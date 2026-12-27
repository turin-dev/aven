package deploy

import (
	"context"
	"testing"

	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
)

// 프로젝트가 있으면 지정된 연결만 쓰고, 지워진 뒤에만 마지막 사용자의 연결을 쓴다.
func TestPreviewCommentToken(t *testing.T) {
	ctx := context.Background()
	st, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u := &store.User{Email: "a@example.com", Name: "a", Role: store.RoleMember}
	if err := st.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := st.SetGitHubConnection(ctx, u.ID, "user-token", "a", "repo"); err != nil {
		t.Fatal(err)
	}
	p := &store.Project{Name: "p"}
	if _, err := st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Store: st, Cfg: Config{GitHubToken: "env-token"}}
	if got := m.PreviewCommentToken(ctx, p.ID, u.ID); got != "env-token" {
		t.Errorf("project without a connection used %q", got)
	}
	if err := st.SetProjectGitHubUser(ctx, p.ID, &u.ID); err != nil {
		t.Fatal(err)
	}
	if got := m.PreviewCommentToken(ctx, p.ID, ""); got != "user-token" {
		t.Errorf("connected project used %q", got)
	}
	if err := st.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if got := m.PreviewCommentToken(ctx, p.ID, u.ID); got != "user-token" {
		t.Errorf("deleted project used %q", got)
	}
	if got := m.PreviewCommentToken(ctx, p.ID, ""); got != "env-token" {
		t.Errorf("deleted project without a user used %q", got)
	}
}
