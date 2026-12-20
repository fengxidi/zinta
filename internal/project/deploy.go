package project

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"agentregistry/internal/protocol"
)

type DeploymentRequest struct {
	GroupID       string `json:"groupId"`
	RequirementID string `json:"requirementId"`
	EnvironmentID string `json:"environmentId"`
	RepositoryID  string `json:"repositoryId"`
	Branch        string `json:"branch"`
	CommitSHA     string `json:"commitSha"`
}

type DeploymentResult struct {
	DeploymentID string
	Status       string
	URL          string
	Message      string
}

type DeployDriver interface {
	Deploy(ctx context.Context, env protocol.ProjectEnvironment, req DeploymentRequest) (DeploymentResult, error)
}

type WebhookDeploy struct {
	Client *http.Client
}

func (d *WebhookDeploy) Deploy(ctx context.Context, env protocol.ProjectEnvironment, req DeploymentRequest) (DeploymentResult, error) {
	if strings.TrimSpace(env.WebhookURL) == "" {
		return DeploymentResult{Status: protocol.DeploymentStatusManual, URL: env.VerifyURL}, nil
	}
	req.EnvironmentID = env.ID
	body, err := json.Marshal(req)
	if err != nil {
		return DeploymentResult{}, err
	}
	client := d.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, env.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return DeploymentResult{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	resp, err := client.Do(httpReq)
	if err != nil {
		return DeploymentResult{}, fmt.Errorf("deployment webhook: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return DeploymentResult{}, fmt.Errorf("read deployment response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := strings.TrimSpace(string(raw))
		if detail == "" {
			detail = resp.Status
		}
		return DeploymentResult{}, fmt.Errorf("deployment webhook status %d: %s", resp.StatusCode, detail)
	}
	var parsed struct {
		DeploymentID string `json:"deploymentId"`
		Status       string `json:"status"`
		URL          string `json:"url"`
		Message      string `json:"message"`
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return DeploymentResult{}, fmt.Errorf("decode deployment response: %w", err)
		}
	}
	if parsed.Status == "" {
		if parsed.DeploymentID != "" || parsed.URL != "" {
			parsed.Status = protocol.DeploymentStatusReady
		} else {
			parsed.Status = protocol.DeploymentStatusRequested
		}
	}
	if parsed.URL == "" {
		parsed.URL = env.VerifyURL
	}
	return DeploymentResult{DeploymentID: parsed.DeploymentID, Status: parsed.Status, URL: parsed.URL, Message: parsed.Message}, nil
}
