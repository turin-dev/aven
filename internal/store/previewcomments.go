package store

import (
	"context"
	"database/sql"
	"time"
)

// PreviewComment는 PR 미리보기 환경의 상태를 알리는 GitHub PR 댓글 하나의 기록이다(internal/prcomment).
// 환경이나 프로젝트가 지워진 뒤에도 댓글을 마지막 상태로 고쳐야 하므로 외래 키로 묶지 않는다.
// 같은 PR이 다시 열리면 같은 행(같은 댓글)을 이어서 쓴다.
type PreviewComment struct {
	ProjectID string
	Repo      string // 정규화된 주소(environments.pr_repo와 같다: github.com/owner/repo)
	PRNumber  int
	// GitHubUserID는 프로젝트를 지울 때 옮겨 적은 프로젝트의 GitHub 사용자다(프로젝트가 있으면 비어 있다).
	GitHubUserID string
	CommentID    int64 // 0이면 아직 댓글이 없다
	// Marker는 댓글 본문에 숨겨 두는 임의 값이다. 만들기 요청의 응답을 받지 못했을 때 댓글을 다시 찾는 데 쓴다.
	Marker string
	// CreateStartedAt은 결과를 모르는 만들기 요청을 보낸 시각이다(응답을 받으면 nil).
	CreateStartedAt *time.Time
	BodyHash        string // 마지막으로 올린 내용의 해시
	Closed          bool   // 마지막 상태(환경 삭제, 설정 끔)까지 올렸다
	Failures        int    // 연속 실패 횟수
	LastError       string // 마지막 실패(성공하면 빈 값). 같은 실패를 활동에 거듭 남기지 않는 데 쓴다
	RetryAt         *time.Time
}

func migratePreviewComments(ctx context.Context, tx *Store) error {
	_, err := tx.q.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS preview_comments (
		project_id TEXT NOT NULL,
		repo TEXT NOT NULL,
		pr_number INTEGER NOT NULL,
		github_user_id TEXT NOT NULL DEFAULT '',
		comment_id INTEGER NOT NULL DEFAULT 0,
		marker TEXT NOT NULL DEFAULT '',
		create_started_at TEXT,
		body_hash TEXT NOT NULL DEFAULT '',
		closed INTEGER NOT NULL DEFAULT 0,
		failures INTEGER NOT NULL DEFAULT 0,
		last_error TEXT NOT NULL DEFAULT '',
		retry_at TEXT,
		PRIMARY KEY (project_id, repo, pr_number)
	)`)
	return err
}

const previewCommentCols = `project_id, repo, pr_number, github_user_id, comment_id, marker, create_started_at, body_hash, closed, failures, last_error, retry_at`

func scanPreviewComment(r scanner) (*PreviewComment, error) {
	var c PreviewComment
	var started, retry sql.NullString
	if err := r.Scan(&c.ProjectID, &c.Repo, &c.PRNumber, &c.GitHubUserID, &c.CommentID, &c.Marker, &started, &c.BodyHash, &c.Closed, &c.Failures, &c.LastError, &retry); err != nil {
		return nil, notFound(err)
	}
	c.CreateStartedAt, c.RetryAt = parseNullTS(started), parseNullTS(retry)
	return &c, nil
}

// GetPreviewComment는 프로젝트의 PR 댓글 기록이다(없으면 ErrNotFound).
func (s *Store) GetPreviewComment(ctx context.Context, projectID, repo string, number int) (*PreviewComment, error) {
	return scanPreviewComment(s.q.QueryRowContext(ctx, `SELECT `+previewCommentCols+` FROM preview_comments WHERE project_id=? AND repo=? AND pr_number=?`,
		projectID, repo, number))
}

// ListOpenPreviewComments는 아직 마지막 상태를 올리지 않은 댓글 기록이다.
func (s *Store) ListOpenPreviewComments(ctx context.Context) ([]*PreviewComment, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT `+previewCommentCols+` FROM preview_comments WHERE closed=0 ORDER BY project_id, repo, pr_number`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*PreviewComment{}
	for rows.Next() {
		c, err := scanPreviewComment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SavePreviewComment는 댓글 기록을 만들거나 바꾼다. github_user_id는 바꾸지 않는다(ReleasePreviewComments만 쓴다).
func (s *Store) SavePreviewComment(ctx context.Context, c *PreviewComment) error {
	_, err := s.q.ExecContext(ctx, `INSERT INTO preview_comments (`+previewCommentCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(project_id, repo, pr_number) DO UPDATE SET comment_id=excluded.comment_id, marker=excluded.marker,
			create_started_at=excluded.create_started_at, body_hash=excluded.body_hash, closed=excluded.closed,
			failures=excluded.failures, last_error=excluded.last_error, retry_at=excluded.retry_at`,
		c.ProjectID, c.Repo, c.PRNumber, c.GitHubUserID, c.CommentID, c.Marker, nullTS(c.CreateStartedAt), c.BodyHash, c.Closed, c.Failures, c.LastError, nullTS(c.RetryAt))
	return err
}

func (s *Store) DeletePreviewComment(ctx context.Context, projectID, repo string, number int) error {
	_, err := s.q.ExecContext(ctx, `DELETE FROM preview_comments WHERE project_id=? AND repo=? AND pr_number=?`, projectID, repo, number)
	return err
}

// RetryPreviewComments는 실패로 미뤄 둔 프로젝트의 댓글을 바로 다시 시도하게 한다(설정이나 GitHub 연결을 바꿨을 때).
func (s *Store) RetryPreviewComments(ctx context.Context, projectID string) error {
	_, err := s.q.ExecContext(ctx, `UPDATE preview_comments SET failures=0, last_error='', retry_at=NULL WHERE project_id=?`, projectID)
	return err
}

// ReleasePreviewComments는 지운 프로젝트의 댓글 기록을 정리한다. 끝난 댓글은 지우고, 남은 댓글은 마지막 상태를 올릴 때
// 쓸 GitHub 사용자(프로젝트에 지정돼 있던 연결)를 적어 둔다.
func (s *Store) ReleasePreviewComments(ctx context.Context, projectID, githubUserID string) error {
	return s.Tx(ctx, func(tx *Store) error {
		if _, err := tx.q.ExecContext(ctx, `DELETE FROM preview_comments WHERE project_id=? AND closed=1`, projectID); err != nil {
			return err
		}
		_, err := tx.q.ExecContext(ctx, `UPDATE preview_comments SET github_user_id=?, failures=0, last_error='', retry_at=NULL WHERE project_id=?`, githubUserID, projectID)
		return err
	})
}
