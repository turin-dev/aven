package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/turin-dev/aven/internal/store"
)

// Older dashboard and CLI builds attach to the same run journal through a POST.
func (s *Server) agentChat(w http.ResponseWriter, r *http.Request) {
	var in agentChatRequest
	if !decode(w, r, &in) {
		return
	}
	model, ok := s.agentModel(w, r)
	if !ok {
		return
	}
	row, err := s.startAgentRun(r.Context(), principalFrom(r), model, in)
	if err != nil {
		s.agentError(w, err)
		return
	}
	s.legacyAgentStream(w, r, row)
}

func (s *Server) confirmAgentAction(w http.ResponseWriter, r *http.Request) {
	in, ok := readDecision(w, r)
	if !ok {
		return
	}
	if in.ThreadID == "" {
		writeErr(w, 400, "thread_id is required")
		return
	}
	model, ok := s.agentModel(w, r)
	if !ok {
		return
	}
	p := principalFrom(r)
	row, err := s.Store.ActiveAgentRun(r.Context(), p.User.ID, in.ThreadID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	row, err = s.decideAgentRun(r.Context(), p, model, row.ID, in.CallID, *in.Approve)
	if errors.Is(err, store.ErrConflict) {
		err = store.ErrNotFound
	}
	if err != nil {
		s.agentError(w, err)
		return
	}
	s.legacyAgentStream(w, r, row)
}

func (s *Server) legacyAgentStream(w http.ResponseWriter, r *http.Request, row *store.AgentRun) {
	stream, ok := newSSE(w)
	if !ok {
		writeErr(w, 500, "streaming unsupported")
		return
	}
	stream.sendJSON("thread", map[string]string{"thread_id": row.ThreadID})
	stream.f.Flush()
	_ = s.followAgentRun(r.Context(), principalFrom(r).User.ID, row.ID, row.Cursor, stream, func(e store.AgentRunEvent) error {
		name := e.Kind
		var data map[string]any
		if err := json.Unmarshal([]byte(e.Data), &data); err != nil {
			return err
		}
		switch name {
		case "message":
			name = "token"
		case "confirmation_required", "done":
			data["thread_id"] = row.ThreadID
		case "cancelled":
			name = "error"
			data["message"] = "run cancelled"
		}
		stream.sendJSON(name, data)
		stream.f.Flush()
		return nil
	})
}
