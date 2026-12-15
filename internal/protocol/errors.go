package protocol

import "errors"

// Error codes shared by the REST API, WS control frames and MCP tools
// (design §7.1.4). The HTTP status mapping lives in hubapi/errors.go.
const (
	CodeUnauthorized     = "unauthorized"       // 401
	CodeForbidden        = "forbidden"          // 403
	CodeNotFound         = "not_found"          // 404
	CodeGone             = "gone"               // 410
	CodeBadRequest       = "bad_request"        // 400
	CodeMethodNotAllowed = "method_not_allowed" // 405
	CodeConflict         = "conflict"           // 409
	CodeSessionClosed    = "session_closed"     // 409
	CodePayloadTooLarge  = "payload_too_large"  // 413
	CodeBusy             = "busy"               // 429
	CodeTooManyRequests  = "too_many_requests"  // 429
	CodeAgentOffline     = "agent_offline"      // 503
	CodeRunnerGone       = "runner_gone"        // 503
	CodeTimeout          = "timeout"            // 504
	CodeAdapterError     = "adapter_error"      // 502
	CodeInternal         = "internal"           // 500
)

// Error is the wire form of an API error: {"error":{"code","message"}}.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ErrorResp wraps Error for JSON responses.
type ErrorResp struct {
	Error Error `json:"error"`
}

func (e Error) Error() string { return e.Code + ": " + e.Message }

// Sentinel errors used across layers; HTTP/WS layers map them exactly once
// (design §10). Wrap them with fmt.Errorf("...: %w", ErrX).
var (
	ErrNotFound      = errors.New("not found")
	ErrGone          = errors.New("gone")
	ErrConflict      = errors.New("conflict")
	ErrForbidden     = errors.New("forbidden")
	ErrUnauthorized  = errors.New("unauthorized")
	ErrBadRequest    = errors.New("bad request")
	ErrUnknownType   = errors.New("unknown agent type")
	ErrOffline       = errors.New("agent offline")
	ErrRunnerGone    = errors.New("runner gone")
	ErrBusy          = errors.New("busy")
	ErrSessionClosed = errors.New("session closed")
	ErrTimeout       = errors.New("timeout")
	ErrAdapter       = errors.New("adapter error")
	ErrRateLimited   = errors.New("rate limited")
	ErrQuotaExceeded = errors.New("quota exceeded")
)

// CodeOf maps a sentinel error to its wire code, defaulting to internal.
func CodeOf(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrGone):
		return CodeGone
	case errors.Is(err, ErrConflict):
		return CodeConflict
	case errors.Is(err, ErrForbidden):
		return CodeForbidden
	case errors.Is(err, ErrUnauthorized):
		return CodeUnauthorized
	case errors.Is(err, ErrBadRequest), errors.Is(err, ErrUnknownType), errors.Is(err, ErrQuotaExceeded):
		return CodeBadRequest
	case errors.Is(err, ErrOffline):
		return CodeAgentOffline
	case errors.Is(err, ErrRunnerGone):
		return CodeRunnerGone
	case errors.Is(err, ErrBusy):
		return CodeBusy
	case errors.Is(err, ErrSessionClosed):
		return CodeSessionClosed
	case errors.Is(err, ErrTimeout):
		return CodeTimeout
	case errors.Is(err, ErrAdapter):
		return CodeAdapterError
	case errors.Is(err, ErrRateLimited):
		return CodeTooManyRequests
	default:
		var e Error
		if errors.As(err, &e) && e.Code != "" {
			return e.Code
		}
		return CodeInternal
	}
}
