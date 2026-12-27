package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/applogin"
	"github.com/turin-dev/aven/internal/proxy"
)

func TestAgentAppLoginAsksServerAndFailsClosed(t *testing.T) {
	h := &Handler{}
	wake := h.WakeHandler()
	visit := func(token string) int {
		r := httptest.NewRequest("GET", "http://"+applogin.Host+applogin.CheckPath, nil)
		for k, v := range map[string]string{applogin.HeaderHost: "a.example.com", applogin.HeaderDomain: "a.example.com", applogin.HeaderMethod: "POST", applogin.HeaderURI: "/", applogin.HeaderScheme: "https"} {
			r.Header.Set(k, v)
		}
		r.AddCookie(&http.Cookie{Name: applogin.SessionCookie, Value: token})
		w := httptest.NewRecorder()
		wake.ServeHTTP(w, r)
		return w.Code
	}
	good, bad := strings.Repeat("A", 43), strings.Repeat("Q", 42)+"A"
	if c := visit(good); c != 503 {
		t.Fatalf("disconnected agent: %d", c)
	}
	var link *upLink
	link = &upLink{write: func(_ context.Context, m agentprotocol.Message) error {
		var c applogin.Call
		json.Unmarshal(m.Payload, &c)
		rep := agentprotocol.Message{ID: m.ID, Reply: true}
		res := applogin.ResultLogin
		if m.Operation == agentprotocol.OpAppLogin && c.Token == good && c.Domain == "a.example.com" {
			res = applogin.ResultAllow
		}
		rep.Payload, _ = json.Marshal(applogin.Reply{Result: res})
		go link.deliver(rep)
		return nil
	}}
	h.setLink(link)
	if c := visit(good); c != 204 {
		t.Fatalf("allowed: %d", c)
	}
	if c := visit(bad); c != 401 {
		t.Fatalf("rejected: %d", c)
	}
	h.setLink(nil)
	if c := visit(bad); c != 503 {
		t.Fatalf("connection lost: %d", c)
	}
}

func TestValidateRoutesAppLogin(t *testing.T) {
	r := proxy.Route{Hosts: []string{"a.example.com"}, Upstreams: []string{"aven-x-1:80"}, AppLogin: &proxy.AppLogin{PublicPaths: []string{"/hooks/*"}}}
	if err := ValidateRoutes([]proxy.Route{r}); err != nil {
		t.Fatal(err)
	}
	r.AppLogin = &proxy.AppLogin{PublicPaths: []string{"/*"}}
	if ValidateRoutes([]proxy.Route{r}) == nil {
		t.Fatal("public path /* accepted")
	}
}
