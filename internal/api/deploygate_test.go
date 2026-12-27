package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/store"
)

// gateAPI is the GitHub fixture behind the real router, with a project viewer, member and admin.
type gateAPI struct {
	*ghFixture
	h                     http.Handler
	viewer, member, admin string
}

func newGateAPI(t *testing.T) *gateAPI {
	f := newGHFixture(t)
	f.srv.AdminPassword, f.srv.SessionKey = "password123", make([]byte, 32)
	g := &gateAPI{ghFixture: f, h: f.srv.Handler()}
	testUser(t, f.st, "owner@example.com", store.RoleOwner)
	mk := func(name, role string) string {
		u := testUser(t, f.st, name+"@example.com", store.RoleMember)
		if err := f.st.SetMember(f.ctx, f.p.ID, u.ID, role); err != nil {
			t.Fatal(err)
		}
		return testSessionCookie(t, f.srv, u)
	}
	g.viewer, g.member, g.admin = mk("viewer", store.RoleViewer), mk("member", store.RoleMember), mk("boss", store.RoleAdmin)
	return g
}

func (g *gateAPI) call(cookie, method, path, body string, out any) int {
	g.t.Helper()
	w := req(g.h, method, "/api"+path, body, withCookie(cookie))
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			g.t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
	}
	return w.Code
}

const freezeBody = `{"require_approval":true,"timezone":"Europe/Berlin","freeze_windows":[{"name":"weekend","days":[6,0],"start":"00:00","end":"00:00"}]}`

func TestProtectionPermissionsAndAudit(t *testing.T) {
	g := newGateAPI(t)
	path := "/environments/" + g.prod.ID + "/protection"
	var p struct {
		RequireApproval bool   `json:"require_approval"`
		Timezone        string `json:"timezone"`
		UpdatedBy       string `json:"updated_by"`
	}
	if code := g.call(g.viewer, "GET", path, "", &p); code != 200 || p.RequireApproval || p.Timezone != "UTC" {
		t.Fatalf("default: %d %+v", code, p)
	}
	if code := g.call(g.member, "PUT", path, freezeBody, nil); code != 403 {
		t.Fatalf("a member changed the protection: %d", code)
	}
	for _, bad := range []string{`{}`, `{"require_approval":true}`, `{"require_approval":true,"timezone":"X/Y","freeze_windows":[]}`} {
		if code := g.call(g.admin, "PUT", path, bad, nil); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code := g.call(g.admin, "PUT", path, freezeBody, &p); code != 200 || !p.RequireApproval || p.UpdatedBy == "" {
		t.Fatalf("%d %+v", code, p)
	}
	g.wantAudit("environment.protection_updated")
}

func (g *gateAPI) wantAudit(kind string) {
	g.t.Helper()
	rows, err := g.st.ListAudit(g.ctx, 100)
	if err != nil {
		g.t.Fatal(err)
	}
	for _, a := range rows {
		if a.Kind == kind && a.Actor != "" {
			return
		}
	}
	g.t.Errorf("no audit entry %s", kind)
}

func (g *gateAPI) protect(approval, frozen bool) {
	g.t.Helper()
	p := &store.EnvironmentProtection{EnvironmentID: g.prod.ID, RequireApproval: approval, Timezone: "UTC"}
	if frozen {
		from := time.Now().UTC().Add(-2 * time.Hour)
		p.FreezeWindows = []store.FreezeWindow{{Days: []int{int(from.Weekday())}, Start: from.Format("15:04"), End: from.Add(4 * time.Hour).Format("15:04")}}
	}
	if err := p.Normalize(); err != nil {
		g.t.Fatal(err)
	}
	if err := g.st.SetEnvironmentProtection(g.ctx, p); err != nil {
		g.t.Fatal(err)
	}
}

func TestApproveAndRejectAPI(t *testing.T) {
	g := newGateAPI(t)
	g.protect(true, true)
	deployPath := "/services/" + g.db.ID + "/instances/" + g.prod.ID + "/deploy"
	var d store.Deployment
	if code := g.call(g.member, "POST", deployPath, "", &d); code != 202 || d.Status != store.DepWaiting || d.Gate == nil || !strings.Contains(d.Gate.RequestedBy, "member") {
		t.Fatalf("%d %+v %+v", code, d.Status, d.Gate)
	}
	var pending []struct {
		ServiceName string            `json:"service_name"`
		Deployment  *store.Deployment `json:"deployment"`
	}
	if code := g.call(g.viewer, "GET", "/environments/"+g.prod.ID+"/pending-deployments", "", &pending); code != 200 || len(pending) != 1 || pending[0].ServiceName != "db" {
		t.Fatalf("pending: %d %+v", code, pending)
	}
	fp := pending[0].Deployment.Gate.Fingerprint
	dep := "/deployments/" + d.ID
	body := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) }
	for _, c := range []struct {
		name, cookie, action, body string
		code                       int
	}{
		{"viewer approves", g.viewer, "/approve", body(map[string]any{"fingerprint": fp}), 403},
		{"requesting member approves", g.member, "/approve", body(map[string]any{"fingerprint": fp}), 403},
		{"member rejects", g.member, "/reject", "", 403},
		{"no fingerprint", g.admin, "/approve", "", 400},
		{"wrong fingerprint", g.admin, "/approve", body(map[string]any{"fingerprint": "x"}), 409},
		{"override without reason", g.admin, "/approve", body(map[string]any{"fingerprint": fp, "override_freeze": true}), 400},
	} {
		if code := g.call(c.cookie, "POST", dep+c.action, c.body, nil); code != c.code {
			t.Errorf("%s: %d, want %d", c.name, code, c.code)
		}
	}
	if len(g.queued()) != 0 {
		t.Fatal("deployed without approval")
	}
	var res struct {
		Released   bool              `json:"released"`
		Deployment *store.Deployment `json:"deployment"`
	}
	if code := g.call(g.admin, "POST", dep+"/approve", body(map[string]any{"fingerprint": fp}), &res); code != 200 || res.Released || res.Deployment.Gate.Approval != store.GateApproved {
		t.Fatalf("approve during freeze: %d %+v", code, res)
	}
	if code := g.call(g.admin, "POST", dep+"/approve", body(map[string]any{"fingerprint": fp, "override_freeze": true, "comment": "outage"}), &res); code != 200 || !res.Released {
		t.Fatalf("override: %d %+v", code, res)
	}
	g.wantAudit("deploy.approved")
	g.wantAudit("deploy.freeze_overridden")

	g.call(g.member, "POST", deployPath, "", &d)
	if code := g.call(g.admin, "POST", "/deployments/"+d.ID+"/reject", `{"comment":"not now"}`, &res); code != 200 || res.Deployment.Status != store.DepCancelled {
		t.Fatalf("reject: %d", code)
	}
	if code := g.call(g.admin, "POST", "/deployments/"+d.ID+"/reject", "", nil); code != 409 {
		t.Fatalf("second reject: %d", code)
	}
	g.wantAudit("deploy.rejected")
}

func TestCIWebhookDoesNotReleaseUnapproved(t *testing.T) {
	g := newGateAPI(t)
	web, _ := g.st.GetInstanceFor(g.ctx, g.web.ID, g.prod.ID)
	web.WaitForCI = true
	g.st.UpdateInstanceConfig(g.ctx, web)
	g.protect(true, false)
	push := pushPayload("main", sha('1'), "acme/app")
	g.hook("push", push)
	ci := func(id int, action, conclusion string) map[string]any {
		return map[string]any{"action": action, "repository": ghRepoJSON("acme/app"),
			"workflow_run": map[string]any{"id": id, "name": "wf", "head_sha": sha('1'), "conclusion": conclusion}}
	}
	_, out := g.hook("workflow_run", ci(1, "completed", "success"))
	d, _ := g.st.LatestDeployment(g.ctx, web.ID)
	gate, err := g.st.GetDeployGate(g.ctx, d.ID)
	if err != nil || d.Status != store.DepWaiting || gate.CI != store.GatePassed || gate.Approval != store.GatePending || len(g.queued()) != 0 {
		t.Fatalf("%s %+v %v queued=%v err=%v", d.Status, gate, out, g.queued(), err)
	}
}

func TestWaitForCIWaitsForOtherWorkflows(t *testing.T) {
	for _, api := range []int{200, 404} { // with the GitHub API, and with webhooks only
		f := newGHFixture(t)
		if api != 200 {
			f.ciStatus = api
		}
		web, _ := f.st.GetInstanceFor(f.ctx, f.web.ID, f.prod.ID)
		web.WaitForCI = true
		f.st.UpdateInstanceConfig(f.ctx, web)
		f.hook("push", pushPayload("main", sha('1'), "acme/app"))
		run := func(id int, status, conclusion string) map[string]any {
			return map[string]any{"id": id, "workflow_id": id, "event": "push", "name": "wf", "head_sha": sha('1'), "status": status, "conclusion": conclusion}
		}
		send := func(action string, r map[string]any) {
			f.hook("workflow_run", map[string]any{"action": action, "repository": ghRepoJSON("acme/app"), "workflow_run": r})
		}
		test, lint := run(1, "in_progress", ""), run(2, "queued", "")
		f.runs = []map[string]any{test, lint}
		send("requested", test)
		send("requested", lint)
		test = run(1, "completed", "success")
		f.runs = []map[string]any{test, lint}
		send("completed", test)
		if len(f.queued()) != 0 {
			t.Fatalf("api %d: released while another workflow is queued", api)
		}
		lint = run(2, "completed", "success")
		f.runs = []map[string]any{test, lint}
		send("completed", lint)
		if len(f.queued()) != 1 {
			t.Fatalf("api %d: not released after the last workflow", api)
		}
	}
}

func TestPushWithUnknownFilesDeploys(t *testing.T) {
	f := newGHFixture(t)
	web, _ := f.st.GetInstanceFor(f.ctx, f.web.ID, f.prod.ID)
	web.WatchPaths = []string{"src/**"}
	f.st.UpdateInstanceConfig(f.ctx, web)
	for name, c := range map[string]struct {
		commits any
		want    store.DeployStatus
	}{
		"no commits":     {[]any{}, store.DepQueued},
		"no files":       {[]any{map[string]any{"added": []string{}}}, store.DepQueued},
		"other files":    {[]any{map[string]any{"modified": []string{"docs/a.md"}}}, store.DepSkipped},
		"matching files": {[]any{map[string]any{"modified": []string{"src/a.go"}}}, store.DepQueued},
	} {
		p := pushPayload("main", sha('1'), "acme/app")
		p["commits"] = c.commits
		f.hook("push", p)
		if d, _ := f.st.LatestDeployment(f.ctx, web.ID); d.Status != c.want {
			t.Errorf("%s: %s, want %s", name, d.Status, c.want)
		}
	}
}

func TestProtectedOperationNeedsAdminAndNoFreeze(t *testing.T) {
	g := newGateAPI(t)
	check := func(level int) (bool, int) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", nil)
		r = r.WithContext(context.WithValue(r.Context(), grantKey{}, level))
		return g.srv.blockProtectedOperation(w, r, g.prod.ID), w.Code
	}
	if blocked, _ := check(lvMember); blocked {
		t.Fatal("blocked in an unprotected environment")
	}
	g.protect(true, false)
	if blocked, code := check(lvMember); !blocked || code != 403 {
		t.Fatalf("member: %v %d", blocked, code)
	}
	if blocked, _ := check(lvAdmin); blocked {
		t.Fatal("admin blocked without a freeze")
	}
	g.protect(false, true)
	if blocked, code := check(lvAdmin); !blocked || code != 409 {
		t.Fatalf("freeze: %v %d", blocked, code)
	}
}
