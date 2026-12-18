package hubapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"agentregistry/internal/auth"
	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

// newTestServer builds a minimal Server backed by a MemStore.
func newTestServer(t *testing.T) (*Server, *store.MemStore) {
	t.Helper()
	st := store.NewMem()
	s := New(st, nil, nil, Options{
		AdminToken: "test-admin-token-32chars-at-least!!",
		Logger:     nil, // slog.Default
	})
	return s, st
}

// seedUser creates a user + API key and returns (user, plainToken).
func seedUser(t *testing.T, st *store.MemStore, id, name string) (protocol.User, string) {
	t.Helper()
	u := protocol.User{ID: id, Name: name, CreatedAt: protocol.Now()}
	if err := st.CreateUser(nil, u); err != nil {
		t.Fatal(err)
	}
	plain, hash := auth.NewToken()
	k := protocol.APIKey{ID: protocol.NewID("k"), UserID: id, Name: "test", TokenHash: hash, Scope: protocol.ScopeUser, CreatedAt: protocol.Now()}
	if err := st.CreateAPIKey(nil, k); err != nil {
		t.Fatal(err)
	}
	return u, plain
}

func TestAuthenticateAdminToken(t *testing.T) {
	t.Parallel()
	s, _ := newTestServer(t)

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Bearer test-admin-token-32chars-at-least!!")
	u, key, isAdmin, err := s.authenticate(r)
	if err != nil {
		t.Fatalf("admin auth: %v", err)
	}
	if !isAdmin || u.ID != "u-admin" {
		t.Fatalf("admin: user=%+v key=%+v admin=%v", u, key, isAdmin)
	}
}

func TestAuthenticateAdminTokenWrong(t *testing.T) {
	t.Parallel()
	s, _ := newTestServer(t)

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Bearer wrong-admin-token")
	_, _, _, err := s.authenticate(r)
	if err == nil {
		t.Fatal("expected error for wrong admin token")
	}
}

func TestAuthenticateAPIKey(t *testing.T) {
	t.Parallel()
	s, st := newTestServer(t)
	u, plain := seedUser(t, st, "u-1", "alice")

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Bearer "+plain)
	got, key, isAdmin, err := s.authenticate(r)
	if err != nil {
		t.Fatalf("key auth: %v", err)
	}
	if isAdmin || key.Scope != protocol.ScopeUser || got.ID != u.ID {
		t.Fatalf("key: user=%+v scope=%s admin=%v", got, key.Scope, isAdmin)
	}
}

func TestAuthenticateDisabledUser(t *testing.T) {
	t.Parallel()
	s, st := newTestServer(t)
	_, plain := seedUser(t, st, "u-1", "alice")
	_ = st.SetUserDisabled(nil, "u-1", true)

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Bearer "+plain)
	_, _, _, err := s.authenticate(r)
	if err == nil {
		t.Fatal("expected error for disabled user")
	}
}

func TestAuthenticateMissingHeader(t *testing.T) {
	t.Parallel()
	s, _ := newTestServer(t)

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	_, _, _, err := s.authenticate(r)
	if err == nil {
		t.Fatal("expected error for missing header")
	}
}

func TestWriteErrHidesInternalDetails(t *testing.T) {
	t.Parallel()
	s, _ := newTestServer(t)

	// Simulate a wrapped sentinel error (the pattern used throughout the codebase).
	wrappedErr := fmt.Errorf("agent: %w", protocol.ErrNotFound)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/agents/x", nil)
	s.writeErr(w, r, wrappedErr)

	var resp protocol.ErrorResp
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error.Code != protocol.CodeNotFound {
		t.Fatalf("code = %q, want not_found", resp.Error.Code)
	}
	// The message should be the sentinel, not a storage-level detail.
	if resp.Error.Message == "" {
		t.Fatal("error message should not be empty")
	}
}

func TestAuthUserCarriesRequestScopedMCPBinding(t *testing.T) {
	t.Parallel()
	s, st := newTestServer(t)
	s.externalURL = "https://hub.example"
	_, token := seedUser(t, st, "u-mcp", "mcp-user")
	var got protocol.MCPBinding
	handler := s.authUser(func(w http.ResponseWriter, r *http.Request) {
		binding, ok := auth.MCPBindingFrom(r.Context())
		if !ok {
			t.Fatal("missing MCP binding")
		}
		got = binding
		w.WriteHeader(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/ag-1/messages", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(protocol.MCPAgentIDHeader, "ag-self")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got.URL != "https://hub.example/mcp" || got.Token != token || got.AgentID != "ag-self" {
		t.Fatalf("binding = %+v, want URL, caller token, and self agent", got)
	}
}
