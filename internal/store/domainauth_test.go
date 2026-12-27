package store

import (
	"context"
	"errors"
	"testing"
)

func TestUpdateInstanceConfigAuthIsAtomic(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	ps, _ := s.ListProjects(ctx)
	envs, _ := s.ListEnvironments(ctx, ps[0].ID)
	svc := &Service{ProjectID: ps[0].ID, Name: "web", SourceType: "image"}
	if err := s.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	in := &Instance{ServiceID: svc.ID, EnvironmentID: envs[0].ID}
	in.Domains = []Domain{{Host: "a.example.com", Kind: "custom", BasicAuth: &BasicAuth{Username: "u", HasPassword: true}}}
	if err := s.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	key := DomainAuthKey(in.ID, "a.example.com")
	if err := s.UpdateInstanceConfigAuth(ctx, in, DomainAuthChanges{"a.example.com": "old"}); err != nil {
		t.Fatal(err)
	}
	state := func(wantHash string, wantDomains int) {
		t.Helper()
		if h, err := s.GetSetting(ctx, key); h != wantHash || (wantHash == "") != errors.Is(err, ErrNotFound) {
			t.Errorf("hash %q (%v), want %q", h, err, wantHash)
		}
		if cur, _ := s.GetInstance(ctx, in.ID); len(cur.Domains) != wantDomains {
			t.Errorf("domains %+v, want %d", cur.Domains, wantDomains)
		}
	}
	state("old", 1)

	next := *in
	next.Domains = []Domain{}
	for _, broken := range []struct{ name, trigger string }{
		{"instance save fails", `CREATE TRIGGER fail_save BEFORE UPDATE ON instances BEGIN SELECT RAISE(ABORT, 'no'); END`},
		{"hash write fails", `CREATE TRIGGER fail_save BEFORE DELETE ON settings BEGIN SELECT RAISE(ABORT, 'no'); END`},
	} {
		if _, err := s.db.ExecContext(ctx, broken.trigger); err != nil {
			t.Fatal(err)
		}
		if err := s.UpdateInstanceConfigAuth(ctx, &next, DomainAuthChanges{"a.example.com": ""}); err == nil {
			t.Errorf("%s: no error", broken.name)
		}
		if _, err := s.db.ExecContext(ctx, `DROP TRIGGER fail_save`); err != nil {
			t.Fatal(err)
		}
		state("old", 1)
	}
	if err := s.UpdateInstanceConfigAuth(ctx, &next, DomainAuthChanges{"a.example.com": ""}); err != nil {
		t.Fatal(err)
	}
	state("", 0)
}
