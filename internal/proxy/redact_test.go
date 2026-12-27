package proxy

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

func TestLogsRedactDeployHookTokens(t *testing.T) {
	b, err := New(Config{}).Build(nil)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Logging struct {
			Logs map[string]struct {
				Encoder struct {
					Format string                       `json:"format"`
					Wrap   map[string]string            `json:"wrap"`
					Fields map[string]map[string]string `json:"fields"`
				} `json:"encoder"`
			} `json:"logs"`
		} `json:"logging"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"default", "access"} { // 오류 로그에도 요청 URI가 남는다
		enc := cfg.Logging.Logs[name].Encoder
		f := enc.Fields["request>uri"]
		if enc.Format != "filter" || enc.Wrap["format"] != "json" || f["filter"] != "regexp" {
			t.Fatalf("%s encoder: %+v", name, enc)
		}
		re := regexp.MustCompile(f["regexp"])
		for in, want := range map[string]string{
			"/api/webhooks/deploy/dh_secret":       "/api/webhooks/deploy/REDACTED",
			"/api/webhooks/deploy/dh_secret?x=1":   "/api/webhooks/deploy/REDACTED?x=1",
			"//api//webhooks/deploy//dh_secret/":   "//api//webhooks/deploy//REDACTED/",
			"/api/webhooks/github":                 "/api/webhooks/github",
			"/shop/api/webhooks/deploy/x?q=secret": "/shop/api/webhooks/deploy/x?q=secret",
		} {
			if got := re.ReplaceAllString(in, f["value"]); got != want {
				t.Errorf("%s: %q, want %q", in, got, want)
			}
		}
	}
	if strings.Contains(string(b), "dh_") {
		t.Error("config must not name tokens")
	}
}
