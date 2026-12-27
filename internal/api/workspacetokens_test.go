package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/turin-dev/aven/internal/store"
)

func TestWorkspaceTokenManagement(t *testing.T) {
	f, h := authServer(t)
	st, ctx := f.st, context.Background()
	mk := func(name, role string) *store.User {
		u := testUser(t, st, name+"@example.com", store.RoleMember)
		if role != "" {
			if err := st.SetWorkspaceMember(ctx, store.DefaultWorkspaceID, u.ID, role); err != nil {
				t.Fatal(err)
			}
		}
		return u
	}
	boss, admin, dev := mk("boss", store.RoleOwner), mk("admin", store.RoleAdmin), mk("dev", store.RoleMember)
	adminC, devC := withCookie(testSessionCookie(t, f.srv, admin)), withCookie(testSessionCookie(t, f.srv, dev))
	tok := func(u *store.User, name, scope, wsID, secret string) *store.APIToken {
		a := &store.APIToken{UserID: u.ID, Name: name, Prefix: "aven_x", Scope: scope, Role: store.RoleMember}
		if wsID != "" {
			a.WorkspaceID = &wsID
		}
		if err := st.CreateAPIToken(ctx, a, hashSecret(secret)); err != nil {
			t.Fatal(err)
		}
		return a
	}
	other, err := st.CreateWorkspace(ctx, "other", boss.ID)
	if err != nil {
		t.Fatal(err)
	}
	bossT := tok(boss, "boss-ci", store.ScopeWorkspace, store.DefaultWorkspaceID, "aven_boss")
	devT := tok(dev, "dev-ci", store.ScopeWorkspace, store.DefaultWorkspaceID, "aven_dev")
	otherT := tok(boss, "elsewhere", store.ScopeWorkspace, other.ID, "aven_other")
	instT := tok(boss, "ops", store.ScopeInstance, "", "aven_inst")
	base := "/api/workspaces/" + store.DefaultWorkspaceID + "/tokens"

	w := req(h, "GET", base, "", adminC)
	if w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	got := map[string]workspaceTokenView{}
	for _, v := range decodeBody[[]workspaceTokenView](t, w) {
		got[v.Name] = v
	}
	if len(got) != 2 || got["dev-ci"].Email != "dev@example.com" || !got["dev-ci"].CanRevoke || got["boss-ci"].CanRevoke {
		t.Fatalf("tokens: %s", w.Body.String())
	}
	if w := req(h, "GET", base, "", devC); w.Code != 403 {
		t.Errorf("member lists tokens: %d", w.Code)
	}
	if w := req(h, "DELETE", base+"/"+bossT.ID, "", devC); w.Code != 403 {
		t.Errorf("member revokes: %d", w.Code)
	}
	if w := req(h, "DELETE", base+"/"+bossT.ID, "", adminC); w.Code != 403 {
		t.Errorf("admin revokes the owner's token: %d", w.Code)
	}
	for _, x := range []*store.APIToken{otherT, instT} {
		if w := req(h, "DELETE", base+"/"+x.ID, "", adminC); w.Code != 404 {
			t.Errorf("token %s outside the workspace: %d", x.Name, w.Code)
		}
	}
	// 범위 있는 토큰과 OAuth는 작업 공간 admin 역할이어도 자격 증명을 관리하지 못한다. AVEN_API_TOKEN은 통과한다.
	wsID := store.DefaultWorkspaceID
	adminT := &store.APIToken{UserID: admin.ID, Name: "admin-ci", Prefix: "aven_x", Scope: store.ScopeWorkspace, WorkspaceID: &wsID, Role: store.RoleAdmin}
	if err := st.CreateAPIToken(ctx, adminT, hashSecret("aven_admin")); err != nil {
		t.Fatal(err)
	}
	if w := req(h, "GET", base, "", withBearer("aven_admin")); w.Code != 403 {
		t.Errorf("list with a scoped token: %d", w.Code)
	}
	if w := req(h, "DELETE", base+"/"+devT.ID, "", withBearer("aven_admin")); w.Code != 403 {
		t.Errorf("revoke with a scoped token: %d", w.Code)
	}
	if w := req(h, "GET", base, "", withBearer("legacy-token")); w.Code != 200 {
		t.Errorf("AVEN_API_TOKEN: %d", w.Code)
	}
	r := httptest.NewRequest("GET", base, nil)
	r = r.WithContext(context.WithValue(r.Context(), principalKey{}, &principal{User: admin, OAuth: new(store.OAuthGrant)}))
	rec := httptest.NewRecorder()
	f.srv.authorize(wsAdminNoToken(), nil, http.HandlerFunc(f.srv.listWorkspaceTokens)).ServeHTTP(rec, r)
	if rec.Code != 403 {
		t.Errorf("OAuth grant: %d", rec.Code)
	}
	if w := req(h, "DELETE", base+"/"+devT.ID, "", adminC); w.Code != 204 {
		t.Fatalf("revoke: %d %s", w.Code, w.Body.String())
	}
	if _, err := st.GetAPITokenByHash(ctx, hashSecret("aven_dev")); err != store.ErrNotFound {
		t.Errorf("revoked token still works: %v", err)
	}
	if _, err := st.GetAPIToken(ctx, bossT.ID); err != nil {
		t.Errorf("owner's token gone: %v", err)
	}
}
