package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/turin-dev/aven/internal/agentchat"
	"github.com/turin-dev/aven/internal/agentrun"
	"github.com/turin-dev/aven/internal/store"
)

type agentRunView struct {
	ID            string             `json:"id"`
	ThreadID      string             `json:"thread_id"`
	Status        string             `json:"status"`
	PendingAction *agentrun.Approval `json:"pending_action,omitempty"`
	Response      string             `json:"response,omitempty"`
	Error         string             `json:"error,omitempty"`
}

func viewRun(row *store.AgentRun) (agentRunView, error) {
	view := agentRunView{ID: row.ID, ThreadID: row.ThreadID, Status: row.Status, Response: row.Response, Error: row.Error}
	if row.Status == agentrun.RequiresAction {
		var p agentrun.Pending
		if err := json.Unmarshal([]byte(row.Pending), &p); err != nil {
			return view, err
		}
		a := p.Approval()
		view.PendingAction = &a
	}
	return view, nil
}

func (s *Server) writeAgentRun(w http.ResponseWriter, code int, row *store.AgentRun, err error) {
	if err != nil {
		s.agentError(w, err)
		return
	}
	view, err := viewRun(row)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, code, view)
}

func (s *Server) createAgentRun(w http.ResponseWriter, r *http.Request) {
	var in agentChatRequest
	if !decode(w, r, &in) {
		return
	}
	cfg, ok := s.agentModel(w, r)
	if !ok {
		return
	}
	row, err := s.startAgentRun(r.Context(), principalFrom(r), cfg, in)
	s.writeAgentRun(w, 201, row, err)
}

func (s *Server) getAgentRun(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r)
	row, err := s.Store.GetAgentRunForToken(r.Context(), p.User.ID, r.PathValue("id"), agentTokenID(p))
	s.writeAgentRun(w, 200, row, err)
}

type agentDecision struct {
	ThreadID string `json:"thread_id"`
	CallID   string `json:"call_id"`
	Approve  *bool  `json:"approve"`
}

func readDecision(w http.ResponseWriter, r *http.Request) (agentDecision, bool) {
	var in agentDecision
	if !decode(w, r, &in) {
		return in, false
	}
	if in.CallID == "" || in.Approve == nil {
		writeErr(w, 400, "call_id and approve are required")
		return in, false
	}
	return in, true
}

func (s *Server) submitAgentDecision(w http.ResponseWriter, r *http.Request) {
	in, ok := readDecision(w, r)
	if !ok {
		return
	}
	cfg, ok := s.agentModel(w, r)
	if !ok {
		return
	}
	row, err := s.decideAgentRun(r.Context(), principalFrom(r), cfg, r.PathValue("id"), in.CallID, *in.Approve)
	if errors.Is(err, store.ErrConflict) {
		writeErr(w, 409, "This call is no longer waiting for a decision.")
		return
	}
	s.writeAgentRun(w, 200, row, err)
}

func (s *Server) cancelAgentRun(w http.ResponseWriter, r *http.Request) {
	row, err := s.stopAgentRun(r.Context(), principalFrom(r), r.PathValue("id"))
	s.writeAgentRun(w, 200, row, err)
}

func (s *Server) streamAgentRun(w http.ResponseWriter, r *http.Request) {
	p, id := principalFrom(r), r.PathValue("id")
	userID := p.User.ID
	row, err := s.Store.GetAgentRunForToken(r.Context(), userID, id, agentTokenID(p))
	if err != nil {
		s.storeErr(w, err)
		return
	}
	cursor := r.URL.Query().Get("after")
	if cursor == "" {
		cursor = r.Header.Get("Last-Event-ID")
	}
	var after int64
	if cursor != "" {
		after, err = strconv.ParseInt(cursor, 10, 64)
	}
	if err != nil || after < 0 || after > row.Cursor {
		writeErr(w, 400, "invalid event cursor")
		return
	}
	stream, ok := newSSE(w)
	if !ok {
		writeErr(w, 500, "streaming unsupported")
		return
	}
	_ = s.followAgentRun(r.Context(), userID, id, after, stream, func(event store.AgentRunEvent) error {
		_, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", event.Seq, event.Kind, event.Data)
		stream.f.Flush()
		return err
	})
}

// The journal is the source of truth for both live and reconnecting subscribers.
// Read the status before the page: a terminal cursor is never observed before its
// events are available. An empty page is EOF only if this run is paused or finished.
func (s *Server) followAgentRun(ctx context.Context, userID, id string, after int64, stream *sse, emit func(store.AgentRunEvent) error) error {
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		changed := s.agentRuns.changes(id)
		row, err := s.Store.GetAgentRun(ctx, userID, id)
		if err != nil {
			return err
		}
		if after < row.Cursor {
			events, err := s.Store.AgentRunEvents(ctx, userID, id, after)
			if err != nil {
				return err
			}
			for _, event := range events {
				if event.Seq > row.Cursor {
					break
				}
				if err := emit(event); err != nil {
					return err
				}
				after = event.Seq
			}
			if after < row.Cursor {
				continue
			}
		}
		if row.Status != agentrun.Running {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		case <-heartbeat.C:
			if _, err := fmt.Fprint(stream.w, ": keep-alive\n\n"); err != nil {
				return err
			}
			stream.f.Flush()
		}
	}
}

type agentThreadItem struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id,omitempty"`
	Title     string `json:"title"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type agentThreadView struct {
	agentThreadItem
	Messages        []agentrun.VisibleMessage `json:"messages"`
	PendingAction   *agentrun.Approval        `json:"pending_action,omitempty"`
	ActiveRunID     string                    `json:"active_run_id,omitempty"`
	ActiveRunCursor int64                     `json:"active_run_cursor"`
	LatestRun       *agentRunView             `json:"latest_run,omitempty"`
}

func agentItem(t *store.AgentThread) agentThreadItem {
	return agentThreadItem{ID: t.ID, ProjectID: t.ProjectID, Title: t.Title, CreatedAt: t.CreatedAt.UTC().Format(agentTimeFmt), UpdatedAt: t.UpdatedAt.UTC().Format(agentTimeFmt)}
}

func (s *Server) listAgentThreads(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r)
	threads, err := s.Store.ListAgentThreads(r.Context(), p.User.ID, 50, r.URL.Query().Get("project_id"), agentTokenID(p))
	if err != nil {
		s.storeErr(w, err)
		return
	}
	out := make([]agentThreadItem, 0, len(threads))
	for _, t := range threads {
		out = append(out, agentItem(t))
	}
	writeJSON(w, 200, out)
}

func (s *Server) getAgentThread(w http.ResponseWriter, r *http.Request) {
	ctx, userID, id := r.Context(), principalFrom(r).User.ID, r.PathValue("id")
	var thread *store.AgentThread
	var row *store.AgentRun
	// The replay cursor and transcript must describe the same checkpoint.
	err := s.Store.Tx(ctx, func(tx *store.Store) error {
		var err error
		thread, err = agentThreadFor(ctx, tx, principalFrom(r), id)
		if err != nil {
			return err
		}
		row, err = tx.LatestAgentRun(ctx, userID, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	})
	if err != nil {
		s.storeErr(w, err)
		return
	}
	var history []agentchat.Message
	if err := json.Unmarshal([]byte(thread.Messages), &history); err != nil {
		s.storeErr(w, err)
		return
	}
	view := agentThreadView{agentThreadItem: agentItem(thread), Messages: agentrun.Visible(history)}
	if row != nil {
		run, err := viewRun(row)
		if err != nil {
			s.storeErr(w, err)
			return
		}
		view.LatestRun = &run
		if row.Status == agentrun.Running || row.Status == agentrun.RequiresAction {
			view.ActiveRunID, view.ActiveRunCursor, view.PendingAction = row.ID, row.Cursor, run.PendingAction
		}
	}
	writeJSON(w, 200, view)
}

func (s *Server) deleteAgentThread(w http.ResponseWriter, r *http.Request) {
	ctx, p, id := r.Context(), principalFrom(r), r.PathValue("id")
	err := s.Store.Tx(ctx, func(tx *store.Store) error {
		if p.Token != nil {
			if _, err := agentThreadFor(ctx, tx, p, id); err != nil {
				return err
			}
		}
		return tx.DeleteAgentThread(ctx, p.User.ID, id)
	})
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, 409, "Finish or cancel the active run before deleting the thread.")
			return
		}
		s.storeErr(w, err)
		return
	}
	w.WriteHeader(204)
}
