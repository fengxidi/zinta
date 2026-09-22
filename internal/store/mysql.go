package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"agentregistry/internal/protocol"

	"github.com/go-sql-driver/mysql"
)

// MySQL is the production Store backed by MySQL 8.x / InnoDB (design §3.6).
type MySQL struct {
	db *sql.DB
}

// Open connects to MySQL, verifies the connection and applies migrations.
func Open(ctx context.Context, dsn string) (*MySQL, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open mysql: %w", err)
	}
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: ping mysql: %w", err)
	}
	m := &MySQL{db: db}
	if err := m.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return m, nil
}

// migrate applies embedded migrations in order, idempotently (design §16.2).
func (m *MySQL) migrate(ctx context.Context) error {
	if _, err := m.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INT         NOT NULL,
		applied_at DATETIME(3) NOT NULL,
		PRIMARY KEY (version)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`); err != nil {
		return fmt.Errorf("store: create schema_migrations: %w", err)
	}
	var current int
	if err := m.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&current); err != nil {
		return fmt.Errorf("store: read schema version: %w", err)
	}
	for _, mg := range migrations {
		if mg.version <= current {
			continue
		}
		tx, err := m.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("store: begin migration %d: %w", mg.version, err)
		}
		for _, stmt := range mg.statements {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				tx.Rollback()
				return fmt.Errorf("store: migration %d failed: %w", mg.version, err)
			}
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`,
			mg.version, protocol.Now()); err != nil {
			tx.Rollback()
			return fmt.Errorf("store: record migration %d: %w", mg.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("store: commit migration %d: %w", mg.version, err)
		}
	}
	return nil
}

type migration struct {
	version    int
	statements []string
}

// migrations is the append-only schema history (design §3.6, v1).
var migrations = []migration{{
	version: 1,
	statements: []string{
		`CREATE TABLE IF NOT EXISTS users (
			id         VARCHAR(32)  NOT NULL,
			name       VARCHAR(64)  NOT NULL,
			is_admin   TINYINT(1)   NOT NULL DEFAULT 0,
			created_at DATETIME(3)  NOT NULL,
			PRIMARY KEY (id),
			UNIQUE KEY uk_users_name (name)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS api_keys (
			id           VARCHAR(32)  NOT NULL,
			user_id      VARCHAR(32)  NOT NULL,
			name         VARCHAR(64)  NOT NULL,
			token_hash   CHAR(64)     NOT NULL,
			scope        ENUM('user','runner') NOT NULL DEFAULT 'user',
			created_at   DATETIME(3)  NOT NULL,
			last_used_at DATETIME(3)  NULL,
			PRIMARY KEY (id),
			UNIQUE KEY uk_api_keys_hash (token_hash),
			KEY idx_api_keys_user (user_id),
			CONSTRAINT fk_api_keys_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS agents (
			id          VARCHAR(32)   NOT NULL,
			name        VARCHAR(63)   NOT NULL,
			owner_id    VARCHAR(32)   NOT NULL,
			type        VARCHAR(32)   NOT NULL,
			description VARCHAR(2048) NOT NULL DEFAULT '',
			visibility  ENUM('private','public') NOT NULL DEFAULT 'private',
			conn_mode   ENUM('ws-connector','http-direct') NOT NULL,
			conn_native JSON          NOT NULL,
			endpoint    VARCHAR(512)  NOT NULL DEFAULT '',
			status      ENUM('online','offline','disabled') NOT NULL DEFAULT 'offline',
			runner_id   VARCHAR(32)   NULL,
			last_check  JSON          NULL,
			created_at  DATETIME(3)   NOT NULL,
			updated_at  DATETIME(3)   NOT NULL,
			PRIMARY KEY (id),
			UNIQUE KEY uk_agents_owner_name (owner_id, name),
			KEY idx_agents_list (visibility, status),
			CONSTRAINT fk_agents_owner FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS sessions (
			id                VARCHAR(32)  NOT NULL,
			agent_id          VARCHAR(32)  NOT NULL,
			user_id           VARCHAR(32)  NOT NULL,
			native_session_id VARCHAR(191) NOT NULL DEFAULT '',
			status            ENUM('active','closed') NOT NULL DEFAULT 'active',
			title             VARCHAR(256) NOT NULL DEFAULT '',
			turns             INT          NOT NULL DEFAULT 0,
			created_at        DATETIME(3)  NOT NULL,
			updated_at        DATETIME(3)  NOT NULL,
			PRIMARY KEY (id),
			KEY idx_sessions_list (user_id, agent_id),
			CONSTRAINT fk_sessions_agent FOREIGN KEY (agent_id) REFERENCES agents(id) ON DELETE CASCADE,
			CONSTRAINT fk_sessions_user  FOREIGN KEY (user_id)  REFERENCES users(id)  ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS turns (
			id            VARCHAR(32)  NOT NULL,
			session_id    VARCHAR(32)  NOT NULL,
			seq           INT          NOT NULL,
			prompt_digest VARCHAR(512) NOT NULL,
			status        ENUM('queued','streaming','done','error','canceled') NOT NULL,
			error         VARCHAR(1024) NULL,
			events_count  INT          NOT NULL DEFAULT 0,
			text_len      INT          NOT NULL DEFAULT 0,
			created_at    DATETIME(3)  NOT NULL,
			started_at    DATETIME(3)  NULL,
			finished_at   DATETIME(3)  NULL,
			PRIMARY KEY (id),
			UNIQUE KEY uk_turns_session_seq (session_id, seq),
			CONSTRAINT fk_turns_session FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS audit_log (
			id      BIGINT       NOT NULL AUTO_INCREMENT,
			at      DATETIME(3)  NOT NULL,
			user_id VARCHAR(32)  NULL,
			action  VARCHAR(32)  NOT NULL,
			target  VARCHAR(128) NULL,
			ip      VARCHAR(45)  NULL,
			meta    JSON         NOT NULL,
			PRIMARY KEY (id),
			KEY idx_audit_at (at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	},
}, {
	// v2: GitHub OAuth account linking (design: github-auth-design.md).
	version: 2,
	statements: []string{
		`ALTER TABLE users ADD COLUMN github_id BIGINT NULL,
		                  ADD COLUMN github_login VARCHAR(64) NOT NULL DEFAULT ''`,
		`CREATE UNIQUE INDEX uk_users_github ON users (github_id)`,
	},
}, {
	// v3: OIDC account linking (design: oidc-auth-design.md).
	version: 3,
	statements: []string{
		`ALTER TABLE users ADD COLUMN oidc_issuer VARCHAR(191) NULL,
		                  ADD COLUMN oidc_subject VARCHAR(191) NULL,
		                  ADD COLUMN oidc_username VARCHAR(64) NOT NULL DEFAULT ''`,
		`CREATE UNIQUE INDEX uk_users_oidc ON users (oidc_issuer, oidc_subject)`,
	},
}, {
	// v4: user management + agent sharing (design: user-sharing-design.md).
	version: 4,
	statements: []string{
		`ALTER TABLE users ADD COLUMN is_disabled TINYINT(1) NOT NULL DEFAULT 0`,
		`CREATE TABLE IF NOT EXISTS agent_shares (
			agent_id   VARCHAR(32) NOT NULL,
			user_id    VARCHAR(32) NOT NULL,
			created_at DATETIME(3) NOT NULL,
			PRIMARY KEY (agent_id, user_id),
			KEY idx_shares_user (user_id),
			CONSTRAINT fk_shares_agent FOREIGN KEY (agent_id) REFERENCES agents(id) ON DELETE CASCADE,
			CONSTRAINT fk_shares_user  FOREIGN KEY (user_id)  REFERENCES users(id)  ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	},
}, {
	// v5: runner binding — binds an agent to a specific runner instance.
	version: 5,
	statements: []string{
		`ALTER TABLE agents ADD COLUMN conn_runner_binding VARCHAR(32) NOT NULL DEFAULT ''`,
	},
}, {
	// v6: share token — per-agent invite link token.
	version: 6,
	statements: []string{
		`ALTER TABLE agents ADD COLUMN share_token VARCHAR(48) NULL DEFAULT NULL`,
		`CREATE UNIQUE INDEX idx_agents_share_token ON agents(share_token)`,
	},
}}

func isDup(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}

// isFK reports whether err is a MySQL foreign-key violation (1452).
func isFK(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1452
}

// ---- JSON helpers ----

func marshalJSON(v any) ([]byte, error) {
	if v == nil {
		return []byte("{}"), nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return []byte("{}"), nil
	}
	return b, nil
}

func unmarshalJSON(b []byte, v any) error {
	if len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, v)
}

// ---- Users ----

func (m *MySQL) CreateUser(ctx context.Context, u protocol.User) error {
	_, err := m.db.ExecContext(ctx,
		`INSERT INTO users(id, name, is_admin, is_disabled, github_id, github_login, oidc_issuer, oidc_subject, created_at)
		 VALUES(?, ?, ?, ?, NULLIF(?, 0), ?, NULLIF(?, ''), NULLIF(?, ''), ?)`,
		u.ID, u.Name, u.IsAdmin, u.IsDisabled, u.GitHubID, u.GitHubLogin, u.OIDCIssuer, u.OIDCSubject, u.CreatedAt)
	if isDup(err) {
		return fmt.Errorf("%w: user name %q taken", protocol.ErrConflict, u.Name)
	}
	return err
}

const userCols = `id, name, is_admin, is_disabled, github_id, github_login, oidc_issuer, oidc_subject, created_at`

func (m *MySQL) UserByName(ctx context.Context, name string) (protocol.User, error) {
	return m.scanUser(m.db.QueryRowContext(ctx,
		`SELECT `+userCols+` FROM users WHERE name = ?`, name))
}

func (m *MySQL) UserByID(ctx context.Context, id string) (protocol.User, error) {
	return m.scanUser(m.db.QueryRowContext(ctx,
		`SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

func (m *MySQL) UserByGitHubID(ctx context.Context, githubID int64) (protocol.User, error) {
	return m.scanUser(m.db.QueryRowContext(ctx,
		`SELECT `+userCols+` FROM users WHERE github_id = ?`, githubID))
}

func (m *MySQL) UserByOIDC(ctx context.Context, issuer, subject string) (protocol.User, error) {
	return m.scanUser(m.db.QueryRowContext(ctx,
		`SELECT `+userCols+` FROM users WHERE oidc_issuer = ? AND oidc_subject = ?`, issuer, subject))
}

func (m *MySQL) ListUsers(ctx context.Context, limit int, cursor string) (protocol.Page[protocol.User], error) {
	q := `SELECT ` + userCols + ` FROM users`
	var args []any
	if cursor != "" {
		cur, err := decodeCursor(cursor)
		if err != nil {
			return protocol.Page[protocol.User]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		q += ` WHERE (created_at < ? OR (created_at = ? AND id < ?))`
		args = append(args, cur.At, cur.At, cur.ID)
	}
	limit = ClampLimit(limit)
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit+1)

	rows, err := m.db.QueryContext(ctx, q, args...)
	if err != nil {
		return protocol.Page[protocol.User]{}, err
	}
	defer rows.Close()
	page := protocol.Page[protocol.User]{Items: []protocol.User{}}
	for rows.Next() {
		u, err := m.scanUserRow(rows)
		if err != nil {
			return protocol.Page[protocol.User]{}, err
		}
		page.Items = append(page.Items, u)
	}
	if err := rows.Err(); err != nil {
		return protocol.Page[protocol.User]{}, err
	}
	if len(page.Items) > limit {
		last := page.Items[limit-1]
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		page.Items = page.Items[:limit]
	}
	return page, nil
}

func (m *MySQL) SetUserDisabled(ctx context.Context, id string, disabled bool) error {
	res, err := m.db.ExecContext(ctx, `UPDATE users SET is_disabled = ? WHERE id = ?`, disabled, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		if _, err := m.UserByID(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (m *MySQL) DeleteUser(ctx context.Context, id string) error {
	res, err := m.db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: user %q", protocol.ErrNotFound, id)
	}
	return nil
}

func (m *MySQL) CountAPIKeysByUser(ctx context.Context, userID string) (int, error) {
	var n int
	err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_keys WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

func (m *MySQL) scanUser(row *sql.Row) (protocol.User, error) {
	var u protocol.User
	var ghID sql.NullInt64
	var oidcIssuer, oidcSubject sql.NullString
	err := row.Scan(&u.ID, &u.Name, &u.IsAdmin, &u.IsDisabled, &ghID, &u.GitHubLogin, &oidcIssuer, &oidcSubject, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.User{}, fmt.Errorf("%w: user", protocol.ErrNotFound)
	}
	if ghID.Valid {
		u.GitHubID = ghID.Int64
	}
	u.OIDCIssuer = oidcIssuer.String
	u.OIDCSubject = oidcSubject.String
	return u, err
}

// scanUserRow scans one user row from a multi-row result set.
func (m *MySQL) scanUserRow(rows *sql.Rows) (protocol.User, error) {
	var u protocol.User
	var ghID sql.NullInt64
	var oidcIssuer, oidcSubject sql.NullString
	err := rows.Scan(&u.ID, &u.Name, &u.IsAdmin, &u.IsDisabled, &ghID, &u.GitHubLogin, &oidcIssuer, &oidcSubject, &u.CreatedAt)
	if err != nil {
		return protocol.User{}, err
	}
	if ghID.Valid {
		u.GitHubID = ghID.Int64
	}
	u.OIDCIssuer = oidcIssuer.String
	u.OIDCSubject = oidcSubject.String
	return u, nil
}

// ---- API keys ----

func (m *MySQL) CreateAPIKey(ctx context.Context, k protocol.APIKey) error {
	_, err := m.db.ExecContext(ctx,
		`INSERT INTO api_keys(id, user_id, name, token_hash, scope, created_at, last_used_at)
		 VALUES(?, ?, ?, ?, ?, ?, NULL)`,
		k.ID, k.UserID, k.Name, k.TokenHash, k.Scope, k.CreatedAt)
	if isDup(err) {
		return fmt.Errorf("%w: token hash exists", protocol.ErrConflict)
	}
	return err
}

func (m *MySQL) APIKeyByHash(ctx context.Context, tokenHash string) (protocol.APIKey, error) {
	var k protocol.APIKey
	var lastUsed sql.NullTime
	err := m.db.QueryRowContext(ctx,
		`SELECT id, user_id, name, token_hash, scope, created_at, last_used_at
		 FROM api_keys WHERE token_hash = ?`, tokenHash).
		Scan(&k.ID, &k.UserID, &k.Name, &k.TokenHash, &k.Scope, &k.CreatedAt, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.APIKey{}, fmt.Errorf("%w: api key", protocol.ErrNotFound)
	}
	if err != nil {
		return protocol.APIKey{}, err
	}
	if lastUsed.Valid {
		k.LastUsedAt = &lastUsed.Time
	}
	return k, nil
}

func (m *MySQL) DeleteAPIKey(ctx context.Context, id, userID string) error {
	res, err := m.db.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: api key %q", protocol.ErrNotFound, id)
	}
	return nil
}

func (m *MySQL) ListAPIKeys(ctx context.Context, userID string) ([]protocol.APIKey, error) {
	rows, err := m.db.QueryContext(ctx,
		`SELECT id, user_id, name, token_hash, scope, created_at, last_used_at
		 FROM api_keys WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.APIKey{}
	for rows.Next() {
		var k protocol.APIKey
		var lastUsed sql.NullTime
		if err := rows.Scan(&k.ID, &k.UserID, &k.Name, &k.TokenHash, &k.Scope, &k.CreatedAt, &lastUsed); err != nil {
			return nil, err
		}
		if lastUsed.Valid {
			k.LastUsedAt = &lastUsed.Time
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (m *MySQL) ListAllAPIKeys(ctx context.Context, userID string, limit int, cursor string) (protocol.Page[protocol.AdminKeyView], error) {
	q := `SELECT k.id, k.user_id, k.name, k.token_hash, k.scope, k.created_at, k.last_used_at, u.name
		 FROM api_keys k JOIN users u ON u.id = k.user_id`
	var args []any
	if userID != "" {
		q += ` WHERE k.user_id = ?`
		args = append(args, userID)
	}
	if cursor != "" {
		cur, err := decodeCursor(cursor)
		if err != nil {
			return protocol.Page[protocol.AdminKeyView]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		if userID != "" {
			q += ` AND`
		} else {
			q += ` WHERE`
		}
		q += ` (k.created_at < ? OR (k.created_at = ? AND k.id < ?))`
		args = append(args, cur.At, cur.At, cur.ID)
	}
	limit = ClampLimit(limit)
	q += ` ORDER BY k.created_at DESC, k.id DESC LIMIT ?`
	args = append(args, limit+1)

	rows, err := m.db.QueryContext(ctx, q, args...)
	if err != nil {
		return protocol.Page[protocol.AdminKeyView]{}, err
	}
	defer rows.Close()
	page := protocol.Page[protocol.AdminKeyView]{Items: []protocol.AdminKeyView{}}
	for rows.Next() {
		var v protocol.AdminKeyView
		var lastUsed sql.NullTime
		if err := rows.Scan(&v.Key.ID, &v.Key.UserID, &v.Key.Name, &v.Key.TokenHash, &v.Key.Scope,
			&v.Key.CreatedAt, &lastUsed, &v.UserName); err != nil {
			return protocol.Page[protocol.AdminKeyView]{}, err
		}
		if lastUsed.Valid {
			v.Key.LastUsedAt = &lastUsed.Time
		}
		page.Items = append(page.Items, v)
	}
	if err := rows.Err(); err != nil {
		return protocol.Page[protocol.AdminKeyView]{}, err
	}
	if len(page.Items) > limit {
		last := page.Items[limit-1].Key
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		page.Items = page.Items[:limit]
	}
	return page, nil
}

func (m *MySQL) DeleteAnyAPIKey(ctx context.Context, id string) error {
	res, err := m.db.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: api key %q", protocol.ErrNotFound, id)
	}
	return nil
}

func (m *MySQL) TouchAPIKey(ctx context.Context, id string, at time.Time) error {
	_, err := m.db.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ? WHERE id = ?`, at, id)
	return err
}

// ---- Agents ----

const agentCols = `id, name, owner_id, type, description, visibility, conn_mode, conn_native,
	endpoint, conn_runner_binding, share_token, status, runner_id, last_check, created_at, updated_at`

func (m *MySQL) CreateAgent(ctx context.Context, a protocol.Agent) error {
	native, err := marshalJSON(a.Conn.Native)
	if err != nil {
		return fmt.Errorf("store: marshal conn.native: %w", err)
	}
	lastCheck, err := marshalJSON(a.LastCheck)
	if err != nil {
		return fmt.Errorf("store: marshal last_check: %w", err)
	}
	_, err = m.db.ExecContext(ctx,
		`INSERT INTO agents(`+agentCols+`)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?, ?, ?)`,
		a.ID, a.Name, a.OwnerID, a.Type, a.Description, a.Visibility, a.Conn.Mode, native,
		a.Conn.Endpoint, a.Conn.RunnerBinding, nullable(a.ShareToken), a.Status, lastCheck, a.CreatedAt, a.UpdatedAt)
	if isDup(err) {
		return fmt.Errorf("%w: agent %q exists", protocol.ErrConflict, a.Name)
	}
	return err
}

func (m *MySQL) AgentByID(ctx context.Context, id string) (protocol.Agent, error) {
	return m.scanAgent(m.db.QueryRowContext(ctx, `SELECT `+agentCols+` FROM agents WHERE id = ?`, id))
}

func (m *MySQL) AgentByName(ctx context.Context, ownerID, name string) (protocol.Agent, error) {
	return m.scanAgent(m.db.QueryRowContext(ctx,
		`SELECT `+agentCols+` FROM agents WHERE owner_id = ? AND name = ?`, ownerID, name))
}

func (m *MySQL) scanAgent(row *sql.Row) (protocol.Agent, error) {
	var a protocol.Agent
	var native, lastCheck []byte
	var runnerID, shareToken sql.NullString
	err := row.Scan(&a.ID, &a.Name, &a.OwnerID, &a.Type, &a.Description, &a.Visibility,
		&a.Conn.Mode, &native, &a.Conn.Endpoint, &a.Conn.RunnerBinding, &shareToken,
		&a.Status, &runnerID, &lastCheck, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Agent{}, fmt.Errorf("%w: agent", protocol.ErrNotFound)
	}
	if err != nil {
		return protocol.Agent{}, err
	}
	if err := unmarshalJSON(native, &a.Conn.Native); err != nil {
		return protocol.Agent{}, fmt.Errorf("store: decode conn.native: %w", err)
	}
	if un := new(protocol.LastCheck); unmarshalJSON(lastCheck, un) == nil && !un.At.IsZero() {
		a.LastCheck = un
	}
	if runnerID.Valid {
		a.RunnerID = runnerID.String
	}
	if shareToken.Valid {
		a.ShareToken = shareToken.String
	}
	return a, nil
}

func (m *MySQL) ListAgents(ctx context.Context, f AgentFilter) (protocol.Page[protocol.Agent], error) {
	q := `SELECT ` + agentCols + ` FROM agents
		WHERE (visibility = 'public' OR owner_id = ? OR id IN (SELECT agent_id FROM agent_shares WHERE user_id = ?))`
	args := []any{f.ViewerID, f.ViewerID}
	if f.OwnerID != "" {
		q += ` AND owner_id = ?`
		args = append(args, f.OwnerID)
	}
	if f.Type != "" {
		q += ` AND type = ?`
		args = append(args, f.Type)
	}
	if f.Status != "" {
		q += ` AND status = ?`
		args = append(args, f.Status)
	}
	if f.Cursor != "" {
		cur, err := decodeCursor(f.Cursor)
		if err != nil {
			return protocol.Page[protocol.Agent]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		q += ` AND (created_at < ? OR (created_at = ? AND id < ?))`
		args = append(args, cur.At, cur.At, cur.ID)
	}
	limit := ClampLimit(f.Limit)
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit+1)

	rows, err := m.db.QueryContext(ctx, q, args...)
	if err != nil {
		return protocol.Page[protocol.Agent]{}, err
	}
	defer rows.Close()
	page := protocol.Page[protocol.Agent]{Items: []protocol.Agent{}}
	for rows.Next() {
		a, err := m.scanAgentRows(rows)
		if err != nil {
			return protocol.Page[protocol.Agent]{}, err
		}
		page.Items = append(page.Items, a)
	}
	if err := rows.Err(); err != nil {
		return protocol.Page[protocol.Agent]{}, err
	}
	if len(page.Items) > limit {
		last := page.Items[limit-1]
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		page.Items = page.Items[:limit]
	}
	return page, nil
}

// scanAgentRows scans one agent row from a multi-row result set.
func (m *MySQL) scanAgentRows(rows *sql.Rows) (protocol.Agent, error) {
	var a protocol.Agent
	var native, lastCheck []byte
	var runnerID, shareToken sql.NullString
	err := rows.Scan(&a.ID, &a.Name, &a.OwnerID, &a.Type, &a.Description, &a.Visibility,
		&a.Conn.Mode, &native, &a.Conn.Endpoint, &a.Conn.RunnerBinding, &shareToken, &a.Status, &runnerID, &lastCheck, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return protocol.Agent{}, err
	}
	if err := unmarshalJSON(native, &a.Conn.Native); err != nil {
		return protocol.Agent{}, fmt.Errorf("store: decode conn.native: %w", err)
	}
	if un := new(protocol.LastCheck); unmarshalJSON(lastCheck, un) == nil && !un.At.IsZero() {
		a.LastCheck = un
	}
	if runnerID.Valid {
		a.RunnerID = runnerID.String
	}
	if shareToken.Valid {
		a.ShareToken = shareToken.String
	}
	return a, nil
}

func (m *MySQL) ListOwnAgents(ctx context.Context, ownerID string) ([]protocol.Agent, error) {
	rows, err := m.db.QueryContext(ctx,
		`SELECT `+agentCols+` FROM agents WHERE owner_id = ? ORDER BY name`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.Agent{}
	for rows.Next() {
		a, err := m.scanAgentRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (m *MySQL) CountAgentsByOwner(ctx context.Context, ownerID string) (int, error) {
	var n int
	err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agents WHERE owner_id = ?`, ownerID).Scan(&n)
	return n, err
}

func (m *MySQL) CountAgentsByStatus(ctx context.Context, status string) (int, error) {
	var n int
	err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agents WHERE status = ?`, status).Scan(&n)
	return n, err
}

func (m *MySQL) BatchCountAgentsByOwner(ctx context.Context, ownerIDs []string) (map[string]int, error) {
	if len(ownerIDs) == 0 {
		return map[string]int{}, nil
	}
	placeholders := make([]string, len(ownerIDs))
	args := make([]any, len(ownerIDs))
	for i, id := range ownerIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	q := `SELECT owner_id, COUNT(*) FROM agents WHERE owner_id IN (` + strings.Join(placeholders, ",") + `) GROUP BY owner_id`
	rows, err := m.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int, len(ownerIDs))
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

func (m *MySQL) BatchCountAPIKeysByUser(ctx context.Context, userIDs []string) (map[string]int, error) {
	if len(userIDs) == 0 {
		return map[string]int{}, nil
	}
	placeholders := make([]string, len(userIDs))
	args := make([]any, len(userIDs))
	for i, id := range userIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	q := `SELECT user_id, COUNT(*) FROM api_keys WHERE user_id IN (` + strings.Join(placeholders, ",") + `) GROUP BY user_id`
	rows, err := m.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int, len(userIDs))
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

func (m *MySQL) UpdateAgent(ctx context.Context, a protocol.Agent) error {
	native, err := marshalJSON(a.Conn.Native)
	if err != nil {
		return fmt.Errorf("store: marshal conn.native: %w", err)
	}
	lastCheck, err := marshalJSON(a.LastCheck)
	if err != nil {
		return fmt.Errorf("store: marshal last_check: %w", err)
	}
	res, err := m.db.ExecContext(ctx,
		`UPDATE agents SET name=?, type=?, description=?, visibility=?, conn_mode=?, conn_native=?,
		 endpoint=?, conn_runner_binding=?, share_token=?, status=?, runner_id=?, last_check=?, updated_at=? WHERE id=?`,
		a.Name, a.Type, a.Description, a.Visibility, a.Conn.Mode, native,
		a.Conn.Endpoint, a.Conn.RunnerBinding, nullable(a.ShareToken), a.Status, nullable(a.RunnerID), lastCheck, a.UpdatedAt, a.ID)
	if isDup(err) {
		return fmt.Errorf("%w: agent %q exists", protocol.ErrConflict, a.Name)
	}
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		// RowsAffected is 0 both for "not found" and "no change"; verify.
		if _, err := m.AgentByID(ctx, a.ID); err != nil {
			return err
		}
	}
	return nil
}

func (m *MySQL) UpdateAgentStatus(ctx context.Context, id, status, runnerID string, at time.Time) error {
	res, err := m.db.ExecContext(ctx,
		`UPDATE agents SET status = ?, runner_id = ?, updated_at = ? WHERE id = ?`,
		status, nullable(runnerID), at, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		if _, err := m.AgentByID(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (m *MySQL) DeleteAgent(ctx context.Context, id string) error {
	res, err := m.db.ExecContext(ctx, `DELETE FROM agents WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: agent %q", protocol.ErrNotFound, id)
	}
	return nil
}

// nullable maps "" to NULL for optional string columns.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ---- agent shares (design: user-sharing-design.md) ----

func (m *MySQL) AddAgentShare(ctx context.Context, agentID, userID string, at time.Time) error {
	_, err := m.db.ExecContext(ctx,
		`INSERT INTO agent_shares(agent_id, user_id, created_at) VALUES(?, ?, ?)`,
		agentID, userID, at)
	if isDup(err) {
		return nil // already shared: idempotent
	}
	if isFK(err) {
		return fmt.Errorf("%w: agent or user", protocol.ErrNotFound)
	}
	return err
}

func (m *MySQL) RemoveAgentShare(ctx context.Context, agentID, userID string) error {
	res, err := m.db.ExecContext(ctx,
		`DELETE FROM agent_shares WHERE agent_id = ? AND user_id = ?`, agentID, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: share", protocol.ErrNotFound)
	}
	return nil
}

func (m *MySQL) ListAgentShares(ctx context.Context, agentID string) ([]protocol.AgentShare, error) {
	rows, err := m.db.QueryContext(ctx,
		`SELECT s.user_id, u.name, s.created_at
		 FROM agent_shares s JOIN users u ON u.id = s.user_id
		 WHERE s.agent_id = ? ORDER BY s.created_at`, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.AgentShare{}
	for rows.Next() {
		var sh protocol.AgentShare
		if err := rows.Scan(&sh.UserID, &sh.UserName, &sh.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

func (m *MySQL) IsAgentSharedWith(ctx context.Context, agentID, userID string) (bool, error) {
	var n int
	err := m.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM agent_shares WHERE agent_id = ? AND user_id = ?`,
		agentID, userID).Scan(&n)
	return n > 0, err
}

func (m *MySQL) AgentByShareToken(ctx context.Context, token string) (protocol.Agent, error) {
	return m.scanAgent(m.db.QueryRowContext(ctx,
		`SELECT `+agentCols+` FROM agents WHERE share_token = ? AND share_token IS NOT NULL`, token))
}

// ---- Sessions ----

const sessionCols = `id, agent_id, user_id, native_session_id, status, title, turns, created_at, updated_at`

func (m *MySQL) CreateSession(ctx context.Context, s protocol.Session) error {
	_, err := m.db.ExecContext(ctx,
		`INSERT INTO sessions(`+sessionCols+`) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.AgentID, s.UserID, s.NativeSessionID, s.Status, s.Title, s.Turns, s.CreatedAt, s.UpdatedAt)
	return err
}

func (m *MySQL) SessionByID(ctx context.Context, id string) (protocol.Session, error) {
	var s protocol.Session
	err := m.db.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM sessions WHERE id = ?`, id).
		Scan(&s.ID, &s.AgentID, &s.UserID, &s.NativeSessionID, &s.Status, &s.Title, &s.Turns, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Session{}, fmt.Errorf("%w: session", protocol.ErrNotFound)
	}
	return s, err
}

func (m *MySQL) ListSessions(ctx context.Context, userID, agentID string, limit int, cursor string) (protocol.Page[protocol.Session], error) {
	q := `SELECT ` + sessionCols + ` FROM sessions WHERE user_id = ?`
	args := []any{userID}
	if agentID != "" {
		q += ` AND agent_id = ?`
		args = append(args, agentID)
	}
	if cursor != "" {
		cur, err := decodeCursor(cursor)
		if err != nil {
			return protocol.Page[protocol.Session]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		q += ` AND (created_at < ? OR (created_at = ? AND id < ?))`
		args = append(args, cur.At, cur.At, cur.ID)
	}
	limit = ClampLimit(limit)
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit+1)

	rows, err := m.db.QueryContext(ctx, q, args...)
	if err != nil {
		return protocol.Page[protocol.Session]{}, err
	}
	defer rows.Close()
	page := protocol.Page[protocol.Session]{Items: []protocol.Session{}}
	for rows.Next() {
		var s protocol.Session
		if err := rows.Scan(&s.ID, &s.AgentID, &s.UserID, &s.NativeSessionID, &s.Status, &s.Title, &s.Turns, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return protocol.Page[protocol.Session]{}, err
		}
		page.Items = append(page.Items, s)
	}
	if err := rows.Err(); err != nil {
		return protocol.Page[protocol.Session]{}, err
	}
	if len(page.Items) > limit {
		last := page.Items[limit-1]
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		page.Items = page.Items[:limit]
	}
	return page, nil
}

func (m *MySQL) CountActiveSessionsByAgent(ctx context.Context, agentID string) (int, error) {
	var n int
	err := m.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sessions WHERE agent_id = ? AND status = 'active'`, agentID).Scan(&n)
	return n, err
}

func (m *MySQL) CloseSession(ctx context.Context, id string) error {
	res, err := m.db.ExecContext(ctx,
		`UPDATE sessions SET status = 'closed', updated_at = ? WHERE id = ?`, protocol.Now(), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		if _, err := m.SessionByID(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (m *MySQL) RecordTurnDone(ctx context.Context, sessionID, nativeSessionID string, at time.Time) error {
	if nativeSessionID != "" {
		_, err := m.db.ExecContext(ctx,
			`UPDATE sessions SET turns = turns + 1, native_session_id = ?, updated_at = ? WHERE id = ?`,
			nativeSessionID, at, sessionID)
		return err
	}
	_, err := m.db.ExecContext(ctx,
		`UPDATE sessions SET turns = turns + 1, updated_at = ? WHERE id = ?`, at, sessionID)
	return err
}

// ---- Turns ----

func (m *MySQL) CreateTurn(ctx context.Context, t protocol.Turn) error {
	_, err := m.db.ExecContext(ctx,
		`INSERT INTO turns(id, session_id, seq, prompt_digest, status, error, events_count, text_len, created_at, started_at, finished_at)
		 VALUES(?, ?, ?, ?, ?, NULL, 0, 0, ?, NULL, NULL)`,
		t.ID, t.SessionID, t.Seq, t.PromptDigest, t.Status, t.CreatedAt)
	return err
}

func (m *MySQL) MaxTurnSeq(ctx context.Context, sessionID string) (int, error) {
	var n sql.NullInt64
	err := m.db.QueryRowContext(ctx,
		`SELECT MAX(seq) FROM turns WHERE session_id = ?`, sessionID).Scan(&n)
	if err != nil {
		return 0, err
	}
	return int(n.Int64), nil
}

func (m *MySQL) MarkTurnStarted(ctx context.Context, id string, at time.Time) error {
	_, err := m.db.ExecContext(ctx,
		`UPDATE turns SET status = 'streaming', started_at = ? WHERE id = ? AND status = 'queued'`,
		at, id)
	return err
}

func (m *MySQL) FinishTurn(ctx context.Context, id, status, errMsg string, events, textLen int, at time.Time) error {
	_, err := m.db.ExecContext(ctx,
		`UPDATE turns SET status = ?, error = ?, events_count = ?, text_len = ?, finished_at = ?
		 WHERE id = ?`,
		status, errMsg, events, textLen, at, id)
	return err
}

// ---- Audit ----

func (m *MySQL) AppendAudit(ctx context.Context, e protocol.AuditEntry) error {
	meta, err := marshalJSON(e.Meta)
	if err != nil {
		return fmt.Errorf("store: marshal audit meta: %w", err)
	}
	if e.At.IsZero() {
		e.At = protocol.Now()
	}
	_, err = m.db.ExecContext(ctx,
		`INSERT INTO audit_log(at, user_id, action, target, ip, meta) VALUES(?, ?, ?, ?, ?, ?)`,
		e.At, nullable(e.UserID), e.Action, nullable(e.Target), nullable(e.IP), meta)
	return err
}

func (m *MySQL) ListAudit(ctx context.Context, limit int, cursor string) (protocol.Page[protocol.AuditEntry], error) {
	q := `SELECT id, at, user_id, action, target, ip, meta FROM audit_log`
	var args []any
	if cursor != "" {
		cur, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil {
			return protocol.Page[protocol.AuditEntry]{}, fmt.Errorf("%w: invalid cursor", protocol.ErrBadRequest)
		}
		q += ` WHERE id < ?`
		args = append(args, cur)
	}
	limit = ClampLimit(limit)
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit+1)

	rows, err := m.db.QueryContext(ctx, q, args...)
	if err != nil {
		return protocol.Page[protocol.AuditEntry]{}, err
	}
	defer rows.Close()
	page := protocol.Page[protocol.AuditEntry]{Items: []protocol.AuditEntry{}}
	for rows.Next() {
		var e protocol.AuditEntry
		var userID, target, ip sql.NullString
		var meta []byte
		if err := rows.Scan(&e.ID, &e.At, &userID, &e.Action, &target, &ip, &meta); err != nil {
			return protocol.Page[protocol.AuditEntry]{}, err
		}
		e.UserID = userID.String
		e.Target = target.String
		e.IP = ip.String
		_ = unmarshalJSON(meta, &e.Meta)
		page.Items = append(page.Items, e)
	}
	if err := rows.Err(); err != nil {
		return protocol.Page[protocol.AuditEntry]{}, err
	}
	if len(page.Items) > limit {
		page.NextCursor = fmt.Sprint(page.Items[limit-1].ID)
		page.Items = page.Items[:limit]
	}
	return page, nil
}

// Close implements Store.
func (m *MySQL) Close() error { return m.db.Close() }
