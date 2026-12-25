package hubapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"zinta/internal/protocol"
)

func TestCreateAndPatchAgentAllowsUnicodeDisplayName(t *testing.T) {
	t.Parallel()
	s, st := newTestServer(t)
	u, token := seedUser(t, st, "u-display-name", "owner")
	createBody := `{"name":"Luca 财务分析 · 智能体","type":"codex","description":"finance","visibility":"private","conn":{"mode":"ws-connector","native":{"workdir":"/tmp"}}}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents", strings.NewReader(createBody))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	var created protocol.Agent
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Name != "Luca 财务分析 · 智能体" || created.OwnerID != u.ID {
		t.Fatalf("created agent = %+v", created)
	}
	patchBody := `{"name":"Luca / 财务分析 (v2)"}`
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/agents/"+created.ID, strings.NewReader(patchBody))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d: %s", rec.Code, rec.Body.String())
	}
	var patched protocol.Agent
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatal(err)
	}
	if patched.Name != "Luca / 财务分析 (v2)" {
		t.Fatalf("patched name = %q", patched.Name)
	}
}

func TestValidateAgentName(t *testing.T) {
	tests := []struct {
		name string
		want string
		ok   bool
	}{
		{name: "Luca 财务分析 / 智能体", want: "Luca 财务分析 / 智能体", ok: true},
		{name: "  Luca (Finance)  ", want: "Luca (Finance)", ok: true},
		{name: "   ", ok: false},
		{name: strings.Repeat("名", 65), ok: false},
	}
	for _, tc := range tests {
		got, err := validateAgentName(tc.name)
		if tc.ok && (err != nil || got != tc.want) {
			t.Fatalf("validateAgentName(%q) = %q, %v", tc.name, got, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("validateAgentName(%q) unexpectedly succeeded", tc.name)
		}
	}
}

func TestPatchAndForceDeleteAgent(t *testing.T) {
	t.Parallel()
	s, st := newTestServer(t)
	u, token := seedUser(t, st, "u-owner", "owner")
	now := protocol.Now()
	agent := protocol.Agent{
		ID: "ag-edit", Name: "before", OwnerID: u.ID, Type: "codex",
		Description: "old", Visibility: protocol.VisibilityPrivate,
		Conn:   protocol.Conn{Mode: protocol.ConnModeWS, Native: map[string]any{"model": "old", "approvalPolicy": "ask"}},
		Policy: protocol.AgentPolicy{MaxTurnsPerSession: 1},
		Status: protocol.StatusOffline, CreatedAt: now, UpdatedAt: now,
	}
	if err := st.CreateAgent(t.Context(), agent); err != nil {
		t.Fatal(err)
	}
	body := `{"name":"after","description":"new","visibility":"public","conn":{"native":{"model":"new","approvalPolicy":"ai"}},"policy":{"maxTurnsPerSession":5,"maxDurationSeconds":60}}`
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/agents/"+agent.ID, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d: %s", rec.Code, rec.Body.String())
	}
	var got protocol.Agent
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "after" || got.Description != "new" || got.Visibility != protocol.VisibilityPublic {
		t.Fatalf("patched agent = %+v", got)
	}
	if got.Conn.Native["model"] != "new" || got.Conn.Native["approvalPolicy"] != "ai" || got.Policy.MaxTurnsPerSession != 5 {
		t.Fatalf("patched runtime config = %+v policy=%+v", got.Conn.Native, got.Policy)
	}

	// An active session requires force=1. The desktop edit/delete flow uses
	// force after its explicit confirmation, so the user is not stranded by an
	// old session that cannot be deleted after the Agent is removed.
	session := protocol.Session{
		ID: "cs-edit", AgentID: agent.ID, UserID: u.ID, Status: protocol.SessionActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := st.CreateSession(t.Context(), session); err != nil {
		t.Fatal(err)
	}
	del := httptest.NewRequest(http.MethodDelete, "/api/v1/agents/"+agent.ID+"?force=1", nil)
	del.Header.Set("Authorization", "Bearer "+token)
	delRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(delRec, del)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status = %d: %s", delRec.Code, delRec.Body.String())
	}
	if _, err := st.AgentByID(t.Context(), agent.ID); err == nil {
		t.Fatal("deleted agent still exists")
	}
}
