package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"time"

	gmysql "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	gormLogger "gorm.io/gorm/logger"

	"zinta/internal/protocol"
	"zinta/internal/store/query"
)

// MySQL is the GORM-backed Store implementation using generated type-safe queries.
type MySQL struct {
	db *gorm.DB
}

// utf8mb4Connector wraps the MySQL driver connector to enforce utf8mb4 on every new connection.
type utf8mb4Connector struct {
	inner driver.Connector
}

func (c *utf8mb4Connector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	if exec, ok := conn.(driver.ExecerContext); ok {
		if _, err := exec.ExecContext(ctx, "SET NAMES utf8mb4", nil); err != nil {
			conn.Close()
			return nil, err
		}
	}
	return conn, nil
}

func (c *utf8mb4Connector) Driver() driver.Driver {
	return c.inner.Driver()
}

// Open connects to MySQL, verifies the connection and applies migrations.
func Open(ctx context.Context, dsn string) (*MySQL, error) {
	// Parse DSN and create the native MySQL connector.
	cfg, err := gmysql.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("store: parse dsn: %w", err)
	}
	inner, err := gmysql.NewConnector(cfg)
	if err != nil {
		return nil, fmt.Errorf("store: create connector: %w", err)
	}
	// Wrap with utf8mb4 enforcement so every pooled connection is guaranteed utf8mb4.
	sqlDB := sql.OpenDB(&utf8mb4Connector{inner: inner})
	sqlDB.SetMaxOpenConns(20)
	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetConnMaxLifetime(5 * time.Minute)

	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB}), &gorm.Config{
		Logger: gormLogger.Default.LogMode(gormLogger.Warn),
	})
	if err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("store: open mysql: %w", err)
	}

	// AutoMigrate creates/updates tables to match the model structs.
	if err := db.WithContext(ctx).AutoMigrate(
		&protocol.User{},
		&protocol.APIKey{},
		&protocol.Agent{},
		&protocol.Session{},
		&protocol.Turn{},
		&protocol.TurnEvent{},
		&protocol.IdempotencyRecord{},
		&protocol.AuditEntry{},
		&protocol.AgentShareRecord{},
		&protocol.OAuthClient{},
		&protocol.OAuthCode{},
		&protocol.OAuthToken{},
		&protocol.GroupConversation{},
		&protocol.Discussion{},
		&protocol.DiscussionEvent{},
		&protocol.ProjectGroup{},
		&protocol.ProjectRequirement{},
		&projectSessionReference{},
	); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("store: auto-migrate: %w", err)
	}

	if err := migrateDiscussionSessionReferences(db.WithContext(ctx)); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("store: migrate discussion session references: %w", err)
	}

	// Migrate legacy per-column conn fields (pre-GORM hand-written schema)
	// into the conn JSON column, then drop the obsolete columns.
	if err := migrateLegacyAgentConn(db); err != nil {
		sqlDB.Close()
		return nil, err
	}

	// Initialize the generated query package so that package-level
	// variables (query.User, query.Agent, …) are populated.
	query.SetDefault(db)

	return &MySQL{db: db}, nil
}

// migrateLegacyAgentConn merges the legacy per-column conn fields
// (conn_mode, conn_native, endpoint, conn_runner_binding) that predate the
// GORM migration into the single conn JSON column, then drops the obsolete
// columns. It is idempotent: once the legacy columns are gone it returns
// immediately.
func migrateLegacyAgentConn(db *gorm.DB) error {
	m := db.Migrator()
	// Nothing to do once the legacy columns have been dropped.
	if !m.HasColumn(&protocol.Agent{}, "conn_native") {
		return nil
	}
	// The legacy columns are the authoritative pre-migration data source;
	// overwrite conn for every row before dropping them.
	if err := db.Exec(`
		UPDATE agents SET conn = JSON_OBJECT(
			'mode', conn_mode,
			'native', conn_native,
			'endpoint', endpoint,
			'runnerBinding', conn_runner_binding
		)`).Error; err != nil {
		return fmt.Errorf("store: migrate legacy conn: %w", err)
	}
	for _, col := range []string{"conn_mode", "conn_native", "endpoint", "conn_runner_binding"} {
		if m.HasColumn(&protocol.Agent{}, col) {
			if err := m.DropColumn(&protocol.Agent{}, col); err != nil {
				return fmt.Errorf("store: drop legacy column %s: %w", col, err)
			}
		}
	}
	return nil
}

// Close implements Store.
func (m *MySQL) Close() error {
	sqlDB, err := m.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// q returns a type-safe query builder bound to the current DB.
func (m *MySQL) q() *query.Query {
	return query.Use(m.db)
}

// ---- error helpers ----

func isNotFound(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound)
}

func isDup(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "1062") ||
		strings.Contains(msg, "unique constraint failed") ||
		strings.Contains(msg, "constraint failed: unique")
}

func wrapNotFound(entity string) error {
	return fmt.Errorf("%w: %s", protocol.ErrNotFound, entity)
}

func wrapDup(entity string) error {
	return fmt.Errorf("%w: %s", protocol.ErrConflict, entity)
}

// ---- Users ----

func (m *MySQL) CreateUser(ctx context.Context, u protocol.User) error {
	// Normalize zero-value fields to NULL for unique indexes
	if u.GitHubID == 0 {
		result := m.db.WithContext(ctx).Exec(
			`INSERT INTO users(id, name, is_admin, is_disabled, github_id, github_login, oidc_issuer, oidc_subject, created_at)
			 VALUES(?, ?, ?, ?, NULLIF(?, 0), ?, NULLIF(?, ''), NULLIF(?, ''), ?)`,
			u.ID, u.Name, u.IsAdmin, u.IsDisabled, u.GitHubID, u.GitHubLogin, u.OIDCIssuer, u.OIDCSubject, u.CreatedAt)
		if result.Error != nil {
			if isDup(result.Error) {
				return wrapDup(fmt.Sprintf("user name %q taken", u.Name))
			}
			return result.Error
		}
		return nil
	}
	if err := m.q().WithContext(ctx).User.Create(&u); err != nil {
		if isDup(err) {
			return wrapDup(fmt.Sprintf("user name %q taken", u.Name))
		}
		return err
	}
	return nil
}

func (m *MySQL) UserByName(ctx context.Context, name string) (protocol.User, error) {
	u, err := m.q().WithContext(ctx).User.Where(query.User.Name.Eq(name)).First()
	if err != nil {
		if isNotFound(err) {
			return protocol.User{}, wrapNotFound("user")
		}
		return protocol.User{}, err
	}
	return *u, nil
}

func (m *MySQL) UserByID(ctx context.Context, id string) (protocol.User, error) {
	u, err := m.q().WithContext(ctx).User.Where(query.User.ID.Eq(id)).First()
	if err != nil {
		if isNotFound(err) {
			return protocol.User{}, wrapNotFound("user")
		}
		return protocol.User{}, err
	}
	return *u, nil
}

func (m *MySQL) UsersByIDs(ctx context.Context, ids []string) (map[string]protocol.User, error) {
	if len(ids) == 0 {
		return map[string]protocol.User{}, nil
	}
	users, err := m.q().WithContext(ctx).User.Where(query.User.ID.In(ids...)).Find()
	if err != nil {
		return nil, err
	}
	out := make(map[string]protocol.User, len(users))
	for _, u := range users {
		out[u.ID] = *u
	}
	return out, nil
}

func (m *MySQL) UserByGitHubID(ctx context.Context, githubID int64) (protocol.User, error) {
	u, err := m.q().WithContext(ctx).User.
		Where(query.User.GitHubID.Eq(githubID), query.User.GitHubID.Neq(0)).First()
	if err != nil {
		if isNotFound(err) {
			return protocol.User{}, wrapNotFound("user")
		}
		return protocol.User{}, err
	}
	return *u, nil
}

func (m *MySQL) UserByOIDC(ctx context.Context, issuer, subject string) (protocol.User, error) {
	u, err := m.q().WithContext(ctx).User.
		Where(query.User.OIDCIssuer.Eq(issuer), query.User.OIDCSubject.Eq(subject)).First()
	if err != nil {
		if isNotFound(err) {
			return protocol.User{}, wrapNotFound("user")
		}
		return protocol.User{}, err
	}
	return *u, nil
}

func (m *MySQL) ListUsers(ctx context.Context, limit int, cursor string) (protocol.Page[protocol.User], error) {
	q := m.q().WithContext(ctx).User
	if cursor != "" {
		cur, err := decodeCursor(cursor)
		if err != nil {
			return protocol.Page[protocol.User]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		q = q.Where(m.q().WithContext(ctx).User.
			Where(query.User.CreatedAt.Lt(cur.At)).
			Or(query.User.CreatedAt.Eq(cur.At), query.User.ID.Lt(cur.ID)))
	}
	limit = ClampLimit(limit)
	users, err := q.Order(query.User.CreatedAt.Desc(), query.User.ID.Desc()).Limit(limit + 1).Find()
	if err != nil {
		return protocol.Page[protocol.User]{}, err
	}
	items := make([]protocol.User, len(users))
	for i, u := range users {
		items[i] = *u
	}
	page := protocol.Page[protocol.User]{Items: items}
	if len(page.Items) > limit {
		last := page.Items[limit-1]
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		page.Items = page.Items[:limit]
	}
	return page, nil
}

func (m *MySQL) SetUserDisabled(ctx context.Context, id string, disabled bool) error {
	info, err := m.q().WithContext(ctx).User.Where(query.User.ID.Eq(id)).
		Update(query.User.IsDisabled, disabled)
	if err != nil {
		return err
	}
	if info.RowsAffected == 0 {
		if _, err := m.UserByID(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (m *MySQL) DeleteUser(ctx context.Context, id string) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockUserDiscussionResources(tx, id); err != nil {
			return err
		}
		if err := guardDiscussionUserDeletion(tx, id); err != nil {
			return err
		}
		if err := deleteUserChildren(tx, id); err != nil {
			return err
		}
		info := tx.Where("id = ?", id).Delete(&protocol.User{})
		if info.Error != nil {
			return info.Error
		}
		if info.RowsAffected == 0 {
			return wrapNotFound(fmt.Sprintf("user %q", id))
		}
		// OAuth grants carry no foreign key; drop them with the owner so a
		// deleted user leaves no live MCP credentials behind (§8.2).
		if err := tx.Where("user_id = ?", id).Delete(&protocol.OAuthToken{}).Error; err != nil {
			return err
		}
		return tx.Where("user_id = ?", id).Delete(&protocol.OAuthCode{}).Error
	})
}

func (m *MySQL) CountAPIKeysByUser(ctx context.Context, userID string) (int, error) {
	n, err := m.q().WithContext(ctx).APIKey.Where(query.APIKey.UserID.Eq(userID)).Count()
	return int(n), err
}

// ---- API keys ----

func (m *MySQL) CreateAPIKey(ctx context.Context, k protocol.APIKey) error {
	if err := m.q().WithContext(ctx).APIKey.Create(&k); err != nil {
		if isDup(err) {
			return wrapDup("token hash exists")
		}
		return err
	}
	return nil
}

func (m *MySQL) APIKeyByHash(ctx context.Context, tokenHash string) (protocol.APIKey, error) {
	k, err := m.q().WithContext(ctx).APIKey.Where(query.APIKey.TokenHash.Eq(tokenHash)).First()
	if err != nil {
		if isNotFound(err) {
			return protocol.APIKey{}, wrapNotFound("api key")
		}
		return protocol.APIKey{}, err
	}
	return *k, nil
}

func (m *MySQL) DeleteAPIKey(ctx context.Context, id, userID string) error {
	info, err := m.q().WithContext(ctx).APIKey.
		Where(query.APIKey.ID.Eq(id), query.APIKey.UserID.Eq(userID)).Delete()
	if err != nil {
		return err
	}
	if info.RowsAffected == 0 {
		return wrapNotFound(fmt.Sprintf("api key %q", id))
	}
	return nil
}

func (m *MySQL) ListAPIKeys(ctx context.Context, userID string) ([]protocol.APIKey, error) {
	keys, err := m.q().WithContext(ctx).APIKey.
		Where(query.APIKey.UserID.Eq(userID)).
		Order(query.APIKey.CreatedAt.Desc()).Find()
	if err != nil {
		return nil, err
	}
	result := make([]protocol.APIKey, len(keys))
	for i, k := range keys {
		result[i] = *k
	}
	return result, nil
}

func (m *MySQL) ListAllAPIKeys(ctx context.Context, userID string, limit int, cursor string) (protocol.Page[protocol.AdminKeyView], error) {
	// Complex JOIN query — use raw GORM
	q := m.db.WithContext(ctx).
		Table("api_keys k").
		Select("k.id, k.user_id, k.name, k.token_hash, k.scope, k.created_at, k.last_used_at, u.name AS user_name").
		Joins("JOIN users u ON u.id = k.user_id")
	if userID != "" {
		q = q.Where("k.user_id = ?", userID)
	}
	if cursor != "" {
		cur, err := decodeCursor(cursor)
		if err != nil {
			return protocol.Page[protocol.AdminKeyView]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		q = q.Where("(k.created_at < ? OR (k.created_at = ? AND k.id < ?))", cur.At, cur.At, cur.ID)
	}
	limit = ClampLimit(limit)
	type row struct {
		protocol.APIKey
		UserName string
	}
	var rows []row
	if err := q.Order("k.created_at DESC, k.id DESC").Limit(limit + 1).Find(&rows).Error; err != nil {
		return protocol.Page[protocol.AdminKeyView]{}, err
	}
	page := protocol.Page[protocol.AdminKeyView]{Items: []protocol.AdminKeyView{}}
	for _, r := range rows {
		page.Items = append(page.Items, protocol.AdminKeyView{Key: r.APIKey, UserName: r.UserName})
	}
	if len(page.Items) > limit {
		last := page.Items[limit-1].Key
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		page.Items = page.Items[:limit]
	}
	return page, nil
}

func (m *MySQL) DeleteAnyAPIKey(ctx context.Context, id string) error {
	info, err := m.q().WithContext(ctx).APIKey.Where(query.APIKey.ID.Eq(id)).Delete()
	if err != nil {
		return err
	}
	if info.RowsAffected == 0 {
		return wrapNotFound(fmt.Sprintf("api key %q", id))
	}
	return nil
}

func (m *MySQL) TouchAPIKey(ctx context.Context, id string, at time.Time) error {
	_, err := m.q().WithContext(ctx).APIKey.Where(query.APIKey.ID.Eq(id)).
		Update(query.APIKey.LastUsedAt, at)
	return err
}

// ---- Agents ----

func (m *MySQL) CreateAgent(ctx context.Context, a protocol.Agent) error {
	// share_token has a unique index but is usually empty: write NULL instead
	// of "" so multiple agents without a link never collide.
	cols := []string{"id", "name", "owner_id", "type", "description", "visibility",
		"conn", "policy", "status", "runner_id", "last_check", "created_at", "updated_at"}
	if a.ShareToken != "" {
		cols = append(cols, "share_token")
	}
	if err := m.db.WithContext(ctx).Select(cols).Create(&a).Error; err != nil {
		if isDup(err) {
			return wrapDup(fmt.Sprintf("agent %q exists", a.Name))
		}
		return err
	}
	return nil
}

func (m *MySQL) AgentByID(ctx context.Context, id string) (protocol.Agent, error) {
	a, err := m.q().WithContext(ctx).Agent.Where(query.Agent.ID.Eq(id)).First()
	if err != nil {
		if isNotFound(err) {
			return protocol.Agent{}, wrapNotFound("agent")
		}
		return protocol.Agent{}, err
	}
	return *a, nil
}

func (m *MySQL) AgentByName(ctx context.Context, ownerID, name string) (protocol.Agent, error) {
	a, err := m.q().WithContext(ctx).Agent.
		Where(query.Agent.OwnerID.Eq(ownerID), query.Agent.Name.Eq(name)).First()
	if err != nil {
		if isNotFound(err) {
			return protocol.Agent{}, wrapNotFound("agent")
		}
		return protocol.Agent{}, err
	}
	return *a, nil
}

func (m *MySQL) ListAgents(ctx context.Context, f AgentFilter) (protocol.Page[protocol.Agent], error) {
	// Complex subquery — use raw GORM for the visibility/shares condition
	q := m.db.WithContext(ctx).Model(&protocol.Agent{}).
		Where("(visibility = 'public' OR owner_id = ? OR id IN (SELECT agent_id FROM agent_shares WHERE user_id = ?))", f.ViewerID, f.ViewerID)
	if f.OwnerID != "" {
		q = q.Where("owner_id = ?", f.OwnerID)
	}
	if f.Type != "" {
		q = q.Where("type = ?", f.Type)
	}
	if f.Status != "" {
		q = q.Where("status = ?", f.Status)
	}
	if f.Cursor != "" {
		cur, err := decodeCursor(f.Cursor)
		if err != nil {
			return protocol.Page[protocol.Agent]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		q = q.Where("(created_at < ? OR (created_at = ? AND id < ?))", cur.At, cur.At, cur.ID)
	}
	limit := ClampLimit(f.Limit)
	var agents []protocol.Agent
	if err := q.Order("created_at DESC, id DESC").Limit(limit + 1).Find(&agents).Error; err != nil {
		return protocol.Page[protocol.Agent]{}, err
	}
	page := protocol.Page[protocol.Agent]{Items: agents}
	if len(page.Items) > limit {
		last := page.Items[limit-1]
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		page.Items = page.Items[:limit]
	}
	return page, nil
}

func (m *MySQL) ListOwnAgents(ctx context.Context, ownerID string) ([]protocol.Agent, error) {
	agents, err := m.q().WithContext(ctx).Agent.
		Where(query.Agent.OwnerID.Eq(ownerID)).
		Order(query.Agent.Name).Find()
	if err != nil {
		return nil, err
	}
	result := make([]protocol.Agent, len(agents))
	for i, a := range agents {
		result[i] = *a
	}
	return result, nil
}

func (m *MySQL) CountAgentsByOwner(ctx context.Context, ownerID string) (int, error) {
	n, err := m.q().WithContext(ctx).Agent.Where(query.Agent.OwnerID.Eq(ownerID)).Count()
	return int(n), err
}

func (m *MySQL) CountAgentsByStatus(ctx context.Context, status string) (int, error) {
	n, err := m.q().WithContext(ctx).Agent.Where(query.Agent.Status.Eq(status)).Count()
	return int(n), err
}

func (m *MySQL) BatchCountAgentsByOwner(ctx context.Context, ownerIDs []string) (map[string]int, error) {
	if len(ownerIDs) == 0 {
		return map[string]int{}, nil
	}
	type result struct {
		OwnerID string
		Count   int
	}
	var results []result
	err := m.db.WithContext(ctx).Model(&protocol.Agent{}).
		Select("owner_id, COUNT(*) as count").
		Where("owner_id IN ?", ownerIDs).
		Group("owner_id").Find(&results).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(results))
	for _, r := range results {
		out[r.OwnerID] = r.Count
	}
	return out, nil
}

func (m *MySQL) BatchCountAPIKeysByUser(ctx context.Context, userIDs []string) (map[string]int, error) {
	if len(userIDs) == 0 {
		return map[string]int{}, nil
	}
	type result struct {
		UserID string
		Count  int
	}
	var results []result
	err := m.db.WithContext(ctx).Model(&protocol.APIKey{}).
		Select("user_id, COUNT(*) as count").
		Where("user_id IN ?", userIDs).
		Group("user_id").Find(&results).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(results))
	for _, r := range results {
		out[r.UserID] = r.Count
	}
	return out, nil
}

func (m *MySQL) UpdateAgent(ctx context.Context, a protocol.Agent) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Use Select + struct to trigger the JSON serializer for Conn/LastCheck.
		// share_token is written separately: NULL when no link exists, so the
		// unique index never sees two empty strings.
		result := tx.Model(&protocol.Agent{}).Where("id = ?", a.ID).
			Select("name", "type", "description", "visibility", "conn", "policy",
				"status", "runner_id", "last_check", "updated_at").
			Updates(&a)
		if result.Error != nil {
			if isDup(result.Error) {
				return wrapDup(fmt.Sprintf("agent %q exists", a.Name))
			}
			return result.Error
		}
		if err := tx.Model(&protocol.Agent{}).Where("id = ?", a.ID).
			Update("share_token", gorm.Expr("NULLIF(?, '')", a.ShareToken)).Error; err != nil {
			return err
		}
		if result.RowsAffected == 0 {
			if _, err := m.AgentByID(ctx, a.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (m *MySQL) UpdateAgentStatus(ctx context.Context, id, status, runnerID string, at time.Time) error {
	result := m.db.WithContext(ctx).Model(&protocol.Agent{}).Where("id = ?", id).
		Updates(map[string]any{
			"status":     status,
			"runner_id":  gorm.Expr("NULLIF(?, '')", runnerID),
			"updated_at": at,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		if _, err := m.AgentByID(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (m *MySQL) ResetAllOnlineAgents(ctx context.Context) error {
	return m.db.WithContext(ctx).Model(&protocol.Agent{}).
		Where("status = ?", protocol.StatusOnline).
		Updates(map[string]any{
			"status":     protocol.StatusOffline,
			"runner_id":  gorm.Expr("NULL"),
			"updated_at": protocol.Now(),
		}).Error
}

func (m *MySQL) ListOnlineAgentIDs(ctx context.Context) ([]string, error) {
	var ids []string
	err := m.db.WithContext(ctx).Model(&protocol.Agent{}).
		Where("status = ?", protocol.StatusOnline).
		Pluck("id", &ids).Error
	return ids, err
}

func (m *MySQL) DeleteAgent(ctx context.Context, id string) error {
	// Delete children explicitly instead of relying on FK cascades: a database
	// bootstrapped by AutoMigrate alone has no foreign keys, and turn_events is
	// always created that way (design §3.6).
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockDiscussionAgent(tx, id); err != nil {
			return err
		}
		if err := lockAgentSessions(tx, id); err != nil {
			return err
		}
		if used, err := discussionAgentDB(tx, id); err != nil {
			return err
		} else if used {
			return discussionConflict("agent is referenced by group discussion history")
		}
		sessions := tx.Model(&protocol.Session{}).Select("id").Where("agent_id = ?", id)
		if err := tx.Exec(`DELETE FROM turn_events WHERE turn_id IN (
			SELECT id FROM turns WHERE session_id IN (?)
		)`, sessions).Error; err != nil {
			return err
		}
		if err := tx.Exec(`DELETE FROM turns WHERE session_id IN (?)`, sessions).Error; err != nil {
			return err
		}
		if err := tx.Where("agent_id = ?", id).Delete(&protocol.Session{}).Error; err != nil {
			return err
		}
		res := tx.Where("id = ?", id).Delete(&protocol.Agent{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return wrapNotFound(fmt.Sprintf("agent %q", id))
		}
		return nil
	})
}

// ---- Agent shares ----

func (m *MySQL) AddAgentShare(ctx context.Context, agentID, userID string, at time.Time) error {
	record := protocol.AgentShareRecord{AgentID: agentID, UserID: userID, CreatedAt: at}
	err := m.q().WithContext(ctx).AgentShareRecord.Create(&record)
	if err != nil {
		if isDup(err) {
			return nil // already shared: idempotent
		}
		if strings.Contains(err.Error(), "1452") {
			return wrapNotFound("agent or user")
		}
		return err
	}
	return nil
}

func (m *MySQL) RemoveAgentShare(ctx context.Context, agentID, userID string) error {
	info, err := m.q().WithContext(ctx).AgentShareRecord.
		Where(query.AgentShareRecord.AgentID.Eq(agentID), query.AgentShareRecord.UserID.Eq(userID)).Delete()
	if err != nil {
		return err
	}
	if info.RowsAffected == 0 {
		return wrapNotFound("share")
	}
	return nil
}

func (m *MySQL) ListAgentShares(ctx context.Context, agentID string) ([]protocol.AgentShare, error) {
	// Complex JOIN — use raw GORM
	type shareRow struct {
		UserID    string
		UserName  string
		CreatedAt time.Time
	}
	var rows []shareRow
	err := m.db.WithContext(ctx).
		Table("agent_shares s").
		Select("s.user_id, u.name AS user_name, s.created_at").
		Joins("JOIN users u ON u.id = s.user_id").
		Where("s.agent_id = ?", agentID).
		Order("s.created_at").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]protocol.AgentShare, len(rows))
	for i, r := range rows {
		out[i] = protocol.AgentShare{UserID: r.UserID, UserName: r.UserName, CreatedAt: r.CreatedAt}
	}
	return out, nil
}

func (m *MySQL) IsAgentSharedWith(ctx context.Context, agentID, userID string) (bool, error) {
	n, err := m.q().WithContext(ctx).AgentShareRecord.
		Where(query.AgentShareRecord.AgentID.Eq(agentID), query.AgentShareRecord.UserID.Eq(userID)).Count()
	return n > 0, err
}

func (m *MySQL) AgentByShareToken(ctx context.Context, token string) (protocol.Agent, error) {
	a, err := m.q().WithContext(ctx).Agent.
		Where(query.Agent.ShareToken.Eq(token), query.Agent.ShareToken.IsNotNull()).First()
	if err != nil {
		if isNotFound(err) {
			return protocol.Agent{}, wrapNotFound("agent")
		}
		return protocol.Agent{}, err
	}
	return *a, nil
}

// ---- Sessions ----

func (m *MySQL) CreateSession(ctx context.Context, s protocol.Session) error {
	return m.q().WithContext(ctx).Session.Create(&s)
}

func (m *MySQL) SessionByID(ctx context.Context, id string) (protocol.Session, error) {
	s, err := m.q().WithContext(ctx).Session.Where(query.Session.ID.Eq(id)).First()
	if err != nil {
		if isNotFound(err) {
			return protocol.Session{}, wrapNotFound("session")
		}
		return protocol.Session{}, err
	}
	return *s, nil
}

func (m *MySQL) ListSessions(ctx context.Context, userID, agentID string, limit int, cursor string) (protocol.Page[protocol.Session], error) {
	db := m.db.WithContext(ctx).Model(&protocol.Session{}).Where("user_id = ?", userID)
	db = db.Where("id NOT IN (?)", m.db.WithContext(ctx).Model(&discussionSessionReference{}).Select("session_id"))
	db = db.Where("id NOT IN (?)", m.db.WithContext(ctx).Model(&projectSessionReference{}).Select("session_id"))
	if agentID != "" {
		db = db.Where("agent_id = ?", agentID)
	}
	if cursor != "" {
		cur, err := decodeCursor(cursor)
		if err != nil {
			return protocol.Page[protocol.Session]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		db = db.Where("(created_at < ? OR (created_at = ? AND id < ?))", cur.At, cur.At, cur.ID)
	}
	limit = ClampLimit(limit)
	var sessions []protocol.Session
	if err := db.Order("created_at DESC").Order("id DESC").Limit(limit + 1).Find(&sessions).Error; err != nil {
		return protocol.Page[protocol.Session]{}, err
	}
	items := make([]protocol.Session, len(sessions))
	for i := range sessions {
		items[i] = sessions[i]
	}
	page := protocol.Page[protocol.Session]{Items: items}
	if len(page.Items) > limit {
		last := page.Items[limit-1]
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		page.Items = page.Items[:limit]
	}
	return page, nil
}

func (m *MySQL) CountActiveSessionsByAgent(ctx context.Context, agentID string) (int, error) {
	n, err := m.q().WithContext(ctx).Session.
		Where(query.Session.AgentID.Eq(agentID), query.Session.Status.Eq("active")).Count()
	return int(n), err
}

func (m *MySQL) CloseSession(ctx context.Context, id string) error {
	info, err := m.q().WithContext(ctx).Session.Where(query.Session.ID.Eq(id)).
		Updates(map[string]any{"status": "closed", "updated_at": protocol.Now()})
	if err != nil {
		return err
	}
	if info.RowsAffected == 0 {
		if _, err := m.SessionByID(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// DeleteSession removes a session with its turns and persisted events. Like
// DeleteAgent it deletes children explicitly: a database bootstrapped by
// AutoMigrate alone has no foreign keys (design §3.6).
func (m *MySQL) DeleteSession(ctx context.Context, id string) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockDiscussionSession(tx, id); err != nil {
			return err
		}
		if used, err := discussionSessionCurrentDB(tx, id); err != nil {
			return err
		} else if used {
			return discussionConflict("session is referenced by group discussion history")
		}
		if err := tx.Exec(`DELETE FROM turn_events WHERE turn_id IN (
			SELECT id FROM turns WHERE session_id = ?
		)`, id).Error; err != nil {
			return err
		}
		if err := tx.Where("session_id = ?", id).Delete(&protocol.Turn{}).Error; err != nil {
			return err
		}
		res := tx.Where("id = ?", id).Delete(&protocol.Session{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return wrapNotFound(fmt.Sprintf("session %q", id))
		}
		return nil
	})
}

func (m *MySQL) SetSessionShare(ctx context.Context, sessionID, token string, expires *time.Time) error {
	var tokenVal any
	if token != "" {
		tokenVal = token
	}
	res := m.db.WithContext(ctx).Model(&protocol.Session{}).Where("id = ?", sessionID).
		Updates(map[string]any{"share_token": tokenVal, "share_expires_at": expires})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		if _, err := m.SessionByID(ctx, sessionID); err != nil {
			return err
		}
	}
	return nil
}

func (m *MySQL) SessionByShareToken(ctx context.Context, token string) (protocol.Session, error) {
	if token == "" {
		return protocol.Session{}, wrapNotFound("session")
	}
	s, err := m.q().WithContext(ctx).Session.Where(query.Session.ShareToken.Eq(token)).First()
	if err != nil {
		if isNotFound(err) {
			return protocol.Session{}, wrapNotFound("session")
		}
		return protocol.Session{}, err
	}
	if s.ShareExpiresAt != nil && protocol.Now().After(*s.ShareExpiresAt) {
		return protocol.Session{}, fmt.Errorf("%w: share link expired", protocol.ErrGone)
	}
	return *s, nil
}

func (m *MySQL) RecordTurnDone(ctx context.Context, sessionID, nativeSessionID string, at time.Time) error {
	updates := map[string]any{
		"turns":      gorm.Expr("turns + 1"),
		"updated_at": at,
	}
	if nativeSessionID != "" {
		updates["native_session_id"] = nativeSessionID
	}
	return m.db.WithContext(ctx).Model(&protocol.Session{}).Where("id = ?", sessionID).Updates(updates).Error
}

// ---- Turns ----

func (m *MySQL) CreateTurn(ctx context.Context, t protocol.Turn) error {
	return m.q().WithContext(ctx).Turn.Create(&t)
}

func (m *MySQL) IdempotencyByKey(ctx context.Context, userID, agentID, keyHash string) (protocol.IdempotencyRecord, error) {
	rec, err := m.q().WithContext(ctx).IdempotencyRecord.
		Where(query.IdempotencyRecord.UserID.Eq(userID),
			query.IdempotencyRecord.AgentID.Eq(agentID),
			query.IdempotencyRecord.KeyHash.Eq(keyHash)).First()
	if err != nil {
		if isNotFound(err) {
			return protocol.IdempotencyRecord{}, wrapNotFound("idempotency key")
		}
		return protocol.IdempotencyRecord{}, err
	}
	return *rec, nil
}

func (m *MySQL) CreateTurnIdempotent(ctx context.Context, t protocol.Turn, rec protocol.IdempotencyRecord) (protocol.IdempotencyRecord, bool, error) {
	err := m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&t).Error; err != nil {
			return err
		}
		return tx.Create(&rec).Error
	})
	if err == nil {
		return rec, false, nil
	}
	if !isDup(err) {
		return protocol.IdempotencyRecord{}, false, err
	}
	// Another request won the race for the key: replay its turn.
	existing, lookupErr := m.IdempotencyByKey(ctx, rec.UserID, rec.AgentID, rec.KeyHash)
	if lookupErr != nil {
		return protocol.IdempotencyRecord{}, false, lookupErr
	}
	return existing, true, nil
}

func (m *MySQL) FailInterruptedTurns(ctx context.Context, at time.Time) (int, error) {
	res := m.db.WithContext(ctx).Model(&protocol.Turn{}).
		Where("status IN ?", []string{protocol.TurnQueued, protocol.TurnStreaming}).
		Updates(map[string]any{
			"status":      protocol.TurnError,
			"error":       "interrupted by hub restart",
			"finished_at": at,
		})
	return int(res.RowsAffected), res.Error
}

func (m *MySQL) TurnByID(ctx context.Context, id string) (protocol.Turn, error) {
	t, err := m.q().WithContext(ctx).Turn.Where(query.Turn.ID.Eq(id)).First()
	if err != nil {
		if isNotFound(err) {
			return protocol.Turn{}, wrapNotFound("turn")
		}
		return protocol.Turn{}, err
	}
	return *t, nil
}

func (m *MySQL) ListTurns(ctx context.Context, sessionID string, limit int, cursor string) (protocol.Page[protocol.Turn], error) {
	q := m.q().WithContext(ctx).Turn.Where(query.Turn.SessionID.Eq(sessionID))
	if cursor != "" {
		cur, err := decodeCursor(cursor)
		if err != nil {
			return protocol.Page[protocol.Turn]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		q = q.Where(m.q().WithContext(ctx).Turn.
			Where(query.Turn.CreatedAt.Lt(cur.At)).
			Or(query.Turn.CreatedAt.Eq(cur.At), query.Turn.ID.Lt(cur.ID)))
	}
	limit = ClampLimit(limit)
	turns, err := q.Order(query.Turn.CreatedAt.Desc(), query.Turn.ID.Desc()).Limit(limit + 1).Find()
	if err != nil {
		return protocol.Page[protocol.Turn]{}, err
	}
	items := make([]protocol.Turn, len(turns))
	for i, t := range turns {
		items[i] = *t
	}
	page := protocol.Page[protocol.Turn]{Items: items}
	if len(page.Items) > limit {
		last := page.Items[limit-1]
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		page.Items = page.Items[:limit]
	}
	return page, nil
}

func (m *MySQL) MaxTurnSeq(ctx context.Context, sessionID string) (int, error) {
	var n *int64
	err := m.db.WithContext(ctx).Model(&protocol.Turn{}).
		Select("MAX(seq)").Where("session_id = ?", sessionID).Scan(&n).Error
	if err != nil {
		return 0, err
	}
	if n == nil {
		return 0, nil
	}
	return int(*n), nil
}

func (m *MySQL) MarkTurnStarted(ctx context.Context, id string, at time.Time) error {
	_, err := m.q().WithContext(ctx).Turn.
		Where(query.Turn.ID.Eq(id), query.Turn.Status.Eq("queued")).
		Updates(map[string]any{"status": "streaming", "started_at": at})
	return err
}

func (m *MySQL) FinishTurn(ctx context.Context, id, status, errMsg string, events, textLen int, at time.Time) error {
	_, err := m.q().WithContext(ctx).Turn.Where(query.Turn.ID.Eq(id)).
		Updates(map[string]any{
			"status":       status,
			"error":        errMsg,
			"events_count": events,
			"text_len":     textLen,
			"finished_at":  at,
		})
	return err
}

func (m *MySQL) FinishTurnAndSession(ctx context.Context, turnID, sessionID, status, errMsg string, events, textLen int, at time.Time, nativeSessionID string) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&protocol.Turn{}).Where("id = ?", turnID).Updates(map[string]any{
			"status":       status,
			"error":        errMsg,
			"events_count": events,
			"text_len":     textLen,
			"finished_at":  at,
		})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return wrapNotFound("turn")
		}
		if status != protocol.TurnDone {
			if nativeSessionID == "" {
				return nil
			}
			return tx.Model(&protocol.Session{}).Where("id = ?", sessionID).
				Update("native_session_id", nativeSessionID).Error
		}
		updates := map[string]any{
			"turns":      gorm.Expr("turns + 1"),
			"updated_at": at,
		}
		if nativeSessionID != "" {
			updates["native_session_id"] = nativeSessionID
		}
		return tx.Model(&protocol.Session{}).Where("id = ?", sessionID).Updates(updates).Error
	})
}

// ---- Turn events ----

func (m *MySQL) AppendTurnEvent(ctx context.Context, ev protocol.TurnEvent) error {
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = protocol.Now()
	}
	// A retried write of the same (turn, seq) overwrites instead of failing:
	// persistence is best-effort and must never break the stream (design §7.1.4).
	return m.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "turn_id"}, {Name: "seq"}},
		DoUpdates: clause.AssignmentColumns([]string{"type", "text", "tool_name", "tool_call_id", "tool_status", "session_id", "approval", "created_at"}),
	}).Create(&ev).Error
}

func (m *MySQL) ListTurnEvents(ctx context.Context, turnID string, afterSeq, limit int) ([]protocol.TurnEvent, error) {
	q := m.q().WithContext(ctx).TurnEvent.Where(query.TurnEvent.TurnID.Eq(turnID))
	if afterSeq > 0 {
		q = q.Where(query.TurnEvent.Seq.Gt(afterSeq))
	}
	if limit <= 0 || limit > MaxTurnEventsLimit {
		limit = MaxTurnEventsLimit
	}
	rows, err := q.Order(query.TurnEvent.Seq.Asc()).Limit(limit).Find()
	if err != nil {
		return nil, err
	}
	out := make([]protocol.TurnEvent, len(rows))
	for i, r := range rows {
		out[i] = *r
	}
	return out, nil
}

// ---- Audit ----

func (m *MySQL) AppendAudit(ctx context.Context, e protocol.AuditEntry) error {
	if e.At.IsZero() {
		e.At = protocol.Now()
	}
	return m.q().WithContext(ctx).AuditEntry.Create(&e)
}

func (m *MySQL) ListAudit(ctx context.Context, limit int, cursor string) (protocol.Page[protocol.AuditEntry], error) {
	q := m.q().WithContext(ctx).AuditEntry
	if cursor != "" {
		var curID int64
		if _, err := fmt.Sscanf(cursor, "%d", &curID); err != nil {
			return protocol.Page[protocol.AuditEntry]{}, fmt.Errorf("%w: invalid cursor", protocol.ErrBadRequest)
		}
		q = q.Where(query.AuditEntry.ID.Lt(curID))
	}
	limit = ClampLimit(limit)
	entries, err := q.Order(query.AuditEntry.ID.Desc()).Limit(limit + 1).Find()
	if err != nil {
		return protocol.Page[protocol.AuditEntry]{}, err
	}
	items := make([]protocol.AuditEntry, len(entries))
	for i, e := range entries {
		items[i] = *e
	}
	page := protocol.Page[protocol.AuditEntry]{Items: items}
	if len(page.Items) > limit {
		page.NextCursor = fmt.Sprint(page.Items[limit-1].ID)
		page.Items = page.Items[:limit]
	}
	return page, nil
}
