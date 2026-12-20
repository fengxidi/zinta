package runner

import (
	"context"
	"iter"
	"testing"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

type sessionControlDriver struct {
	deleted *string
}

func (sessionControlDriver) Name() string                  { return "session-control-test" }
func (sessionControlDriver) Validate(adapter.Config) error { return nil }
func (sessionControlDriver) Detect(context.Context, adapter.Config) (adapter.DetectInfo, error) {
	return adapter.DetectInfo{}, nil
}
func (sessionControlDriver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true, Sessions: true}
}
func (sessionControlDriver) ChatStream(context.Context, adapter.Config, adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	return func(func(adapter.Event) bool) {}, nil
}
func (sessionControlDriver) Sessions(context.Context, adapter.Config) ([]adapter.SessionInfo, error) {
	return []adapter.SessionInfo{{ID: "native-1", Title: "Native"}}, nil
}
func (d sessionControlDriver) DeleteSession(_ context.Context, _ adapter.Config, sessionID string) error {
	*d.deleted = sessionID
	return nil
}

func TestControlSessionsExposeAndDeleteNativeSession(t *testing.T) {
	typeName := protocol.NewID("sessions-test")
	deleted := ""
	adapter.Register(typeName, func(adapter.Config) (adapter.Driver, error) {
		return sessionControlDriver{deleted: &deleted}, nil
	})
	r, err := New(Config{HubURL: "http://example.invalid", Key: "test", StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	listed := r.handleControl(context.Background(), controlRequest{Op: "sessions", Type: typeName, Config: map[string]any{}})
	if !listed.OK || len(listed.Sessions) != 1 || !listed.Sessions[0].Deletable {
		t.Fatalf("sessions response = %+v", listed)
	}
	removed := r.handleControl(context.Background(), controlRequest{
		Op: "delete-session", Type: typeName, Config: map[string]any{}, SessionID: "native-1",
	})
	if !removed.OK || deleted != "native-1" {
		t.Fatalf("delete response = %+v, deleted = %q", removed, deleted)
	}
}
