package claudecode

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"zinta/internal/adapter"
	"zinta/internal/adapter/nativehistory"
	"zinta/internal/protocol"
)

// Sessions discovers Claude Code's native JSONL conversations for this work
// directory. Claude stores one file per session under
// ~/.claude/projects/<encoded-cwd>/<session-id>.jsonl, so we resolve the
// workdir's project directory directly instead of walking every project and
// parsing unrelated transcripts.
func (d *driver) Sessions(ctx context.Context, cfg adapter.Config) ([]adapter.SessionInfo, error) {
	workdir := strings.TrimSpace(cfg.String("workdir", ""))
	if workdir == "" {
		return []adapter.SessionInfo{}, nil
	}
	dirs := claudeProjectDirsForWorkdir(cfg, workdir)
	files := make([]nativehistory.FileRef, 0)
	for _, dir := range dirs {
		refs, err := nativehistory.WalkFilesContext(ctx, dir, ".jsonl")
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			continue
		}
		for _, ref := range refs {
			rel, err := filepath.Rel(dir, ref.Path)
			if err != nil || strings.ContainsRune(rel, os.PathSeparator) {
				continue
			}
			files = append(files, ref)
		}
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].ModTime.After(files[j].ModTime) })
	out := make([]adapter.SessionInfo, 0, 100)
	seen := map[string]bool{}
	for _, file := range files {
		if ctx.Err() != nil {
			break
		}
		info, err := parseClaudeFileCached(file)
		if err != nil || info.ID == "" || !nativehistory.SameWorkdir(info.Cwd, workdir) || seen[info.ID] {
			continue
		}
		seen[info.ID] = true
		out = append(out, info)
		if len(out) >= 100 {
			break
		}
	}
	return out, nil
}

type claudeSessionCacheEntry struct {
	size    int64
	modTime int64
	info    adapter.SessionInfo
}

var claudeSessionInfoCache sync.Map

// parseClaudeFileCached avoids re-parsing unchanged transcripts each time the
// user switches back to this Agent.
func parseClaudeFileCached(file nativehistory.FileRef) (adapter.SessionInfo, error) {
	if raw, ok := claudeSessionInfoCache.Load(file.Path); ok {
		cached := raw.(claudeSessionCacheEntry)
		if cached.size == file.Size && cached.modTime == file.ModTime.UnixNano() {
			return cached.info, nil
		}
	}
	info, _, err := parseClaudeFile(file.Path, false)
	if err != nil {
		return adapter.SessionInfo{}, err
	}
	claudeSessionInfoCache.Store(file.Path, claudeSessionCacheEntry{
		size: file.Size, modTime: file.ModTime.UnixNano(), info: info,
	})
	return info, nil
}

func (d *driver) SessionHistory(ctx context.Context, cfg adapter.Config, sessionID string) ([]protocol.Event, error) {
	for _, projects := range claudeProjectDirs(cfg) {
		refs, err := nativehistory.WalkFilesContext(ctx, projects, ".jsonl")
		if err != nil {
			if ctx.Err() != nil {
				return []protocol.Event{}, ctx.Err()
			}
			continue
		}
		for _, ref := range refs {
			if strings.TrimSuffix(filepath.Base(ref.Path), ".jsonl") != sessionID {
				continue
			}
			info, events, err := parseClaudeFile(ref.Path, true)
			if err == nil && (info.ID == "" || info.ID == sessionID) {
				return events, nil
			}
		}
	}
	return []protocol.Event{}, nil
}

func (d *driver) DeleteSession(ctx context.Context, cfg adapter.Config, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || filepath.Base(sessionID) != sessionID {
		return fmt.Errorf("claudecode: invalid session id")
	}
	removed := false
	for _, projects := range claudeProjectDirs(cfg) {
		refs, err := nativehistory.WalkFilesContext(ctx, projects, ".jsonl")
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		for _, ref := range refs {
			if strings.TrimSuffix(filepath.Base(ref.Path), ".jsonl") != sessionID {
				continue
			}
			if err := os.Remove(ref.Path); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("claudecode: delete session: %w", err)
			}
			removed = true
		}
	}
	if !removed {
		return fmt.Errorf("claudecode: session %q not found", sessionID)
	}
	return nil
}

// claudeProjectDirName mirrors Claude Code's project directory encoding: every
// character outside [A-Za-z0-9] becomes '-'. For example
// /home/alice/.claude -> -home-alice--claude.
func claudeProjectDirName(workdir string) string {
	clean := filepath.Clean(strings.TrimSpace(workdir))
	var out strings.Builder
	out.Grow(len(clean))
	for _, r := range clean {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			out.WriteRune(r)
		} else {
			out.WriteByte('-')
		}
	}
	return out.String()
}

func claudeProjectDirsForWorkdir(cfg adapter.Config, workdir string) []string {
	names := make([]string, 0, 2)
	addName := func(path string) {
		if strings.TrimSpace(path) == "" {
			return
		}
		name := claudeProjectDirName(path)
		for _, existing := range names {
			if existing == name {
				return
			}
		}
		names = append(names, name)
	}
	addName(workdir)
	if resolved, err := filepath.EvalSymlinks(filepath.Clean(workdir)); err == nil {
		addName(resolved)
	}
	out := make([]string, 0, len(names))
	for _, root := range claudeConfigRoots(cfg) {
		projects := filepath.Join(root, "projects")
		for _, name := range names {
			dir := filepath.Join(projects, name)
			if stat, err := os.Stat(dir); err != nil || !stat.IsDir() {
				continue
			}
			exists := false
			for _, existing := range out {
				if filepath.Clean(existing) == filepath.Clean(dir) {
					exists = true
					break
				}
			}
			if !exists {
				out = append(out, dir)
			}
		}
	}
	return out
}

// claudeProjectDirs returns the workdir's project directories first (when the
// workdir is known), followed by every configured Claude project directory as
// a compatibility fallback for history lookup and deletion.
func claudeProjectDirs(cfg adapter.Config) []string {
	out := claudeProjectDirsForWorkdir(cfg, cfg.String("workdir", ""))
	add := func(dir string) {
		for _, existing := range out {
			if filepath.Clean(existing) == filepath.Clean(dir) {
				return
			}
		}
		out = append(out, dir)
	}
	for _, root := range claudeConfigRoots(cfg) {
		add(filepath.Join(root, "projects"))
	}
	return out
}

func claudeConfigRoots(cfg adapter.Config) []string {
	roots := make([]string, 0, 4)
	add := func(value string) {
		for _, item := range filepath.SplitList(strings.TrimSpace(value)) {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if strings.HasSuffix(filepath.Clean(item), string(os.PathSeparator)+"projects") {
				item = filepath.Dir(item)
			}
			exists := false
			for _, root := range roots {
				if filepath.Clean(root) == filepath.Clean(item) {
					exists = true
					break
				}
			}
			if !exists {
				roots = append(roots, item)
			}
		}
	}
	env := cfg.StringMap("env")
	add(env["CLAUDE_CONFIG_DIR"])
	add(os.Getenv("CLAUDE_CONFIG_DIR"))
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".claude"))
	}
	return roots
}

func parseClaudeFile(path string, includeEvents bool) (adapter.SessionInfo, []protocol.Event, error) {
	info := adapter.SessionInfo{}
	if stat, err := os.Stat(path); err == nil {
		info.UpdatedAt = stat.ModTime()
	}
	fallbackID := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	events := make([]protocol.Event, 0)
	toolMessages := map[string]string{}
	firstUser := ""
	var latest time.Time

	err := nativehistory.ScanLines(path, func(line []byte) error {
		record := nativehistory.ParseObject(line)
		if record == nil {
			return nil
		}
		recordType := nativehistory.FieldString(record, "type")
		at := nativehistory.TimeValue(record["timestamp"])
		latest = nativehistory.Later(latest, at)
		if cwd := nativehistory.FieldString(record, "cwd"); cwd != "" {
			info.Cwd = cwd
		}
		if sessionID := nativehistory.FieldString(record, "sessionId"); sessionID != "" {
			info.ID = sessionID
		}
		switch recordType {
		case "custom-title":
			if title := strings.TrimSpace(nativehistory.FieldString(record, "customTitle")); title != "" {
				info.Title = title
			}
			return nil
		case "ai-title":
			if title := strings.TrimSpace(nativehistory.FieldString(record, "aiTitle")); title != "" && info.Title == "" {
				info.Title = title
			}
			return nil
		case "agent-name":
			if title := strings.TrimSpace(nativehistory.FieldString(record, "agentName")); title != "" && info.Title == "" {
				info.Title = title
			}
			return nil
		case "user":
			message := nativehistory.AsMap(record["message"])
			if message == nil {
				return nil
			}
			messageID := nativehistory.FieldString(record, "uuid")
			if messageID == "" {
				messageID = fallbackID + "-user-" + at.Format(time.RFC3339Nano)
			}
			meta := nativehistory.FieldBool(record, "isMeta")
			if meta {
				return nil
			}
			content := message["content"]
			if text, ok := content.(string); ok {
				if !meta && strings.TrimSpace(text) != "" {
					if firstUser == "" {
						firstUser = nativehistory.TitleFromText(text)
					}
					if includeEvents {
						events = append(events, protocol.Event{Type: protocol.EventUserMessage, Text: text, MessageID: messageID, At: at})
					}
				}
				return nil
			}
			for _, raw := range nativehistory.AsSlice(content) {
				block := nativehistory.AsMap(raw)
				if block == nil {
					continue
				}
				switch nativehistory.FieldString(block, "type") {
				case "text":
					text := nativehistory.TextFromContent(block)
					if text == "" || meta {
						continue
					}
					if firstUser == "" {
						firstUser = nativehistory.TitleFromText(text)
					}
					if includeEvents {
						events = append(events, protocol.Event{Type: protocol.EventUserMessage, Text: text, MessageID: messageID, At: at})
					}
				case "image":
					markdown := nativehistory.MarkdownFromContent(block)
					if markdown == "" || meta {
						continue
					}
					if firstUser == "" {
						firstUser = "图片"
					}
					if includeEvents {
						events = append(events, protocol.Event{Type: protocol.EventUserMessage, Text: markdown, MessageID: messageID, At: at})
					}
				case "tool_result":
					toolID := nativehistory.FieldString(block, "tool_use_id")
					status := "completed"
					if nativehistory.FieldBool(block, "is_error") {
						status = "failed"
					}
					messageForTool := toolMessages[toolID]
					if messageForTool == "" {
						messageForTool = messageID
					}
					if includeEvents {
						events = append(events, protocol.Event{
							Type: protocol.EventToolResult, Text: nativehistory.MarkdownFromContent(block["content"]),
							ToolCallID: toolID, ToolStatus: status, MessageID: messageForTool, At: at,
						})
					}
				}
			}
			return nil
		case "assistant":
			message := nativehistory.AsMap(record["message"])
			if message == nil {
				return nil
			}
			messageID := nativehistory.FieldString(message, "id")
			if messageID == "" {
				messageID = nativehistory.FieldString(record, "uuid")
			}
			if messageID == "" {
				messageID = fallbackID + "-assistant-" + at.Format(time.RFC3339Nano)
			}
			content := message["content"]
			if text, ok := content.(string); ok {
				if includeEvents && text != "" {
					events = append(events, protocol.Event{Type: protocol.EventText, Text: text, MessageID: messageID, At: at})
				}
				return nil
			}
			for _, raw := range nativehistory.AsSlice(content) {
				block := nativehistory.AsMap(raw)
				if block == nil {
					continue
				}
				switch nativehistory.FieldString(block, "type") {
				case "text":
					if text := nativehistory.MarkdownFromContent(block); text != "" && includeEvents {
						events = append(events, protocol.Event{Type: protocol.EventText, Text: text, MessageID: messageID, At: at})
					}
				case "image":
					if text := nativehistory.MarkdownFromContent(block); text != "" && includeEvents {
						events = append(events, protocol.Event{Type: protocol.EventText, Text: text, MessageID: messageID, At: at})
					}
				case "thinking":
					if text := nativehistory.TextFromContent(block); text != "" && includeEvents {
						events = append(events, protocol.Event{Type: protocol.EventThinking, Text: text, MessageID: messageID, At: at})
					}
				case "tool_use":
					toolID := nativehistory.FieldString(block, "id")
					name := nativehistory.FieldString(block, "name")
					if name == "" {
						name = "tool"
					}
					toolMessages[toolID] = messageID
					if includeEvents {
						events = append(events, protocol.Event{
							Type: protocol.EventToolCall, Text: nativehistory.JSONText(block["input"]),
							ToolCallID: toolID, ToolName: name, ToolStatus: "running", MessageID: messageID, At: at,
						})
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return adapter.SessionInfo{}, nil, err
	}
	if info.ID == "" {
		info.ID = fallbackID
	}
	if info.Title == "" {
		info.Title = firstUser
	}
	if latest.After(info.UpdatedAt) {
		info.UpdatedAt = latest
	}
	return info, events, nil
}
