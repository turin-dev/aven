package store

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestUserAppearanceAtomicInitializeAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.db")
	open := func(t *testing.T) *Store {
		t.Helper()
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	var winner Appearance
	t.Run("concurrent initializers", func(t *testing.T) {
		dbs := []*Store{open(t), open(t)}
		if got, err := dbs[0].UserAppearance(t.Context(), BuiltinUserID); err != nil || got != nil {
			t.Fatalf("pre-existing account: %+v %v", got, err)
		}
		choices := []Appearance{{Theme: "classic", Mode: "light"}, {Theme: "railway", Mode: "system"}}
		var saved [2]*Appearance
		var errs [2]error
		var group sync.WaitGroup
		start := make(chan struct{})
		for i, db := range dbs {
			group.Go(func() {
				<-start
				saved[i], errs[i] = db.SetUserAppearance(t.Context(), BuiltinUserID, choices[i], true)
			})
		}
		close(start)
		group.Wait()
		for i := range dbs {
			if errs[i] != nil || saved[i] == nil {
				t.Fatalf("initializer %d: %+v %v", i, saved[i], errs[i])
			}
		}
		winner = *saved[0]
		if winner != *saved[1] || (winner != choices[0] && winner != choices[1]) {
			t.Fatalf("initializers returned %+v and %+v", winner, *saved[1])
		}
	})
	if t.Failed() {
		return
	}
	if got, err := open(t).UserAppearance(t.Context(), BuiltinUserID); err != nil || got == nil || *got != winner {
		t.Fatalf("reopened account: %+v %v, want %+v", got, err, winner)
	}
}
