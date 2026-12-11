package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
)

type Appearance struct {
	Theme string `json:"theme"`
	Mode  string `json:"mode"`
}

var ErrInvalidAppearance = errors.New("theme must be classic or railway and mode must be system, light or dark")

func migrateUserAppearance(ctx context.Context, tx *Store) error {
	cols, err := tx.tableColumns(ctx, "users")
	if err != nil {
		return err
	}
	if slices.Contains(cols, "appearance") {
		return nil
	}
	_, err = tx.q.ExecContext(ctx, `ALTER TABLE users ADD COLUMN appearance TEXT`)
	return err
}

func scanAppearance(row scanner) (*Appearance, error) {
	var raw sql.NullString
	if err := row.Scan(&raw); err != nil {
		return nil, notFound(err)
	}
	if !raw.Valid {
		return nil, nil
	}
	var appearance Appearance
	if err := json.Unmarshal([]byte(raw.String), &appearance); err != nil {
		return nil, err
	}
	return &appearance, nil
}

func (s *Store) UserAppearance(ctx context.Context, userID string) (*Appearance, error) {
	return scanAppearance(s.q.QueryRowContext(ctx, `SELECT appearance FROM users WHERE id=?`, userID))
}

// SetUserAppearance returns the value selected by the write, including when
// another session already initialized this account's preference.
func (s *Store) SetUserAppearance(ctx context.Context, userID string, a Appearance, onlyIfUnset bool) (*Appearance, error) {
	validTheme := a.Theme == "classic" || a.Theme == "railway"
	validMode := a.Mode == "system" || a.Mode == "light" || a.Mode == "dark"
	if !validTheme || !validMode {
		return nil, ErrInvalidAppearance
	}
	return scanAppearance(s.q.QueryRowContext(ctx, `UPDATE users
		SET appearance = CASE WHEN ? AND appearance IS NOT NULL THEN appearance ELSE ? END
		WHERE id=? RETURNING appearance`, onlyIfUnset, jsonStr(a), userID))
}
