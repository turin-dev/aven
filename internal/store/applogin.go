package store

import (
	"context"
	"database/sql"
	"time"
)

// ---------------- 앱 도메인의 aven 로그인(applogin) ----------------
//
// app_login_codes는 대시보드가 앱 호스트로 돌려보내는 일회용 코드, app_login_sessions는 앱 호스트의 로그인 쿠키다.
// 비밀 값은 모두 SHA-256 해시만 저장한다. 둘 다 대시보드 세션에 딸려 있어 로그아웃하거나 세션을 지우면 함께 지워진다.

func migrateAppLogin(ctx context.Context, tx *Store) error {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS app_login_codes (
			code_hash TEXT PRIMARY KEY,
			host TEXT NOT NULL,
			domain TEXT NOT NULL,
			binder_hash TEXT NOT NULL,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
			location TEXT NOT NULL,
			expires_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS app_login_codes_user ON app_login_codes(user_id)`,
		`CREATE INDEX IF NOT EXISTS app_login_codes_session ON app_login_codes(session_id)`,
		`CREATE INDEX IF NOT EXISTS app_login_codes_expires ON app_login_codes(expires_at)`,
		`CREATE TABLE IF NOT EXISTS app_login_sessions (
			token_hash TEXT PRIMARY KEY,
			host TEXT NOT NULL,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			expires_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS app_login_sessions_user ON app_login_sessions(user_id)`,
		`CREATE INDEX IF NOT EXISTS app_login_sessions_session ON app_login_sessions(session_id)`,
		`CREATE INDEX IF NOT EXISTS app_login_sessions_expires ON app_login_sessions(expires_at)`,
	} {
		if _, err := tx.q.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// AppLoginCode는 앱 호스트에서 한 번만 쓸 수 있는 로그인 코드다.
type AppLoginCode struct {
	Host, Domain, BinderHash string
	UserID, SessionID        string
	Location                 string // 로그인 뒤 돌아갈 앱의 전체 주소
	ExpiresAt                time.Time
}

// AppLoginSession은 앱 호스트 하나의 로그인이다.
type AppLoginSession struct {
	Host              string
	UserID, SessionID string
	CreatedAt         time.Time
	ExpiresAt         time.Time
}

// CreateAppLoginCode는 코드를 저장하고 만료된 코드를 지운다.
func (s *Store) CreateAppLoginCode(ctx context.Context, c *AppLoginCode, codeHash string) error {
	if _, err := s.q.ExecContext(ctx, `DELETE FROM app_login_codes WHERE expires_at <= ?`, ts(time.Now())); err != nil {
		return err
	}
	_, err := s.q.ExecContext(ctx, `INSERT INTO app_login_codes (code_hash, host, domain, binder_hash, user_id, session_id, location, expires_at) VALUES (?,?,?,?,?,?,?,?)`,
		codeHash, c.Host, c.Domain, c.BinderHash, c.UserID, c.SessionID, c.Location, ts(c.ExpiresAt))
	return err
}

// ConsumeAppLoginCode는 코드를 읽으면서 지운다. 동시에 두 번 내도 한 번만 성공한다. 없거나 만료됐으면 ErrNotFound다.
func (s *Store) ConsumeAppLoginCode(ctx context.Context, codeHash string) (*AppLoginCode, error) {
	var c AppLoginCode
	var exp string
	err := s.q.QueryRowContext(ctx, `DELETE FROM app_login_codes WHERE code_hash=? RETURNING host, domain, binder_hash, user_id, session_id, location, expires_at`, codeHash).
		Scan(&c.Host, &c.Domain, &c.BinderHash, &c.UserID, &c.SessionID, &c.Location, &exp)
	if err != nil {
		return nil, notFound(err)
	}
	if c.ExpiresAt = parseTS(exp); !time.Now().Before(c.ExpiresAt) {
		return nil, notFound(sql.ErrNoRows)
	}
	return &c, nil
}

// CreateAppLoginSession은 앱 로그인을 저장하고 만료된 것을 지운다.
func (s *Store) CreateAppLoginSession(ctx context.Context, a *AppLoginSession, tokenHash string) error {
	if _, err := s.q.ExecContext(ctx, `DELETE FROM app_login_sessions WHERE expires_at <= ?`, ts(time.Now())); err != nil {
		return err
	}
	a.CreatedAt = time.Now().UTC()
	_, err := s.q.ExecContext(ctx, `INSERT INTO app_login_sessions (token_hash, host, user_id, session_id, created_at, expires_at) VALUES (?,?,?,?,?,?)`,
		tokenHash, a.Host, a.UserID, a.SessionID, ts(a.CreatedAt), ts(a.ExpiresAt))
	return err
}

// GetAppLoginSession은 만료되지 않은 앱 로그인을 찾는다.
func (s *Store) GetAppLoginSession(ctx context.Context, tokenHash string) (*AppLoginSession, error) {
	var a AppLoginSession
	var created, exp string
	err := s.q.QueryRowContext(ctx, `SELECT host, user_id, session_id, created_at, expires_at FROM app_login_sessions WHERE token_hash=? AND expires_at > ?`, tokenHash, ts(time.Now())).
		Scan(&a.Host, &a.UserID, &a.SessionID, &created, &exp)
	if err != nil {
		return nil, notFound(err)
	}
	a.CreatedAt, a.ExpiresAt = parseTS(created), parseTS(exp)
	return &a, nil
}

// GetSessionByID는 만료되지 않은 대시보드 세션을 ID로 찾는다.
func (s *Store) GetSessionByID(ctx context.Context, id string) (*Session, error) {
	return scanSession(s.q.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM sessions WHERE id=? AND expires_at > ?`, id, ts(time.Now())))
}
