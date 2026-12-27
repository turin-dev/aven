package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/edge"
	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/proxy"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
	"golang.org/x/crypto/bcrypt"
)

const authHost = "app.acme.dev"

// syncCounter는 proxy 적용 횟수를 센다(Caddy 관리 API가 없어도 Apply는 엣지 엔진을 먼저 설정한다).
type syncCounter struct{ n int }

func (c *syncCounter) Configure(map[string]edge.Policy) { c.n++ }

// newAuthFixture는 소켓을 열지 않는 fixture다: web 서비스에 basic auth(admin/old-pass)가 걸린 커스텀 도메인이 있다.
func newAuthFixture(t *testing.T) (*ghFixture, *syncCounter) {
	t.Helper()
	ctx := context.Background()
	st, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &ghFixture{t: t, ctx: ctx, st: st, p: &store.Project{Name: "acme"}}
	f.mgr = &deploy.Manager{Store: st, Docker: testDocker(), Cfg: deploy.Config{DataDir: t.TempDir(), BaseDomain: "example.com"},
		Dispatch: func(string, string) {}, HTTPLogs: deploy.NewHTTPLogHub(10), Proxy: proxy.New(proxy.Config{AdminPort: 1}),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	syncs := &syncCounter{}
	f.mgr.Proxy.SetEdge(syncs)
	f.srv = &Server{Store: st, Deploy: f.mgr, Events: &events.Bus{Store: st}, Log: f.mgr.Log}
	if f.prod, err = st.CreateProject(ctx, f.p); err != nil {
		t.Fatal(err)
	}
	f.web = &store.Service{ProjectID: f.p.ID, Name: "web", SourceType: "image"}
	if err := st.CreateService(ctx, f.web); err != nil {
		t.Fatal(err)
	}
	img, cpu := "nginx:1", 1.0
	in := &store.Instance{ServiceID: f.web.ID, EnvironmentID: f.prod.ID}
	in.Image, in.CPULimit = &img, &cpu
	in.Domains = []store.Domain{{Host: authHost, Kind: "custom"}}
	if err := st.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	if code, out := f.call(f.srv.patchDomain, "PATCH", "/x", `{"basic_auth":{"username":"admin","password":"old-pass"}}`, f.domainPV(authHost)); code != 200 {
		t.Fatalf("protect: %d %v", code, out)
	}
	f.wantAuth("old-pass")
	return f, syncs
}

func (f *ghFixture) instPV() map[string]string {
	return map[string]string{"sid": f.web.ID, "eid": f.prod.ID}
}

func (f *ghFixture) domainPV(host string) map[string]string {
	return map[string]string{"sid": f.web.ID, "eid": f.prod.ID, "host": host}
}

func (f *ghFixture) webInstance() *store.Instance {
	f.t.Helper()
	in, err := f.st.GetInstanceFor(f.ctx, f.web.ID, f.prod.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return in
}

// wantAuth는 authHost가 보호돼 있고 비밀번호가 password인지 본다.
func (f *ghFixture) wantAuth(password string) {
	f.t.Helper()
	in := f.webInstance()
	for _, d := range in.Domains {
		if d.Host == authHost && (d.BasicAuth == nil || d.BasicAuth.Password != "") {
			f.t.Errorf("domain not protected or stores the password: %+v", d.BasicAuth)
		}
	}
	h, err := f.st.GetSetting(f.ctx, store.DomainAuthKey(in.ID, authHost))
	if err != nil || bcrypt.CompareHashAndPassword([]byte(h), []byte(password)) != nil {
		f.t.Errorf("stored hash does not match %q: %q %v", password, h, err)
	}
}

// refuseSaves는 이후의 모든 설정 저장이 store에서 409(자원 한도)로 실패하게 한다.
func (f *ghFixture) refuseSaves() {
	f.t.Helper()
	in := f.webInstance()
	sp := in.Spec
	sp.CPULimit = nil
	d := &store.Deployment{ServiceID: in.ServiceID, EnvironmentID: in.EnvironmentID, InstanceID: in.ID, Trigger: "manual", Spec: sp, ReqSpec: sp, Status: store.DepFailed}
	if err := f.st.CreateDeployment(f.ctx, d); err != nil {
		f.t.Fatal(err)
	}
	cpu := 100.0
	if err := f.st.SetWorkspaceResourceLimits(f.ctx, store.DefaultWorkspaceID, store.ResourceLimits{CPU: &cpu}); err != nil {
		f.t.Fatal(err)
	}
	// 현재 배포가 되면 CPU 제한이 없는 항목으로 세어져 한도를 넘는다(이 갱신은 한도를 검사하지 않는다).
	f.st.SetInstanceStatus(f.ctx, in.ID, store.InstOnline, &d.ID)
	if err := f.st.UpdateInstanceConfig(f.ctx, f.webInstance()); err == nil {
		f.t.Fatal("saves still succeed")
	}
}

// 도메인 다음에 검사하는 설정이 틀려서 요청이 실패하면 예전 비밀번호와 보호가 그대로 남는다.
func TestInstancePatchFailureKeepsDomainAuth(t *testing.T) {
	remove := `[{"host":"app.acme.dev"}]`
	change := `[{"host":"app.acme.dev","basic_auth":{"username":"admin","password":"new-pass"}}]`
	for name, body := range map[string]string{
		"remove auth, bad port":       `{"domains":` + remove + `,"port":99999}`,
		"remove domain, bad port":     `{"domains":[],"port":99999}`,
		"change password, bad port":   `{"domains":` + change + `,"port":99999}`,
		"change password, bad vars":   `{"domains":` + change + `,"variables":{"bad key":"x"}}`,
		"remove auth, bad node":       `{"domains":` + remove + `,"placement":[{"node_id":"nod_missing","replicas":1}]}`,
		"change password, long other": `{"domains":[{"host":"app.acme.dev","basic_auth":{"username":"admin","password":"new-pass"}},{"host":"b.acme.dev","basic_auth":{"username":"u","password":"` + strings.Repeat("x", 73) + `"}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := newAuthFixture(t)
			if code, out := f.call(f.srv.patchInstance, "PATCH", "/x", body, f.instPV()); code != 400 {
				t.Fatalf("want 400: %d %v", code, out)
			}
			f.wantAuth("old-pass")
		})
	}
}

// 정책이 새 생성 도메인을 막으면(403) 같은 요청의 basic auth 해제도 반영되지 않는다.
func TestInstancePatchPolicyDenialKeepsDomainAuth(t *testing.T) {
	f, _ := newAuthFixture(t)
	if err := f.st.SetAccessControlSettings(f.ctx, &store.AccessControlSettings{RestrictGeneratedDomains: true}); err != nil {
		t.Fatal(err)
	}
	member := func(w http.ResponseWriter, r *http.Request) {
		p := &principal{User: &store.User{ID: "usr_m", Role: "member"}}
		f.srv.patchInstance(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	}
	if code, out := f.call(member, "PATCH", "/x", `{"domains":[{"host":"app.acme.dev"},{"host":"new.example.com"}]}`, f.instPV()); code != 403 {
		t.Fatalf("want 403: %d %v", code, out)
	}
	f.wantAuth("old-pass")
}

// 저장 자체가 실패하면(트랜잭션 롤백) 어떤 엔드포인트에서도 해시가 바뀌지 않는다.
func TestStoreFailureKeepsDomainAuth(t *testing.T) {
	f, _ := newAuthFixture(t)
	f.refuseSaves()
	for name, call := range map[string]func() (int, map[string]any){
		"delete domain": func() (int, map[string]any) {
			return f.call(f.srv.deleteDomain, "DELETE", "/x", "", f.domainPV(authHost))
		},
		"remove auth": func() (int, map[string]any) {
			return f.call(f.srv.patchDomain, "PATCH", "/x", `{"basic_auth":null}`, f.domainPV(authHost))
		},
		"change password": func() (int, map[string]any) {
			return f.call(f.srv.patchDomain, "PATCH", "/x", `{"basic_auth":{"username":"admin","password":"new-pass"}}`, f.domainPV(authHost))
		},
		"patch instance": func() (int, map[string]any) {
			return f.call(f.srv.patchInstance, "PATCH", "/x", `{"domains":[]}`, f.instPV())
		},
		"add domain": func() (int, map[string]any) {
			return f.call(f.srv.addDomain, "POST", "/x", `{"host":"b.acme.dev","basic_auth":{"username":"u","password":"pw"}}`, f.instPV())
		},
	} {
		if code, out := call(); code != 409 {
			t.Errorf("%s: want 409: %d %v", name, code, out)
		}
		f.wantAuth("old-pass")
	}
	if h, _ := f.st.GetSetting(f.ctx, store.DomainAuthKey(f.webInstance().ID, "b.acme.dev")); h != "" {
		t.Error("hash left behind for a domain that was never added")
	}
}

// IaC로 도메인을 빼는 적용이 저장에서 실패해도 해시는 남는다. 성공하면 도메인과 함께 지워진다.
func TestIACDomainAuthFollowsSave(t *testing.T) {
	stubIACRuntime(t)
	drop := func(f *ghFixture) (int, map[string]any) {
		d := f.iacExport(false)
		iacSvc(d, "web").Settings["domains"] = json.RawMessage(`[]`)
		p := f.iacPlan(d)
		if len(p.Errors) > 0 {
			f.t.Fatalf("plan: %v", p.Errors)
		}
		return f.iacApply(d, p.PlanHash, true)
	}
	f, _ := newAuthFixture(t)
	f.refuseSaves()
	if code, out := drop(f); code != 409 {
		t.Fatalf("want 409: %d %v", code, out)
	}
	f.wantAuth("old-pass")

	f, _ = newAuthFixture(t)
	if code, out := drop(f); code != 200 {
		t.Fatalf("apply: %d %v", code, out)
	}
	in := f.webInstance()
	if h, _ := f.st.GetSetting(f.ctx, store.DomainAuthKey(in.ID, authHost)); h != "" || len(in.Domains) != 0 {
		t.Errorf("hash kept for a removed domain: %q %+v", h, in.Domains)
	}
}

// 성공한 변경은 설정과 함께 저장되고, 비밀번호만 바꿔도 proxy에 바로 반영한다.
func TestDomainAuthChangesSavedAndSynced(t *testing.T) {
	f, syncs := newAuthFixture(t)
	n := syncs.n
	if code, out := f.call(f.srv.patchInstance, "PATCH", "/x", `{"domains":[{"host":"app.acme.dev","basic_auth":{"username":"admin","password":"new-pass"}}]}`, f.instPV()); code != 200 {
		t.Fatalf("change: %d %v", code, out)
	}
	f.wantAuth("new-pass")
	if syncs.n == n {
		t.Error("a password-only change must reach the proxy right away")
	}
	// 비밀번호 없이 다른 값만 바꾸면 해시를 유지한다.
	if code, out := f.call(f.srv.patchDomain, "PATCH", "/x", `{"target_port":3000,"basic_auth":{"username":"root"}}`, f.domainPV(authHost)); code != 200 {
		t.Fatalf("username: %d %v", code, out)
	}
	f.wantAuth("new-pass")
	if code, _ := f.call(f.srv.deleteDomain, "DELETE", "/x", "", f.domainPV(authHost)); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if h, _ := f.st.GetSetting(f.ctx, store.DomainAuthKey(f.webInstance().ID, authHost)); h != "" {
		t.Error("hash kept after the domain was deleted")
	}
}

// 해시가 없어진 도메인은 has_password=false로 보이고, 이름을 바꿔도 보호가 풀리지 않으며, 비밀번호를 다시 저장하면 풀린다.
func TestMissingDomainAuthHashIsVisibleAndRepairable(t *testing.T) {
	f, _ := newAuthFixture(t)
	hasPassword := func(out map[string]any) bool {
		t.Helper()
		ba, ok := out["basic_auth"].(map[string]any)
		if !ok {
			t.Fatalf("protection gone: %v", out)
		}
		return ba["has_password"] == true
	}
	code, out := f.call(f.srv.addDomain, "POST", "/x", `{"basic_auth":{"username":"u","password":"pw"}}`, f.instPV())
	if code != 201 || !hasPassword(out) {
		t.Fatalf("add: %d %v", code, out)
	}
	host := out["host"].(string)
	id := f.webInstance().ID
	// 정상 해시는 이름 변경을 따라간다.
	code, out = f.call(f.srv.patchDomain, "PATCH", "/x", `{"host":"first.example.com"}`, f.domainPV(host))
	if code != 200 || !hasPassword(out) {
		t.Fatalf("rename with a password: %d %v", code, out)
	}
	host = "first.example.com"
	f.st.DeleteSetting(f.ctx, store.DomainAuthKey(id, host))
	code, out = f.call(f.srv.patchDomain, "PATCH", "/x", `{"host":"moved.example.com"}`, f.domainPV(host))
	if code != 200 || hasPassword(out) {
		t.Fatalf("rename: %d %v", code, out)
	}
	in := f.webInstance()
	if d := in.Domains[len(in.Domains)-1]; d.Host != "moved.example.com" || d.BasicAuth == nil {
		t.Fatalf("protection lost on rename: %+v", d)
	}
	code, out = f.call(f.srv.patchDomain, "PATCH", "/x", `{"basic_auth":{"username":"u","password":"again"}}`, f.domainPV("moved.example.com"))
	if code != 200 || !hasPassword(out) {
		t.Fatalf("repair: %d %v", code, out)
	}
}
