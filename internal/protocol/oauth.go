package protocol

import (
	"fmt"
	"strings"
	"time"
)

// OAuth 2.1 authorization-code + PKCE for the MCP endpoint (design §8.2).
//
// The hub is the authorization server: MCP clients register dynamically, send
// the user through /oauth/authorize, exchange the code at /oauth/token and
// then use the resulting access token exactly like an API key on /mcp. Static
// bearer keys keep working, so nothing that already integrates breaks.
const (
	// OAuthTokenPrefix marks MCP OAuth access tokens; API keys use "agt_".
	OAuthTokenPrefix = "mcp_at_"

	// OAuthCodeTTL bounds the authorization code lifetime (RFC 6749 §4.1.2
	// recommends 10 minutes; 5 keeps replay windows small).
	OAuthCodeTTL = 5 * time.Minute
	// OAuthTokenTTL bounds an access token. The T3 reference implementation
	// signs MCP clients in for 30 days; the token stays revocable.
	OAuthTokenTTL = 30 * 24 * time.Hour

	// OAuthGrantType is the only grant the hub implements.
	OAuthGrantType = "authorization_code"
)

// OAuthClient is a dynamically registered MCP client (RFC 7591). Public
// clients only: there is no secret and PKCE is mandatory.
type OAuthClient struct {
	ID           string    `gorm:"primaryKey;size:32" json:"clientId"`
	Name         string    `gorm:"size:200;not null" json:"clientName"`
	RedirectURIs []string  `gorm:"serializer:json;type:json" json:"redirectUris"`
	CreatedAt    time.Time `gorm:"not null" json:"createdAt"`
}

func (OAuthClient) TableName() string { return "oauth_clients" }

// AllowsRedirect reports whether uri was registered for this client.
func (c OAuthClient) AllowsRedirect(uri string) bool {
	for _, u := range c.RedirectURIs {
		if u == uri {
			return true
		}
	}
	return false
}

// OAuthCode is a pending authorization code. Only the hash is stored.
type OAuthCode struct {
	Hash          string     `gorm:"primaryKey;size:64" json:"-"`
	ClientID      string     `gorm:"size:32;not null;index:idx_oauth_codes_client" json:"clientId"`
	UserID        string     `gorm:"size:32;not null" json:"userId"`
	Scope         string     `gorm:"size:128;not null" json:"scope"`
	CodeChallenge string     `gorm:"size:128;not null" json:"-"`
	RedirectURI   string     `gorm:"size:512;not null" json:"redirectUri"`
	CreatedAt     time.Time  `gorm:"not null" json:"createdAt"`
	ExpiresAt     time.Time  `gorm:"not null" json:"expiresAt"`
	UsedAt        *time.Time `json:"usedAt,omitempty"`
}

func (OAuthCode) TableName() string { return "oauth_codes" }

// Expired reports whether the code can no longer be exchanged.
func (c OAuthCode) Expired(now time.Time) bool { return !now.Before(c.ExpiresAt) }

// OAuthToken is an MCP access token; only the hash is stored.
type OAuthToken struct {
	Hash      string    `gorm:"primaryKey;size:64" json:"-"`
	ClientID  string    `gorm:"size:32;not null" json:"clientId"`
	UserID    string    `gorm:"size:32;not null;index:idx_oauth_tokens_user" json:"userId"`
	Scope     string    `gorm:"size:128;not null" json:"scope"`
	CreatedAt time.Time `gorm:"not null" json:"createdAt"`
	ExpiresAt time.Time `gorm:"not null" json:"expiresAt"`
	Revoked   bool      `gorm:"not null;default:false" json:"revoked"`
}

func (OAuthToken) TableName() string { return "oauth_tokens" }

// Active reports whether the token still authenticates requests.
func (t OAuthToken) Active(now time.Time) bool {
	return !t.Revoked && now.Before(t.ExpiresAt)
}

// OAuthScopes splits a space-delimited scope string, dropping blanks.
func OAuthScopes(scope string) []string {
	out := make([]string, 0, 2)
	for _, s := range strings.Fields(scope) {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// FormatOAuthScopes joins scopes the way the token endpoint echoes them.
func FormatOAuthScopes(scopes []string) string { return strings.Join(scopes, " ") }

// ValidateOAuthScope checks that every requested scope is an MCP tool scope
// and returns the canonical space-delimited form.
func ValidateOAuthScope(scope string) (string, error) {
	scopes := OAuthScopes(scope)
	if len(scopes) == 0 {
		return FormatOAuthScopes(MCPToolScopes()), nil
	}
	seen := make(map[string]bool, len(scopes))
	out := make([]string, 0, len(scopes))
	for _, s := range scopes {
		if !ValidMCPToolScope(s) {
			return "", fmt.Errorf("unsupported scope %q (supported: %s)", s, strings.Join(MCPToolScopes(), " "))
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return FormatOAuthScopes(out), nil
}
