package nativehistory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"zinta/internal/adapter"
	"zinta/internal/protocol"
)

// Pi and OMP both write the same versioned JSONL session format. The OMP
// adapter normally uses ACP session/list + session/load, while Pi has no ACP
// server and relies on this reader.
func ListPiStyleSessions(roots []string, workdir string, limit int) ([]adapter.SessionInfo, error) {
	return ListPiStyleSessionsContext(context.Background(), roots, workdir, limit)
}

// ListPiStyleSessionsContext discovers Pi/OMP sessions for workdir. It reads
// only the session header first so transcripts belonging to other workdirs
// are never parsed in full.
func ListPiStyleSessionsContext(ctx context.Context, roots []string, workdir string, limit int) ([]adapter.SessionInfo, error) {
	if limit <= 0 {
		limit = 100
	}
	seen := map[string]adapter.SessionInfo{}
	files := make([]FileRef, 0)
	for _, root := range roots {
		refs, err := WalkFilesContext(ctx, root, ".jsonl")
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		files = append(files, refs...)
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].ModTime.After(files[j].ModTime) })
	for _, file := range files {
		if ctx.Err() != nil {
			break
		}
		header, err := parsePiStyleHeader(file.Path)
		if err != nil || header.ID == "" || !SameWorkdir(header.Cwd, workdir) {
			continue
		}
		if _, ok := seen[header.ID]; ok {
			continue
		}
		info, err := parsePiStyleFileCached(file)
		if err != nil || info.ID == "" || !SameWorkdir(info.Cwd, workdir) {
			continue
		}
		seen[info.ID] = info
		if len(seen) >= limit {
			break
		}
	}
	out := make([]adapter.SessionInfo, 0, len(seen))
	for _, item := range seen {
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

type piStyleCacheEntry struct {
	size    int64
	modTime int64
	info    adapter.SessionInfo
}

var piStyleSessionCache sync.Map

func parsePiStyleFileCached(file FileRef) (adapter.SessionInfo, error) {
	if raw, ok := piStyleSessionCache.Load(file.Path); ok {
		cached := raw.(piStyleCacheEntry)
		if cached.size == file.Size && cached.modTime == file.ModTime.UnixNano() {
			return cached.info, nil
		}
	}
	info, _, err := parsePiStyleFile(file.Path, false)
	if err != nil {
		return adapter.SessionInfo{}, err
	}
	piStyleSessionCache.Store(file.Path, piStyleCacheEntry{
		size: file.Size, modTime: file.ModTime.UnixNano(), info: info,
	})
	return info, nil
}

func LoadPiStyleHistory(roots []string, sessionID string) ([]protocol.Event, error) {
	return LoadPiStyleHistoryContext(context.Background(), roots, sessionID)
}

// LoadPiStyleHistoryContext finds one transcript by id using the filename and
// header, then parses only that file in full.
func LoadPiStyleHistoryContext(ctx context.Context, roots []string, sessionID string) ([]protocol.Event, error) {
	files := make([]FileRef, 0)
	for _, root := range roots {
		refs, err := WalkFilesContext(ctx, root, ".jsonl")
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		files = append(files, refs...)
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].ModTime.After(files[j].ModTime) })
	for _, file := range files {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if piStyleFileSessionID(file.Path) != sessionID {
			header, err := parsePiStyleHeader(file.Path)
			if err != nil || header.ID != sessionID {
				continue
			}
		}
		info, events, err := parsePiStyleFile(file.Path, true)
		if err == nil && info.ID == sessionID {
			return events, nil
		}
	}
	return []protocol.Event{}, nil
}

// DeletePiStyleSession removes a Pi/OMP JSONL conversation and the optional
// companion artifact directory used by newer OMP releases.
func DeletePiStyleSession(roots []string, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || filepath.Base(sessionID) != sessionID {
		return fmt.Errorf("invalid session id")
	}
	removed := false
	for _, root := range roots {
		refs, err := WalkFiles(root, ".jsonl")
		if err != nil {
			continue
		}
		for _, ref := range refs {
			if piStyleFileSessionID(ref.Path) != sessionID {
				continue
			}
			if err := removePiStyleSessionFile(ref.Path); err != nil {
				return err
			}
			removed = true
		}
	}
	if !removed {
		for _, root := range roots {
			refs, err := WalkFiles(root, ".jsonl")
			if err != nil {
				continue
			}
			for _, ref := range refs {
				info, err := parsePiStyleHeader(ref.Path)
				if err != nil || info.ID != sessionID {
					continue
				}
				if err := removePiStyleSessionFile(ref.Path); err != nil {
					return err
				}
				removed = true
			}
		}
	}
	if !removed {
		return fmt.Errorf("session %q not found", sessionID)
	}
	return nil
}

var errPiStyleHeaderFound = errors.New("pi style session header found")

// parsePiStyleHeader only reads until the session header line, which contains
// the id and cwd needed to filter sessions before full parsing.
func parsePiStyleHeader(path string) (adapter.SessionInfo, error) {
	info := adapter.SessionInfo{}
	fallbackID := piStyleFileSessionID(path)
	err := ScanLines(path, func(line []byte) error {
		record := ParseObject(line)
		if record == nil || FieldString(record, "type") != "session" {
			return nil
		}
		info.ID = EnsureSessionID(FieldString(record, "id"), fallbackID)
		info.Cwd = FieldString(record, "cwd")
		if at := TimeValue(record["timestamp"]); !at.IsZero() {
			info.UpdatedAt = at
		}
		return errPiStyleHeaderFound
	})
	if err != nil && !errors.Is(err, errPiStyleHeaderFound) {
		return adapter.SessionInfo{}, err
	}
	if info.ID == "" {
		info.ID = fallbackID
	}
	return info, nil
}

func removePiStyleSessionFile(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	companion := strings.TrimSuffix(path, ".jsonl")
	if companion == path {
		return nil
	}
	if stat, err := os.Stat(companion); err == nil && stat.IsDir() {
		return os.RemoveAll(companion)
	}
	return nil
}

func parsePiStyleFile(path string, includeEvents bool) (adapter.SessionInfo, []protocol.Event, error) {
	info := adapter.SessionInfo{}
	events := make([]protocol.Event, 0)
	toolMessages := map[string]string{}
	firstUser := ""
	messageSeq := 0
	var latest time.Time
	if stat, statErr := os.Stat(path); statErr == nil {
		info.UpdatedAt = stat.ModTime()
	}
	fallbackID := piStyleFileSessionID(path)
	err := ScanLines(path, func(line []byte) error {
		record := ParseObject(line)
		if record == nil {
			return nil
		}
		recordType := FieldString(record, "type")
		at := TimeValue(record["timestamp"])
		if at.IsZero() {
			at = TimeValue(record["updatedAt"])
		}
		latest = Later(latest, at)

		switch recordType {
		case "session":
			info.ID = EnsureSessionID(FieldString(record, "id"), fallbackID)
			info.Cwd = FieldString(record, "cwd")
			if info.UpdatedAt.IsZero() {
				info.UpdatedAt = at
			}
		case "title", "session_info", "title_change":
			title := strings.TrimSpace(FieldString(record, "title"))
			if title == "" {
				title = strings.TrimSpace(FieldString(record, "name"))
			}
			if title != "" {
				info.Title = title
			}
		case "message":
			messageSeq++
			message := AsMap(record["message"])
			if message == nil {
				return nil
			}
			role := FieldString(message, "role")
			messageID := FieldString(record, "id")
			if messageID == "" {
				messageID = FieldString(message, "id")
			}
			if messageID == "" {
				messageID = fmt.Sprintf("%s-%s-%d", fallbackID, recordType, messageSeq)
			}
			messageAt := TimeValue(message["timestamp"])
			if messageAt.IsZero() {
				messageAt = at
			}
			latest = Later(latest, messageAt)

			switch role {
			case "user":
				text := TextFromContent(message["content"])
				markdown := MarkdownFromContent(message["content"])
				if strings.TrimSpace(markdown) == "" {
					return nil
				}
				if firstUser == "" {
					firstUser = TitleFromText(text)
					if firstUser == "" {
						firstUser = "图片"
					}
				}
				if includeEvents {
					events = append(events, protocol.Event{Type: protocol.EventUserMessage, Text: markdown, MessageID: messageID, At: messageAt})
				}
			case "assistant":
				blocks := AsSlice(message["content"])
				if blocks == nil {
					if text := MarkdownFromContent(message["content"]); text != "" && includeEvents {
						events = append(events, protocol.Event{Type: protocol.EventText, Text: text, MessageID: messageID, At: messageAt})
					}
				} else {
					for _, raw := range blocks {
						block := AsMap(raw)
						if block == nil {
							continue
						}
						kind := FieldString(block, "type")
						switch kind {
						case "text", "input_text", "output_text", "image", "input_image", "output_image":
							if includeEvents {
								if text := MarkdownFromContent(block); text != "" {
									events = append(events, protocol.Event{Type: protocol.EventText, Text: text, MessageID: messageID, At: messageAt})
								}
							}
						case "thinking", "reasoning":
							if includeEvents {
								if text := TextFromContent(block); text != "" {
									events = append(events, protocol.Event{Type: protocol.EventThinking, Text: text, MessageID: messageID, At: messageAt})
								}
							}
						case "toolCall", "tool_use", "tool_call":
							toolID := FieldString(block, "id")
							if toolID == "" {
								toolID = FieldString(block, "toolCallId")
							}
							name := FieldString(block, "name")
							if name == "" {
								name = FieldString(block, "toolName")
							}
							if name == "" {
								name = "tool"
							}
							input := block["arguments"]
							if input == nil {
								input = block["input"]
							}
							toolMessages[toolID] = messageID
							if includeEvents {
								events = append(events, protocol.Event{
									Type: protocol.EventToolCall, Text: JSONText(input), ToolCallID: toolID,
									ToolName: name, ToolStatus: "running", MessageID: messageID, At: messageAt,
								})
							}
						}
					}
				}
				if includeEvents {
					if errText := strings.TrimSpace(FieldString(message, "errorMessage")); errText != "" {
						events = append(events, protocol.Event{Type: protocol.EventError, Text: errText, MessageID: messageID, At: messageAt})
					}
				}
			case "toolResult", "tool_result":
				toolID := FieldString(message, "toolCallId")
				if toolID == "" {
					toolID = FieldString(message, "tool_use_id")
				}
				status := "completed"
				if FieldBool(message, "isError") {
					status = "failed"
				}
				messageForTool := toolMessages[toolID]
				if messageForTool == "" {
					messageForTool = messageID
				}
				if includeEvents {
					events = append(events, protocol.Event{
						Type: protocol.EventToolResult, Text: MarkdownFromContent(message["content"]), ToolCallID: toolID,
						ToolName: FieldString(message, "toolName"), ToolStatus: status, MessageID: messageForTool, At: messageAt,
					})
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

func piStyleFileSessionID(path string) string {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if index := strings.LastIndex(base, "_"); index >= 0 && index+1 < len(base) {
		return base[index+1:]
	}
	return base
}
