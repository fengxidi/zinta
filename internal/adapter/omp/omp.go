// Package omp drives oh-my-pi through its native ACP server (`omp acp`).
//
// OMP is a Pi-compatible coding agent, but its ACP entrypoint is the better
// integration point for this Runner: it provides real bidirectional permission
// requests, session/load continuation and client-supplied HTTP MCP servers.
// Verified against omp 19.6.1 (ACP protocol 1).
package omp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/adapter/acp"
	"agentregistry/internal/adapter/nativehistory"
	"agentregistry/internal/protocol"
)

const (
	defaultBinary = "omp"
	// minDiscussionVersion is the oldest OMP release whose combined ACP,
	// no-tools/--tools= and startup-discovery switches were verified here.
	minDiscussionVersion = "19.6.1"
)

func init() {
	adapter.Register("omp", func(cfg adapter.Config) (adapter.Driver, error) {
		return &driver{}, nil
	})
}

type driver struct {
	overlay modelsOverlay
}

func (d *driver) Name() string { return "omp" }

func (d *driver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true, Sessions: true, Discussion: true}
}

func (d *driver) Validate(cfg adapter.Config) error {
	bin := cfg.String("binary", defaultBinary)
	if strings.TrimSpace(bin) == "" {
		return errors.New("omp: binary must not be empty")
	}
	if strings.ContainsAny(bin, ";|&$`\n") {
		return errors.New("omp: binary must not contain shell metacharacters")
	}
	args := cfg.StringSlice("args")
	if len(args) > 32 {
		return errors.New("omp: at most 32 extra args")
	}
	for _, a := range args {
		if strings.ContainsAny(a, ";|&$`\n") {
			return fmt.Errorf("omp: arg %q contains shell metacharacters", a)
		}
	}
	if rawArgs, ok := cfg.Raw["args"].([]any); ok {
		if len(rawArgs) > 32 {
			return errors.New("omp: at most 32 extra args")
		}
		for _, item := range rawArgs {
			if _, ok := item.(string); !ok {
				return errors.New("omp: args must be strings")
			}
		}
	}
	switch policy := cfg.String("approvalPolicy", ""); policy {
	case "", "ask", "never":
	case "ai":
		return errors.New("omp: interactive AI approval is not exposed by the omp CLI; choose request approval or full access")
	default:
		return errors.New(`omp: approvalPolicy must be "ask" or "never"`)
	}
	return nil
}

func (d *driver) Detect(ctx context.Context, cfg adapter.Config) (adapter.DetectInfo, error) {
	bin := cfg.String("binary", defaultBinary)
	path, err := exec.LookPath(bin)
	if err != nil {
		return adapter.DetectInfo{}, fmt.Errorf("omp: %s not found on PATH", bin)
	}
	if _, err := adapter.Workdir("omp", cfg.String("workdir", "")); err != nil {
		return adapter.DetectInfo{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, "--version").Output()
	if err != nil {
		return adapter.DetectInfo{Detail: "oh-my-pi found at " + path + " (version probe failed)"}, nil
	}
	version := strings.TrimSpace(string(out))
	if version == "" {
		return adapter.DetectInfo{Detail: "oh-my-pi found at " + path + " (empty version probe; ACP mode)"}, nil
	}
	return adapter.DetectInfo{Version: version, Detail: version + " at " + path + " (ACP mode)"}, nil
}

// Models reads OMP's configured model catalog. Selectors already include the
// provider prefix and are the exact value accepted by --model and ACP config.
func (d *driver) Models(ctx context.Context, cfg adapter.Config) ([]adapter.ModelOption, error) {
	bin := cfg.String("binary", defaultBinary)
	path, err := exec.LookPath(bin)
	if err != nil {
		return nil, fmt.Errorf("omp: %s not found on PATH", bin)
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, "models", "--json", "--no-extensions").Output()
	if err != nil {
		return nil, fmt.Errorf("omp: list models: %w", err)
	}
	return parseModelsCatalog(out)
}

// Sessions exposes OMP's own session store for the agent's working directory.
// It deliberately avoids the model overlay used for turns: the overlay points
// PI_CODING_AGENT_DIR at a temporary config and would hide the user's real
// native conversation history.
func (d *driver) Sessions(ctx context.Context, cfg adapter.Config) ([]adapter.SessionInfo, error) {
	if sessions, err := nativehistory.ListPiStyleSessions(ompNativeSessionRoots(cfg), cfg.String("workdir", ""), 100); err == nil && len(sessions) > 0 {
		return sessions, nil
	}
	discoverer, ok := acp.NewDriver().(adapter.SessionDiscoverer)
	if !ok {
		return nil, errors.New("omp: ACP session discovery is unavailable")
	}
	return discoverer.Sessions(ctx, d.acpConfig(cfg, adapter.ChatRequest{}))
}

// SessionHistory replays one OMP native conversation through ACP session/load.
func (d *driver) SessionHistory(ctx context.Context, cfg adapter.Config, sessionID string) ([]protocol.Event, error) {
	if events, err := nativehistory.LoadPiStyleHistory(ompNativeSessionRoots(cfg), sessionID); err == nil && len(events) > 0 {
		return events, nil
	}
	loader, ok := acp.NewDriver().(adapter.SessionHistoryLoader)
	if !ok {
		return nil, errors.New("omp: ACP history replay is unavailable")
	}
	return loader.SessionHistory(ctx, d.acpConfig(cfg, adapter.ChatRequest{}), sessionID)
}

func (d *driver) DeleteSession(_ context.Context, cfg adapter.Config, sessionID string) error {
	return nativehistory.DeletePiStyleSession(ompNativeSessionRoots(cfg), sessionID)
}

func parseModelsCatalog(out []byte) ([]adapter.ModelOption, error) {
	var payload struct {
		Models []struct {
			Provider string `json:"provider"`
			ID       string `json:"id"`
			Selector string `json:"selector"`
			Name     string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return nil, fmt.Errorf("decode model catalog: %w", err)
	}
	seen := map[string]bool{}
	models := make([]adapter.ModelOption, 0, len(payload.Models))
	for _, item := range payload.Models {
		value := strings.TrimSpace(item.Selector)
		if value == "" && item.Provider != "" && item.ID != "" {
			value = item.Provider + "/" + item.ID
		}
		if value == "" || seen[value] {
			continue
		}
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = value
		}
		label := name
		if item.Provider != "" && name != value {
			label = item.Provider + " / " + name
		}
		models = append(models, adapter.ModelOption{Value: value, Label: label, Provider: item.Provider})
		seen[value] = true
	}
	return models, nil
}

// ChatStream delegates the wire protocol to the ACP driver after wrapping the
// command as `omp acp`. OMP's ACP server exposes real permission prompts and
// session/load, while the wrapper enforces OMP-specific tool/approval flags.
func (d *driver) ChatStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	if req.Discussion {
		if err := adapter.ValidateDiscussion("omp", cfg); err != nil {
			return nil, err
		}
		if err := checkDiscussionRuntime(ctx, cfg.String("binary", defaultBinary)); err != nil {
			return nil, err
		}
		req.MCP = nil
		req.Approve = nil
	}
	acpReq := req
	// The ACP driver's own discussion policy is intentionally stricter and
	// rejects every generic ACP binary. OMP has already validated its static
	// isolation above, so present this turn as a normal ACP request after the
	// isolation flags have been added.
	acpReq.Discussion = false
	acpCfg := d.acpConfig(cfg, req)
	overlayDir, err := d.overlay.prepare(cfg)
	if err != nil {
		return nil, err
	}
	if overlayDir != "" {
		acpCfg = configWithEnv(acpCfg, "PI_CODING_AGENT_DIR", overlayDir)
	}
	return acp.NewDriver().ChatStream(ctx, acpCfg, acpReq)
}

// Close removes the isolated OMP config view created for the last turn.
func (d *driver) Close() error {
	return d.overlay.close()
}

func (d *driver) acpConfig(cfg adapter.Config, req adapter.ChatRequest) adapter.Config {
	raw := make(map[string]any, len(cfg.Raw)+4)
	for key, value := range cfg.Raw {
		raw[key] = value
	}
	raw["binary"] = cfg.String("binary", defaultBinary)
	raw["args"] = d.buildArgs(cfg, req)
	// The ACP driver's default permission is permissive. OMP always supplies
	// an explicit approval policy below, so deny is only a fail-closed guard
	// for a malformed or future programmatic request.
	raw["permission"] = "deny"
	// OMP uses ACP elicitation forms for non-bash tool approvals (notably
	// edit/write). Advertise support only for the OMP wrapper so generic ACP
	// agents keep their previous handshake behavior.
	raw["elicitation"] = true
	if req.Discussion {
		// Discussion turns never get an approval callback. Force ask so a
		// hypothetical permission request is declined rather than auto-allowed.
		raw["approvalPolicy"] = "ask"
	} else if cfg.String("approvalPolicy", "") == "never" {
		raw["approvalPolicy"] = "never"
	} else {
		raw["approvalPolicy"] = "ask"
	}
	return adapter.Config{Raw: raw}
}

// buildArgs applies the OMP envelope and returns only arguments after the
// configured binary. User arguments are accepted for ordinary private turns;
// discussion turns reject them in ValidateDiscussion.
func (d *driver) buildArgs(cfg adapter.Config, req adapter.ChatRequest) []string {
	args := []string{"acp"}
	if provider := cfg.String("provider", ""); provider != "" {
		args = append(args, "--provider", provider)
	}
	if model := cfg.String("model", ""); model != "" {
		args = append(args, "--model", model)
	}
	if thinking := cfg.String("thinking", ""); thinking != "" {
		args = append(args, "--thinking", thinking)
	}
	// ACP cannot draw OMP's PTY bash UI. The CLI's own switch disables it
	// without affecting ordinary subprocess tools.
	args = append(args, "--no-pty")
	args = append(args, cfg.StringSlice("args")...)

	if req.Discussion {
		// --no-tools makes discovery stop before MCP/LSP/extension/custom
		// tool/memory loading; the additional switches close filesystem
		// instruction discovery and nonessential startup helpers. MCP is
		// supplied only by ACP session/new, which is empty on discussion turns.
		args = append(args,
			"--no-tools", "--tools=",
			"--no-extensions", "--no-skills", "--no-rules",
			"--no-context-files", "--no-lsp", "--offline",
		)
	}
	if !req.Discussion && cfg.String("approvalPolicy", "") == "never" {
		args = append(args, "--approval-mode", "yolo")
	} else {
		// OMP maps this to ACP session/request_permission. For discussion it
		// is a fail-closed default because no approval callback is available.
		args = append(args, "--approval-mode", "always-ask")
	}
	return args
}

var ompVersionPattern = regexp.MustCompile(`^\s*(?:omp/)?(\d+)\.(\d+)\.(\d+)(?:[^0-9].*)?$`)

func discussionVersionSupported(version string) bool {
	parts := ompVersionPattern.FindStringSubmatch(strings.TrimSpace(version))
	if len(parts) != 4 {
		return false
	}
	major, _ := strconv.Atoi(parts[1])
	minor, _ := strconv.Atoi(parts[2])
	patch, _ := strconv.Atoi(parts[3])
	// 19.6.1 is the oldest installed release verified with the complete
	// no-tools/--tools= and startup-discovery switch set. Unknown major
	// releases fail closed until their combination is reviewed.
	return major == 19 && (minor > 6 || minor == 6 && patch >= 1)
}

func checkDiscussionRuntime(ctx context.Context, binary string) error {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, binary, "--version").Output()
	if err != nil {
		return fmt.Errorf("omp: discussion runtime version check failed: %w", err)
	}
	version := strings.TrimSpace(string(out))
	if !discussionVersionSupported(version) {
		if len(version) > 100 {
			version = version[:100]
		}
		return fmt.Errorf("omp: discussion requires oh-my-pi %s or newer on major 19; detected %q", minDiscussionVersion, version)
	}
	return nil
}
