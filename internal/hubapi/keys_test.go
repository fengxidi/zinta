package hubapi

import (
	"testing"

	"agentregistry/internal/protocol"
)

func TestNormalizeScopes(t *testing.T) {
	t.Parallel()

	got, err := normalizeScopes(nil, protocol.ScopeUser)
	if err != nil || got != nil {
		t.Fatalf("empty scopes = %v, %v; want nil", got, err)
	}
	got, err = normalizeScopes([]string{protocol.ScopeMCPRead, protocol.ScopeMCPRead, protocol.ScopeMCPChat}, protocol.ScopeUser)
	if err != nil {
		t.Fatalf("dedupe: %v", err)
	}
	if len(got) != 2 || got[0] != protocol.ScopeMCPRead || got[1] != protocol.ScopeMCPChat {
		t.Fatalf("dedupe result = %v", got)
	}
	if _, err := normalizeScopes([]string{"mcp:admin"}, protocol.ScopeUser); err == nil {
		t.Fatal("unknown scope accepted")
	}
	if _, err := normalizeScopes([]string{protocol.ScopeMCPRead}, protocol.ScopeRunner); err == nil {
		t.Fatal("runner key accepted MCP tool scopes")
	}
}

func TestAPIKeyAllows(t *testing.T) {
	t.Parallel()

	legacy := protocol.APIKey{Scope: protocol.ScopeUser}
	if !legacy.Allows(protocol.ScopeMCPRead) || !legacy.Allows(protocol.ScopeMCPChat) {
		t.Fatal("legacy key should allow every MCP tool")
	}
	read := protocol.APIKey{Scope: protocol.ScopeUser, Scopes: []string{protocol.ScopeMCPRead}}
	if !read.Allows(protocol.ScopeMCPRead) || read.Allows(protocol.ScopeMCPChat) {
		t.Fatalf("read-only key allows = read:%v chat:%v",
			read.Allows(protocol.ScopeMCPRead), read.Allows(protocol.ScopeMCPChat))
	}
	runner := protocol.APIKey{Scope: protocol.ScopeRunner}
	if runner.Allows(protocol.ScopeMCPRead) {
		t.Fatal("runner key must not grant MCP tools")
	}
}
