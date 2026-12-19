package discussion

import (
	"context"
	"errors"

	"agentregistry/internal/protocol"
)

// Recover runs once at startup after FailInterruptedTurns, before serving requests.
// It repairs missing event references, but never restarts external model work.
func (s *Service) Recover(ctx context.Context) error {
	ds, err := s.st.ActiveDiscussions(ctx)
	if err != nil {
		return err
	}
	for _, d := range ds {
		for _, e := range d.Executions {
			turnID := e.TurnID
			if turnID == "" {
				rec, err := s.st.IdempotencyByKey(ctx, d.OwnerUserID, e.AgentID, hash("discussion-"+e.ID))
				if err != nil && !errors.Is(err, protocol.ErrNotFound) {
					return err
				}
				if err == nil {
					turnID = rec.TurnID
					if _, err = s.mutate(ctx, d.ID, func(d *protocol.Discussion) ([]protocol.DiscussionEvent, error) {
						v := execution(d, e.ID)
						v.TurnID = rec.TurnID
						v.SessionID = rec.SessionID
						return event("execution_recovered"), nil
					}); err != nil {
						return err
					}
				}
			}
			if turnID == "" {
				continue
			}
			after := e.LastTurnSeq
			for {
				events, err := s.st.ListTurnEvents(ctx, turnID, after, 500)
				if err != nil {
					return err
				}
				if len(events) == 0 {
					break
				}
				batch := make([]protocol.Event, 0, len(events))
				for _, ev := range events {
					batch = append(batch, ev.Event())
				}
				if err = s.bridgeBatch(ctx, d.ID, e.ID, batch); err != nil {
					return err
				}
				after = events[len(events)-1].Seq
			}
			// A durable successful Turn must never become an apparent failed attempt
			// merely because the coordinator crashed before publishing its final state.
			turn, loadErr := s.st.TurnByID(ctx, turnID)
			if loadErr != nil {
				return loadErr
			}
			if turn.Status == protocol.TurnDone {
				_, err = s.mutate(ctx, d.ID, func(current *protocol.Discussion) ([]protocol.DiscussionEvent, error) {
					child := execution(current, e.ID)
					if child.Status == "succeeded" {
						return nil, nil // final state and event were already published
					}
					if child.Output != "" {
						child.Status = "succeeded"
						child.Error = ""
					} else {
						child.Status = "failed"
						child.Error = "Agent 未返回可见回答"
					}
					return []protocol.DiscussionEvent{{Type: "execution_finished", ExecutionID: child.ID, AgentID: child.AgentID, TurnID: turnID}}, nil
				})
				if err != nil {
					return err
				}
			}
		}
		_, err = s.mutate(ctx, d.ID, func(d *protocol.Discussion) ([]protocol.DiscussionEvent, error) {
			d.Status = "interrupted"
			// A completed summary is a usable result even when publishSummary did not run.
			for i := len(d.Executions) - 1; i >= 0; i-- {
				child := d.Executions[i]
				if child.Kind == "summary" && child.Revision == d.ActiveRevision && child.Status == "succeeded" {
					if r := activeRevision(d); r != nil {
						r.Summary = child.Output
						r.SummaryTurnID = child.TurnID
					}
					d.Status = "completed"
					if len(limitations(*d)) > 0 {
						d.Status = "partial"
					}
					break
				}
			}
			for i := range d.Executions {
				if protocol.ExecutionActive(d.Executions[i].Status) {
					d.Executions[i].Status = "interrupted"
					d.Executions[i].Error = "Hub 重启，未自动重新执行"
				}
			}
			if r := activeRevision(d); r != nil {
				r.Status = d.Status
				r.Limitations = limitations(*d)
				if d.Status == "interrupted" {
					r.Limitations = append(r.Limitations, "Hub 重启，历史已恢复；任务不会自动重新执行。")
				}
			}
			return event("discussion_finished"), nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
