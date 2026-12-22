// Package nativehistory reads conversation history persisted by local agent
// runtimes. It is intentionally provider-agnostic: each adapter supplies the
// file/database format and this package normalizes the result to protocol
// events so the desktop can render every agent with one transcript model.
package nativehistory

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type FileRef struct {
	Path    string
	ModTime time.Time
	Size    int64
}

// ScanLines scans plain JSONL or Codex's optional .jsonl.zst files. zstd is
// invoked only for compressed files, so ordinary sessions have no external
// runtime dependency.
func ScanLines(path string, fn func([]byte) error) error {
	scan := func(r io.Reader) error {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64<<10), 32<<20)
		for sc.Scan() {
			line := bytes.TrimSpace(sc.Bytes())
			if len(line) == 0 {
				continue
			}
			if err := fn(line); err != nil {
				return err
			}
		}
		return sc.Err()
	}

	if strings.HasSuffix(strings.ToLower(path), ".zst") {
		zstd, err := exec.LookPath("zstd")
		if err != nil {
			return errors.New("zstd decompressor is not available")
		}
		cmd := exec.Command(zstd, "-dc", path)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		scanErr := scan(stdout)
		if scanErr != nil {
			// A callback may intentionally stop after the session_meta line.
			// Close the pipe and reap the decompressor so Wait cannot block on a
			// full pipe.
			_ = stdout.Close()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		}
		waitErr := cmd.Wait()
		if scanErr != nil {
			return scanErr
		}
		return waitErr
	}

	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return scan(file)
}

func WalkFiles(root string, suffixes ...string) ([]FileRef, error) {
	return WalkFilesContext(context.Background(), root, suffixes...)
}

// WalkFilesContext walks root like WalkFiles but stops promptly when ctx is
// cancelled. Agent homes can contain tens of thousands of transcripts, and a
// timed-out control request must not keep walking them in the background.
func WalkFilesContext(ctx context.Context, root string, suffixes ...string) ([]FileRef, error) {
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return []FileRef{}, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return []FileRef{}, nil
	}
	out := make([]FileRef, 0)
	err = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		lower := strings.ToLower(entry.Name())
		matched := len(suffixes) == 0
		for _, suffix := range suffixes {
			if strings.HasSuffix(lower, strings.ToLower(suffix)) {
				matched = true
				break
			}
		}
		if !matched {
			return nil
		}
		stat, statErr := entry.Info()
		if statErr != nil {
			return nil
		}
		out = append(out, FileRef{Path: path, ModTime: stat.ModTime(), Size: stat.Size()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ModTime.After(out[j].ModTime) })
	return out, nil
}

func AsMap(value any) map[string]any {
	if m, ok := value.(map[string]any); ok {
		return m
	}
	return nil
}

func AsSlice(value any) []any {
	if v, ok := value.([]any); ok {
		return v
	}
	return nil
}

func StringValue(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	return ""
}

func FieldString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	return StringValue(m[key])
}

func FieldBool(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	v, _ := m[key].(bool)
	return v
}

func JSONText(value any) string {
	if value == nil {
		return ""
	}
	if s, ok := value.(string); ok {
		return s
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(raw)
}

// ImageURL extracts an image URL from a content block in the common Codex,
// Claude and OpenAI content shapes.
func ImageURL(value map[string]any) string {
	if value == nil {
		return ""
	}
	switch image := value["image_url"].(type) {
	case string:
		if image != "" {
			return image
		}
	case map[string]any:
		if url := StringValue(image["url"]); url != "" {
			return url
		}
	}
	if url := StringValue(value["url"]); strings.HasPrefix(url, "data:image/") {
		return url
	}
	if mime := strings.ToLower(StringValue(value["mime"])); strings.HasPrefix(mime, "image/") {
		if url := StringValue(value["url"]); url != "" {
			return url
		}
		if path := StringValue(value["path"]); path != "" {
			return path
		}
	}
	if source := AsMap(value["source"]); source != nil {
		if url := StringValue(source["url"]); url != "" {
			return url
		}
		if StringValue(source["type"]) == "base64" {
			media := StringValue(source["media_type"])
			data := StringValue(source["data"])
			if media != "" && data != "" {
				return "data:" + media + ";base64," + data
			}
		}
	}
	return ""
}

// MarkdownFromContent extracts visible text plus Markdown image blocks. Titles
// should continue to use TextFromContent so data URLs never become titles.
func MarkdownFromContent(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if text := MarkdownFromContent(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		if image := ImageURL(v); image != "" {
			return fmt.Sprintf("![image](<%s>)", image)
		}
		if text := StringValue(v["text"]); text != "" {
			return text
		}
		if text := StringValue(v["thinking"]); text != "" {
			return text
		}
		if content, ok := v["content"]; ok {
			return MarkdownFromContent(content)
		}
		if output, ok := v["output"]; ok {
			return MarkdownFromContent(output)
		}
	}
	return ""
}

// TextFromContent extracts visible text from the common content shapes used by
// Claude, Codex, Pi, OMP and OpenCode.
func TextFromContent(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if text := TextFromContent(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		if text := StringValue(v["text"]); text != "" {
			return text
		}
		if text := StringValue(v["thinking"]); text != "" {
			return text
		}
		if content, ok := v["content"]; ok {
			return TextFromContent(content)
		}
		if output, ok := v["output"]; ok {
			return TextFromContent(output)
		}
	}
	return ""
}

func TimeValue(value any) time.Time {
	switch v := value.(type) {
	case string:
		v = strings.TrimSpace(v)
		if v == "" {
			return time.Time{}
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
			if parsed, err := time.Parse(layout, v); err == nil {
				return parsed
			}
		}
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return UnixMillis(n)
		}
	case float64:
		return UnixMillis(int64(v))
	case int64:
		return UnixMillis(v)
	case int:
		return UnixMillis(int64(v))
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return UnixMillis(n)
		}
	}
	return time.Time{}
}

func UnixMillis(n int64) time.Time {
	if n <= 0 {
		return time.Time{}
	}
	// Some runtimes store seconds, most store milliseconds.
	if n < 100_000_000_000 {
		return time.Unix(n, 0).UTC()
	}
	return time.UnixMilli(n).UTC()
}

func Later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func SameWorkdir(a, b string) bool {
	a = filepath.Clean(strings.TrimSpace(a))
	b = filepath.Clean(strings.TrimSpace(b))
	if a == "" || b == "" || a == "." || b == "." {
		return false
	}
	if a == b {
		return true
	}
	ar, aerr := filepath.EvalSymlinks(a)
	br, berr := filepath.EvalSymlinks(b)
	return aerr == nil && berr == nil && ar == br
}

func TitleFromText(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	text = strings.Join(strings.Fields(text), " ")
	const limit = 100
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit]) + "…"
}

func ParseObject(line []byte) map[string]any {
	var out map[string]any
	if err := json.Unmarshal(line, &out); err != nil {
		return nil
	}
	return out
}

func EnsureSessionID(value, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value)
	}
	return fallback
}

func Errorf(format string, args ...any) error { return fmt.Errorf(format, args...) }
