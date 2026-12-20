package adapter

import (
	"strings"
	"testing"

	"agentregistry/internal/protocol"
)

func TestPromptWithAttachments(t *testing.T) {
	attachments := []protocol.Attachment{
		{Name: "shot.png", Path: "/tmp/shot.png", Kind: "image", MimeType: "image/png"},
		{Name: "notes.md", Path: "/tmp/notes.md", Kind: "file", MimeType: "text/markdown"},
	}
	prompt := PromptWithAttachments("review this", attachments)
	for _, want := range []string{"review this", "image: shot.png — /tmp/shot.png (image/png)", "file: notes.md — /tmp/notes.md (text/markdown)"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt = %q, want %q", prompt, want)
		}
	}
	if fallback := AttachmentFallbackPrompt(attachments); fallback != "请查看附件：shot.png、notes.md" {
		t.Fatalf("fallback = %q", fallback)
	}
}
