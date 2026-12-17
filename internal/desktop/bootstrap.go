package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agentregistry/internal/auth"
	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

type localCredentials struct {
	AdminToken string
	UserToken  string
	RunnerKey  string
	User       protocol.User
}

// bootstrapLocalCredentials ensures the local Hub has stable user and Runner
// credentials. Plaintext is retained only in 0600 files owned by the desktop
// user; the Hub database stores hashes just like normal API keys.
func bootstrapLocalCredentials(ctx context.Context, st store.Store, dataDir string) (localCredentials, error) {
	if err := ensurePrivateDir(dataDir); err != nil {
		return localCredentials{}, err
	}
	adminToken, err := ensurePlainSecret(filepath.Join(dataDir, "admin-token"), auth.NewToken)
	if err != nil {
		return localCredentials{}, err
	}

	user, err := st.UserByName(ctx, "local")
	if err != nil {
		if !errors.Is(err, protocol.ErrNotFound) {
			return localCredentials{}, fmt.Errorf("desktop: find local user: %w", err)
		}
		user = protocol.User{
			ID:        protocol.NewID("u"),
			Name:      "local",
			CreatedAt: protocol.Now(),
		}
		if err := st.CreateUser(ctx, user); err != nil {
			return localCredentials{}, fmt.Errorf("desktop: create local user: %w", err)
		}
	} else if user.IsDisabled {
		if err := st.SetUserDisabled(ctx, user.ID, false); err != nil {
			return localCredentials{}, fmt.Errorf("desktop: enable local user: %w", err)
		}
		user.IsDisabled = false
	}

	userToken, err := ensureUserKey(ctx, st, user.ID, "desktop-user", protocol.ScopeUser, filepath.Join(dataDir, "desktop-token"))
	if err != nil {
		return localCredentials{}, err
	}
	runnerKey, err := ensureUserKey(ctx, st, user.ID, "desktop-runner", protocol.ScopeRunner, filepath.Join(dataDir, "runner-key"))
	if err != nil {
		return localCredentials{}, err
	}
	return localCredentials{
		AdminToken: adminToken,
		UserToken:  userToken,
		RunnerKey:  runnerKey,
		User:       user,
	}, nil
}

func ensureUserKey(ctx context.Context, st store.Store, userID, name, scope, path string) (string, error) {
	if raw, err := readSecretFile(path); err == nil && raw != "" {
		if key, lookupErr := st.APIKeyByHash(ctx, auth.Hash(raw)); lookupErr == nil && key.UserID == userID && key.Scope == scope {
			return raw, nil
		}
	} else if err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("desktop: read %s: %w", filepath.Base(path), err)
	}

	plain, hash := auth.NewToken()
	if scope == protocol.ScopeRunner {
		plain, hash = auth.NewRunnerToken()
	}
	key := protocol.APIKey{
		ID:        protocol.NewID("k"),
		UserID:    userID,
		Name:      name,
		TokenHash: hash,
		Scope:     scope,
		CreatedAt: protocol.Now(),
	}
	if err := st.CreateAPIKey(ctx, key); err != nil {
		return "", fmt.Errorf("desktop: create %s key: %w", name, err)
	}
	if err := writeSecretFile(path, plain); err != nil {
		return "", err
	}
	return plain, nil
}

func ensurePlainSecret(path string, create func() (string, string)) (string, error) {
	if raw, err := readSecretFile(path); err == nil && raw != "" {
		return raw, nil
	} else if err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("desktop: read %s: %w", filepath.Base(path), err)
	}
	plain, _ := create()
	if err := writeSecretFile(path, plain); err != nil {
		return "", err
	}
	return plain, nil
}

func ensurePrivateDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("desktop: create data dir: %w", err)
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return fmt.Errorf("desktop: protect data dir: %w", err)
	}
	return nil
}

func readSecretFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func writeSecretFile(path, value string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("desktop: create secret dir: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("desktop: create temporary secret: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("desktop: chmod secret: %w", err)
	}
	if _, err := tmp.WriteString(value); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("desktop: write secret: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("desktop: sync secret: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("desktop: close secret: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("desktop: install secret: %w", err)
	}
	return nil
}
