package store

import (
	"context"
	"time"

	"agentregistry/internal/protocol"
)

// ---- OAuth 2.1 for MCP clients (design §8.2) ----
//
// These tables are young and small, so they use plain GORM calls instead of
// the generated query package; migrate() AutoMigrates the same models.

func (m *MySQL) CreateOAuthClient(ctx context.Context, c protocol.OAuthClient) error {
	if err := m.db.WithContext(ctx).Create(&c).Error; err != nil {
		if isDup(err) {
			return wrapDup("oauth client exists")
		}
		return err
	}
	return nil
}

func (m *MySQL) OAuthClientByID(ctx context.Context, id string) (protocol.OAuthClient, error) {
	var c protocol.OAuthClient
	if err := m.db.WithContext(ctx).Where("id = ?", id).First(&c).Error; err != nil {
		if isNotFound(err) {
			return protocol.OAuthClient{}, wrapNotFound("oauth client")
		}
		return protocol.OAuthClient{}, err
	}
	return c, nil
}

func (m *MySQL) CreateOAuthCode(ctx context.Context, c protocol.OAuthCode) error {
	if err := m.db.WithContext(ctx).Create(&c).Error; err != nil {
		if isDup(err) {
			return wrapDup("authorization code exists")
		}
		return err
	}
	return nil
}

func (m *MySQL) ConsumeOAuthCode(ctx context.Context, hash string, now time.Time) (protocol.OAuthCode, error) {
	// Single UPDATE keeps the consume atomic across concurrent token requests:
	// exactly one caller flips used_at from NULL.
	result := m.db.WithContext(ctx).Model(&protocol.OAuthCode{}).
		Where("hash = ? AND used_at IS NULL AND expires_at > ?", hash, now).
		Update("used_at", now)
	if result.Error != nil {
		return protocol.OAuthCode{}, result.Error
	}
	if result.RowsAffected == 0 {
		return protocol.OAuthCode{}, wrapNotFound("authorization code")
	}
	var c protocol.OAuthCode
	if err := m.db.WithContext(ctx).Where("hash = ?", hash).First(&c).Error; err != nil {
		return protocol.OAuthCode{}, err
	}
	return c, nil
}

func (m *MySQL) CreateOAuthToken(ctx context.Context, t protocol.OAuthToken) error {
	if err := m.db.WithContext(ctx).Create(&t).Error; err != nil {
		if isDup(err) {
			return wrapDup("oauth token exists")
		}
		return err
	}
	return nil
}

func (m *MySQL) OAuthTokenByHash(ctx context.Context, hash string, now time.Time) (protocol.OAuthToken, error) {
	var t protocol.OAuthToken
	if err := m.db.WithContext(ctx).
		Where("hash = ? AND revoked = ? AND expires_at > ?", hash, false, now).
		First(&t).Error; err != nil {
		if isNotFound(err) {
			return protocol.OAuthToken{}, wrapNotFound("oauth token")
		}
		return protocol.OAuthToken{}, err
	}
	return t, nil
}

func (m *MySQL) RevokeOAuthToken(ctx context.Context, hash string, _ time.Time) error {
	result := m.db.WithContext(ctx).Model(&protocol.OAuthToken{}).
		Where("hash = ?", hash).Update("revoked", true)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return wrapNotFound("oauth token")
	}
	return nil
}
