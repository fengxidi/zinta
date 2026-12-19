package hubapi

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"agentregistry/internal/protocol"
)

func groupRequest(s *Server, token, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}
func TestGroupCRUDAndOwnership(t *testing.T) {
	s, st := newTestServer(t)
	defer s.Close()
	u, token := seedUser(t, st, "group-owner", "group-owner")
	_, other := seedUser(t, st, "other", "other")
	for _, id := range []string{"a", "b"} {
		if err := st.CreateAgent(t.Context(), protocol.Agent{ID: id, OwnerID: u.ID, Name: "name-" + id, Type: "mock", Status: protocol.StatusOnline}); err != nil {
			t.Fatal(err)
		}
	}
	create := func(body string) *httptest.ResponseRecorder {
		return groupRequest(s, token, "POST", "/api/v1/groups", body)
	}
	for _, body := range []string{
		`{"name":"test","members":[{"agentId":"a"},{"agentId":"a"}]}`,
		`{"name":"test","members":[{"agentId":"a"},{"agentId":"b"}],"maxRounds":3}`,
		`{"name":"test","members":[{"agentId":"a"},{"agentId":"b"}],"timeoutSeconds":59}`,
		`{"name":"test","members":[{"agentId":"a"},{"agentId":"b"}],"moderatorAgentId":"unknown"}`,
	} {
		if w := create(body); w.Code != 400 {
			t.Fatalf("invalid request: %d %s", w.Code, w.Body)
		}
	}
	w := create(`{"name":"test","members":[{"agentId":"a","name":"forged","role":"review"},{"agentId":"b"}]}`)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var g protocol.GroupConversation
	if err := json.Unmarshal(w.Body.Bytes(), &g); err != nil {
		t.Fatal(err)
	}
	if g.Version != 1 || g.TimeoutSeconds != 900 || g.MaxRounds != 2 || g.AllowTools || g.Members[0].Name != "name-a" {
		t.Fatalf("defaults/snapshot: %+v", g)
	}
	path := "/api/v1/groups/" + g.ID
	for _, route := range []struct{ method, path, body string }{{"GET", path, ""}, {"PATCH", path, `{"version":1,"name":"stolen"}`}, {"DELETE", path, ""}, {"POST", path + "/archive", `{"version":1}`}, {"GET", path + "/discussions", ""}, {"POST", path + "/discussions", `{"topic":"secret"}`}} {
		if w := groupRequest(s, other, route.method, route.path, route.body); w.Code != 404 {
			t.Fatalf("ownership %s: %d %s", route.path, w.Code, w.Body)
		}
		if w := groupRequest(s, "", route.method, route.path, route.body); w.Code != 401 {
			t.Fatalf("auth: %d", w.Code)
		}
	}
	a, _ := st.AgentByID(t.Context(), "a")
	a.Name = "renamed"
	if err := st.UpdateAgent(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	w = groupRequest(s, token, "PATCH", path, `{"version":1,"maxRounds":1}`)
	if w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body)
	}
	json.Unmarshal(w.Body.Bytes(), &g)
	if g.Version != 2 || g.Members[0].Name != "renamed" || g.Members[0].Role != "review" {
		t.Fatalf("patch snapshots: %+v", g)
	}
	if w := groupRequest(s, token, "PATCH", path, `{"version":1,"name":"stale"}`); w.Code != 409 {
		t.Fatalf("stale: %d", w.Code)
	}
	d := protocol.Discussion{ID: "d-active", GroupID: g.ID, GroupVersion: g.Version, OwnerUserID: u.ID, Status: "pending", Version: 1, CreatedAt: protocol.Now()}
	if _, _, err := st.CreateDiscussion(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	g, _ = st.GroupByID(t.Context(), g.ID)
	if w := groupRequest(s, token, "PATCH", path, fmt.Sprintf(`{"version":%d,"maxRounds":2}`, g.Version)); w.Code != 409 {
		t.Fatalf("active patch: %d %s", w.Code, w.Body)
	}
	if w := groupRequest(s, token, "POST", path+"/archive", fmt.Sprintf(`{"version":%d}`, g.Version)); w.Code != 409 {
		t.Fatalf("active archive: %d %s", w.Code, w.Body)
	}
}

func TestGroupToolModeAllowsNormalAgents(t *testing.T) {
	s, st := newTestServer(t)
	defer s.Close()
	u, token := seedUser(t, st, "tool-owner", "tool-owner")
	for _, a := range []protocol.Agent{
		{ID: "codex", Name: "codex", OwnerID: u.ID, Type: "codex", Status: protocol.StatusOnline},
		{ID: "opencode", Name: "opencode", OwnerID: u.ID, Type: "opencode", Status: protocol.StatusOnline},
	} {
		if err := st.CreateAgent(t.Context(), a); err != nil {
			t.Fatal(err)
		}
	}
	body := `{"name":"tool group","allowTools":true,"members":[{"agentId":"codex","role":"reviewer"},{"agentId":"opencode","role":"implementer"}]}`
	w := groupRequest(s, token, "POST", "/api/v1/groups", body)
	if w.Code != 201 {
		t.Fatalf("create tool group: %d %s", w.Code, w.Body)
	}
	var g protocol.GroupConversation
	if err := json.Unmarshal(w.Body.Bytes(), &g); err != nil {
		t.Fatal(err)
	}
	if !g.AllowTools {
		t.Fatalf("group mode not persisted: %+v", g)
	}
	if w := groupRequest(s, token, "POST", "/api/v1/groups", `{"name":"text group","members":[{"agentId":"codex"},{"agentId":"opencode"}]}`); w.Code != 400 {
		t.Fatalf("pure mode should reject codex/opencode: %d %s", w.Code, w.Body)
	}
	if w := groupRequest(s, token, "PATCH", "/api/v1/groups/"+g.ID, `{"version":1,"allowTools":false}`); w.Code != 400 {
		t.Fatalf("switching to pure mode should revalidate members: %d %s", w.Code, w.Body)
	}
	w = groupRequest(s, token, "GET", "/api/v1/groups/capabilities", "")
	var caps struct {
		Items []struct {
			AgentID        string `json:"agentId"`
			Supported      bool   `json:"supported"`
			ToolsSupported bool   `json:"toolsSupported"`
		} `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &caps); err != nil {
		t.Fatal(err)
	}
	for _, c := range caps.Items {
		if c.AgentID == "codex" && (c.Supported || !c.ToolsSupported) {
			t.Fatalf("codex capability = %+v", c)
		}
	}
}

func TestGroupCapabilitiesAndArchive(t *testing.T) {
	s, st := newTestServer(t)
	defer s.Close()
	u, token := seedUser(t, st, "owner", "owner")
	for _, a := range []protocol.Agent{{ID: "mine", Name: "mine", OwnerID: u.ID, Type: "mock"}, {ID: "hidden", Name: "hidden", OwnerID: "other", Type: "mock", Visibility: protocol.VisibilityPrivate}, {ID: "unsupported", Name: "unsupported", OwnerID: u.ID, Type: "codex"}} {
		if err := st.CreateAgent(t.Context(), a); err != nil {
			t.Fatal(err)
		}
	}
	w := groupRequest(s, token, "GET", "/api/v1/groups/capabilities", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "hidden") {
		t.Fatalf("capabilities: %d %s", w.Code, w.Body)
	}
	var out struct {
		Items []struct {
			AgentID        string
			Supported      bool
			Reason         string
			ToolsSupported bool
			ToolsReason    string
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 2 {
		t.Fatalf("items: %s", w.Body)
	}
	for _, v := range out.Items {
		if v.Supported != (v.AgentID == "mine") || v.Reason == "" || !v.ToolsSupported {
			t.Fatalf("capability: %+v", v)
		}
	}
	g := protocol.GroupConversation{ID: "g", OwnerUserID: u.ID, Status: "active", Version: 1}
	if err := st.CreateGroup(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	w = groupRequest(s, token, "POST", "/api/v1/groups/g/archive", `{"version":1}`)
	if w.Code != 200 {
		t.Fatalf("archive: %d %s", w.Code, w.Body)
	}
	got, _ := st.GroupByID(t.Context(), g.ID)
	if got.Version != 2 || got.Status != "archived" {
		t.Fatalf("archived: %+v", got)
	}
	if w := groupRequest(s, token, "POST", "/api/v1/groups/g/archive", `{"version":1}`); w.Code != 409 {
		t.Fatalf("stale archive: %d", w.Code)
	}
}

func TestDeleteGroup(t *testing.T) {
	s, st := newTestServer(t)
	defer s.Close()
	u, token := seedUser(t, st, "delete-owner", "delete-owner")
	g := protocol.GroupConversation{ID: "delete-me", OwnerUserID: u.ID, Name: "delete me", Status: "active", Version: 1, CreatedAt: protocol.Now()}
	if err := st.CreateGroup(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	d := protocol.Discussion{ID: "active", GroupID: g.ID, GroupVersion: g.Version, OwnerUserID: u.ID, Status: "pending", Version: 1, CreatedAt: protocol.Now()}
	if _, _, err := st.CreateDiscussion(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	if w := groupRequest(s, token, "DELETE", "/api/v1/groups/"+g.ID, ""); w.Code != 409 {
		t.Fatalf("active delete: %d %s", w.Code, w.Body)
	}
	d.Status = "completed"
	d.Version++
	if err := st.SaveDiscussion(t.Context(), d, 1, nil); err != nil {
		t.Fatal(err)
	}
	if w := groupRequest(s, token, "DELETE", "/api/v1/groups/"+g.ID, ""); w.Code != 204 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if _, err := st.GroupByID(t.Context(), g.ID); err == nil {
		t.Fatal("group still exists after delete")
	}
	if w := groupRequest(s, token, "DELETE", "/api/v1/groups/"+g.ID, ""); w.Code != 404 {
		t.Fatalf("second delete: %d %s", w.Code, w.Body)
	}
}
