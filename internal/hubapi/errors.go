package hubapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"agentregistry/internal/protocol"
)

// statusFor maps a wire error code to its HTTP status (design §7.1.4).
func statusFor(code string) int {
	switch code {
	case protocol.CodeUnauthorized:
		return http.StatusUnauthorized
	case protocol.CodeForbidden:
		return http.StatusForbidden
	case protocol.CodeNotFound:
		return http.StatusNotFound
	case protocol.CodeGone:
		return http.StatusGone
	case protocol.CodeBadRequest:
		return http.StatusBadRequest
	case protocol.CodeMethodNotAllowed:
		return http.StatusMethodNotAllowed
	case protocol.CodeConflict, protocol.CodeSessionClosed:
		return http.StatusConflict
	case protocol.CodePayloadTooLarge:
		return http.StatusRequestEntityTooLarge
	case protocol.CodeBusy, protocol.CodeTooManyRequests:
		return http.StatusTooManyRequests
	case protocol.CodeAgentOffline, protocol.CodeRunnerGone:
		return http.StatusServiceUnavailable
	case protocol.CodeTimeout:
		return http.StatusGatewayTimeout
	case protocol.CodeAdapterError:
		return http.StatusBadGateway
	default:
		return http.StatusInternalServerError
	}
}

// writeJSON renders v with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeErr maps err to a wire error response. Internal errors keep details in
// the log, not the response. For non-internal errors, only the sentinel
// message is exposed to prevent leaking storage internals.
func (s *Server) writeErr(w http.ResponseWriter, r *http.Request, err error) {
	code := protocol.CodeOf(err)
	if code == protocol.CodeInternal {
		s.log.Error("hubapi: request failed",
			slog.String("path", r.URL.Path), slog.String("err", err.Error()))
		writeJSON(w, statusFor(code), protocol.ErrorResp{Error: protocol.Error{
			Code: code, Message: "internal error",
		}})
		return
	}
	msg := err.Error()
	// Prefer the sentinel message when available; strip underlying storage errors.
	var typed protocol.Error
	if errors.As(err, &typed) && typed.Message != "" {
		msg = typed.Message
	} else if unwrapped := errors.Unwrap(err); unwrapped != nil {
		// Has a wrapping layer: use the outer sentinel, not the inner storage error.
		var inner protocol.Error
		if errors.As(unwrapped, &inner) && inner.Message != "" {
			msg = inner.Message
		}
	}
	writeJSON(w, statusFor(code), protocol.ErrorResp{Error: protocol.Error{Code: code, Message: msg}})
}
