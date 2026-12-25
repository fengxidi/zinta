// Package project implements persistent project groups and their requirement
// orchestration lifecycle. It sits above chatrunner: agents execute through
// durable turns, while Hub-owned Git and deployment adapters provide the
// controlled side effects.
package project

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"zinta/internal/chatrunner"
	"zinta/internal/protocol"
	"zinta/internal/store"
)

const (
	defaultProgressWarning = 15 * time.Minute
	defaultStallThreshold  = 30 * time.Minute
	defaultAutoRetries     = 2
)

// TurnHandle is the minimal chatrunner.Stream contract used by the project
// coordinator. It is exported so tests and alternative runtimes can inject a
// deterministic turn starter.
type TurnHandle interface {
	Recv(context.Context, int) (protocol.Event, bool, error)
	Wait() chatrunner.EndState
	Cancel()
}

type TurnExecution struct {
	Handle    TurnHandle
	TurnID    string
	SessionID string
}

type startedTurn struct {
	TurnHandle
	turnID    string
	sessionID string
}

type turnOutcome struct {
	Text         string
	Status       string
	Error        string
	Deliverables []string
}

type liveTurn struct {
	turn          startedTurn
	requirementID string
	taskID        string
}

type Options struct {
	Git             GitManager
	Deploy          DeployDriver
	Logger          *slog.Logger
	ValidateAgent   func(context.Context, string, string, bool) error
	AllowTurn       func(string) bool
	ProgressWarning time.Duration
	StallThreshold  time.Duration
	AutoRetryLimit  int
	RetryBackoff    []time.Duration
	Now             func() time.Time
	TurnStarter     func(context.Context, chatrunner.Request) (TurnExecution, error)
}

type Service struct {
	st     store.Store
	chat   *chatrunner.Service
	git    GitManager
	deploy DeployDriver
	opts   Options

	start func(context.Context, chatrunner.Request) (startedTurn, error)

	mu           sync.Mutex
	live         map[string]*liveTurn
	agentBusy    map[string]string
	advancing    map[string]bool
	advanceAgain map[string]bool
	integrating  map[string]bool
	timers       map[string]*time.Timer
	closed       bool
	wg           sync.WaitGroup
}

func New(st store.Store, chat *chatrunner.Service, opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Git == nil {
		opts.Git = NewCommandGit(filepath.Join(os.TempDir(), "zinta-projects"))
	}
	if opts.Deploy == nil {
		opts.Deploy = &WebhookDeploy{}
	}
	if opts.ProgressWarning <= 0 {
		opts.ProgressWarning = defaultProgressWarning
	}
	if opts.StallThreshold <= 0 {
		opts.StallThreshold = defaultStallThreshold
	}
	if opts.AutoRetryLimit <= 0 {
		opts.AutoRetryLimit = defaultAutoRetries
	}
	if opts.RetryBackoff == nil {
		opts.RetryBackoff = []time.Duration{30 * time.Second, 2 * time.Minute}
	}
	if opts.Now == nil {
		opts.Now = protocol.Now
	}
	s := &Service{
		st: st, chat: chat, git: opts.Git, deploy: opts.Deploy, opts: opts,
		live: map[string]*liveTurn{}, agentBusy: map[string]string{},
		advancing: map[string]bool{}, advanceAgain: map[string]bool{},
		integrating: map[string]bool{},
		timers:      map[string]*time.Timer{},
	}
	s.start = func(ctx context.Context, req chatrunner.Request) (startedTurn, error) {
		if s.chat == nil {
			return startedTurn{}, fmt.Errorf("project: chatrunner is not configured")
		}
		stream, _, err := s.chat.Start(ctx, req)
		if err != nil {
			return startedTurn{}, err
		}
		return startedTurn{TurnHandle: stream, turnID: stream.TurnID, sessionID: stream.SessionID}, nil
	}
	if opts.TurnStarter != nil {
		s.start = func(ctx context.Context, req chatrunner.Request) (startedTurn, error) {
			turn, err := opts.TurnStarter(ctx, req)
			if err != nil {
				return startedTurn{}, err
			}
			return startedTurn{TurnHandle: turn.Handle, turnID: turn.TurnID, sessionID: turn.SessionID}, nil
		}
	}
	return s
}

func (s *Service) now() time.Time { return s.opts.Now() }

func (s *Service) CreateGroup(ctx context.Context, user protocol.User, g protocol.ProjectGroup) (protocol.ProjectGroup, error) {
	if user.ID == "" {
		return protocol.ProjectGroup{}, protocol.ErrUnauthorized
	}
	g.ID = protocol.NewID("pg")
	g.OwnerUserID = user.ID
	g.Status = protocol.ProjectGroupStatusActive
	g.Version = 1
	now := s.now()
	g.CreatedAt, g.UpdatedAt = now, now
	if err := s.normalizeAndValidateGroup(ctx, &g); err != nil {
		return protocol.ProjectGroup{}, err
	}
	if err := s.st.CreateProjectGroup(ctx, g); err != nil {
		return protocol.ProjectGroup{}, err
	}
	return g, nil
}

func (s *Service) UpdateGroup(ctx context.Context, user protocol.User, g protocol.ProjectGroup, expectedVersion int) (protocol.ProjectGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, err := s.st.ProjectGroupByID(ctx, g.ID)
	if err != nil {
		return protocol.ProjectGroup{}, err
	}
	if old.OwnerUserID != user.ID {
		return protocol.ProjectGroup{}, protocol.ErrNotFound
	}
	g.OwnerUserID = old.OwnerUserID
	g.Status = old.Status
	g.ActiveRequirementID = old.ActiveRequirementID
	g.CreatedAt = old.CreatedAt
	g.Version = expectedVersion + 1
	g.UpdatedAt = s.now()
	if err := s.normalizeAndValidateGroup(ctx, &g); err != nil {
		return protocol.ProjectGroup{}, err
	}
	if old.ActiveRequirementID != "" {
		if err := s.validateGroupChangeDuringActive(ctx, old, g); err != nil {
			return protocol.ProjectGroup{}, err
		}
	}
	if err := s.st.SaveProjectGroup(ctx, g, expectedVersion); err != nil {
		return protocol.ProjectGroup{}, err
	}
	return g, nil
}

func (s *Service) validateGroupChangeDuringActive(ctx context.Context, old, next protocol.ProjectGroup) error {
	req, err := s.st.ProjectRequirementByID(ctx, old.ActiveRequirementID)
	if err != nil {
		return err
	}
	newRepos := map[string]protocol.ProjectRepository{}
	for _, repo := range next.Repositories {
		newRepos[repo.ID] = repo
	}
	if old.ProjectType != next.ProjectType {
		return fmt.Errorf("%w: project type cannot change during an active requirement", protocol.ErrConflict)
	}
	if next.ProjectType == protocol.ProjectTypeBusiness && old.WorkspaceRoot != next.WorkspaceRoot {
		return fmt.Errorf("%w: business workspaceRoot cannot change during an active requirement", protocol.ErrConflict)
	}
	for _, task := range req.Tasks {
		if next.ProjectType == protocol.ProjectTypeBusiness {
			if task.AssigneeAgentID != "" {
				if member := findMember(next, task.AssigneeAgentID); member == nil || member.Role != protocol.ProjectRoleDeveloper {
					return fmt.Errorf("%w: developer %q is used by an active requirement", protocol.ErrConflict, task.AssigneeAgentID)
				}
			}
			continue
		}
		if _, ok := newRepos[task.RepositoryID]; !ok {
			return fmt.Errorf("%w: repository %q is used by an active requirement", protocol.ErrConflict, task.RepositoryID)
		}
		if task.AssigneeAgentID != "" {
			worktree, ok := findDeveloperWorktree(next, task.AssigneeAgentID, task.RepositoryID)
			if !ok {
				return fmt.Errorf("%w: developer %q is used by an active requirement", protocol.ErrConflict, task.AssigneeAgentID)
			}
			if task.WorktreePath != "" && worktree != task.WorktreePath {
				return fmt.Errorf("%w: worktree binding for %q changed during an active requirement", protocol.ErrConflict, task.AssigneeAgentID)
			}
		}
	}
	if req.LeaderAgentID != "" {
		m := findMember(next, req.LeaderAgentID)
		if m == nil || m.Role != protocol.ProjectRoleLeader {
			return fmt.Errorf("%w: active requirement leader cannot be removed", protocol.ErrConflict)
		}
	}
	return nil
}

func (s *Service) DeleteGroup(ctx context.Context, user protocol.User, id string) error {
	g, err := s.st.ProjectGroupByID(ctx, id)
	if err != nil {
		return err
	}
	if g.OwnerUserID != user.ID {
		return protocol.ErrNotFound
	}
	return s.st.DeleteProjectGroup(ctx, id)
}

func (s *Service) ArchiveGroup(ctx context.Context, user protocol.User, id string) (protocol.ProjectGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.st.ProjectGroupByID(ctx, id)
	if err != nil {
		return g, err
	}
	if g.OwnerUserID != user.ID {
		return protocol.ProjectGroup{}, protocol.ErrNotFound
	}
	if g.ActiveRequirementID != "" {
		return g, fmt.Errorf("%w: project group has an active requirement", protocol.ErrConflict)
	}
	if g.Status == protocol.ProjectGroupStatusArchived {
		return g, nil
	}
	old := g.Version
	g.Status = protocol.ProjectGroupStatusArchived
	g.Version++
	g.UpdatedAt = s.now()
	if err := s.st.SaveProjectGroup(ctx, g, old); err != nil {
		return g, err
	}
	return g, nil
}

func (s *Service) loadOwnedRequirement(ctx context.Context, userID, id string) (protocol.ProjectRequirement, protocol.ProjectGroup, error) {
	req, err := s.st.ProjectRequirementByID(ctx, id)
	if err != nil {
		return req, protocol.ProjectGroup{}, err
	}
	if req.OwnerUserID != userID {
		return protocol.ProjectRequirement{}, protocol.ProjectGroup{}, protocol.ErrNotFound
	}
	group, err := s.st.ProjectGroupByID(ctx, req.GroupID)
	if err != nil {
		return req, group, err
	}
	return req, group, nil
}

func (s *Service) ensureProjectSession(ctx context.Context, userID, agentID, existingID, title string) (string, error) {
	now := s.now()
	if existingID != "" {
		sess, err := s.st.SessionByID(ctx, existingID)
		if err != nil {
			return "", err
		}
		if sess.UserID != userID || sess.AgentID != agentID || sess.Status != protocol.SessionActive {
			return "", fmt.Errorf("%w: project session %q is not usable", protocol.ErrConflict, existingID)
		}
		linked, err := s.st.ProjectSession(ctx, existingID)
		if err != nil {
			return "", err
		}
		if !linked {
			return "", fmt.Errorf("%w: project session %q is not linked", protocol.ErrConflict, existingID)
		}
		return existingID, nil
	}
	id := protocol.NewID("ps")
	sess := protocol.Session{ID: id, AgentID: agentID, UserID: userID, Status: protocol.SessionActive, Title: truncateRunes(title, 120), CreatedAt: now, UpdatedAt: now}
	if err := store.CreateScopedSession(ctx, s.st, sess); err != nil {
		return "", err
	}
	return id, nil
}

func (s *Service) linkSession(ctx context.Context, sessionID, requirementID string) error {
	return s.st.LinkProjectSession(ctx, sessionID, requirementID)
}

// startTurnLocked starts one project turn. Caller holds s.mu.
func (s *Service) startTurnLocked(ctx context.Context, req chatrunner.Request, requirementID, taskID, key string, cb func(turnOutcome)) (startedTurn, error) {
	req.Project = true
	if busy := s.agentBusy[req.Agent.ID]; busy != "" {
		return startedTurn{}, fmt.Errorf("%w: agent %q is busy with %s", protocol.ErrBusy, req.Agent.Name, busy)
	}
	if s.opts.AllowTurn != nil && !s.opts.AllowTurn(req.User.ID) {
		return startedTurn{}, protocol.ErrRateLimited
	}
	turn, err := s.start(ctx, req)
	if err != nil {
		return startedTurn{}, err
	}
	if turn.turnID == "" {
		turn.turnID = protocol.NewID("tn")
	}
	live := &liveTurn{turn: turn, requirementID: requirementID, taskID: taskID}
	s.live[key] = live
	s.agentBusy[req.Agent.ID] = key
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		outcome := s.collectTurn(requirementID, taskID, turn)
		s.mu.Lock()
		delete(s.live, key)
		if s.agentBusy[req.Agent.ID] == key {
			delete(s.agentBusy, req.Agent.ID)
		}
		s.mu.Unlock()
		cb(outcome)
	}()
	return turn, nil
}

func (s *Service) collectTurn(requirementID, taskID string, turn startedTurn) turnOutcome {
	var result, text, errText strings.Builder
	after := 0
	lastPersist := s.now()
	eventsSeen := 0
	for {
		ev, ok, err := turn.Recv(context.Background(), after)
		if err != nil {
			if errText.Len() == 0 {
				errText.WriteString(err.Error())
			}
			break
		}
		if !ok {
			break
		}
		after++
		eventsSeen++
		switch ev.Type {
		case protocol.EventResult:
			result.Reset()
			result.WriteString(ev.Text)
		case protocol.EventText:
			text.WriteString(ev.Text)
		case protocol.EventError:
			errText.Reset()
			errText.WriteString(ev.Text)
		}
		if ev.Type == protocol.EventApprovalRequest || ev.Type == protocol.EventApprovalResolved || eventsSeen%16 == 0 || s.now().Sub(lastPersist) >= 2*time.Second {
			s.recordTurnProgress(requirementID, taskID, ev)
			lastPersist = s.now()
		}
	}
	end := turn.Wait()
	out := turnOutcome{Status: end.Status, Error: end.Error, Deliverables: append([]string(nil), end.Artifacts...)}
	if result.Len() > 0 {
		out.Text = result.String()
	} else {
		out.Text = text.String()
	}
	if errText.Len() > 0 {
		out.Error = errText.String()
	}
	return out
}

func (s *Service) recordTurnProgress(requirementID, taskID string, ev protocol.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	req, err := s.st.ProjectRequirementByID(context.Background(), requirementID)
	if err != nil || req.Terminal() {
		return
	}
	now := s.now()
	old := req.Version
	req.Version++
	req.UpdatedAt = now
	req.LastProgressAt = now
	req.ProgressWarningAt = nil
	req.WaitingApproval = ev.Type == protocol.EventApprovalRequest
	if ev.Type == protocol.EventApprovalResolved {
		req.WaitingApproval = false
	}
	if taskID != "" {
		for i := range req.Tasks {
			if req.Tasks[i].ID != taskID {
				continue
			}
			req.Tasks[i].LastProgressAt = now
			req.Tasks[i].ProgressWarningAt = nil
			if ev.Type == protocol.EventApprovalRequest {
				req.Tasks[i].WaitingApproval = true
			} else if ev.Type == protocol.EventApprovalResolved {
				req.Tasks[i].WaitingApproval = false
			}
		}
	}
	if err := s.st.SaveProjectRequirement(context.Background(), req, old); err != nil {
		s.opts.Logger.Warn("project: persist progress failed", "requirement", requirementID, "error", err)
	}
}

func (s *Service) cancelLiveTurnLocked(key string) {
	if live := s.live[key]; live != nil {
		live.turn.Cancel()
	}
}

func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	for _, live := range s.live {
		live.turn.Cancel()
	}
	for _, timer := range s.timers {
		timer.Stop()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

func turnKey(requirementID, taskID string) string {
	if taskID != "" {
		return "task:" + taskID
	}
	return "leader:" + requirementID
}

func hashRequirement(groupID, prompt string) string {
	sum := sha256.Sum256([]byte(groupID + "\x00" + prompt))
	return hex.EncodeToString(sum[:])
}

func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
