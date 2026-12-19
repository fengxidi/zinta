package runner

import (
	"context"
	"iter"
	"testing"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

type modelControlDriver struct{}

func (modelControlDriver) Name() string                  { return "model-control-test" }
func (modelControlDriver) Validate(adapter.Config) error { return nil }
func (modelControlDriver) Detect(context.Context, adapter.Config) (adapter.DetectInfo, error) {
	return adapter.DetectInfo{}, nil
}
func (modelControlDriver) Models(context.Context, adapter.Config) ([]adapter.ModelOption, error) {
	return []adapter.ModelOption{{Value: "openwebui/gemini-4-carbon", Label: "openwebui / gemini-4-carbon"}}, nil
}
func (modelControlDriver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true}
}
func (modelControlDriver) ChatStream(context.Context, adapter.Config, adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	return func(func(adapter.Event) bool) {}, nil
}

func TestControlModelsUsesDiscoverer(t *testing.T) {
	typeName := protocol.NewID("models-test")
	adapter.Register(typeName, func(adapter.Config) (adapter.Driver, error) { return modelControlDriver{}, nil })
	r, err := New(Config{HubURL: "http://example.invalid", Key: "test", StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	resp := r.handleControl(context.Background(), controlRequest{Op: "models", Type: typeName, Config: map[string]any{}})
	if !resp.OK || len(resp.Models) != 1 || resp.Models[0].Value != "openwebui/gemini-4-carbon" {
		t.Fatalf("response = %+v", resp)
	}
}
