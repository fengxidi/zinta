package protocol

import (
	"errors"
	"strings"
	"testing"
)

func TestNewIDPrefixAndLength(t *testing.T) {
	t.Parallel()
	ids := make(map[string]bool)
	for i := 0; i < 100; i++ {
		id := NewID("ag")
		if !strings.HasPrefix(id, "ag-") {
			t.Fatalf("missing prefix: %q", id)
		}
		// suffix should be 12 chars (9 bytes base64url = 12 chars)
		suffix := id[len("ag-"):]
		if len(suffix) != 12 {
			t.Fatalf("suffix len = %d, want 12: %q", len(suffix), suffix)
		}
		if ids[id] {
			t.Fatalf("duplicate ID: %q", id)
		}
		ids[id] = true
	}
}

func TestNewIDDifferentPrefixes(t *testing.T) {
	t.Parallel()
	for _, prefix := range []string{"k", "cs", "tn", "rn", "u"} {
		id := NewID(prefix)
		if !strings.HasPrefix(id, prefix+"-") {
			t.Fatalf("prefix %q: got %q", prefix, id)
		}
	}
}

func TestCodeOfSentinels(t *testing.T) {
	t.Parallel()
	cases := []struct {
		err  error
		want string
	}{
		{ErrNotFound, CodeNotFound},
		{ErrConflict, CodeConflict},
		{ErrForbidden, CodeForbidden},
		{ErrUnauthorized, CodeUnauthorized},
		{ErrBadRequest, CodeBadRequest},
		{ErrOffline, CodeAgentOffline},
		{ErrRunnerGone, CodeRunnerGone},
		{ErrBusy, CodeBusy},
		{ErrSessionClosed, CodeSessionClosed},
		{ErrTimeout, CodeTimeout},
		{ErrAdapter, CodeAdapterError},
		{ErrRateLimited, CodeTooManyRequests},
		{ErrQuotaExceeded, CodeBadRequest},
		{nil, ""},
	}
	for _, tc := range cases {
		got := CodeOf(tc.err)
		if got != tc.want {
			t.Errorf("CodeOf(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestCodeOfWrappedSentinel(t *testing.T) {
	t.Parallel()
	wrapped := errors.Join(errors.New("context"), ErrNotFound)
	if got := CodeOf(wrapped); got != CodeNotFound {
		t.Fatalf("wrapped sentinel: got %q, want %q", got, CodeNotFound)
	}
}

func TestCodeOfUnknownError(t *testing.T) {
	t.Parallel()
	if got := CodeOf(errors.New("random")); got != CodeInternal {
		t.Fatalf("unknown error: got %q, want %q", got, CodeInternal)
	}
}

func TestCodeOfProtocolError(t *testing.T) {
	t.Parallel()
	e := Error{Code: CodeForbidden, Message: "denied"}
	if got := CodeOf(e); got != CodeForbidden {
		t.Fatalf("protocol.Error: got %q, want %q", got, CodeForbidden)
	}
}

func TestErrorString(t *testing.T) {
	t.Parallel()
	e := Error{Code: CodeNotFound, Message: "agent"}
	want := "not_found: agent"
	if e.Error() != want {
		t.Fatalf("Error() = %q, want %q", e.Error(), want)
	}
}
