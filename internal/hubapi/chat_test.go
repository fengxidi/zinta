package hubapi

import (
	"errors"
	"testing"

	"agentregistry/internal/protocol"
)

func TestValidateMessageAllowsAttachmentsOnly(t *testing.T) {
	attachment := protocol.Attachment{Name: "shot.png", Path: "/tmp/shot.png", Kind: "image", MimeType: "image/png", Size: 42}
	if err := validateMessage("", []protocol.Attachment{attachment}); err != nil {
		t.Fatalf("valid attachment-only message rejected: %v", err)
	}
	if err := validateMessage("", nil); !errors.Is(err, protocol.ErrBadRequest) {
		t.Fatalf("empty message error = %v", err)
	}
	bad := attachment
	bad.Kind = "archive"
	if err := validateMessage("look", []protocol.Attachment{bad}); !errors.Is(err, protocol.ErrBadRequest) {
		t.Fatalf("bad attachment kind error = %v", err)
	}
}
