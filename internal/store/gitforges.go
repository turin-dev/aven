package store

import (
	"context"
	"database/sql"
	"time"
)

// Git 연결 제공자. 배포의 trigger 이름과 같다.
const (
	GitProviderGitLab  = "gitlab"
	GitProviderGitea   = "gitea"
	GitProviderForgejo = "forgejo"
)

// ValidGitProvider는 지원하는 Git 연결 제공자인지다.
func ValidGitProvider(p string) bool {
	return p == GitProviderGitLab || p == GitProviderGitea || p == GitProviderForgejo
}

// GitConnection은 프로젝트가 GitLab·Gitea·Forgejo 인스턴스 하나에서 push 웹훅을 받는 연결이다.
// 비밀은 마스터 키로 암호화해 저장하고, 만들거나 교체할 때만 API로 내보낸다.
type GitConnection struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Provider  string    `json:"provider"`
	BaseURL   string    `json:"base_url"` // 정규화된 인스턴스 주소(포트·하위 경로 포함)
	SSHHost   string    `json:"ssh_host"` // SSH 주소의 host[:port]가 BaseURL과 다를 때만
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	RotatedAt time.Time `json:"rotated_at"`
	// LastDelivery는 마지막으로 받은 요청의 처리 결과다(대시보드의 연결 진단용).
	LastDeliveryAt *time.Time `json:"last_delivery_at"`
	LastDelivery   string     `json:"last_delivery"`
	secret         string
}

// DeployHook은 서비스 인스턴스(서비스×환경)의 배포 웹훅이다. 비밀 URL의 토큰은 SHA-256 해시만 저장한다.
type DeployHook struct {
	InstanceID string     `json:"service_instance_id"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	RotatedAt  time.Time  `json:"rotated_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// gitDeliveryKeep은 중복 확인용 전달 기록을 남겨 두는 기간이다.
const gitDeliveryKeep = 30 * 24 * time.Hour

// migrateGitForges는 GitLab·Gitea·Forgejo 연결, 중복 전달 기록, 배포 웹훅 테이블이다.
func migrateGitForges(ctx context.Context, tx *Store) error {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS git_connections (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
			provider TEXT NOT NULL,
			base_url TEXT NOT NULL,
			ssh_host TEXT NOT NULL DEFAULT '',
			secret TEXT NOT NULL,
			created_by TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			rotated_at TEXT NOT NULL,
			last_delivery_at TEXT,
			last_delivery TEXT NOT NULL DEFAULT '',
			UNIQUE (project_id, provider, base_url)
		)`,
		`CREATE TABLE IF NOT EXISTS git_webhook_deliveries (
			connection_id TEXT NOT NULL REFERENCES git_connections(id) ON DELETE CASCADE,
			delivery_key TEXT NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY (connection_id, delivery_key)
		) WITHOUT ROWID`,
		`CREATE TABLE IF NOT EXISTS deploy_hooks (
			instance_id TEXT PRIMARY KEY REFERENCES instances(id) ON DELETE CASCADE,
			token_hash TEXT NOT NULL UNIQUE,
			created_by TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			rotated_at TEXT NOT NULL,
			last_used_at TEXT
		)`,
	} {
		if _, err := tx.q.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// insertedOne은 ON CONFLICT DO NOTHING으로 넣은 행이 이미 있었으면 ErrConflict다.
func insertedOne(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrConflict
	}
	return err
}

// ---- Git 연결 ----

const gitConnectionCols = `id, project_id, provider, base_url, ssh_host, secret, created_by, created_at, rotated_at, last_delivery_at, last_delivery`

func scanGitConnection(r scanner) (*GitConnection, error) {
	var c GitConnection
	var created, rotated string
	var last sql.NullString
	if err := r.Scan(&c.ID, &c.ProjectID, &c.Provider, &c.BaseURL, &c.SSHHost, &c.secret, &c.CreatedBy, &created, &rotated, &last, &c.LastDelivery); err != nil {
		return nil, notFound(err)
	}
	c.CreatedAt, c.RotatedAt, c.LastDeliveryAt = parseTS(created), parseTS(rotated), parseNullTS(last)
	return &c, nil
}

// CreateGitConnection은 연결을 만든다. 같은 프로젝트에 같은 제공자·주소의 연결이 있으면 ErrConflict.
func (s *Store) CreateGitConnection(ctx context.Context, c *GitConnection, secret string) error {
	now := time.Now().UTC()
	c.ID, c.CreatedAt, c.RotatedAt, c.secret = NewID("gcn"), now, now, s.Seal(secret)
	return insertedOne(s.q.ExecContext(ctx, `INSERT INTO git_connections (id, project_id, provider, base_url, ssh_host, secret, created_by, created_at, rotated_at)
		VALUES (?,?,?,?,?,?,?,?,?) ON CONFLICT(project_id, provider, base_url) DO NOTHING`,
		c.ID, c.ProjectID, c.Provider, c.BaseURL, c.SSHHost, c.secret, c.CreatedBy, ts(now), ts(now)))
}

func (s *Store) GetGitConnection(ctx context.Context, id string) (*GitConnection, error) {
	return scanGitConnection(s.q.QueryRowContext(ctx, `SELECT `+gitConnectionCols+` FROM git_connections WHERE id=?`, id))
}

func (s *Store) ListGitConnections(ctx context.Context, projectID string) ([]*GitConnection, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT `+gitConnectionCols+` FROM git_connections WHERE project_id=? ORDER BY created_at, id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*GitConnection{}
	for rows.Next() {
		c, err := scanGitConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GitConnectionSecret은 웹훅 비밀을 복호화한다. 서명 확인에만 쓴다.
func (s *Store) GitConnectionSecret(c *GitConnection) (string, error) { return s.Unseal(c.secret) }

// RotateGitConnectionSecret은 비밀을 바꾼다. 이전 비밀로 서명한 요청은 바로 거부된다.
func (s *Store) RotateGitConnectionSecret(ctx context.Context, id, secret string) error {
	return affected(s.q.ExecContext(ctx, `UPDATE git_connections SET secret=?, rotated_at=? WHERE id=?`, s.Seal(secret), ts(time.Now().UTC()), id))
}

func (s *Store) DeleteGitConnection(ctx context.Context, id string) error {
	return affected(s.q.ExecContext(ctx, `DELETE FROM git_connections WHERE id=?`, id))
}

// SetGitConnectionDelivery는 마지막 요청의 처리 결과를 남긴다.
func (s *Store) SetGitConnectionDelivery(ctx context.Context, id, result string) error {
	return affected(s.q.ExecContext(ctx, `UPDATE git_connections SET last_delivery_at=?, last_delivery=? WHERE id=?`, ts(time.Now().UTC()), result, id))
}

// ClaimGitDelivery는 전달 key를 처음 보면 기록하고 true, 이미 처리했거나 처리 중이면 false다(동시에 와도 하나만 이긴다).
func (s *Store) ClaimGitDelivery(ctx context.Context, connectionID, key string) (bool, error) {
	now := time.Now().UTC()
	if _, err := s.q.ExecContext(ctx, `DELETE FROM git_webhook_deliveries WHERE connection_id=? AND created_at<?`, connectionID, ts(now.Add(-gitDeliveryKeep))); err != nil {
		return false, err
	}
	res, err := s.q.ExecContext(ctx, `INSERT INTO git_webhook_deliveries (connection_id, delivery_key, created_at) VALUES (?,?,?)
		ON CONFLICT(connection_id, delivery_key) DO NOTHING`, connectionID, key, ts(now))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// ReleaseGitDelivery는 배포를 하나도 만들지 못한 전달의 기록을 지워, 원인을 고친 뒤 다시 보낼 수 있게 한다.
func (s *Store) ReleaseGitDelivery(ctx context.Context, connectionID, key string) error {
	_, err := s.q.ExecContext(ctx, `DELETE FROM git_webhook_deliveries WHERE connection_id=? AND delivery_key=?`, connectionID, key)
	return err
}

// ---- 배포 웹훅 ----

const deployHookCols = `instance_id, created_by, created_at, rotated_at, last_used_at`

func scanDeployHook(r scanner) (*DeployHook, error) {
	var h DeployHook
	var created, rotated string
	var used sql.NullString
	if err := r.Scan(&h.InstanceID, &h.CreatedBy, &created, &rotated, &used); err != nil {
		return nil, notFound(err)
	}
	h.CreatedAt, h.RotatedAt, h.LastUsedAt = parseTS(created), parseTS(rotated), parseNullTS(used)
	return &h, nil
}

// CreateDeployHook은 인스턴스의 배포 웹훅을 만든다. 이미 있으면 ErrConflict.
func (s *Store) CreateDeployHook(ctx context.Context, h *DeployHook, tokenHash string) error {
	now := time.Now().UTC()
	h.CreatedAt, h.RotatedAt = now, now
	return insertedOne(s.q.ExecContext(ctx, `INSERT INTO deploy_hooks (instance_id, token_hash, created_by, created_at, rotated_at) VALUES (?,?,?,?,?)
		ON CONFLICT(instance_id) DO NOTHING`, h.InstanceID, tokenHash, h.CreatedBy, ts(now), ts(now)))
}

func (s *Store) GetDeployHook(ctx context.Context, instanceID string) (*DeployHook, error) {
	return scanDeployHook(s.q.QueryRowContext(ctx, `SELECT `+deployHookCols+` FROM deploy_hooks WHERE instance_id=?`, instanceID))
}

func (s *Store) GetDeployHookByHash(ctx context.Context, tokenHash string) (*DeployHook, error) {
	return scanDeployHook(s.q.QueryRowContext(ctx, `SELECT `+deployHookCols+` FROM deploy_hooks WHERE token_hash=?`, tokenHash))
}

// RotateDeployHook은 토큰을 바꾼다. 이전 URL은 바로 쓸 수 없다.
func (s *Store) RotateDeployHook(ctx context.Context, instanceID, tokenHash string) error {
	return affected(s.q.ExecContext(ctx, `UPDATE deploy_hooks SET token_hash=?, rotated_at=? WHERE instance_id=?`, tokenHash, ts(time.Now().UTC()), instanceID))
}

func (s *Store) TouchDeployHook(ctx context.Context, instanceID string) error {
	return affected(s.q.ExecContext(ctx, `UPDATE deploy_hooks SET last_used_at=? WHERE instance_id=?`, ts(time.Now().UTC()), instanceID))
}

func (s *Store) DeleteDeployHook(ctx context.Context, instanceID string) error {
	return affected(s.q.ExecContext(ctx, `DELETE FROM deploy_hooks WHERE instance_id=?`, instanceID))
}
