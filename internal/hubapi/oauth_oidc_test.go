package hubapi

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// makeJWT builds a minimal unsigned JWT with the given header and claims.
func makeJWT(t *testing.T, header, claims any) string {
	t.Helper()
	hb, _ := json.Marshal(header)
	cb, _ := json.Marshal(claims)
	h := base64.RawURLEncoding.EncodeToString(hb)
	c := base64.RawURLEncoding.EncodeToString(cb)
	return h + "." + c + ".sig"
}

func TestParseJWTClaimsRejectsAlgNone(t *testing.T) {
	t.Parallel()
	raw := makeJWT(t,
		map[string]any{"alg": "none", "typ": "JWT"},
		map[string]any{"iss": "https://idp", "sub": "user1", "aud": "client", "exp": 9999999999},
	)
	_, err := parseJWTClaims(raw)
	if err == nil {
		t.Fatal("expected error for alg=none")
	}
	if !strings.Contains(err.Error(), "unsupported JWT algorithm") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseJWTClaimsRejectsHS256(t *testing.T) {
	t.Parallel()
	raw := makeJWT(t,
		map[string]any{"alg": "HS256", "typ": "JWT"},
		map[string]any{"iss": "https://idp", "sub": "user1", "aud": "client", "exp": 9999999999},
	)
	_, err := parseJWTClaims(raw)
	if err == nil {
		t.Fatal("expected error for alg=HS256")
	}
	if !strings.Contains(err.Error(), "unsupported JWT algorithm") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseJWTClaimsAcceptsRS256(t *testing.T) {
	t.Parallel()
	raw := makeJWT(t,
		map[string]any{"alg": "RS256", "typ": "JWT"},
		map[string]any{"iss": "https://idp", "sub": "user1", "aud": "client", "exp": 9999999999},
	)
	claims, err := parseJWTClaims(raw)
	if err != nil {
		t.Fatalf("valid JWT rejected: %v", err)
	}
	if claims.Issuer != "https://idp" || claims.Subject != "user1" {
		t.Fatalf("claims: %+v", claims)
	}
}

func TestParseJWTClaimsRejectsBadFormat(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"", "a.b", "not-a-jwt"} {
		if _, err := parseJWTClaims(raw); err == nil {
			t.Fatalf("expected error for %q", raw)
		}
	}
}

func TestValidateIDTokenIssuerMismatch(t *testing.T) {
	t.Parallel()
	p := newOIDCProvider(OIDCOAuth{Issuer: "https://expected", ClientID: "client"})
	raw := makeJWT(t,
		map[string]any{"alg": "RS256"},
		map[string]any{"iss": "https://wrong", "sub": "user1", "aud": "client", "exp": 9999999999, "nonce": "n1"},
	)
	_, err := p.validateIDToken(raw, "https://expected", "n1")
	if err == nil {
		t.Fatal("expected issuer mismatch error")
	}
}

func TestValidateIDTokenNonceMismatch(t *testing.T) {
	t.Parallel()
	p := newOIDCProvider(OIDCOAuth{Issuer: "https://idp", ClientID: "client"})
	raw := makeJWT(t,
		map[string]any{"alg": "RS256"},
		map[string]any{"iss": "https://idp", "sub": "user1", "aud": "client", "exp": 9999999999, "nonce": "wrong"},
	)
	_, err := p.validateIDToken(raw, "https://idp", "expected-nonce")
	if err == nil {
		t.Fatal("expected nonce mismatch error")
	}
}

func TestValidateIDTokenAudienceArray(t *testing.T) {
	t.Parallel()
	p := newOIDCProvider(OIDCOAuth{Issuer: "https://idp", ClientID: "client"})
	raw := makeJWT(t,
		map[string]any{"alg": "RS256"},
		map[string]any{"iss": "https://idp", "sub": "user1", "aud": []string{"other", "client"}, "exp": 9999999999, "nonce": "n1"},
	)
	claims, err := p.validateIDToken(raw, "https://idp", "n1")
	if err != nil {
		t.Fatalf("audience array: %v", err)
	}
	if claims.Subject != "user1" {
		t.Fatalf("subject = %q", claims.Subject)
	}
}

func TestIDTokenClaimsAudienceContains(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		aud    any
		target string
		want   bool
	}{
		{"string match", `"client"`, "client", true},
		{"string miss", `"other"`, "client", false},
		{"array match", `["a","client","b"]`, "client", true},
		{"array miss", `["a","b"]`, "client", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := &idTokenClaims{Audience: json.RawMessage(fmt.Sprintf(`%s`, tc.aud))}
			if got := c.audienceContains(tc.target); got != tc.want {
				t.Fatalf("audienceContains(%q) = %v, want %v", tc.target, got, tc.want)
			}
		})
	}
}
