package store

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	gsqlite "github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormLogger "gorm.io/gorm/logger"

	"agentregistry/internal/protocol"
	"agentregistry/internal/store/query"
)

// SQLite is a GORM-backed Store for single-node deployments. It reuses the
// portable GORM/query implementation from MySQL; only opening, pragmas and
// dialect-specific error handling differ.
type SQLite struct {
	*MySQL
}

var _ Store = (*SQLite)(nil)

// OpenSQLite opens (creating when needed) a local SQLite database and applies
// the same schema migrations as MySQL. path may be ":memory:" for tests.
func OpenSQLite(ctx context.Context, path string) (*SQLite, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("store: sqlite path is required")
	}
	path, err := prepareSQLitePath(path)
	if err != nil {
		return nil, err
	}
	memory := path == ":memory:"
	dsn := sqliteDSN(path, memory)

	// GORM's default logger writes to stdout. The desktop sidecar reserves
	// stdout for JSON Lines protocol messages, so SQLite logs stay on stderr.
	dbLogger := gormLogger.New(log.New(os.Stderr, "\r\n", log.LstdFlags), gormLogger.Config{
		SlowThreshold:             200 * time.Millisecond,
		LogLevel:                  gormLogger.Warn,
		IgnoreRecordNotFoundError: true,
		Colorful:                  false,
	})
	db, err := gorm.Open(gsqlite.Open(dsn), &gorm.Config{
		Logger:         dbLogger,
		TranslateError: true,
	})
	if err != nil {
		return nil, fmt.Errorf("store: open sqlite: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("store: sqlite db: %w", err)
	}
	if memory {
		// A plain :memory: database is private to one connection.
		sqlDB.SetMaxOpenConns(1)
	} else {
		sqlDB.SetMaxOpenConns(8)
		sqlDB.SetMaxIdleConns(2)
	}
	sqlDB.SetConnMaxLifetime(0)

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
		_ = sqlDB.Close()
		return nil, fmt.Errorf("store: sqlite auto-migrate: %w", err)
	}
	if err := migrateDiscussionSessionReferences(db.WithContext(ctx)); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("store: migrate discussion session references: %w", err)
	}

	if !memory {
		// SQLite creates files according to the process umask. Tighten the
		// database file explicitly even when --sqlite-path is outside data-dir.
		if err := os.Chmod(path, 0o600); err != nil {
			_ = sqlDB.Close()
			return nil, fmt.Errorf("store: protect sqlite database: %w", err)
		}
	}
	// The generated query package exposes field expressions used by the shared
	// GORM implementation; initialize it just like the MySQL opener.
	query.SetDefault(db)

	return &SQLite{MySQL: &MySQL{db: db}}, nil
}

// prepareSQLitePath expands a leading ~ and creates the parent directory so a
// first local deployment does not need any external setup.
func prepareSQLitePath(path string) (string, error) {
	if path == ":memory:" {
		return path, nil
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("store: sqlite home dir: %w", err)
		}
		path = filepath.Join(home, path[2:])
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("store: sqlite path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return "", fmt.Errorf("store: sqlite parent dir: %w", err)
	}
	return abs, nil
}

// sqliteDSN enables WAL, a finite busy timeout and immediate transactions.
// The latter two avoid transient SQLITE_BUSY errors under concurrent Hub
// requests while keeping SQLite's single-writer model intact.
func sqliteDSN(path string, memory bool) string {
	if memory {
		return "file::memory:?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_txlock=immediate"
	}
	u := &url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	q := u.Query()
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Set("_txlock", "immediate")
	u.RawQuery = q.Encode()
	return u.String()
}
