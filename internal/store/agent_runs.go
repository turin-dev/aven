package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

type AgentRun struct {
	ID       string `json:"id"`
	ThreadID string `json:"thread_id"`
	Status   string `json:"status"`
	Pending  string `json:"-"`
	Response string `json:"response,omitempty"`
	Error    string `json:"error,omitempty"`
	Round    int    `json:"round"`
	Revision int64  `json:"revision"`
	Cursor   int64  `json:"cursor"`
}

type AgentRunEvent struct {
	Seq  int64
	Kind string
	Data string // Encoded JSON.
}

// AgentRunEventPageSize is the maximum number of events in a single replay page.
const AgentRunEventPageSize = 100

const activeAgentRunSQL = `status IN ('running','requires_action')`

func (s *Store) CreateAgentRun(ctx context.Context, userID string, run *AgentRun) error {
	created := *run
	if created.ID == "" {
		created.ID = NewID("run")
	}
	if created.Status == "" {
		created.Status = "running"
	}
	created.Revision, created.Cursor = 0, 0
	err := affected(s.q.ExecContext(ctx, `INSERT INTO agent_runs (id,thread_id,status,pending,response,error,round)
		SELECT ?,id,?,?,?,?,? FROM agent_threads WHERE id=? AND user_id=?`,
		created.ID, created.Status, s.sealVars(created.Pending), s.sealVars(created.Response), created.Error, created.Round, created.ThreadID, userID))
	if err == nil {
		*run = created
	}
	return err
}

const selectAgentRun = `SELECT r.id,r.thread_id,r.status,r.pending,r.response,r.error,r.round,r.revision,r.cursor
	FROM agent_runs r JOIN agent_threads t ON t.id=r.thread_id WHERE t.user_id=?`

func (s *Store) scanAgentRun(row scanner) (*AgentRun, error) {
	var r AgentRun
	if err := row.Scan(&r.ID, &r.ThreadID, &r.Status, &r.Pending, &r.Response, &r.Error, &r.Round, &r.Revision, &r.Cursor); err != nil {
		return nil, notFound(err)
	}
	var err error
	if r.Pending, err = s.openVars("pending action of agent run "+r.ID, r.Pending); err != nil {
		return nil, err
	}
	if r.Response, err = s.openVars("response of agent run "+r.ID, r.Response); err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) GetAgentRun(ctx context.Context, userID, id string) (*AgentRun, error) {
	return s.GetAgentRunForToken(ctx, userID, id, "")
}

// GetAgentRunForToken also checks the credential that owns the thread when a scoped token is used.
func (s *Store) GetAgentRunForToken(ctx context.Context, userID, id, tokenID string) (*AgentRun, error) {
	return s.scanAgentRun(s.q.QueryRowContext(ctx, selectAgentRun+` AND r.id=? AND (?='' OR t.token_id=?)`, userID, id, tokenID, tokenID))
}

func (s *Store) ActiveAgentRun(ctx context.Context, userID, threadID string) (*AgentRun, error) {
	return s.scanAgentRun(s.q.QueryRowContext(ctx, selectAgentRun+` AND t.id=? AND `+activeAgentRunSQL, userID, threadID))
}

// LatestAgentRun returns the last run created for the thread, including terminal runs.
func (s *Store) LatestAgentRun(ctx context.Context, userID, threadID string) (*AgentRun, error) {
	return s.scanAgentRun(s.q.QueryRowContext(ctx, selectAgentRun+` AND t.id=? ORDER BY r.created_seq DESC LIMIT 1`, userID, threadID))
}

// An API transaction can handle a failed run write and continue. Roll back both the
// state and the journal in that case, even when the enclosing transaction commits.
func (s *Store) agentRunWrite(ctx context.Context, write func(*Store) error) (err error) {
	if _, nested := s.q.(*sql.Tx); !nested {
		return s.Tx(ctx, write)
	}
	if _, err := s.q.ExecContext(ctx, `SAVEPOINT agent_run_write`); err != nil {
		return err
	}
	released := false
	defer func() {
		if !released {
			_, undoErr := s.q.ExecContext(context.WithoutCancel(ctx), `ROLLBACK TO agent_run_write; RELEASE agent_run_write`)
			if undoErr != nil {
				err = errors.Join(err, undoErr)
			}
		}
	}()
	if err := write(s); err != nil {
		return err
	}
	_, err = s.q.ExecContext(ctx, `RELEASE agent_run_write`)
	released = err == nil
	return err
}

// UpdateAgentRun compares the caller's revision and assigns event sequences from the stored cursor.
func (s *Store) UpdateAgentRun(ctx context.Context, userID string, run *AgentRun, events ...AgentRunEvent) error {
	const ownedRun = `id=? AND thread_id=(SELECT id FROM agent_threads WHERE id=? AND user_id=?)`
	var revision, cursor int64
	err := s.agentRunWrite(ctx, func(tx *Store) error {
		err := tx.q.QueryRowContext(ctx, `UPDATE agent_runs SET status=?,pending=?,response=?,error=?,round=?,
			revision=revision+1,cursor=cursor+? WHERE `+ownedRun+` AND revision=? RETURNING revision,cursor`,
			run.Status, tx.sealVars(run.Pending), tx.sealVars(run.Response), run.Error, run.Round, len(events), run.ID, run.ThreadID, userID, run.Revision).Scan(&revision, &cursor)
		if errors.Is(err, sql.ErrNoRows) {
			var one int
			if err := tx.q.QueryRowContext(ctx, `SELECT 1 FROM agent_runs WHERE `+ownedRun, run.ID, run.ThreadID, userID).Scan(&one); err != nil {
				return notFound(err)
			}
			return ErrConflict
		}
		if err != nil {
			return conflict(err)
		}
		seq := cursor - int64(len(events))
		for _, event := range events {
			if !json.Valid([]byte(event.Data)) {
				return errors.New("agent run event data must be valid JSON")
			}
			seq++
			if _, err := tx.q.ExecContext(ctx, `INSERT INTO agent_run_events (run_id,seq,kind,data) VALUES (?,?,?,?)`,
				run.ID, seq, event.Kind, tx.sealVars(event.Data)); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		run.Revision, run.Cursor = revision, cursor
	}
	return err
}

// AgentRunEvents returns one page of events strictly after the supplied sequence number.
func (s *Store) AgentRunEvents(ctx context.Context, userID, id string, after int64) ([]AgentRunEvent, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT coalesce(e.seq,0),coalesce(e.kind,''),coalesce(e.data,'')
		FROM agent_runs r JOIN agent_threads t ON t.id=r.thread_id
		LEFT JOIN agent_run_events e ON e.run_id=r.id AND e.seq>?
		WHERE t.user_id=? AND r.id=? ORDER BY e.seq LIMIT ?`, after, userID, id, AgentRunEventPageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []AgentRunEvent
	for rows.Next() {
		var event AgentRunEvent
		if err := rows.Scan(&event.Seq, &event.Kind, &event.Data); err != nil {
			return nil, err
		}
		if event.Seq == 0 { // The owned run exists and the LEFT JOIN found an empty page.
			return []AgentRunEvent{}, nil
		}
		if event.Data, err = s.openVars("event of agent run "+id, event.Data); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(events) == 0 {
		return nil, ErrNotFound
	}
	return events, nil
}

// InterruptAgentRuns records interrupted work at server startup, before workers accept new runs.
func (s *Store) InterruptAgentRuns(ctx context.Context) error {
	const message = "The server restarted during this run. Any external effects of actions already started are unknown."
	return s.agentRunWrite(ctx, func(tx *Store) error {
		_, err := tx.q.ExecContext(ctx, `INSERT INTO agent_run_events (run_id,seq,kind,data)
			SELECT id,cursor+1,'error',? FROM agent_runs WHERE status='running'`, tx.sealVars(jsonStr(map[string]string{"message": message})))
		if err != nil {
			return err
		}
		_, err = tx.q.ExecContext(ctx, `UPDATE agent_runs SET status='failed',error=?,revision=revision+1,cursor=cursor+1
			WHERE status='running'`, message)
		return err
	})
}
