package codex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"zinta/internal/adapter"
	"zinta/internal/adapter/nativehistory"
	"zinta/internal/protocol"
)

var (
	codexUUIDPattern     = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	codexImageTagPattern = regexp.MustCompile(`(?s)<image\b[^>]*>`)
)

// Sessions reads Codex's native rollout files and filters them by the agent's
// workdir. Plain JSONL and Codex's optional .jsonl.zst archives are supported.
func (d *driver) Sessions(ctx context.Context, cfg adapter.Config) ([]adapter.SessionInfo, error) {
	workdir := cfg.String("workdir", "")
	files := make([]nativehistory.FileRef, 0)
	for _, root := range codexSessionRoots(cfg) {
		refs, err := nativehistory.WalkFilesContext(ctx, root, ".jsonl", ".jsonl.zst")
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			continue
		}
		files = append(files, refs...)
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].ModTime.After(files[j].ModTime) })
	out := make([]adapter.SessionInfo, 0, 100)
	seen := map[string]bool{}
	for _, file := range files {
		if ctx.Err() != nil {
			break
		}
		if !strings.HasPrefix(strings.ToLower(filepath.Base(file.Path)), "rollout-") {
			continue
		}
		info, internal, err := codexSessionMetadataCached(file)
		if err != nil || internal || info.ID == "" || !nativehistory.SameWorkdir(info.Cwd, workdir) || seen[info.ID] {
			continue
		}
		// Only parse the full listing metadata for sessions that belong to this
		// workdir; older Codex homes can contain thousands of rollouts.
		if detailed, _, err := parseCodexFile(file.Path, false); err == nil {
			if detailed.Title != "" {
				info.Title = detailed.Title
			}
			if detailed.UpdatedAt.After(info.UpdatedAt) {
				info.UpdatedAt = detailed.UpdatedAt
			}
		}
		seen[info.ID] = true
		out = append(out, info)
		if len(out) >= 100 {
			break
		}
	}
	return out, nil
}

type codexMetadataCacheEntry struct {
	size     int64
	modTime  int64
	info     adapter.SessionInfo
	internal bool
}

var codexSessionMetadataCache sync.Map

// codexSessionMetadataCached keeps rollout headers warm across Agent switches.
// The cache key includes size and mtime so changed rollout files are re-read.
func codexSessionMetadataCached(file nativehistory.FileRef) (adapter.SessionInfo, bool, error) {
	if raw, ok := codexSessionMetadataCache.Load(file.Path); ok {
		cached := raw.(codexMetadataCacheEntry)
		if cached.size == file.Size && cached.modTime == file.ModTime.UnixNano() {
			return cached.info, cached.internal, nil
		}
	}
	info, internal, err := codexSessionMetadata(file.Path)
	if err != nil {
		return adapter.SessionInfo{}, false, err
	}
	codexSessionMetadataCache.Store(file.Path, codexMetadataCacheEntry{
		size: file.Size, modTime: file.ModTime.UnixNano(), info: info, internal: internal,
	})
	return info, internal, nil
}

func codexSessionMetadata(path string) (adapter.SessionInfo, bool, error) {
	info := adapter.SessionInfo{}
	internal := false
	if stat, err := os.Stat(path); err == nil {
		info.UpdatedAt = stat.ModTime()
	}
	err := nativehistory.ScanLines(path, func(line []byte) error {
		record := nativehistory.ParseObject(line)
		if record == nil || nativehistory.FieldString(record, "type") != "session_meta" {
			return nil
		}
		payload := nativehistory.AsMap(record["payload"])
		info.ID = nativehistory.FieldString(payload, "id")
		info.Cwd = nativehistory.FieldString(payload, "cwd")
		internal = isCodexInternalSession(payload)
		if ts := nativehistory.TimeValue(payload["timestamp"]); !ts.IsZero() {
			info.UpdatedAt = nativehistory.Later(info.UpdatedAt, ts)
		}
		return errCodexScanComplete
	})
	if err != nil && !errors.Is(err, errCodexScanComplete) {
		return adapter.SessionInfo{}, false, err
	}
	if info.ID == "" {
		info.ID = codexFileSessionID(path)
	}
	return info, internal, nil
}

func isCodexInternalSession(payload map[string]any) bool {
	if threadSource := nativehistory.FieldString(payload, "thread_source"); threadSource != "" && !strings.EqualFold(threadSource, "user") {
		return true
	}
	_, structuredSource := payload["source"].(map[string]any)
	return structuredSource
}

func (d *driver) SessionHistory(ctx context.Context, cfg adapter.Config, sessionID string) ([]protocol.Event, error) {
	files := make([]nativehistory.FileRef, 0)
	for _, root := range codexSessionRoots(cfg) {
		refs, err := nativehistory.WalkFilesContext(ctx, root, ".jsonl", ".jsonl.zst")
		if err != nil {
			if ctx.Err() != nil {
				return []protocol.Event{}, ctx.Err()
			}
			continue
		}
		files = append(files, refs...)
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].ModTime.After(files[j].ModTime) })
	for _, file := range files {
		if ctx.Err() != nil {
			return []protocol.Event{}, ctx.Err()
		}
		if codexFileSessionID(file.Path) != sessionID && !strings.Contains(filepath.Base(file.Path), sessionID) {
			continue
		}
		info, events, err := parseCodexFile(file.Path, true)
		if err == nil && (info.ID == "" || strings.EqualFold(info.ID, sessionID)) {
			return events, nil
		}
	}
	return []protocol.Event{}, nil
}

func (d *driver) DeleteSession(ctx context.Context, cfg adapter.Config, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || filepath.Base(sessionID) != sessionID {
		return errors.New("codex: invalid session id")
	}
	var cliErr error
	bin := cfg.String("binary", "codex")
	if path, err := exec.LookPath(bin); err == nil {
		cmd := exec.CommandContext(ctx, path, "delete", "--force", sessionID)
		env := os.Environ()
		for key, value := range cfg.StringMap("env") {
			env = adapter.EnvWithValue(env, key, value)
		}
		cmd.Env = env
		if workdir, workdirErr := adapter.Workdir("codex", cfg.String("workdir", "")); workdirErr == nil && workdir != "" {
			cmd.Dir = workdir
		}
		if _, err := cmd.CombinedOutput(); err == nil {
			return nil
		} else {
			cliErr = err
		}
	}
	removed, err := deleteCodexSessionFiles(ctx, cfg, sessionID)
	if err != nil {
		return err
	}
	if removed {
		return nil
	}
	if cliErr != nil {
		return fmt.Errorf("codex: delete session: %w", cliErr)
	}
	return fmt.Errorf("codex: session %q not found", sessionID)
}

func deleteCodexSessionFiles(ctx context.Context, cfg adapter.Config, sessionID string) (bool, error) {
	removed := false
	needle := strings.ToLower(sessionID)
	for _, root := range codexSessionRoots(cfg) {
		refs, err := nativehistory.WalkFilesContext(ctx, root, ".jsonl", ".jsonl.zst")
		if err != nil {
			continue
		}
		for _, file := range refs {
			if ctx.Err() != nil {
				return removed, ctx.Err()
			}
			if !strings.Contains(strings.ToLower(filepath.Base(file.Path)), needle) {
				continue
			}
			info, _, err := codexSessionMetadataCached(file)
			if err != nil || !strings.EqualFold(info.ID, sessionID) {
				continue
			}
			if err := os.Remove(file.Path); err != nil && !os.IsNotExist(err) {
				return removed, err
			}
			removed = true
		}
	}
	return removed, nil
}

func codexSessionRoots(cfg adapter.Config) []string {
	roots := make([]string, 0, 4)
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		base := filepath.Base(filepath.Clean(path))
		if base != "sessions" {
			path = filepath.Join(path, "sessions")
		}
		for _, existing := range roots {
			if filepath.Clean(existing) == filepath.Clean(path) {
				return
			}
		}
		roots = append(roots, path)
	}
	if explicit := cfg.String("sessionsDir", ""); explicit != "" {
		add(explicit)
	}
	env := cfg.StringMap("env")
	add(env["CODEX_HOME"])
	add(os.Getenv("CODEX_HOME"))
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".codex"))
	}
	return roots
}

var errCodexScanComplete = errors.New("codex scan complete")

func parseCodexFile(path string, includeEvents bool) (adapter.SessionInfo, []protocol.Event, error) {
	info := adapter.SessionInfo{}
	if stat, err := os.Stat(path); err == nil {
		info.UpdatedAt = stat.ModTime()
	}
	fallbackID := codexFileSessionID(path)
	events := make([]protocol.Event, 0)
	toolMessages := map[string]string{}
	firstUser := ""
	turnBucket := fallbackID + "-turn-1"
	turnNumber := 1
	var latest time.Time
	lineCount := 0

	err := nativehistory.ScanLines(path, func(line []byte) error {
		lineCount++
		if !includeEvents && lineCount > 500 {
			return errCodexScanComplete
		}
		record := nativehistory.ParseObject(line)
		if record == nil {
			return nil
		}
		recordType := nativehistory.FieldString(record, "type")
		at := nativehistory.TimeValue(record["timestamp"])
		latest = nativehistory.Later(latest, at)
		payload := nativehistory.AsMap(record["payload"])
		if payload == nil {
			return nil
		}
		switch recordType {
		case "session_meta":
			if id := nativehistory.FieldString(payload, "id"); id != "" {
				info.ID = id
			}
			if cwd := nativehistory.FieldString(payload, "cwd"); cwd != "" {
				info.Cwd = cwd
			}
			if ts := nativehistory.TimeValue(payload["timestamp"]); !ts.IsZero() {
				latest = nativehistory.Later(latest, ts)
			}
			return nil
		case "turn_context":
			if cwd := nativehistory.FieldString(payload, "cwd"); cwd != "" {
				info.Cwd = cwd
			}
			return nil
		case "event_msg":
			eventType := nativehistory.FieldString(payload, "type")
			switch eventType {
			case "user_message":
				text := nativehistory.TextFromContent(payload["message"])
				if text == "" {
					text = nativehistory.FieldString(payload, "message")
				}
				markdown := nativehistory.MarkdownFromContent(payload["message"])
				if markdown == "" {
					markdown = text
				}
				if markdown != "" && !isCodexInjectedUserText(text) {
					turnNumber++
					turnBucket = fallbackID + "-turn-" + itoa(turnNumber)
					if firstUser == "" {
						firstUser = codexTitleFromText(text)
						if firstUser == "" {
							firstUser = "图片"
						}
					}
					if includeEvents {
						events = append(events, protocol.Event{Type: protocol.EventUserMessage, Text: markdown, MessageID: turnBucket + "-user", At: at})
					}
				}
			case "agent_message":
				if text := nativehistory.MarkdownFromContent(payload["message"]); text != "" && includeEvents {
					events = append(events, protocol.Event{Type: protocol.EventText, Text: text, MessageID: turnBucket, At: at})
				}
			}
			return nil
		case "response_item":
			itemType := nativehistory.FieldString(payload, "type")
			switch itemType {
			case "message":
				role := nativehistory.FieldString(payload, "role")
				if role != "user" && role != "assistant" {
					return nil
				}
				text := nativehistory.TextFromContent(payload["content"])
				markdown := nativehistory.MarkdownFromContent(payload["content"])
				if markdown == "" {
					return nil
				}
				if role == "user" {
					if isCodexInjectedUserText(text) {
						return nil
					}
					turnNumber++
					turnBucket = fallbackID + "-turn-" + itoa(turnNumber)
					if firstUser == "" {
						firstUser = codexTitleFromText(text)
						if firstUser == "" {
							firstUser = "图片"
						}
					}
					if includeEvents {
						messageID := nativehistory.FieldString(payload, "id")
						if messageID == "" {
							messageID = turnBucket + "-user"
						}
						events = append(events, protocol.Event{Type: protocol.EventUserMessage, Text: markdown, MessageID: messageID, At: at})
					}
				} else if includeEvents {
					events = append(events, protocol.Event{Type: protocol.EventText, Text: markdown, MessageID: turnBucket, At: at})
				}
			case "reasoning":
				if includeEvents {
					if text := codexReasoningText(payload); text != "" {
						events = append(events, protocol.Event{Type: protocol.EventThinking, Text: text, MessageID: turnBucket, At: at})
					}
				}
			case "custom_tool_call", "function_call", "custom_tool_call_output", "function_call_output":
				toolID := nativehistory.FieldString(payload, "call_id")
				if toolID == "" {
					toolID = nativehistory.FieldString(payload, "id")
				}
				if strings.HasSuffix(itemType, "_output") {
					messageID := toolMessages[toolID]
					if messageID == "" {
						messageID = turnBucket
					}
					if includeEvents {
						events = append(events, protocol.Event{
							Type: protocol.EventToolResult, Text: nativehistory.MarkdownFromContent(payload["output"]),
							ToolCallID: toolID, ToolStatus: "completed", MessageID: messageID, At: at,
						})
					}
					return nil
				}
				name := nativehistory.FieldString(payload, "name")
				if name == "" {
					name = "tool"
				}
				input := payload["input"]
				if input == nil {
					input = payload["arguments"]
				}
				toolMessages[toolID] = turnBucket
				if includeEvents {
					events = append(events, protocol.Event{
						Type: protocol.EventToolCall, Text: nativehistory.JSONText(input), ToolCallID: toolID,
						ToolName: name, ToolStatus: "running", MessageID: turnBucket, At: at,
					})
				}
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errCodexScanComplete) {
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

func codexReasoningText(payload map[string]any) string {
	summary := nativehistory.AsSlice(payload["summary"])
	parts := make([]string, 0, len(summary))
	for _, raw := range summary {
		if block := nativehistory.AsMap(raw); block != nil {
			if text := nativehistory.TextFromContent(block); text != "" {
				parts = append(parts, text)
			}
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, "\n")
	}
	return nativehistory.TextFromContent(payload["content"])
}

func codexTitleFromText(text string) string {
	for _, marker := range []string{"## My request:", "## Request:", "## 我的请求:"} {
		if index := strings.Index(text, marker); index >= 0 {
			if title := nativehistory.TitleFromText(text[index+len(marker):]); title != "" {
				return title
			}
		}
	}
	text = codexImageTagPattern.ReplaceAllString(text, " ")
	if strings.HasPrefix(strings.TrimSpace(text), "# Files mentioned by the user:") {
		lines := strings.Split(text, "\n")
		kept := make([]string, 0, len(lines))
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "# Files mentioned by the user:") ||
				(strings.HasPrefix(trimmed, "## ") && strings.Contains(trimmed, ": /")) ||
				strings.HasPrefix(trimmed, "Image attachment:") || strings.HasPrefix(trimmed, "Distinguish instructions") {
				continue
			}
			kept = append(kept, trimmed)
		}
		if len(kept) > 0 {
			return nativehistory.TitleFromText(strings.Join(kept, " "))
		}
	}
	return nativehistory.TitleFromText(text)
}

func isCodexInjectedUserText(text string) bool {
	trimmed := strings.TrimSpace(text)
	return strings.HasPrefix(trimmed, "<environment_context>") ||
		strings.HasPrefix(trimmed, "<app-context>") ||
		strings.HasPrefix(trimmed, "<permissions instructions>") ||
		strings.HasPrefix(trimmed, "<skills_instructions>") ||
		strings.HasPrefix(trimmed, "<turn_aborted>") ||
		strings.HasPrefix(trimmed, "<subagent_notification>")
}

func codexFileSessionID(path string) string {
	name := filepath.Base(path)
	name = strings.TrimSuffix(name, ".zst")
	name = strings.TrimSuffix(name, ".jsonl")
	matches := codexUUIDPattern.FindAllString(name, -1)
	if len(matches) > 0 {
		return strings.ToLower(matches[len(matches)-1])
	}
	return name
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for value > 0 {
		i--
		digits[i] = byte('0' + value%10)
		value /= 10
	}
	return string(digits[i:])
}
