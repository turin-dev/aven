package prcomment

import (
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/store"
)

func TestEscape(t *testing.T) {
	for in, want := range map[string]string{
		"web-1":               "web-1",
		"웹 서비스":               "웹 서비스",
		"a|b":                 "a&#124;b",
		"`x`":                 "&#96;x&#96;",
		"</code><img src=x>":  "&#60;&#47;code&#62;&#60;img src&#61;x&#62;",
		"@octocat #12":        "&#64;octocat &#35;12",
		"[a](https://e.test)": "&#91;a&#93;&#40;https&#58;&#47;&#47;e&#46;test&#41;",
		"a\n| b":              "a &#124; b",
		"a\u202eb\x00":        "ab",
	} {
		if got := escape(in); got != want {
			t.Errorf("escape(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRenderActive(t *testing.T) {
	env := &store.Environment{ProjectID: "prj_1", Name: "pr-7"}
	mk := func(name string, status store.DeployStatus, domains ...store.Domain) row {
		in := &store.Instance{ServiceID: "svc_" + name}
		in.Domains = domains
		return row{service: name, inst: in, dep: &store.Deployment{ID: "dep_" + name, Status: status}}
	}
	rows := []row{
		mk("web", store.DepLive, store.Domain{Host: "a.example.com"}, store.Domain{Host: "old.example.com", Redirect: &store.Redirect{To: "a.example.com"}},
			store.Domain{Host: "*.example.com"}, store.Domain{Host: "plain.example.com", TLS: "off"}),
		mk("a|<b>@x", store.DepQueued),
		mk("skipped", store.DepSkipped, store.Domain{Host: "skipped.example.com"}),
	}
	b := renderActive("p|q", env, rows, "https://aven.example.com", false)
	for _, want := range []string{
		"project <code>p&#124;q</code>", "| <code>a&#124;&#60;b&#62;&#64;x</code> | Queued | – |",
		`<a href="https://a.example.com/">a&#46;example&#46;com</a>`, `href="http://plain.example.com/"`,
	} {
		if !strings.Contains(b, want) {
			t.Errorf("missing %q in\n%s", want, b)
		}
	}
	for _, bad := range []string{"old.example.com", "*.example.com", "skipped.example.com", "dep_skipped"} {
		if strings.Contains(b, bad) {
			t.Errorf("unexpected %q in\n%s", bad, b)
		}
	}
	for _, line := range strings.Split(b, "\n") {
		if strings.HasPrefix(line, "| ") && strings.Count(line, "|") != 5 {
			t.Errorf("broken table row: %s", line)
		}
	}
	if b := renderActive("p", env, rows, "", true); strings.Contains(b, "Logs") || strings.Contains(b, "?project=") || !strings.Contains(b, "http://a.example.com/") {
		t.Errorf("without a public URL:\n%s", b)
	}
	var many []row
	for i := 0; i < maxRows+5; i++ {
		many = append(many, mk(strings.Repeat("|", 40), store.DepLive, store.Domain{Host: strings.Repeat("a", 60) + ".example.com"}))
	}
	if b := renderActive("p", env, many, "https://aven.example.com", false); len(b) > 65000 || !strings.Contains(b, "more services are not shown") {
		t.Errorf("long comment: %d bytes", len(b))
	}
	for i := range many {
		many[i].service = "s"
	}
	if b := renderActive("p", env, many, "", false); !strings.Contains(b, "5 more services") {
		t.Errorf("row limit not applied")
	}
}

func TestStatusText(t *testing.T) {
	old, ci := "dep_old", "CI 실패"
	for _, tc := range []struct {
		status store.DeployStatus
		inst   string
		cur    *string
		err    *string
		want   string
	}{
		{store.DepWaiting, "", nil, nil, "Waiting for CI"},
		{store.DepBuilding, "", nil, nil, "Deploying"},
		{store.DepLive, store.InstOnline, nil, nil, "**Ready**"},
		{store.DepLive, store.InstOffline, nil, nil, "Stopped"},
		{store.DepCrashed, store.InstCrashed, nil, nil, "Crashed"},
		{store.DepFailed, store.InstOnline, &old, nil, "**Failed**, the previous version is still running"},
		{store.DepFailed, store.InstFailed, nil, nil, "**Failed**"},
		{store.DepSkipped, "", nil, nil, "Not deployed (unchanged, uses the base environment)"},
		{store.DepSkipped, "", nil, &ci, "Not deployed (CI failed)"},
		{"new-status", "", nil, nil, "Unknown"},
	} {
		in := &store.Instance{Status: tc.inst, CurrentDeploymentID: tc.cur}
		if got := statusText(in, &store.Deployment{ID: "dep_new", Status: tc.status, Error: tc.err}); got != tc.want {
			t.Errorf("%s/%s = %q, want %q", tc.status, tc.inst, got, tc.want)
		}
	}
}
