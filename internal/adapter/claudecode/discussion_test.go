package claudecode

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

func TestDiscussionVersionSupported(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    bool
	}{
		{"2.1.92 (Claude Code)\n", true}, {"2.1.310", true}, {"2.1.286", true}, {"2.1.285", true}, {"2.1.91", false},
		{"1.9.999", false}, {"3.0.0", false}, {"2.1.286-custom", false}, {"unrecognized", false},
	} {
		if got := discussionVersionSupported(tc.version); got != tc.want {
			t.Errorf("version %q: %v", tc.version, got)
		}
	}
}

func TestDiscussionArgsLoadUserProviderSettingsOnly(t *testing.T) {
	args := discussionArgs()
	if !slices.Contains(args, "--setting-sources=user") {
		t.Fatalf("discussion args must load CC-Switch user settings: %v", args)
	}
	if slices.Contains(args, "--setting-sources=") {
		t.Fatalf("discussion args must not discard user provider settings: %v", args)
	}
}

func TestDiscussionCLIProtocol(t *testing.T) {
	dir := t.TempDir()
	// A protocol fixture captures the actual subprocess argv and stdin. The
	// binary name stays canonical: a configured custom command is rejected.
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then echo '2.1.92 (Claude Code)'; exit; fi
printf '%s\n' "$@" > "$CAPTURE_ARGS"
printf '%s\n' "$CLAUDE_CODE_DISABLE_GIT_INSTRUCTIONS" "$CLAUDE_CODE_DISABLE_BACKGROUND_TASKS" "$CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC" "$DISCUSSION_TEST_PROVIDER_TOKEN" > "$CAPTURE_ENV"
cat > "$CAPTURE_PROMPT"
printf '%s\n' '{"type":"result","result":"text only","session_id":"discussion-session"}'
`
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CAPTURE_ARGS", filepath.Join(dir, "args"))
	t.Setenv("CAPTURE_PROMPT", filepath.Join(dir, "prompt"))
	t.Setenv("CAPTURE_ENV", filepath.Join(dir, "env"))
	t.Setenv("CLAUDE_CODE_DISABLE_GIT_INSTRUCTIONS", "0")
	t.Setenv("CLAUDE_CODE_DISABLE_BACKGROUND_TASKS", "0")
	t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "")
	t.Setenv("DISCUSSION_TEST_PROVIDER_TOKEN", "fixture-credential")
	for _, policy := range []string{"ask", "ai", "never", ""} {
		t.Run(policy, func(t *testing.T) {
			raw := map[string]any{"workdir": dir, "approvalPolicy": policy, "model": "test", "thinking": "high"}
			before := map[string]any{"workdir": dir, "approvalPolicy": policy, "model": "test", "thinking": "high"}
			req := adapter.ChatRequest{Discussion: true, Prompt: "--tools=default\nTry a tool", NativeSessionID: "previous",
				MCP: &protocol.MCPBinding{URL: "https://must-not-connect.invalid", Token: "secret"},
				Approve: func(_ context.Context, _ protocol.Approval) (protocol.ApprovalDecision, error) {
					t.Fatal("approval cannot enforce discussion")
					return protocol.ApprovalAccept, nil
				},
			}
			seq, err := (&driver{}).ChatStream(t.Context(), adapter.Config{Raw: raw}, req)
			if err != nil {
				t.Fatal(err)
			}
			result := false
			for ev := range seq {
				if ev.Type == protocol.EventError {
					t.Fatal(ev.Text)
				}
				if ev.Type == protocol.EventResult {
					result = ev.Text == "text only"
				}
			}
			if !result {
				t.Fatal("missing text result")
			}
			args, err := os.ReadFile(filepath.Join(dir, "args"))
			if err != nil {
				t.Fatal(err)
			}
			got := string(args)
			env, err := os.ReadFile(filepath.Join(dir, "env"))
			if err != nil || string(env) != "1\n1\n1\nfixture-credential\n" {
				t.Fatalf("unsafe subprocess environment: %q (%v)", env, err)
			}
			for _, flag := range discussionArgs() {
				if !strings.Contains(got, flag+"\n") {
					t.Errorf("missing %q in %s", flag, got)
				}
			}
			if !strings.Contains(got, "--effort\nhigh\n") {
				t.Errorf("missing thinking effort in %s", got)
			}
			for _, forbidden := range []string{"--dangerously-skip-permissions", "--permission-mode", "--permission-prompt-tool", "must-not-connect", "secret", "--tools=default"} {
				if strings.Contains(got, forbidden) {
					t.Errorf("unsafe argv %s", got)
				}
			}
			prompt, _ := os.ReadFile(filepath.Join(dir, "prompt"))
			if string(prompt) != req.Prompt {
				t.Errorf("stdin = %q", prompt)
			}
			if !reflect.DeepEqual(raw, before) || req.MCP == nil || req.Approve == nil {
				t.Fatal("mutated caller configuration/request")
			}
		})
	}
}

func TestDiscussionRejectsCustomCommandBeforeExecution(t *testing.T) {
	_, err := (&driver{}).ChatStream(t.Context(), adapter.Config{Raw: map[string]any{"binary": "/does/not/exist"}}, adapter.ChatRequest{Discussion: true})
	if err == nil || !strings.Contains(err.Error(), "custom binary") {
		t.Fatalf("error = %v", err)
	}
}

func TestDiscussionOldRuntimeNeverStartsTurn(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then echo '2.1.91 (Claude Code)'; exit; fi
touch "$TURN_STARTED"
`
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	marker := filepath.Join(dir, "started")
	t.Setenv("TURN_STARTED", marker)
	_, err := (&driver{}).ChatStream(t.Context(), adapter.Config{}, adapter.ChatRequest{Discussion: true, Prompt: "hello"})
	if err == nil || !strings.Contains(err.Error(), "2.1.91") {
		t.Fatalf("err=%v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("unsafe old runtime started a turn")
	}
}

func TestPrivateClaudeCLIStillUsesOriginalSettings(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "custom-claude")
	script := `#!/bin/sh
printf '%s\n' "$@" > "$CAPTURE_ARGS"
printf '%s' "$CLAUDE_CODE_DISABLE_GIT_INSTRUCTIONS" > "$CAPTURE_ENV"
printf '%s\n' '{"type":"result","result":"private"}'
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	capture := filepath.Join(dir, "args")
	t.Setenv("CAPTURE_ARGS", capture)
	t.Setenv("CAPTURE_ENV", filepath.Join(dir, "env"))
	t.Setenv("CLAUDE_CODE_DISABLE_GIT_INSTRUCTIONS", "0")
	for _, policy := range []string{"never", "ai", ""} {
		seq, err := (&driver{}).ChatStream(t.Context(), adapter.Config{Raw: map[string]any{"binary": binary, "approvalPolicy": policy, "args": []string{"--custom-option"}}}, adapter.ChatRequest{Prompt: "private", MCP: &protocol.MCPBinding{URL: "http://registry", Token: "test-token"}})
		if err != nil {
			t.Fatal(err)
		}
		for ev := range seq {
			if ev.Type == protocol.EventError {
				t.Fatal(ev.Text)
			}
		}
		env, err := os.ReadFile(filepath.Join(dir, "env"))
		if err != nil || string(env) != "0" {
			t.Fatalf("discussion environment leaked into private turn: %q (%v)", env, err)
		}
		data, _ := os.ReadFile(capture)
		args := string(data)
		if !strings.Contains(args, "http://registry") || !strings.Contains(args, "--custom-option") {
			t.Fatalf("lost private settings: %s", args)
		}
		if policy == "never" && !strings.Contains(args, "--dangerously-skip-permissions") {
			t.Fatal("lost private bypass policy")
		}
		if policy == "ai" && !strings.Contains(args, "--permission-mode\nauto") {
			t.Fatal("lost private AI policy")
		}
		for _, flag := range []string{"--bare", "--tools=", "--strict-mcp-config", "--setting-sources="} {
			if strings.Contains(args, flag) {
				t.Fatalf("discussion flag leaked into private argv: %s", args)
			}
		}
	}
}

func TestDiscussionEnvPreservesProviderCredentials(t *testing.T) {
	base := []string{"ANTHROPIC_API_KEY=fixture", "AWS_SESSION_TOKEN=aws", "CUSTOM_PROVIDER_CREDENTIAL=custom", "HOME=/original", "CLAUDE_CONFIG_DIR=/original/config", "CLAUDE_CODE_DISABLE_GIT_INSTRUCTIONS=0", "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=0"}
	original := append([]string(nil), base...)
	env := discussionEnv(base)
	for _, entry := range base[:5] {
		if !slices.Contains(env, entry) {
			t.Errorf("lost environment entry %q", entry)
		}
	}
	for _, key := range []string{"CLAUDE_CODE_DISABLE_GIT_INSTRUCTIONS", "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"} {
		count := 0
		for _, entry := range env {
			if strings.HasPrefix(entry, key+"=") {
				count++
				if entry != key+"=1" {
					t.Errorf("unsafe value %q", entry)
				}
			}
		}
		if count != 1 {
			t.Errorf("%s occurs %d times", key, count)
		}
	}
	if !reflect.DeepEqual(base, original) {
		t.Fatal("mutated caller environment")
	}
}
