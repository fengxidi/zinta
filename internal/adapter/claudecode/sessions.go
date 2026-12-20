package claudecode

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/adapter/nativehistory"
	"agentregistry/internal/protocol"
)

// Sessions discovers Claude Code's native JSONL conversations for this work
// directory. Claude stores one file per session under
// ~/.claude/projects/<encoded-cwd>/<session-id>.jsonl.
func (d *driver) Sessions(_ context.Context, cfg adapter.Config) ([]adapter.SessionInfo, error) {
	workdir := cfg.String("workdir", "")
	files := make([]nativehistory.FileRef, 0)
	for _, root := range claudeConfigRoots(cfg) {
		projects := filepath.Join(root, "projects")
		refs, err := nativehistory.WalkFiles(projects, ".jsonl")
		if err != nil {
			continue
		}
		for _, ref := range refs {
			rel, err := filepath.Rel(projects, ref.Path)
			if err != nil || strings.Count(rel, string(os.PathSeparator)) != 1 {
				continue
			}
			files = append(files, ref)
		}
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].ModTime.After(files[j].ModTime) })
	out := make([]adapter.SessionInfo, 0, 100)
	seen := map[string]bool{}
	for _, file := range files {
		info, _, err := parseClaudeFile(file.Path, false)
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

func (d *driver) SessionHistory(_ context.Context, cfg adapter.Config, sessionID string) ([]protocol.Event, error) {
	for _, root := range claudeConfigRoots(cfg) {
		refs, err := nativehistory.WalkFiles(filepath.Join(root, "projects"), ".jsonl")
		if err != nil {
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

func (d *driver) DeleteSession(_ context.Context, cfg adapter.Config, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || filepath.Base(sessionID) != sessionID {
		return fmt.Errorf("claudecode: invalid session id")
	}
	removed := false
	for _, root := range claudeConfigRoots(cfg) {
		refs, err := nativehistory.WalkFiles(filepath.Join(root, "projects"), ".jsonl")
		if err != nil {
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
