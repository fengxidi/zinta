package adapter

import (
	"fmt"
	"strings"

	"agentregistry/internal/protocol"
)

// AttachmentFallbackPrompt supplies a non-empty prompt when the user sends
// only attachments.
func AttachmentFallbackPrompt(attachments []protocol.Attachment) string {
	names := make([]string, 0, len(attachments))
	for _, attachment := range attachments {
		name := strings.TrimSpace(attachment.Name)
		if name == "" {
			name = strings.TrimSpace(attachment.Path)
		}
		if name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "请查看附件。"
	}
	return "请查看附件：" + strings.Join(names, "、")
}

// PromptWithAttachments appends explicit local file references to a prompt.
// Image-capable adapters also receive the structured attachments so they can
// send native multimodal input instead of relying on text alone.
func PromptWithAttachments(prompt string, attachments []protocol.Attachment) string {
	if len(attachments) == 0 {
		return prompt
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(prompt))
	if b.Len() > 0 {
		b.WriteString("\n\n")
	}
	b.WriteString("Attached files:\n")
	for _, attachment := range attachments {
		kind := strings.TrimSpace(attachment.Kind)
		if kind == "" {
			kind = "file"
		}
		b.WriteString("- ")
		b.WriteString(kind)
		b.WriteString(": ")
		if name := strings.TrimSpace(attachment.Name); name != "" {
			b.WriteString(name)
			b.WriteString(" — ")
		}
		b.WriteString(strings.TrimSpace(attachment.Path))
		if mime := strings.TrimSpace(attachment.MimeType); mime != "" {
			b.WriteString(fmt.Sprintf(" (%s)", mime))
		}
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}
