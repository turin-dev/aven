package redact

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"
)

// 비밀 검사 도구가 이 파일을 신고하지 않도록 토큰 모양은 이어 붙여 만든다.
var (
	fakeGitHub = "ghp" + "_" + strings.Repeat("aB3d", 9)
	fakeAWS    = "AKIA" + "IOSFODNN7EXAMPLE"
	fakeJWT    = "eyJ" + "hbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.c2lnbmF0dXJlLXZhbHVl"
	fakeStripe = "sk" + "_live_" + strings.Repeat("4eC3", 6)
	fakeOpenAI = "sk" + "-proj-" + strings.Repeat("Ab1x", 8)
	keyLine1   = "MIIEpAIBAAKCAQEA" + strings.Repeat("x7Kd", 12)
	keyLine2   = "Zm9vYmFyYmF6cXV4" + strings.Repeat("Q2w9", 12)
	fakePEM    = "-----BEGIN RSA " + "PRIVATE KEY-----\n" + keyLine1 + "\n" + keyLine2 + "\nQw==\n-----END RSA " + "PRIVATE KEY-----"
)

func TestPatterns(t *testing.T) {
	r := New()
	for _, tc := range []struct{ in, want string }{
		{"clone with " + fakeGitHub + " ok", "clone with [redacted] ok"},
		{"key=" + fakeAWS, "key=[redacted]"},
		{"POST https://aven.example.com/api/webhooks/deploy/dh_" + strings.Repeat("aB3", 14) + "z", "POST https://aven.example.com/api/webhooks/deploy/[redacted]"},
		{"jwt " + fakeJWT + " end", "jwt [redacted] end"},
		{"\x1b[32m" + fakeOpenAI + "\x1b[0m", "\x1b[32m[redacted]\x1b[0m"},
		{`line\n` + fakeStripe, `line\n[redacted]`},
		{"postgres://app:p@ss,w0rd@db:5432/x", "postgres://app:[redacted]@db:5432/x"},
		{"redis://:hunter22@cache:6379", "redis://:[redacted]@cache:6379"},
		{"https://" + strings.Repeat("a1", 12) + "@sentry.io/1", "https://[redacted]@sentry.io/1"},
		{"Authorization: Bearer abc123def", "Authorization: Bearer [redacted]"},
		{"map[Authorization:[Basic dXNlcjpwYXNz] Accept:[*/*]]", "map[Authorization:[Basic [redacted]] Accept:[*/*]]"},
		{`{"authorization":"Bearer abc123def"}`, `{"authorization":"Bearer [redacted]"}`},
		{"X-Api-Key: 9f8e7d6c5b", "X-Api-Key: [redacted]"},
		{"Set-Cookie: sid=abc123; Path=/", "Set-Cookie: [redacted]"},
		{"password=hunter2 user=app", "password=[redacted] user=app"},
		{"DB_PASSWORD: 'correct horse battery'", "DB_PASSWORD: '[redacted]'"},
		{`{"password":"a \"quoted\" pass","port":5432}`, `{"password":"[redacted]","port":5432}`},
		{`{\"password\":\"hunter2\",\"user\":\"app\"}`, `{\"password\":\"[redacted]\",\"user\":\"app\"}`},
		{"GET /cb?access_token=zz91kq0x&state=1", "GET /cb?access_token=[redacted]&state=1"},
		{"mytool --password hunter2 --verbose", "mytool --password [redacted] --verbose"},
		{"ALTER USER app PASSWORD 'hunter2'", "ALTER USER app PASSWORD '[redacted]'"},
		{"before\n" + fakePEM + "\nafter", "before\n[redacted]\nafter"},
		{strings.ReplaceAll(fakePEM, "\n", `\n`), "[redacted]"},
	} {
		got := r.Text(tc.in)
		if got != tc.want {
			t.Errorf("Text(%q)\n got %q\nwant %q", tc.in, got, tc.want)
		}
		if again := r.Text(got); again != got {
			t.Errorf("not stable: %q then %q", got, again)
		}
	}
}

func TestPatternsKeepOrdinaryLogs(t *testing.T) {
	r := New()
	for _, s := range []string{
		"listening on http://0.0.0.0:8080/healthz",
		"password authentication failed for user \"app\"",
		"password: invalid", "token: expired", "error: missing secret: required",
		"max_tokens=4096 total_tokens: 128000", "password=$DB_PASSWORD", "PASSWORD=${DB_PASSWORD}",
		"tests passed=120 bypassed", "PWD=/app", "SECRET_FILE=/run/secrets/db", "TOKEN_URL=https://auth.example.com/token",
		"task-runner-7d9f8b6c5-abcdefghij started", "sha256:" + strings.Repeat("ab12", 16),
		"commit 9cc0020f1262f8e00abbf1234567890abcdef123", "dep_abcdefghij234 live, svc_zyxwvutsrq765",
		"password: \"<sealed>\"", "git clone ssh://git@github.com/acme/web.git", "비밀번호가 틀렸습니다",
	} {
		if got := r.Text(s); got != s {
			t.Errorf("changed %q to %q", s, got)
		}
	}
}

func TestKnownValues(t *testing.T) {
	r := New()
	r.AddVariable("DB_PASSWORD", "p@ss \"w\"&/rd<9>", false)
	r.AddVariable("SESSION", "correcthorsebattery", true)
	r.AddVariable("DATABASE_URL", "postgres://app:s3cr%40tpw@db/x", false)
	r.AddVariable("PLAIN_NAME", "Zx81-Quux", false)
	r.AddVariable("CERT", fakePEM, false)
	r.AddVariable("GCP", `{"type":"service_account","private_key_id":"0a1b2c3d4e5f","client_email":"a@b.c"}`, false)
	pw := "p@ss \"w\"&/rd<9>"
	once, _ := json.Marshal(pw)
	twice, _ := json.Marshal(string(once))
	for _, s := range []string{
		"got " + pw, "got " + string(once), "got " + string(twice), "q=" + url.QueryEscape(pw), url.PathEscape(pw),
		"xcorrecthorsebatteryx", "auth s3cr@tpw", "auth s3cr%40tpw", "Zx81-Quux", "line " + keyLine2, "id 0a1b2c3d4e5f",
	} {
		got := r.Text(s)
		if !strings.Contains(got, Placeholder) || strings.Contains(got, pw) || strings.Contains(got, "correcthorse") || strings.Contains(got, "s3cr") || strings.Contains(got, keyLine2) {
			t.Errorf("Text(%q) = %q", s, got)
		}
	}
	if got := r.Text("type service_account for a@b.c"); strings.Contains(got, Placeholder) {
		t.Errorf("ordinary JSON fields masked: %q", got)
	}
}

func TestTrivialValuesAreKept(t *testing.T) {
	r := New()
	for k, v := range map[string]string{
		"SECRET_ENABLED": "true", "TOKEN": "none", "KEY_PORT": "5432", "PASSWORD": "postgres", "API_KEY": "abc", "SECRET_X": "******",
		"NODE_ENV": "production", "LOG_LEVEL": "debug", "REGION": "eu-central-1", "HOST": "db1.internal", "MODEL": "gpt-4.1-mini",
		"API_URL": "https://api.example.com/v1", "TOKEN_URL": "https://auth.example.com", "GIT_SHA": "9cc0020f1262f8e00abbf123",
		"SERVICE_KEY": "svc_abcdefghij234", "AVEN_PROJECT_ID": "prj_abcdefghij234", "PG_SECRET_REF": "${{db.PASSWORD}}",
	} {
		r.AddVariable(k, v, false)
	}
	r.AddVariable("FLAG", "true", true)
	r.AddVariable("SEALED_PORT", "8080", true)
	r.AddVariable("ODD", "redacted", true)
	r.AddSecret("")
	if len(r.seen) != 0 {
		t.Fatalf("trivial values registered: %v", r.seen)
	}
	// 짧은 비밀은 낱말로 나올 때만 가린다.
	r.AddVariable("PIN", "cat5", true)
	if got := r.Text(`cat5 concat55 \ncat5`); got != `[redacted] concat55 \n[redacted]` {
		t.Fatalf("short value: %q", got)
	}
}

func TestOverlappingValues(t *testing.T) {
	r := New()
	r.AddSecret("abcdef12")
	r.AddSecret("ef12ghij")
	r.AddSecret("abcdef12-long-form")
	for in, want := range map[string]string{
		"x abcdef12ghij y":       "x [redacted] y",
		"x abcdef12-long-form y": "x [redacted] y",
		"tok " + fakeJWT[:20] + "abcdef12." + fakeJWT[21:] + " y": "tok [redacted] y",
	} {
		if got := r.Text(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

func TestJSONKeepsShape(t *testing.T) {
	r := New()
	r.AddSecret("s3cr3t\nvalue")
	in := `{"z":1.50,"a":"x s3cr3t\nvalue \u003cb\u003e","set":{"API_TOKEN":"generated-by-model","MODE":"fast"},"names":["API_TOKEN"],"n":12345678901234567890}`
	want := `{"z":1.50,"a":"x [redacted] \u003cb\u003e","set":{"API_TOKEN":"[redacted]","MODE":"fast"},"names":["API_TOKEN"],"n":12345678901234567890}`
	if got := string(r.JSON([]byte(in))); got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
	if got := string(r.JSON([]byte("not json password=hunter2"))); got != "not json password=[redacted]" {
		t.Fatalf("plain text = %s", got)
	}
}

func TestPrivateKeySplitAcrossLogLines(t *testing.T) {
	type entry struct {
		T   string `json:"t"`
		Msg string `json:"msg"`
	}
	pem := strings.Split(fakePEM, "\n")
	for name, lines := range map[string][]string{
		"whole":    pem,
		"no begin": pem[1:],
		"no end":   pem[:3],
		"middle":   pem[1:3],
	} {
		logs := []entry{{"1", "starting"}}
		for _, l := range lines {
			logs = append(logs, entry{"2", l})
		}
		logs = append(logs, entry{"3", "ready on port 80"})
		raw, _ := json.Marshal(map[string]any{"logs": logs})
		got := string(New().JSON(raw))
		if strings.Contains(got, keyLine1) || strings.Contains(got, keyLine2) || strings.Contains(got, "Qw==") ||
			!strings.Contains(got, "starting") || !strings.Contains(got, "ready on port 80") || !json.Valid([]byte(got)) {
			t.Errorf("%s: %s", name, got)
		}
	}
}

// 가리기 전에 24,000바이트에서 잘라 저장한 옛 결과: 로그 JSON이 문자열 안에 한 번 더 이스케이프돼 있고 끝이 잘려 있다.
func TestLegacyTruncatedResult(t *testing.T) {
	r := New()
	r.AddVariable("SESSION_KEY", "tr0ub4dor \"and\" three", false)
	inner, _ := json.Marshal(map[string]string{"msg": `{"v":"tr0ub4dor \"and\" three"}`, "z": "tr0ub4dor \"and\" three"})
	cut := string(inner[:len(inner)-9])
	raw, _ := json.Marshal(map[string]any{"truncated": true, "preview": cut})
	got := string(r.JSON(raw))
	if strings.Contains(got, "tr0ub") || strings.Count(got, Placeholder) != 2 {
		t.Fatalf("legacy result = %s", got)
	}
}

func TestNilRedactorUsesPatterns(t *testing.T) {
	var r *Redactor
	if got := r.Text("password=hunter2"); got != "password=[redacted]" {
		t.Fatal(got)
	}
	if got := string(r.JSON([]byte(`{"truncated":true,"preview":"password=hunter2"}`))); strings.Contains(got, "hunter2") {
		t.Fatal(got)
	}
}

func bigLog() (*Redactor, string) {
	r := New()
	for i := range 2000 {
		r.AddSecret("secret-" + strings.Repeat(string(rune('a'+i%26)), 3) + "-" + time.Unix(int64(i)*7919, 0).UTC().Format("150405.02012006"))
	}
	line := `2026-12-25T10:00:00Z INFO request method=GET path=/api/items/42 status=200 token_count=12 user="kim" 처리 완료` + "\n"
	return r, strings.Repeat(line, 40000)
}

func TestLargeLogIsFast(t *testing.T) {
	r, s := bigLog()
	start := time.Now()
	if got := r.Text(s + "password=hunter2"); !strings.HasSuffix(got, "password=[redacted]") {
		t.Fatal("missed the last line")
	}
	// 느린 CI도 통과하는 넉넉한 상한이다. 제곱 시간이 되면 이보다 훨씬 오래 걸린다.
	if d := time.Since(start); d > 20*time.Second {
		t.Fatalf("%d bytes took %s", len(s), d)
	}
}

// 로그 내용은 서비스가 정한다. 되풀이되는 글로 서버를 붙잡아 둘 수 없어야 한다.
func TestHostileLogsAreFast(t *testing.T) {
	r := New()
	r.AddSecret("zebra-battery-42")
	const size = 1 << 20
	for _, unit := range []string{"token:", "token=", "password=\"", "a", "api_key", "https://a:", "authorization:", "eyJa.", "-----BEGIN PRIVATE KEY-----", "--token", "cookie:", "sk-", "[0;"} {
		start := time.Now()
		r.Text(strings.Repeat(unit, size/len(unit)))
		if d := time.Since(start); d > 10*time.Second {
			t.Errorf("%q: %s", unit, d)
		} else {
			t.Logf("%q: %s", unit, d)
		}
	}
}

func BenchmarkText(b *testing.B) {
	r, s := bigLog()
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		r.Text(s)
	}
}
