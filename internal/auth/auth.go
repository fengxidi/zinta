// Package auth mints and verifies bearer tokens (design §9.3) and carries
// the authenticated user through request contexts.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"

	"agentregistry/internal/protocol"
)

// NewToken generates a fresh API key. It returns the plaintext (shown to the
// user exactly once) and the hash that is persisted.
func NewToken() (plain, hash string) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("auth: crypto/rand: %v", err))
	}
	plain = protocol.TokenPrefix + new(big.Int).SetBytes(b[:]).Text(62)
	return plain, Hash(plain)
}

// NewRunnerToken is like NewToken but marks the key as runner-scoped.
func NewRunnerToken() (plain, hash string) { return NewToken() }

// Hash returns the sha256 hex digest stored in api_keys.token_hash.
func Hash(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// LooksLikeToken reports whether s can possibly be an agentctl token; used to
// reject malformed Authorization headers before hitting the store.
func LooksLikeToken(s string) bool {
	return strings.HasPrefix(s, protocol.TokenPrefix) && len(s) > len(protocol.TokenPrefix)+16
}

type userKey struct{}

// WithUser attaches the authenticated user to ctx.
func WithUser(ctx context.Context, u protocol.User) context.Context {
	return context.WithValue(ctx, userKey{}, u)
}

// UserFrom returns the authenticated user, if any.
func UserFrom(ctx context.Context) (protocol.User, bool) {
	u, ok := ctx.Value(userKey{}).(protocol.User)
	return u, ok
}

// BearerToken extracts the token from an "Authorization: Bearer x" header.
func BearerToken(header string) (string, bool) {
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	tok := strings.TrimSpace(header[len(prefix):])
	if tok == "" {
		return "", false
	}
	return tok, true
}
