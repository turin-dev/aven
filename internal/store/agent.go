package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

type AgentModelSettings struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	APIKey   string `json:"api_key"`
}

// AgentModelSettings returns the workspace model configuration with its key decrypted for server use.
func (s *Store) AgentModelSettings(ctx context.Context) (AgentModelSettings, error) {
	raw, err := s.GetSetting(ctx, "agent_model")
	if errors.Is(err, ErrNotFound) {
		return AgentModelSettings{}, nil
	}
	if err != nil {
		return AgentModelSettings{}, err
	}
	var cfg AgentModelSettings
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return AgentModelSettings{}, err
	}
	cfg.APIKey, err = s.Unseal(cfg.APIKey)
	return cfg, err
}

func (s *Store) SetAgentModelSettings(ctx context.Context, cfg AgentModelSettings) error {
	cfg.APIKey = s.Seal(cfg.APIKey)
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, "agent_model", string(b))
}

type AgentThread struct {
	ID        string    `json:"id"`
	UserID    string    `json:"-"`
	TokenID   string    `json:"-"`
	ProjectID string    `json:"project_id,omitempty"`
	Title     string    `json:"title"`
	Messages  string    `json:"-"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (s *Store) CreateAgentThread(ctx context.Context, t *AgentThread) error {
	if t.ID == "" {
		t.ID = NewID("agt")
	}
	now := time.Now().UTC()
	if t.CreatedAt.IsZero() {
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	if t.Messages == "" {
		t.Messages = "[]"
	}
	_, err := s.q.ExecContext(ctx, `INSERT INTO agent_threads (`+agentThreadCols+`) VALUES (?,?,?,?,?,?,?,?)`,
		t.ID, t.UserID, t.TokenID, t.ProjectID, t.Title, s.sealVars(t.Messages), ts(t.CreatedAt), ts(t.UpdatedAt))
	return conflict(err)
}

func (s *Store) scanAgentThread(row scanner) (*AgentThread, error) {
	var t AgentThread
	var created, updated string
	if err := row.Scan(&t.ID, &t.UserID, &t.TokenID, &t.ProjectID, &t.Title, &t.Messages, &created, &updated); err != nil {
		return nil, notFound(err)
	}
	var err error
	if t.Messages, err = s.openVars("messages of agent thread "+t.ID, t.Messages); err != nil {
		return nil, err
	}
	t.CreatedAt, t.UpdatedAt = parseTS(created), parseTS(updated)
	return &t, nil
}

const agentThreadCols = `id,user_id,token_id,project_id,title,messages,created_at,updated_at`

func (s *Store) GetAgentThread(ctx context.Context, userID, id string) (*AgentThread, error) {
	return s.scanAgentThread(s.q.QueryRowContext(ctx, `SELECT `+agentThreadCols+` FROM agent_threads WHERE user_id=? AND id=?`, userID, id))
}

// ListAgentThreads returns the user's newest threads matching the supplied project and token filters.
func (s *Store) ListAgentThreads(ctx context.Context, userID string, limit int, projectID, tokenID string) ([]*AgentThread, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	q := `SELECT ` + agentThreadCols + ` FROM agent_threads WHERE user_id=?`
	args := []any{userID}
	if projectID != "" {
		q += ` AND project_id=?`
		args = append(args, projectID)
	}
	if tokenID != "" {
		q += ` AND token_id=?`
		args = append(args, tokenID)
	}
	rows, err := s.q.QueryContext(ctx, q+` ORDER BY updated_at DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AgentThread{}
	for rows.Next() {
		t, err := s.scanAgentThread(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) SaveAgentThread(ctx context.Context, t *AgentThread) error {
	t.UpdatedAt = time.Now().UTC()
	return affected(s.q.ExecContext(ctx, `UPDATE agent_threads SET project_id=?,title=?,messages=?,updated_at=? WHERE id=? AND user_id=?`,
		t.ProjectID, t.Title, s.sealVars(t.Messages), ts(t.UpdatedAt), t.ID, t.UserID))
}

func (s *Store) DeleteAgentThread(ctx context.Context, userID, id string) error {
	return s.Tx(ctx, func(tx *Store) error {
		var active bool
		err := tx.q.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM agent_runs WHERE thread_id=agent_threads.id AND `+activeAgentRunSQL+`
		) FROM agent_threads WHERE user_id=? AND id=?`, userID, id).Scan(&active)
		if err != nil {
			return notFound(err)
		}
		if active {
			return ErrConflict
		}
		return affected(tx.q.ExecContext(ctx, `DELETE FROM agent_threads WHERE user_id=? AND id=?`, userID, id))
	})
}
