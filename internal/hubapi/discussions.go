package hubapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"agentregistry/internal/discussion"
	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

// RecoverDiscussions must run after the store has settled interrupted turns.
func (s *Server) RecoverDiscussions(ctx context.Context) error { return s.discussions.Recover(ctx) }

// Close stops server-owned orchestration before its backing store is closed.
func (s *Server) Close() {
	if s.projectMonitorCancel != nil {
		s.projectMonitorCancel()
	}
	if s.discussions != nil {
		s.discussions.Close()
	}
	if s.projects != nil {
		s.projects.Close()
	}
}

func (s *Server) ownDiscussion(r *http.Request) (protocol.Discussion, error) {
	d, err := s.st.DiscussionByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return d, err
	}
	if d.OwnerUserID != userOf(r).ID {
		return protocol.Discussion{}, protocol.ErrNotFound
	}
	return d, nil
}
func (s *Server) handleStartDiscussion(w http.ResponseWriter, r *http.Request) {
	g, err := s.ownGroup(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var in discussion.StartInput
	if err := readJSON(w, r, &in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	in.MCP = requestMCPBinding(r)
	// A submitted request can replay after a member goes offline. The service
	// and store still compare its request hash and reject changed input.
	replay := false
	if in.IdempotencyKey != "" {
		_, err := s.st.DiscussionByIdempotency(r.Context(), userOf(r).ID, g.ID, in.IdempotencyKey)
		if err != nil && !errors.Is(err, protocol.ErrNotFound) {
			s.writeErr(w, r, err)
			return
		}
		replay = err == nil
	}

	if !replay {
		if g.Status == "archived" {
			s.writeErr(w, r, groupError(protocol.CodeConflict, "group is archived"))
			return
		}
		for _, member := range g.Members {
			if err := s.validateDiscussionAgent(r.Context(), userOf(r).ID, protocol.Agent{ID: member.AgentID}, g.AllowTools); err != nil {
				s.writeErr(w, r, err)
				return
			}
		}
	}
	d, err := s.discussions.Start(r.Context(), userOf(r), g, in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	d.CanResume = discussion.CanResume(d)
	writeJSON(w, http.StatusAccepted, d)
}
func (s *Server) handleListDiscussions(w http.ResponseWriter, r *http.Request) {
	g, err := s.ownGroup(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	page, err := s.st.ListDiscussions(r.Context(), g.ID, queryLimit(r, store.DefaultLimit, store.MaxLimit), r.URL.Query().Get("cursor"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	for i := range page.Items {
		page.Items[i].CanResume = discussion.CanResume(page.Items[i])
	}
	writeJSON(w, http.StatusOK, page)
}
func (s *Server) handleGetDiscussion(w http.ResponseWriter, r *http.Request) {
	d, err := s.ownDiscussion(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	d.CanResume = discussion.CanResume(d)
	writeJSON(w, http.StatusOK, d)
}
func (s *Server) handleCancelDiscussion(w http.ResponseWriter, r *http.Request) {
	d, err := s.ownDiscussion(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	d, err = s.discussions.Cancel(r.Context(), userOf(r).ID, d.ID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	d.CanResume = discussion.CanResume(d)
	writeJSON(w, http.StatusAccepted, d)
}
func (s *Server) handleRetryDiscussion(w http.ResponseWriter, r *http.Request) {
	d, err := s.ownDiscussion(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	d, err = s.discussions.Retry(r.Context(), userOf(r).ID, d.ID, r.PathValue("executionId"), requestMCPBinding(r))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	d.CanResume = discussion.CanResume(d)
	writeJSON(w, http.StatusAccepted, d)
}

// Poll the durable log, so reconnects and commits between reads cannot lose events.
func (s *Server) handleDiscussionEvents(w http.ResponseWriter, r *http.Request) {
	d, err := s.ownDiscussion(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	after := 0
	if raw := r.URL.Query().Get("after"); raw != "" {
		after, err = strconv.Atoi(raw)
		if err != nil || after < 0 {
			s.writeErr(w, r, groupError(protocol.CodeBadRequest, "after must be a nonnegative integer"))
			return
		}
	}
	limit := queryLimit(r, store.DefaultLimit, store.MaxLimit)
	events, err := s.discussions.Events(r.Context(), d.ID, after, limit)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	flush := func() {
		if flusher != nil {
			flusher.Flush()
		}
	}
	enc := json.NewEncoder(w)
	flush()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		for _, ev := range events {
			if err := enc.Encode(ev); err != nil {
				return
			}
			after = ev.Seq
		}
		flush()
		// Status is read BEFORE the next log page. A terminal snapshot can only
		// end the stream after that subsequent page is drained.
		if !protocol.DiscussionActive(d.Status) && len(events) == 0 {
			_ = enc.Encode(map[string]any{"type": "end", "status": d.Status, "lastSeq": d.LastSeq})
			flush()
			return
		}
		if len(events) == 0 {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
			}
		}
		d, err = s.ownDiscussion(r)
		if err != nil {
			return
		}
		events, err = s.discussions.Events(r.Context(), d.ID, after, limit)
		if err != nil {
			return
		}
	}
}

// handleResumeDiscussion only accepts an owned discussion; eligibility and
// revision creation are enforced atomically by the coordinator.
func (s *Server) handleResumeDiscussion(w http.ResponseWriter, r *http.Request) {
	d, err := s.ownDiscussion(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	d, err = s.discussions.Resume(r.Context(), userOf(r).ID, d.ID, requestMCPBinding(r))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	d.CanResume = discussion.CanResume(d)
	writeJSON(w, http.StatusAccepted, d)
}
