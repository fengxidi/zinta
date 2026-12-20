package project

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"agentregistry/internal/protocol"
)

func TestWebhookDeployPostsRequestAndParsesResult(t *testing.T) {
	var got DeploymentRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("bad request %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"deploymentId":"dep-1","status":"ready","url":"https://preview.example/req1"}`))
	}))
	defer server.Close()
	driver := &WebhookDeploy{}
	env := protocol.ProjectEnvironment{ID: "preview", Name: "Preview", WebhookURL: server.URL, VerifyURL: "https://fallback.example"}
	req := DeploymentRequest{RequirementID: "req1", GroupID: "pg1", RepositoryID: "r1", Branch: "project/req1/verify", CommitSHA: "abc123"}
	result, err := driver.Deploy(context.Background(), env, req)
	if err != nil {
		t.Fatal(err)
	}
	if got.RequirementID != req.RequirementID || got.Branch != req.Branch || got.CommitSHA != req.CommitSHA {
		t.Fatalf("deploy request=%+v", got)
	}
	if result.DeploymentID != "dep-1" || result.Status != protocol.DeploymentStatusReady || result.URL != "https://preview.example/req1" {
		t.Fatalf("deploy result=%+v", result)
	}
}

func TestWebhookDeployRejectsHTTPFailureAndSupportsManual(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer server.Close()
	driver := &WebhookDeploy{}
	if _, err := driver.Deploy(context.Background(), protocol.ProjectEnvironment{WebhookURL: server.URL}, DeploymentRequest{}); err == nil {
		t.Fatal("expected webhook error")
	}
	manual, err := driver.Deploy(context.Background(), protocol.ProjectEnvironment{VerifyURL: "https://manual.example"}, DeploymentRequest{})
	if err != nil || manual.Status != protocol.DeploymentStatusManual || manual.URL != "https://manual.example" {
		t.Fatalf("manual=%+v err=%v", manual, err)
	}
}
