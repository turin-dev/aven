package store

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
)

func migrateAgentRuns(ctx context.Context, tx *Store) error {
	cols, err := tx.tableColumns(ctx, "agent_threads")
	if err != nil {
		return err
	}
	if !slices.Contains(cols, "token_id") {
		if _, err := tx.q.ExecContext(ctx, `ALTER TABLE agent_threads ADD COLUMN token_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS agent_runs (
			created_seq INTEGER PRIMARY KEY,
			id TEXT NOT NULL UNIQUE,
			thread_id TEXT NOT NULL REFERENCES agent_threads(id) ON DELETE CASCADE,
			status TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running','requires_action','completed','failed','cancelled')),
			pending TEXT NOT NULL DEFAULT '',
			response TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			round INTEGER NOT NULL DEFAULT 0,
			revision INTEGER NOT NULL DEFAULT 0,
			cursor INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS agent_runs_thread_creation ON agent_runs(thread_id,created_seq DESC)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS agent_runs_active_thread ON agent_runs(thread_id) WHERE ` + activeAgentRunSQL,
		`CREATE TABLE IF NOT EXISTS agent_run_events (
			run_id TEXT NOT NULL REFERENCES agent_runs(id) ON DELETE CASCADE,
			seq INTEGER NOT NULL CHECK (seq > 0),
			kind TEXT NOT NULL,
			data TEXT NOT NULL,
			PRIMARY KEY(run_id,seq)
		) WITHOUT ROWID`,
		`CREATE INDEX IF NOT EXISTS agent_threads_user_project_updated ON agent_threads(user_id,project_id,updated_at DESC)`,
	} {
		if _, err := tx.q.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	const hasPending = `pending_call_id<>'' OR pending_action<>''`
	rows, err := tx.q.QueryContext(ctx, `SELECT id,pending_call_id,pending_action FROM agent_threads WHERE `+hasPending)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var threadID, callID, raw string
		if err := rows.Scan(&threadID, &callID, &raw); err != nil {
			return err
		}
		run := AgentRun{ID: NewID("run"), ThreadID: threadID, Status: "requires_action", Pending: raw}
		event, ok := legacyAgentConfirmation(callID, raw)
		if !ok {
			run.Status, run.Pending = "failed", ""
			run.Error = "The pending approval could not be recovered during the upgrade because its stored data was invalid."
			event = AgentRunEvent{Kind: "error", Data: jsonStr(map[string]string{"message": run.Error})}
		}
		_, err := tx.q.ExecContext(ctx, `INSERT INTO agent_runs (id,thread_id,status,pending,error,revision,cursor)
			VALUES (?,?,?,?,?,1,1)`, run.ID, run.ThreadID, run.Status, run.Pending, run.Error)
		if err != nil {
			return err
		}
		if _, err := tx.q.ExecContext(ctx, `INSERT INTO agent_run_events (run_id,seq,kind,data) VALUES (?,1,?,?)`,
			run.ID, event.Kind, event.Data); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = tx.q.ExecContext(ctx, `UPDATE agent_threads SET pending_call_id='',pending_action='' WHERE `+hasPending)
	return err
}

// Decode the v53 pending-call format, including the remaining batch that must be readable on resume.
func legacyAgentConfirmation(callID, raw string) (AgentRunEvent, bool) {
	type toolCall struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	var pending struct {
		Call      toolCall   `json:"call"`
		Remaining []toolCall `json:"remaining"`
		Summary   string     `json:"summary"`
	}
	if err := json.Unmarshal([]byte(raw), &pending); err != nil {
		return AgentRunEvent{}, false
	}
	call := pending.Call
	args := strings.TrimSpace(call.Function.Arguments)
	if strings.TrimSpace(callID) == "" || call.ID != callID || strings.TrimSpace(call.Function.Name) == "" ||
		!strings.HasPrefix(args, "{") {
		return AgentRunEvent{}, false
	}
	seen := map[string]bool{call.ID: true}
	for _, next := range pending.Remaining {
		if strings.TrimSpace(next.ID) == "" || seen[next.ID] || strings.TrimSpace(next.Function.Name) == "" {
			return AgentRunEvent{}, false
		}
		seen[next.ID] = true
	}
	data, err := json.Marshal(map[string]any{"call_id": call.ID, "name": call.Function.Name, "arguments": json.RawMessage(args), "summary": pending.Summary})
	return AgentRunEvent{Kind: "confirmation_required", Data: string(data)}, err == nil
}
