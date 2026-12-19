package omp

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"agentregistry/internal/adapter"
	"gopkg.in/yaml.v3"
)

const (
	ompAgentDirEnv = "PI_CODING_AGENT_DIR"
	ompModelsFile  = "models.yml"
)

// modelsOverlay is a per-driver view of OMP's agent directory. OMP has no CLI
// overlay for models.yml (--config only covers config.yml), so a compatibility
// fix is applied to a private copy while all other agent state is linked back
// to the user's normal directory.
type modelsOverlay struct {
	mu  sync.Mutex
	key string
	dir string
}

func (m *modelsOverlay) close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dir == "" {
		return nil
	}
	dir := m.dir
	m.dir = ""
	m.key = ""
	return os.RemoveAll(dir)
}

func (m *modelsOverlay) prepare(cfg adapter.Config) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	sourceDir, ok := ompSourceAgentDir(cfg)
	if !ok {
		return m.clearLocked()
	}
	provider, model := selectedOMPModel(cfg)
	if provider == "" && model == "" {
		return m.clearLocked()
	}
	modelsPath := filepath.Join(sourceDir, ompModelsFile)
	original, err := os.ReadFile(modelsPath)
	if errors.Is(err, os.ErrNotExist) {
		return m.clearLocked()
	}
	if err != nil {
		return "", fmt.Errorf("omp: read models config: %w", err)
	}
	patched, changed, err := disableStoreCompat(original, provider, model)
	if err != nil {
		return "", fmt.Errorf("omp: prepare model compatibility: %w", err)
	}
	if !changed {
		return m.clearLocked()
	}

	sum := sha256.Sum256(original)
	key := strings.Join([]string{sourceDir, provider, model, fmt.Sprintf("%x", sum)}, "\x00")
	if m.dir != "" && m.key == key {
		return m.dir, nil
	}

	dir, err := createAgentOverlay(sourceDir, patched)
	if err != nil {
		return "", err
	}
	old := m.dir
	m.dir = dir
	m.key = key
	if old != "" {
		_ = os.RemoveAll(old)
	}
	return dir, nil
}

func (m *modelsOverlay) clearLocked() (string, error) {
	if m.dir == "" {
		return "", nil
	}
	old := m.dir
	m.dir = ""
	m.key = ""
	return "", os.RemoveAll(old)
}

// ompSourceAgentDir mirrors the default OMP state location. Profile runs are
// deliberately left alone: OMP replaces PI_CODING_AGENT_DIR when --profile is
// active, so applying an isolated view there would silently lose profile
// semantics rather than fix compatibility.
func ompSourceAgentDir(cfg adapter.Config) (string, bool) {
	for _, arg := range cfg.StringSlice("args") {
		if arg == "--profile" || strings.HasPrefix(arg, "--profile=") {
			return "", false
		}
	}
	for _, name := range []string{"OMP_PROFILE", "PI_PROFILE"} {
		if profile := strings.TrimSpace(os.Getenv(name)); profile != "" && profile != "default" {
			return "", false
		}
	}
	if dir := strings.TrimSpace(os.Getenv(ompAgentDirEnv)); dir != "" {
		return adapter.ExpandHome(dir), true
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	configDir := strings.TrimSpace(os.Getenv("PI_CONFIG_DIR"))
	if configDir == "" {
		configDir = ".omp"
	}
	return filepath.Join(home, configDir, "agent"), true
}

func selectedOMPModel(cfg adapter.Config) (provider, model string) {
	provider = strings.TrimSpace(cfg.String("provider", ""))
	model = strings.TrimSpace(cfg.String("model", ""))
	if model == "" {
		return provider, ""
	}
	if p, rest, ok := strings.Cut(model, "/"); ok && p != "" {
		if provider == "" {
			provider = p
		}
		if provider == p {
			model = rest
		}
	}
	return provider, stripThinkingSuffix(model)
}

func stripThinkingSuffix(model string) string {
	i := strings.LastIndexByte(model, ':')
	if i <= 0 {
		return model
	}
	switch model[i+1:] {
	case "off", "minimal", "low", "medium", "high", "xhigh", "max", "persistent", "auto":
		return model[:i]
	default:
		return model
	}
}

// disableStoreCompat adds the compatibility switch OMP otherwise lacks for
// custom OpenAI-compatible gateways such as LiteLLM. The flag controls
// whether OMP sends `store: false`; omitting it is semantically equivalent on
// OpenAI and is required by providers that reject the parameter.
func disableStoreCompat(data []byte, provider, model string) ([]byte, bool, error) {
	var root map[string]any
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, false, err
	}
	providers, ok := stringMap(root["providers"])
	if !ok {
		return data, false, nil
	}
	if provider == "" {
		var matches []string
		for name, raw := range providers {
			pcfg, ok := stringMap(raw)
			if !ok {
				continue
			}
			if modelMatchesProvider(pcfg, model) {
				matches = append(matches, name)
			}
		}
		if len(matches) != 1 {
			return data, false, nil
		}
		provider = matches[0]
	}
	pcfg, ok := stringMap(providers[provider])
	if !ok {
		return data, false, nil
	}

	modelCfg := findModelConfig(pcfg, model)
	modelOverride := findModelOverride(pcfg, model)
	if hasCompatKey(pcfg, "supportsStore") ||
		hasCompatKey(modelCfg, "supportsStore") ||
		hasCompatKey(modelOverride, "supportsStore") {
		return data, false, nil
	}

	api := stringValue(pcfg["api"])
	if modelCfg != nil {
		if v := stringValue(modelCfg["api"]); v != "" {
			api = v
		}
	}
	if modelOverride != nil {
		if v := stringValue(modelOverride["api"]); v != "" {
			api = v
		}
	}
	providerType := stringValue(pcfg["type"])
	if api != "openai-completions" && !(api == "" && providerType == "litellm") {
		return data, false, nil
	}

	compat := map[string]any{}
	if raw, exists := pcfg["compat"]; exists && raw != nil {
		var ok bool
		compat, ok = stringMap(raw)
		if !ok {
			return data, false, nil
		}
	}
	compat["supportsStore"] = false
	pcfg["compat"] = compat
	out, err := yaml.Marshal(root)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

func modelMatchesProvider(provider map[string]any, model string) bool {
	if model == "" {
		return true
	}
	if findModelConfig(provider, model) != nil || findModelOverride(provider, model) != nil {
		return true
	}
	return false
}

func findModelConfig(provider map[string]any, model string) map[string]any {
	if model == "" {
		return nil
	}
	items, _ := provider["models"].([]any)
	var match map[string]any
	for _, item := range items {
		cfg, ok := stringMap(item)
		if !ok {
			continue
		}
		if stringValue(cfg["id"]) != model {
			continue
		}
		if match != nil {
			return nil
		}
		match = cfg
	}
	return match
}

func findModelOverride(provider map[string]any, model string) map[string]any {
	if model == "" {
		return nil
	}
	overrides, ok := stringMap(provider["modelOverrides"])
	if !ok {
		return nil
	}
	cfg, _ := stringMap(overrides[model])
	return cfg
}

func hasCompatKey(cfg map[string]any, key string) bool {
	if cfg == nil {
		return false
	}
	compat, ok := stringMap(cfg["compat"])
	if !ok {
		return false
	}
	_, exists := compat[key]
	return exists
}

func stringMap(value any) (map[string]any, bool) {
	m, ok := value.(map[string]any)
	return m, ok
}

func stringValue(value any) string {
	s, _ := value.(string)
	return strings.TrimSpace(s)
}

func createAgentOverlay(sourceDir string, modelsYAML []byte) (string, error) {
	dir, err := os.MkdirTemp("", "agent-registry-omp-")
	if err != nil {
		return "", fmt.Errorf("omp: create isolated config directory: %w", err)
	}
	cleanup := func(cause error) (string, error) {
		_ = os.RemoveAll(dir)
		return "", cause
	}
	if err := os.WriteFile(filepath.Join(dir, ompModelsFile), modelsYAML, 0o600); err != nil {
		return cleanup(fmt.Errorf("omp: write isolated models config: %w", err))
	}
	entries, err := os.ReadDir(sourceDir)
	if err != nil {
		return cleanup(fmt.Errorf("omp: read agent directory: %w", err))
	}
	for _, entry := range entries {
		if entry.Name() == ompModelsFile {
			continue
		}
		target := filepath.Join(sourceDir, entry.Name())
		link := filepath.Join(dir, entry.Name())
		if err := os.Symlink(target, link); err != nil {
			return cleanup(fmt.Errorf("omp: isolate agent state %s: %w", entry.Name(), err))
		}
	}
	return dir, nil
}

func configWithEnv(cfg adapter.Config, key, value string) adapter.Config {
	raw := make(map[string]any, len(cfg.Raw)+1)
	for k, v := range cfg.Raw {
		raw[k] = v
	}
	env := cfg.StringMap("env")
	env[key] = value
	raw["env"] = env
	return adapter.Config{Raw: raw}
}
