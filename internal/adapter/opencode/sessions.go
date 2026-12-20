package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "github.com/glebarez/go-sqlite"

	"agentregistry/internal/adapter"
	"agentregistry/internal/adapter/nativehistory"
	"agentregistry/internal/protocol"
)

// Sessions reads OpenCode's local SQLite session index and filters it by the
// agent workdir. Current OpenCode releases store sessions, messages and parts
// in opencode.db; older file-backed stores are handled by the fallback below.
func (d *driver) Sessions(_ context.Context, cfg adapter.Config) ([]adapter.SessionInfo, error) {
	workdir := cfg.String("workdir", "")
	seen := map[string]adapter.SessionInfo{}
	for _, path := range opencodeDatabasePaths(cfg) {
		db, err := openOpenCodeReadOnly(path)
		if err != nil {
			continue
		}
		rows, err := db.Query(`SELECT id, title, directory, time_updated, COALESCE(parent_id, '') FROM session WHERE COALESCE(parent_id, '') = '' ORDER BY time_updated DESC`)
		if err != nil {
			_ = db.Close()
			continue
		}
		type sessionRow struct {
			id, title, directory, parentID string
			updated                        int64
		}
		candidates := make([]sessionRow, 0, 128)
		for rows.Next() {
			var row sessionRow
			if err := rows.Scan(&row.id, &row.title, &row.directory, &row.updated, &row.parentID); err == nil && row.id != "" && row.parentID == "" {
				candidates = append(candidates, row)
			}
		}
		rowErr := rows.Err()
		_ = rows.Close()
		if rowErr != nil {
			_ = db.Close()
			continue
		}
		for _, row := range candidates {
			if !nativehistory.SameWorkdir(row.directory, workdir) {
				continue
			}
			title := strings.TrimSpace(row.title)
			if title == "" || strings.HasPrefix(title, "New session - ") {
				if fallback := openCodeFallbackTitle(db, row.id); fallback != "" {
					title = fallback
				}
			}
			seen[row.id] = adapter.SessionInfo{ID: row.id, Title: title, Cwd: row.directory, UpdatedAt: nativehistory.UnixMillis(row.updated)}
			if len(seen) >= 100 {
				break
			}
		}
		_ = db.Close()
		if len(seen) >= 100 {
			break
		}
	}
	out := make([]adapter.SessionInfo, 0, len(seen))
	for _, item := range seen {
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

func openCodeFallbackTitle(db *sql.DB, sessionID string) string {
	var data string
	err := db.QueryRow(`
		SELECT p.data
		FROM part p
		JOIN message m ON m.id = p.message_id
		WHERE p.session_id = ?
		  AND json_extract(m.data, '$.role') = 'user'
		  AND json_extract(p.data, '$.type') = 'text'
		  AND COALESCE(json_extract(p.data, '$.synthetic'), 0) = 0
		ORDER BY p.time_created, p.id
		LIMIT 1
	`, sessionID).Scan(&data)
	if err != nil {
		return ""
	}
	var payload map[string]any
	if json.Unmarshal([]byte(data), &payload) != nil {
		return ""
	}
	return nativehistory.TitleFromText(nativehistory.TextFromContent(payload))
}

func (d *driver) SessionHistory(_ context.Context, cfg adapter.Config, sessionID string) ([]protocol.Event, error) {
	for _, path := range opencodeDatabasePaths(cfg) {
		db, err := openOpenCodeReadOnly(path)
		if err != nil {
			continue
		}
		var exists int
		if err := db.QueryRow(`SELECT 1 FROM session WHERE id = ? LIMIT 1`, sessionID).Scan(&exists); err != nil {
			_ = db.Close()
			continue
		}
		events, err := readOpenCodeHistory(db, sessionID)
		_ = db.Close()
		if err == nil {
			return events, nil
		}
	}
	return []protocol.Event{}, nil
}

func (d *driver) DeleteSession(ctx context.Context, cfg adapter.Config, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return fmt.Errorf("opencode: invalid session id")
	}
	bin := cfg.String("binary", "opencode")
	if path, err := exec.LookPath(bin); err == nil {
		cmd := exec.CommandContext(ctx, path, "session", "delete", sessionID)
		env := os.Environ()
		for key, value := range cfg.StringMap("env") {
			env = adapter.EnvWithValue(env, key, value)
		}
		cmd.Env = env
		if err := cmd.Run(); err == nil {
			return nil
		}
	}
	for _, path := range opencodeDatabasePaths(cfg) {
		db, err := openOpenCodeReadWrite(path)
		if err != nil {
			continue
		}
		if _, err := db.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
			_ = db.Close()
			continue
		}
		result, err := db.ExecContext(ctx, `DELETE FROM session WHERE id = ?`, sessionID)
		if err != nil {
			_ = db.Close()
			continue
		}
		affected, _ := result.RowsAffected()
		_ = db.Close()
		if affected > 0 {
			return nil
		}
	}
	return fmt.Errorf("opencode: session %q not found", sessionID)
}

func opencodeDatabasePaths(cfg adapter.Config) []string {
	candidates := make([]string, 0, 6)
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		if stat, err := os.Stat(path); err == nil && stat.IsDir() {
			path = filepath.Join(path, "opencode.db")
		}
		for _, existing := range candidates {
			if filepath.Clean(existing) == filepath.Clean(path) {
				return
			}
		}
		candidates = append(candidates, path)
	}
	if explicit := cfg.String("dbPath", ""); explicit != "" {
		add(explicit)
	}
	env := cfg.StringMap("env")
	if value := env["OPENCODE_DB"]; value != "" {
		add(value)
	} else if value := os.Getenv("OPENCODE_DB"); value != "" {
		add(value)
	}
	if value := env["OPENCODE_DATA_DIR"]; value != "" {
		add(value)
	} else if value := os.Getenv("OPENCODE_DATA_DIR"); value != "" {
		add(value)
	}
	if xdg := env["XDG_DATA_HOME"]; xdg != "" {
		add(filepath.Join(xdg, "opencode"))
	} else if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		add(filepath.Join(xdg, "opencode"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".local", "share", "opencode"))
	}
	return candidates
}

func openOpenCodeReadOnly(path string) (*sql.DB, error) {
	return openOpenCodeDatabase(path, "ro")
}

func openOpenCodeReadWrite(path string) (*sql.DB, error) {
	return openOpenCodeDatabase(path, "rw")
}

func openOpenCodeDatabase(path, mode string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	u := &url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	query := u.Query()
	query.Set("mode", mode)
	u.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

type openCodePartRow struct {
	Data json.RawMessage
	At   time.Time
}

func readOpenCodeHistory(db *sql.DB, sessionID string) ([]protocol.Event, error) {
	partRows, err := db.Query(`SELECT message_id, data, time_created FROM part WHERE session_id = ? ORDER BY time_created, id`, sessionID)
	if err != nil {
		return nil, err
	}
	parts := map[string][]openCodePartRow{}
	for partRows.Next() {
		var messageID string
		var data string
		var created int64
		if err := partRows.Scan(&messageID, &data, &created); err != nil {
			continue
		}
		parts[messageID] = append(parts[messageID], openCodePartRow{Data: json.RawMessage(data), At: nativehistory.UnixMillis(created)})
	}
	if err := partRows.Err(); err != nil {
		_ = partRows.Close()
		return nil, err
	}
	_ = partRows.Close()

	messageRows, err := db.Query(`SELECT id, data, time_created FROM message WHERE session_id = ? ORDER BY time_created, id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer messageRows.Close()
	events := make([]protocol.Event, 0, 64)
	for messageRows.Next() {
		var messageID, data string
		var created int64
		if err := messageRows.Scan(&messageID, &data, &created); err != nil {
			continue
		}
		var message map[string]any
		if err := json.Unmarshal([]byte(data), &message); err != nil {
			continue
		}
		role := nativehistory.FieldString(message, "role")
		at := nativehistory.TimeValue(nativehistory.AsMap(message["time"])["created"])
		if at.IsZero() {
			at = nativehistory.UnixMillis(created)
		}
		for _, part := range parts[messageID] {
			var payload map[string]any
			if err := json.Unmarshal(part.Data, &payload); err != nil {
				continue
			}
			partType := nativehistory.FieldString(payload, "type")
			partAt := part.At
			if partAt.IsZero() {
				partAt = at
			}
			if nativehistory.FieldBool(payload, "synthetic") || (role != "user" && role != "assistant") {
				continue
			}
			switch partType {
			case "text":
				text := nativehistory.MarkdownFromContent(payload)
				if text == "" {
					continue
				}
				eventType := protocol.EventText
				if role == "user" {
					eventType = protocol.EventUserMessage
				}
				events = append(events, protocol.Event{Type: eventType, Text: text, MessageID: messageID, At: partAt})
			case "reasoning":
				if role == "assistant" {
					if text := nativehistory.MarkdownFromContent(payload); text != "" {
						events = append(events, protocol.Event{Type: protocol.EventThinking, Text: text, MessageID: messageID, At: partAt})
					}
				}
			case "file":
				if role != "user" && role != "assistant" {
					continue
				}
				text := nativehistory.MarkdownFromContent(payload)
				if text == "" {
					continue
				}
				eventType := protocol.EventText
				if role == "user" {
					eventType = protocol.EventUserMessage
				}
				events = append(events, protocol.Event{Type: eventType, Text: text, MessageID: messageID, At: partAt})
			case "patch":
				if role != "assistant" {
					continue
				}
				callID := nativehistory.FieldString(payload, "hash")
				if callID == "" {
					callID = messageID + "-patch-" + partAt.Format(time.RFC3339Nano)
				}
				events = append(events, protocol.Event{
					Type: protocol.EventToolCall, Text: nativehistory.JSONText(payload["files"]),
					ToolCallID: callID, ToolName: "patch", ToolStatus: "completed", MessageID: messageID, At: partAt,
				})
			case "tool":
				if role != "assistant" {
					continue
				}
				toolID := nativehistory.FieldString(payload, "callID")
				toolName := nativehistory.FieldString(payload, "tool")
				if toolName == "" {
					toolName = "tool"
				}
				state := nativehistory.AsMap(payload["state"])
				status := openCodeToolStatus(nativehistory.FieldString(state, "status"))
				events = append(events, protocol.Event{
					Type: protocol.EventToolCall, Text: nativehistory.JSONText(state["input"]),
					ToolCallID: toolID, ToolName: toolName, ToolStatus: "running", MessageID: messageID, At: partAt,
				})
				output := state["output"]
				if output == nil {
					output = state["error"]
				}
				events = append(events, protocol.Event{
					Type: protocol.EventToolResult, Text: nativehistory.MarkdownFromContent(output),
					ToolCallID: toolID, ToolName: toolName, ToolStatus: status, MessageID: messageID, At: partAt,
				})
			}
		}
	}
	return events, messageRows.Err()
}

func openCodeToolStatus(status string) string {
	switch strings.ToLower(status) {
	case "completed", "complete", "success":
		return "completed"
	case "error", "failed", "cancelled", "canceled":
		return "failed"
	default:
		return "running"
	}
}
