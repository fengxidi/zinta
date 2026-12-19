package omp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
	"gopkg.in/yaml.v3"
)

const storeCompatFixture = `providers:
  openwebui:
    baseUrl: https://example.test/api/
    api: openai-completions
    apiKey: test-secret
    compat:
      supportsDeveloperRole: false
    models:
      - id: glm-5.4
        name: glm-5.4
  other:
    baseUrl: https://other.test/v1
    api: openai-completions
    models:
      - id: other-model
        name: other-model
`

func TestDisableStoreCompat(t *testing.T) {
	t.Parallel()
	got, changed, err := disableStoreCompat([]byte(storeCompatFixture), "openwebui", "glm-5.4")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected a compatibility override")
	}
	var root map[string]any
	if err := yaml.Unmarshal(got, &root); err != nil {
		t.Fatal(err)
	}
	providers := root["providers"].(map[string]any)
	openwebui := providers["openwebui"].(map[string]any)
	compat := openwebui["compat"].(map[string]any)
	if compat["supportsStore"] != false {
		t.Fatalf("supportsStore = %#v", compat["supportsStore"])
	}
	if compat["supportsDeveloperRole"] != false {
		t.Fatalf("existing compat key lost: %#v", compat)
	}
	if openwebui["apiKey"] != "test-secret" {
		t.Fatalf("apiKey changed: %#v", openwebui["apiKey"])
	}
	other := providers["other"].(map[string]any)
	if _, exists := other["compat"]; exists {
		t.Fatalf("unrelated provider was changed: %#v", other)
	}

	_, changed, err = disableStoreCompat(got, "openwebui", "glm-5.4")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("existing supportsStore must not be overwritten")
	}
}

func TestDisableStoreCompatInfersProvider(t *testing.T) {
	t.Parallel()
	_, changed, err := disableStoreCompat([]byte(storeCompatFixture), "", "glm-5.4")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("unique model should identify its provider")
	}

	_, changed, err = disableStoreCompat([]byte(storeCompatFixture), "openwebui", "missing-model")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("provider-level compatibility should cover a configured provider's model")
	}
}

func TestDisableStoreCompatRespectsExplicitModelOverride(t *testing.T) {
	t.Parallel()
	input := `providers:
  gateway:
    api: openai-completions
    models:
      - id: model-a
        compat:
          supportsStore: true
`
	_, changed, err := disableStoreCompat([]byte(input), "gateway", "model-a")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("explicit model compatibility must be preserved")
	}

	input = `providers:
  gateway:
    api: openai-completions
    modelOverrides:
      model-a:
        compat:
          supportsStore: true
`
	_, changed, err = disableStoreCompat([]byte(input), "gateway", "model-a")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("explicit model override must be preserved")
	}
}

func TestDisableStoreCompatLeavesOtherAPIsAlone(t *testing.T) {
	t.Parallel()
	input := `providers:
  gateway:
    api: anthropic-messages
    models:
      - id: model-a
`
	_, changed, err := disableStoreCompat([]byte(input), "gateway", "model-a")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("non-OpenAI provider must not be changed")
	}
}

func TestChatStreamUsesIsolatedModelsConfig(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	sourceDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(sourceDir, "models.yml"), []byte(storeCompatFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "config.yml"), []byte("theme: dark\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", sourceDir)
	t.Setenv("OMP_PROFILE", "")
	t.Setenv("PI_PROFILE", "")

	dir := t.TempDir()
	envFile := filepath.Join(dir, "env")
	modelsFile := filepath.Join(dir, "models.yml")
	script := filepath.Join(dir, "fake-omp.py")
	const source = `#!/usr/bin/env python3
import json, os, shutil, sys
with open(os.environ["OMP_ENV_FILE"], "w", encoding="utf-8") as f:
    f.write(os.environ.get("PI_CODING_AGENT_DIR", ""))
agent_dir = os.environ.get("PI_CODING_AGENT_DIR", "")
if agent_dir:
    shutil.copyfile(os.path.join(agent_dir, "models.yml"), os.environ["OMP_MODELS_FILE"])
def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()
for line in sys.stdin:
    if not line.strip():
        continue
    msg = json.loads(line)
    method = msg.get("method")
    if method == "initialize":
        send({"jsonrpc":"2.0","id":msg["id"],"result":{"protocolVersion":1}})
    elif method == "session/new":
        send({"jsonrpc":"2.0","id":msg["id"],"result":{"sessionId":"ses-new"}})
    elif method == "session/prompt":
        send({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-new","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}})
        send({"jsonrpc":"2.0","id":msg["id"],"result":{"stopReason":"end_turn"}})
`
	if err := os.WriteFile(script, []byte(source), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMP_ENV_FILE", envFile)
	t.Setenv("OMP_MODELS_FILE", modelsFile)
	cfg := testConfig(map[string]any{
		"binary":         script,
		"workdir":        dir,
		"model":          "openwebui/glm-5.4",
		"approvalPolicy": "ask",
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	drv := &driver{}
	defer drv.Close()
	seq, err := drv.ChatStream(ctx, cfg, adapter.ChatRequest{Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	var events []adapter.Event
	for ev := range seq {
		events = append(events, ev)
	}
	if len(events) == 0 || events[len(events)-1].Type != protocol.EventResult {
		t.Fatalf("events = %+v", events)
	}
	rawEnv, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	overlayDir := strings.TrimSpace(string(rawEnv))
	if overlayDir == "" || overlayDir == sourceDir {
		t.Fatalf("child PI_CODING_AGENT_DIR = %q, source = %q", overlayDir, sourceDir)
	}
	rawModels, err := os.ReadFile(modelsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawModels), "supportsStore: false") {
		t.Fatalf("isolated models.yml did not contain compatibility override:\n%s", rawModels)
	}
	linkTarget, err := os.Readlink(filepath.Join(overlayDir, "config.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if linkTarget != filepath.Join(sourceDir, "config.yml") {
		t.Fatalf("config.yml link = %q", linkTarget)
	}
	if err := drv.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(overlayDir); !os.IsNotExist(err) {
		t.Fatalf("overlay directory was not removed: %v", err)
	}
}
