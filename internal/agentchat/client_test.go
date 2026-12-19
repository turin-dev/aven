package agentchat

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestCompleteStreamsTextAndToolCalls(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("authorization = %q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"Checking "}}]}`)
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"list_","arguments":"{\"project_id\":"}}]}}]}`)
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"projects","arguments":"\"prj_1\"}"}}]}}]}`)
		fmt.Fprintln(w, `data: [DONE]`)
	}))
	defer server.Close()

	var streamed strings.Builder
	got, err := (&Client{BaseURL: server.URL + "/v1", APIKey: "test-key", Model: "test-model"}).Complete(
		context.Background(), []Message{{Role: "user", Content: "check"}}, nil, func(s string) { streamed.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if streamed.String() != "Checking " || got.Content != "Checking " {
		t.Fatalf("streamed=%q content=%q", streamed.String(), got.Content)
	}
	if len(got.ToolCalls) != 1 || got.ToolCalls[0].ID != "call_1" || got.ToolCalls[0].Function.Name != "list_projects" || got.ToolCalls[0].Function.Arguments != `{"project_id":"prj_1"}` {
		t.Fatalf("tool call = %#v", got.ToolCalls)
	}
}

func TestCompleteReportsProviderErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, "slow down")
	}))
	defer server.Close()
	_, err := (&Client{BaseURL: server.URL, Model: "test"}).Complete(context.Background(), nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "slow down") {
		t.Fatalf("expected provider error, got %v", err)
	}
}

func TestCompleteAcceptsCompactDataAndFinishReason(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": keepalive\n\n")
		fmt.Fprint(w, "data:{\"choices\":[{\"delta\":{\"content\":\"안녕\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
	}))
	defer server.Close()
	got, err := (&Client{BaseURL: server.URL + "/v1/chat/completions", Model: "m"}).Complete(context.Background(), nil, nil, nil)
	if err != nil || got.Content != "안녕" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestCompleteRejectsTruncatedStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"half\"}}]}\n\n")
	}))
	defer server.Close()
	if _, err := (&Client{BaseURL: server.URL, Model: "m"}).Complete(context.Background(), nil, nil, nil); err == nil {
		t.Fatal("expected an error for a stream without [DONE] or finish_reason")
	}
}

func streamServer(t *testing.T, lines ...string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, l := range lines {
			fmt.Fprint(w, "data: "+l+"\n\n")
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestCompleteAssemblesToolCallsRobustly(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []string
		want  string // name(args) joined by ;
	}{
		{"index starts at 1", []string{
			`{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"c1","type":"function","function":{"name":"whoami","arguments":"{}"}}]}}]}`,
			`[DONE]`,
		}, "whoami({})"},
		{"no index, one id per call", []string{
			`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"list_projects","arguments":"{"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"}"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"id":"b","function":{"name":"whoami","arguments":"{}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		}, "list_projects({});whoami({})"},
		{"index 0 reused with a new id", []string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"list_projects","arguments":"{}"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"b","function":{"name":"whoami","arguments":"{}"}}]}}]}`,
			`[DONE]`,
		}, "list_projects({});whoami({})"},
		{"two indexes interleaved", []string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"get_","arguments":""}},{"index":1,"id":"b","function":{"name":"who","arguments":"{}"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"name":"ami"}},{"index":0,"function":{"name":"logs","arguments":"{}"}}]}}]}`,
			`[DONE]`,
		}, "get_logs({});whoami({})"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := streamServer(t, tc.lines...)
			got, err := (&Client{BaseURL: server.URL, Model: "m"}).Complete(context.Background(), nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			parts := []string{}
			for _, c := range got.ToolCalls {
				parts = append(parts, c.Function.Name+"("+c.Function.Arguments+")")
			}
			if strings.Join(parts, ";") != tc.want {
				t.Fatalf("tool calls = %v, want %s", parts, tc.want)
			}
		})
	}
}

func TestCompleteProviderErrorFormats(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   []string
	}{
		{401, `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error"}}`, []string{"401", "Incorrect API key provided", "check the agent API key"}},
		{404, `{"error":"model not found"}`, []string{"model not found", "endpoint URL and model name"}},
		{500, `{"detail":"upstream exploded"}`, []string{"upstream exploded"}},
		{502, ``, []string{"502 Bad Gateway"}},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		}))
		_, err := (&Client{BaseURL: server.URL, Model: "m"}).Complete(context.Background(), nil, nil, nil)
		server.Close()
		for _, w := range tc.want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("%d %s: %v, want %q", tc.status, tc.body, err, w)
			}
		}
	}
	// 스트림 중간의 오류: 객체와 문자열 모두
	for _, chunk := range []string{`{"error":{"message":"context length exceeded"}}`, `{"error":"context length exceeded"}`} {
		server := streamServer(t, chunk)
		if _, err := (&Client{BaseURL: server.URL, Model: "m"}).Complete(context.Background(), nil, nil, nil); err == nil || !strings.Contains(err.Error(), "context length exceeded") {
			t.Errorf("stream error %s: %v", chunk, err)
		}
	}
}

func TestCompleteAcceptsNonStreamingJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"whoami","arguments":"{}"}}]}}]}`)
	}))
	defer server.Close()
	got, err := (&Client{BaseURL: server.URL, Model: "m"}).Complete(context.Background(), nil, nil, nil)
	if err != nil || len(got.ToolCalls) != 1 || got.ToolCalls[0].Function.Name != "whoami" || got.Content != "" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestCompleteBoundsResponseSize(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		line := "data: {\"choices\":[{\"delta\":{\"content\":\"" + strings.Repeat("x", 64<<10) + "\"}}]}\n\n"
		for i := 0; i < (MaxResponseBytes/len(line))+10; i++ {
			if _, err := fmt.Fprint(w, line); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	if _, err := (&Client{BaseURL: server.URL, Model: "m"}).Complete(context.Background(), nil, nil, nil); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("oversized stream: %v", err)
	}
}

func requireRejectedTurn(t *testing.T, got Message, err error, reason string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), reason) {
		t.Fatalf("error = %v, want %q", err, reason)
	}
	if !reflect.DeepEqual(got, Message{}) {
		t.Fatalf("rejected turn returned %+v", got)
	}
}

func TestProviderTurnValidation(t *testing.T) {
	const function = `"function":{"name":"whoami","arguments":"{}"}`
	const call = `{"id":"c1",` + function + `}`
	withCalls := func(entries ...string) string {
		return `{"content":"preview","tool_calls":[` + strings.Join(entries, ",") + `]}`
	}
	for _, tc := range []struct {
		name    string
		message string
		finish  string
		wantErr string
	}{
		{"length with a complete-looking call", withCalls(call), "length", "length"},
		{"filtered call", withCalls(call), "content_filter", "content_filter"},
		{"truncated text", `{"content":"half"}`, "length", "length"},
		{"unknown finish", withCalls(call), "interrupted", "interrupted"},
		{"stop with a call", withCalls(call), "stop", "stop"},
		{"tool finish without a call", `{"content":"answer"}`, "tool_calls", "tool_calls"},
		{"missing ID", withCalls(`{` + function + `}`), "tool_calls", "ID"},
		{"empty ID", withCalls(`{"id":"",` + function + `}`), "tool_calls", "ID"},
		{"padded ID", withCalls(`{"id":" c1",` + function + `}`), "tool_calls", "ID"},
		{"control in ID", withCalls(`{"id":"a\u0000b",` + function + `}`), "tool_calls", "ID"},
		{"duplicate IDs", withCalls(call, call), "tool_calls", "duplicate"},
		{"empty explicit type", withCalls(`{"id":"c1","type":"",` + function + `}`), "tool_calls", "tool type"},
		{"unsupported second call", withCalls(call, `{"id":"c2","type":"custom",`+function+`}`), "tool_calls", "tool type"},
		{"blank function", withCalls(`{"id":"c1","function":{"name":" ","arguments":"{}"}}`), "tool_calls", "function name"},
		{"truncated arguments in second call", withCalls(call, `{"id":"c2","function":{"name":"whoami","arguments":"{"}}`), "tool_calls", "arguments"},
		{"missing arguments", withCalls(`{"id":"c1","function":{"name":"whoami"}}`), "tool_calls", "arguments"},
		{"non-object arguments", withCalls(`{"id":"c1","function":{"name":"whoami","arguments":"null"}}`), "tool_calls", "arguments"},
		{"wrong role", `{"role":"tool","content":"result"}`, "stop", "role"},
		{"legacy call", `{"function_call":{"name":"whoami","arguments":"{}"}}`, "", "function_call"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const envelope = `{"choices":[{%q:%s,"finish_reason":%q}]}`
			t.Run("JSON", func(t *testing.T) {
				got, err := readCompletion(strings.NewReader(fmt.Sprintf(envelope, "message", tc.message, tc.finish)))
				requireRejectedTurn(t, got, err, tc.wantErr)
			})
			t.Run("SSE", func(t *testing.T) {
				chunk := fmt.Sprintf(envelope, "delta", tc.message, tc.finish)
				got, err := readStream(strings.NewReader("data: "+chunk+"\n\ndata: [DONE]\n"), nil)
				requireRejectedTurn(t, got, err, tc.wantErr)
			})
		})
	}
}

func TestCompletionRequiresOneChoice(t *testing.T) {
	for _, tc := range []struct{ body, wantErr string }{
		{`{"choices":[]}`, "no choices"},
		{`{"choices":[{"index":0,"message":{"content":"a"}},{"index":1,"message":{"content":"b"}}]}`, "multiple choices"},
		{`{"choices":[{"finish_reason":"stop"}]}`, "message"},
	} {
		got, err := readCompletion(strings.NewReader(tc.body))
		requireRejectedTurn(t, got, err, tc.wantErr)
	}
}

func TestStreamRejectsAmbiguousTurns(t *testing.T) {
	const first = `{"choices":[{"index":0,"delta":{"content":"preview"}}]}`
	const stop = `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
	const tool = `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"whoami","arguments":"{}"}}]}}]}`
	for _, tc := range []struct {
		name    string
		chunks  []string
		wantErr string
	}{
		{"usage alone", []string{`{"choices":[],"usage":{}}`}, "no choices"},
		{"two choices in one chunk", []string{`{"choices":[{"delta":{"content":"a"}},{"delta":{"content":"b"}}]}`}, "multiple choices"},
		{"choice changes across chunks", []string{tool, `{"choices":[{"index":1,"delta":{"content":"other"}}]}`}, "multiple choices"},
		{"late unsafe finish", []string{tool, `{"choices":[{"finish_reason":"length"}]}`}, "length"},
		{"data after finish", []string{first, stop, tool}, "after finish_reason"},
		{"conflicting finish", []string{first, stop, `{"choices":[{"finish_reason":"content_filter"}]}`}, "after finish_reason"},
		{"provider error after finish", []string{first, stop, `{"error":"upstream failure"}`}, "upstream failure"},
		{"same ID claims another index", []string{tool, `{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"a","function":{"arguments":" "}}]}}]}`}, "duplicate"},
		{"same index redeclares named ID", []string{tool, tool}, "duplicate"},
		{"unsupported type on continuation", []string{tool, `{"choices":[{"delta":{"tool_calls":[{"index":0,"type":"custom"}]}}]}`}, "tool type"},
		{"anonymous continuation after interleaving", []string{
			tool, `{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"b","function":{"name":"other","arguments":"{"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"}"}}]}}]}`,
		}, "ambiguous"},
		{"two entries merged via missing ID", []string{
			`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"get_","arguments":"{"}},{"function":{"name":"logs","arguments":"}"}}]}}]}`,
		}, "ambiguous"},
		{"anonymous continuation after two unindexed calls in one delta", []string{
			`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"who","arguments":"{}"}},{"id":"b","function":{"name":"get_","arguments":"{}"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"function":{"name":"logs"}}]}}]}`,
		}, "ambiguous"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := streamServer(t, append(tc.chunks, "[DONE]")...)
			got, err := (&Client{BaseURL: server.URL, Model: "m"}).Complete(context.Background(), nil, nil, nil)
			requireRejectedTurn(t, got, err, tc.wantErr)
		})
	}
}

func TestMultipleCallsMatchAcrossTransports(t *testing.T) {
	const args = `{"key":1}`
	want := Message{Role: "assistant", ToolCalls: []ToolCall{
		{ID: "a", Type: "function", Function: Function{Name: "first", Arguments: args}},
		{ID: "b", Type: "function", Function: Function{Name: "second", Arguments: "{}"}},
	}}
	got, err := readCompletion(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"a","function":{"name":"first","arguments":"{\"key\":1}"}},{"id":"b","type":"function","function":{"name":"second","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("JSON returned %+v, %v", got, err)
	}
	server := streamServer(t,
		`{"choices":[{"delta":{"content":" ","tool_calls":[{"id":"a","function":{"name":"first","arguments":"{"}},{"id":"b","function":{"name":"second","arguments":"{"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"id":"b","function":{"arguments":"}"}},{"id":"a","function":{"arguments":"\"key\":1}"}}]},"finish_reason":"tool_calls"}]}`,
		"[DONE]",
	)
	got, err = (&Client{BaseURL: server.URL, Model: "m"}).Complete(context.Background(), nil, nil, nil)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("SSE returned %+v, %v", got, err)
	}
}

func TestStreamTerminalDeltaAndUsage(t *testing.T) {
	server := streamServer(t,
		`{"choices":[{"index":0,"delta":{"role":"assistant","content":"checking","tool_calls":[{"index":2,"id":"opaque:1","function":{"name":"get_","arguments":" {"}}]},"finish_reason":null}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":2,"function":{"name":"logs"}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"id":"opaque:1","function":{"arguments":"} "}}]},"finish_reason":"tool_calls"}]}`,
		`{"choices":[],"usage":{"completion_tokens":10}}`,
	)
	var preview strings.Builder
	got, err := (&Client{BaseURL: server.URL, Model: "m"}).Complete(context.Background(), nil, nil, func(s string) { preview.WriteString(s) })
	want := Message{Role: "assistant", Content: "checking", ToolCalls: []ToolCall{{
		ID: "opaque:1", Type: "function", Function: Function{Name: "get_logs", Arguments: " {} "},
	}}}
	if err != nil || !reflect.DeepEqual(got, want) || preview.String() != want.Content {
		t.Fatalf("got %+v, %v, preview %q", got, err, preview.String())
	}
}

func TestResponseByteLimit(t *testing.T) {
	const jsonBody = `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`
	const chunk = "data: " + `{"choices":[{"delta":{"content":"ok"}}]}` + "\r\n"
	const done = "data: [DONE]" // the final line need not have a newline
	comment := ":" + strings.Repeat("x", 64<<10) + "\r\n"
	padding := MaxResponseBytes - len(chunk) - len(done)
	sseBody := chunk + strings.Repeat(comment, padding/len(comment)) + done + strings.Repeat(" ", padding%len(comment))
	for _, tc := range []struct {
		name string
		body string
		read func(io.Reader) (Message, error)
	}{
		{"JSON", jsonBody + strings.Repeat(" ", MaxResponseBytes-len(jsonBody)), readCompletion},
		{"SSE with CRLF", sseBody, func(r io.Reader) (Message, error) { return readStream(r, nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.read(strings.NewReader(tc.body))
			if err != nil || got.Content != "ok" {
				t.Fatalf("at limit: got %+v, %v", got, err)
			}
			got, err = tc.read(strings.NewReader(tc.body + "\n"))
			requireRejectedTurn(t, got, err, "larger than")
		})
	}
}
