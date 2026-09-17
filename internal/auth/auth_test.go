package auth

import (
	"context"
	"testing"

	"agentregistry/internal/protocol"
)

func TestTokenRoundTrip(t *testing.T) {
	t.Parallel()
	plain, hash := NewToken()
	if len(plain) < 20 || plain[:4] != "agt_" {
		t.Fatalf("unexpected token shape: %q", plain)
	}
	if Hash(plain) != hash {
		t.Fatal("hash mismatch")
	}
	if !LooksLikeToken(plain) {
		t.Fatal("own token not recognized")
	}
	if LooksLikeToken("agt_short") || LooksLikeToken("nope") {
		t.Fatal("bad tokens accepted")
	}
	plain2, _ := NewToken()
	if plain2 == plain {
		t.Fatal("tokens must be unique")
	}
}

func TestBearerToken(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"Bearer agt_abc": "agt_abc",
		"bearer agt_xyz": "agt_xyz",
	}
	for header, want := range cases {
		got, ok := BearerToken(header)
		if !ok || got != want {
			t.Fatalf("BearerToken(%q) = %q, %v", header, got, ok)
		}
	}
	for _, bad := range []string{"", "Basic abc", "Bearer ", "raw-token"} {
		if _, ok := BearerToken(bad); ok {
			t.Fatalf("BearerToken(%q) unexpectedly ok", bad)
		}
	}
}

func TestUserContext(t *testing.T) {
	t.Parallel()
	u := protocol.User{ID: "u-1", Name: "alice"}
	ctx := WithUser(context.Background(), u)
	got, ok := UserFrom(ctx)
	if !ok || got.ID != u.ID {
		t.Fatalf("UserFrom = %+v, %v", got, ok)
	}
	if _, ok := UserFrom(context.Background()); ok {
		t.Fatal("empty context returned a user")
	}
}
