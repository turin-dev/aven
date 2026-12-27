package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/turin-dev/aven/internal/store"
)

const testBotToken = "123456789:AAExampleExampleExampleExample_12345"

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func tgResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

// tgNotifier는 요청을 rt로 받고 기다림을 waits에 적는 Notifier다(실제로 기다리지 않는다).
func tgNotifier(rt roundTrip, waits *[]time.Duration) *Notifier {
	return &Notifier{client: &http.Client{Transport: rt}, Backoff: []time.Duration{2 * time.Second, 8 * time.Second},
		wait: func(d time.Duration) <-chan time.Time {
			*waits = append(*waits, d)
			c := make(chan time.Time, 1)
			c <- time.Time{}
			return c
		}}
}

func TestTelegramRequest(t *testing.T) {
	var waits []time.Duration
	var got map[string]any
	n := tgNotifier(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.URL.String() != "https://api.telegram.org/bot"+testBotToken+"/sendMessage" {
			t.Errorf("request: %s %s", r.Method, r.URL)
		}
		got = nil
		json.NewDecoder(r.Body).Decode(&got)
		return tgResponse(200, `{"ok":true,"result":{}}`), nil
	}, &waits)
	pl := &Payload{Kind: "deploy.failed", Message: "<b>*x*</b>", Project: Ref{Name: "acme"}}
	cfg := store.ChannelConfig{BotToken: testBotToken, ChatID: "-1001234567890", TopicID: 7}
	res := n.sendTelegram(context.Background(), cfg, pl)
	if res.Err != nil || res.Attempts != 1 || res.StatusCode == nil || *res.StatusCode != 200 {
		t.Fatalf("result: %+v", res)
	}
	if got["chat_id"] != "-1001234567890" || got["message_thread_id"] != float64(7) || got["text"] != "[acme] deploy.failed: <b>*x*</b>" {
		t.Errorf("body: %v", got)
	}
	if _, ok := got["parse_mode"]; ok {
		t.Error("message must be plain text")
	}
	cfg.TopicID = 0
	n.sendTelegram(context.Background(), cfg, pl)
	if _, ok := got["message_thread_id"]; ok {
		t.Error("message_thread_id sent without a topic")
	}
}

// 응답이 토큰을 되풀이하면 자르기 전에 가린다. 자른 뒤에는 토큰의 앞부분만 남아 알아볼 수 없다.
func TestTelegramErrorHidesCutToken(t *testing.T) {
	var waits []time.Duration
	n := tgNotifier(func(*http.Request) (*http.Response, error) {
		return tgResponse(404, `{"ok":false,"description":"`+strings.Repeat("x", 160)+" "+testBotToken+`"}`), nil
	}, &waits)
	res := n.sendTelegram(context.Background(), store.ChannelConfig{BotToken: testBotToken, ChatID: "@ops_channel"}, &Payload{})
	if res.Err == nil || strings.Contains(res.Err.Error(), testBotToken[:15]) {
		t.Fatalf("error: %v", res.Err)
	}
}

func TestTelegramTextLimit(t *testing.T) {
	units := func(s string) int { return len(utf16.Encode([]rune(s))) }
	for _, s := range []string{strings.Repeat("가", 5000), strings.Repeat("😀", 3000), "a" + strings.Repeat("😀", 3000), strings.Repeat("a", 4097)} {
		out := telegramText(s)
		if n := units(out); n > telegramTextLimit || n < telegramTextLimit-2 || !strings.HasSuffix(out, "…") || strings.Contains(out, "\uFFFD") {
			t.Errorf("cut to %d units", n)
		}
	}
	for _, s := range []string{"", "짧은 글", strings.Repeat("a", 4096), strings.Repeat("😀", 2048)} {
		if telegramText(s) != s {
			t.Errorf("text of %d units was changed", units(s))
		}
	}
}

func TestTelegramRetryAfter(t *testing.T) {
	var waits []time.Duration
	calls := 0
	n := tgNotifier(func(*http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			return tgResponse(429, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 17","parameters":{"retry_after":17}}`), nil
		case 2:
			return tgResponse(502, "bad gateway"), nil
		}
		return tgResponse(200, `{"ok":true}`), nil
	}, &waits)
	cfg := store.ChannelConfig{BotToken: testBotToken, ChatID: "@ops_channel"}
	res := n.sendTelegram(context.Background(), cfg, &Payload{})
	if res.Err != nil || res.Attempts != 3 || len(waits) != 2 || waits[0] != 17*time.Second || waits[1] != 8*time.Second {
		t.Fatalf("result %+v waits %v", res, waits)
	}

	// 너무 긴 retry_after나 시간 제한을 넘는 기다림은 하지 않고 이유를 남긴다
	limited := func(*http.Request) (*http.Response, error) {
		return tgResponse(429, `{"ok":false,"description":"Too Many Requests: retry after 50","parameters":{"retry_after":50}}`), nil
	}
	waits = nil
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res = tgNotifier(limited, &waits).sendTelegram(ctx, cfg, &Payload{})
	if res.Err == nil || !strings.Contains(res.Err.Error(), "retry after 50") || res.Attempts != 1 || len(waits) != 0 {
		t.Errorf("deadline: %+v waits %v", res, waits)
	}
	res = tgNotifier(func(*http.Request) (*http.Response, error) {
		return tgResponse(429, `{"ok":false,"parameters":{"retry_after":3600}}`), nil
	}, &waits).sendTelegram(context.Background(), cfg, &Payload{})
	if res.Err == nil || res.Attempts != 1 || len(waits) != 0 {
		t.Errorf("long retry_after: %+v waits %v", res, waits)
	}
}

func TestTelegramErrorsDoNotLeakToken(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	ch := &store.NotificationChannel{Kind: store.ChannelTelegram, Name: "tg", Enabled: true, Events: []string{"*"},
		Config: store.ChannelConfig{BotToken: testBotToken, ChatID: "42"}}
	if err := st.CreateChannel(ctx, ch); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		rt       roundTrip
		attempts int
		want     string
	}{
		"network": {func(*http.Request) (*http.Response, error) { return nil, errors.New("connection refused") }, 3, "connection refused"},
		"echo": {func(r *http.Request) (*http.Response, error) {
			return tgResponse(404, `{"ok":false,"description":"Not Found: `+r.URL.Path+`"}`), nil
		}, 1, "HTTP 404"},
		"rejected": {func(*http.Request) (*http.Response, error) {
			return tgResponse(403, `{"ok":false,"description":"Forbidden: bot was kicked"}`), nil
		}, 1, "bot was kicked"},
		"migrated": {func(*http.Request) (*http.Response, error) {
			return tgResponse(400, `{"ok":false,"description":"Bad Request: group chat was upgraded","parameters":{"migrate_to_chat_id":-100777}}`), nil
		}, 1, "-100777"},
		"not ok": {func(*http.Request) (*http.Response, error) { return tgResponse(200, "<html>"), nil }, 1, "HTTP 200"},
	} {
		var logs bytes.Buffer
		var waits []time.Duration
		n := tgNotifier(tc.rt, &waits)
		n.Store, n.Log = st, slog.New(slog.NewTextHandler(&logs, nil))
		res := n.Test(ctx, ch, nil, "")
		if res.Err == nil || res.Attempts != tc.attempts || !strings.Contains(res.Err.Error(), tc.want) {
			t.Errorf("%s: %+v", name, res)
		}
		ds, _ := st.ListDeliveries(ctx, ch.ID)
		if len(ds) == 0 || ds[0].Status != "failed" {
			t.Fatalf("%s: no failed delivery", name)
		}
		if all := res.Err.Error() + ds[0].Error + logs.String(); strings.Contains(all, testBotToken) || strings.Contains(all, "AAExample") {
			t.Errorf("%s: token leaked: %s", name, all)
		}
	}
}

func TestTelegramRejectsBadConfigWithoutSending(t *testing.T) {
	var waits []time.Duration
	n := tgNotifier(func(*http.Request) (*http.Response, error) {
		t.Error("request sent")
		return nil, errors.New("x")
	}, &waits)
	for _, cfg := range []store.ChannelConfig{{}, {BotToken: testBotToken}, {BotToken: "1/../x", ChatID: "1"}} {
		if res := n.sendTelegram(context.Background(), cfg, &Payload{}); res.Err == nil {
			t.Errorf("%+v accepted", cfg)
		}
	}
	for s, want := range map[string]bool{"42": true, "-1001234567890": true, "@channel_1": true, "": false, "0": false, "@x": false, "abc": false, "1 2": false} {
		if ValidTelegramChat(s) != want {
			t.Errorf("ValidTelegramChat(%q) != %v", s, want)
		}
	}
}

func TestDispatchSendsTelegram(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	p := &store.Project{Name: "acme"}
	if _, err := st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	ch := &store.NotificationChannel{ProjectID: &p.ID, Kind: store.ChannelTelegram, Name: "tg", Enabled: true, Events: []string{"backup.failed"},
		Config: store.ChannelConfig{BotToken: testBotToken, ChatID: "42"}}
	if err := st.CreateChannel(ctx, ch); err != nil {
		t.Fatal(err)
	}
	var texts []string
	var waits []time.Duration
	n := tgNotifier(func(r *http.Request) (*http.Response, error) {
		var b struct{ Text string }
		json.NewDecoder(r.Body).Decode(&b)
		texts = append(texts, b.Text)
		return tgResponse(200, `{"ok":true}`), nil
	}, &waits)
	n.Store = st
	for _, k := range []string{"volume.backup.failed", "dbbackup.failed", "backup.done"} {
		n.Dispatch(&store.Event{ID: store.NewID("evt"), ProjectID: p.ID, Kind: k, Message: "m", CreatedAt: time.Now()})
	}
	if len(texts) != 2 || !strings.Contains(texts[0], "volume.backup.failed") || !strings.Contains(texts[1], "dbbackup.failed") {
		t.Errorf("sent: %v", texts)
	}
}
