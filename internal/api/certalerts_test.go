package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/netcheck"
	"github.com/turin-dev/aven/internal/proxy"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
)

type notifyFixture struct {
	ctx context.Context
	st  *store.Store
	srv *Server
	p   *store.Project
	in  *store.Instance
}

// newNotifyFixture는 소켓을 열지 않는 작은 서버다.
func newNotifyFixture(t *testing.T) *notifyFixture {
	t.Helper()
	st, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &notifyFixture{ctx: context.Background(), st: st, p: &store.Project{Name: "acme"}}
	env, err := st.CreateProject(f.ctx, f.p)
	if err != nil {
		t.Fatal(err)
	}
	svc := &store.Service{ProjectID: f.p.ID, Name: "web", SourceType: "image"}
	if err := st.CreateService(f.ctx, svc); err != nil {
		t.Fatal(err)
	}
	f.in = &store.Instance{ServiceID: svc.ID, EnvironmentID: env.ID}
	if err := st.CreateInstance(f.ctx, f.in); err != nil {
		t.Fatal(err)
	}
	f.srv = &Server{Store: st, Events: &events.Bus{Store: st}, APIToken: "legacy-token", SessionKey: []byte("0123456789abcdef0123456789abcdef"),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return f
}

func TestTelegramChannelAPI(t *testing.T) {
	f := newNotifyFixture(t)
	h := f.srv.Handler()
	admin := withBearer("legacy-token")
	base := "/api/projects/" + f.p.ID + "/notification-channels"
	const token = "123456789:AAExampleExampleExampleExample_12345"
	for _, body := range []string{
		`{"kind":"telegram","name":"tg","chat_id":"42"}`,
		`{"kind":"telegram","name":"tg","bot_token":"SECRET/../x","chat_id":"42"}`,
		`{"kind":"telegram","name":"tg","bot_token":"` + token + `"}`,
		`{"kind":"telegram","name":"tg","bot_token":"` + token + `","chat_id":"my chat"}`,
		`{"kind":"telegram","name":"tg","bot_token":"` + token + `","chat_id":"42","topic_id":-1}`,
	} {
		if w := req(h, "POST", base, body, admin); w.Code != 400 || strings.Contains(w.Body.String(), "AAExample") || strings.Contains(w.Body.String(), "SECRET") {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	w := req(h, "POST", base, `{"kind":"telegram","name":"tg","bot_token":"`+token+`","chat_id":"-100123","topic_id":5,"url":"https://x.example.com","secret":"s"}`, admin)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	type view struct {
		ID          string  `json:"id"`
		URL         *string `json:"url"`
		SecretSet   bool    `json:"secret_set"`
		BotTokenSet bool    `json:"bot_token_set"`
		ChatID      *string `json:"chat_id"`
		TopicID     *int    `json:"topic_id"`
	}
	noToken := func(what string, body string) {
		t.Helper()
		if strings.Contains(body, "AAExample") {
			t.Errorf("%s returns the token: %s", what, body)
		}
	}
	noToken("create", w.Body.String())
	c := decodeBody[view](t, w)
	if !c.BotTokenSet || c.URL != nil || c.SecretSet || c.ChatID == nil || *c.ChatID != "-100123" || c.TopicID == nil || *c.TopicID != 5 {
		t.Errorf("view: %+v", c)
	}
	noToken("list", req(h, "GET", base, "", admin).Body.String())
	// 토큰을 주지 않으면 그대로 두고, topic 0은 지운다. 빈 토큰은 거절한다
	w = req(h, "PATCH", base+"/"+c.ID, `{"chat_id":"@ops_alerts","topic_id":0}`, admin)
	noToken("patch", w.Body.String())
	if v := decodeBody[view](t, w); w.Code != 200 || !v.BotTokenSet || *v.ChatID != "@ops_alerts" || v.TopicID != nil {
		t.Errorf("patch: %d %+v", w.Code, v)
	}
	if got, err := f.st.GetChannel(f.ctx, c.ID); err != nil || got.Config.BotToken != token || got.Config.URL != "" {
		t.Errorf("stored token changed: %v", err)
	}
	if w := req(h, "PATCH", base+"/"+c.ID, `{"bot_token":""}`, admin); w.Code != 400 {
		t.Errorf("empty token: %d", w.Code)
	}
	// 권한: viewer·member는 만들거나 바꾸거나 시험할 수 없다
	for role, email := range map[string]string{store.RoleViewer: "tv@example.com", store.RoleMember: "tm@example.com"} {
		u := testUser(t, f.st, email, store.RoleViewer)
		f.st.SetMember(f.ctx, f.p.ID, u.ID, role)
		auth := withCookie(testSessionCookie(t, f.srv, u))
		noToken(role+" list", req(h, "GET", base, "", auth).Body.String())
		for _, q := range [][2]string{{"POST", base}, {"PATCH", base + "/" + c.ID}, {"POST", base + "/" + c.ID + "/test"}} {
			if w := req(h, q[0], q[1], `{}`, auth); w.Code != http.StatusForbidden {
				t.Errorf("%s %s %s: %d", role, q[0], q[1], w.Code)
			}
		}
	}
}

func TestCertAlertableTargets(t *testing.T) {
	s := &Server{ProxyTLS: proxy.TLSAuto}
	dep := "dep_1"
	local, remote := []nodeIP{{id: store.LocalNodeID}}, []nodeIP{{id: "node_1"}}
	live := &store.Instance{Status: store.InstOnline, CurrentDeploymentID: &dep}
	for name, tc := range map[string]struct {
		mode  proxy.TLSMode
		in    *store.Instance
		d     store.Domain
		nodes []nodeIP
		want  bool
	}{
		"live":                {proxy.TLSAuto, live, store.Domain{}, local, true},
		"sleeping":            {proxy.TLSAuto, &store.Instance{Status: store.InstSleeping, CurrentDeploymentID: &dep}, store.Domain{}, local, true},
		"stopped":             {proxy.TLSAuto, &store.Instance{Status: store.InstOffline, CurrentDeploymentID: &dep}, store.Domain{}, local, false},
		"never deployed":      {proxy.TLSAuto, &store.Instance{Status: store.InstDeploying}, store.Domain{}, local, false},
		"redirect only":       {proxy.TLSAuto, &store.Instance{Status: store.InstOffline}, store.Domain{Redirect: &store.Redirect{To: "x.example.com"}}, local, true},
		"domain off":          {proxy.TLSAuto, live, store.Domain{TLS: "off"}, local, false},
		"domain internal":     {proxy.TLSAuto, live, store.Domain{TLS: "internal"}, local, false},
		"server off":          {proxy.TLSOff, live, store.Domain{}, local, false},
		"server off override": {proxy.TLSOff, live, store.Domain{TLS: "auto"}, local, true},
		"remote node":         {proxy.TLSOff, live, store.Domain{}, remote, true},
	} {
		s.ProxyTLS = tc.mode
		if got := s.certAlertable(tc.in, tc.d, tc.nodes); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestEmitCertAlert(t *testing.T) {
	f := newNotifyFixture(t)
	in := f.in
	f.srv.EmitCertAlert(f.ctx, netcheck.CertAlert{Kind: netcheck.CertAlertExpiring, Host: "a.example.com", InstanceID: in.ID, Days: 7, NotAfter: time.Now()})
	f.srv.EmitCertAlert(f.ctx, netcheck.CertAlert{Kind: netcheck.CertAlertInvalid, Host: "a.example.com", InstanceID: in.ID, Reason: netcheck.CertReasonMissing})
	f.srv.EmitCertAlert(f.ctx, netcheck.CertAlert{Kind: netcheck.CertAlertInvalid, Host: "gone.example.com", InstanceID: "ins_gone"})
	evs, _ := f.st.ListEvents(f.ctx, f.p.ID, "", 50)
	got := map[string]int{}
	for _, e := range evs {
		if strings.HasPrefix(e.Kind, "domain.cert_") {
			got[e.Kind]++
			if e.ServiceID == nil || *e.ServiceID != in.ServiceID || !strings.Contains(e.Message, "a.example.com") {
				t.Errorf("event: %+v", e)
			}
		}
	}
	if got["domain.cert_expiring"] != 1 || got["domain.cert_invalid"] != 1 {
		t.Errorf("events: %v", got)
	}
}
