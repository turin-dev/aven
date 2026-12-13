package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
)

func TestParseAgentFlags(t *testing.T) {
	o, err := parseAgentFlags([]string{"-p", "show logs", "--json", "-s", "web", "-e", "staging"})
	if err != nil || o.prompt != "show logs" || !o.json || o.svc != "web" || o.env != "staging" {
		t.Fatalf("%+v %v", o, err)
	}
	o, err = parseAgentFlags([]string{"-y", "what", "is", "failing?"})
	if err != nil || o.prompt != "what is failing?" || !o.yes {
		t.Fatalf("positional prompt: %+v %v", o, err)
	}
	for _, args := range [][]string{{"--list", "--json"}, {"--thread-id", "agt_1"}, {"--thread-id", "agt_1", "--json"}, {"--run-id", "run_1", "--cancel", "--json"}} {
		if _, err := parseAgentFlags(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	for _, bad := range [][]string{{"--list", "-p", "x"}, {"--json"}, {"-p", "x", "extra"}, {"--nope"}, {"--cancel"}, {"--thread-id", "t", "--run-id", "r"}, {"--run-id", "r", "-p", "x"}} {
		if _, err := parseAgentFlags(bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}

const (
	testRunPath = "/ai/runs/{run_id}"
	testRunning = `{"id":"{run_id}","thread_id":"agt_1","status":"running"}`
	testPending = `{"id":"{run_id}","thread_id":"agt_1","status":"requires_action","pending_action":{"call_id":"call_2","name":"restart_service","arguments":{"service":"web"},"summary":"Restart web?"}}`
	testTool    = `{"call_id":"call_1","name":"list_services","arguments":{},"is_error":false}`
)

var clientRunIDPattern = regexp.MustCompile(`^run_[0-9a-f]{32}$`)

func agentFrame(seq int, event, data string) string {
	return fmt.Sprintf("id: %d\nevent: %s\ndata: %s\n\n", seq, event, data)
}

type agentExchange struct {
	path       string // includes the query, relative to /api
	post       string // empty for a GET
	reply      string
	status     int
	disconnect bool // abort the connection after sending reply
}

// Check the entire sequence, including mutations that must occur only once.
func serveAgent(t *testing.T, exchanges ...agentExchange) *config {
	t.Helper()
	var mu sync.Mutex
	next := 0
	runID := "run_1" // Scripts can attach to this existing run or capture a new ID on create.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		i := next
		next++
		if i >= len(exchanges) {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		x := exchanges[i]
		method := "GET"
		if x.post != "" {
			method = "POST"
		}
		path := "/api" + strings.ReplaceAll(x.path, "{run_id}", runID)
		if r.Method != method || r.URL.RequestURI() != path {
			t.Errorf("request %d = %s %s, want %s %s", i, r.Method, r.URL, method, path)
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-agent" || !strings.HasPrefix(r.UserAgent(), "aven-cli/") {
			t.Error("agent request missing CLI authentication or user agent")
		}
		if x.post != "" {
			var got, want map[string]any
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil || json.Unmarshal([]byte(x.post), &want) != nil {
				t.Errorf("%s: invalid request or fixture JSON: %v", x.path, err)
				return
			}
			if x.path == "/ai/runs" {
				id, _ := got["run_id"].(string)
				if !clientRunIDPattern.MatchString(id) || id == runID {
					t.Errorf("expected a fresh client run_id, got %q", id)
				}
				runID, want["run_id"] = id, id
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s body = %v, want %v", x.path, got, want)
			}
		}
		if strings.Contains(x.path, "/events?") {
			w.Header().Set("Content-Type", "text/event-stream")
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		if x.status != 0 {
			w.WriteHeader(x.status)
		} else if x.path == "/ai/runs" {
			w.WriteHeader(http.StatusCreated)
		}
		io.WriteString(w, strings.ReplaceAll(x.reply, "{run_id}", runID))
		if x.disconnect {
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
	}))
	t.Cleanup(func() {
		srv.Close()
		mu.Lock()
		defer mu.Unlock()
		if next != len(exchanges) {
			t.Errorf("got %d requests, want %d", next, len(exchanges))
		}
	})
	t.Setenv("AVEN_TOKEN", "test-agent")
	return &config{URL: srv.URL}
}

func testAgentCLI(t *testing.T, c *config, input string, tty bool, args ...string) (string, string, error) {
	t.Helper()
	o, err := parseAgentFlags(args)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	s := agentSession{c: c, in: bufio.NewReader(strings.NewReader(input)), out: &stdout, notes: &stderr, canPrompt: tty, yes: o.yes}
	err = s.run(o)
	return stdout.String(), stderr.String(), err
}

func TestAgentReconnectsAtCommittedCursor(t *testing.T) {
	tool := agentFrame(2, "tool", testTool)
	// A complete JSON payload without its terminating SSE blank line is uncommitted.
	partial := strings.TrimSuffix(agentFrame(3, "message", `{"text":"partial frame"}`), "\n")
	c := serveAgent(t,
		agentExchange{path: "/ai/runs", post: `{"prompt":"inspect","project_id":"p","environment_id":"e","service_id":"s"}`, reply: testRunning},
		agentExchange{path: testRunPath + "/events?after=0", reply: agentFrame(1, "message", `{"text":"Checking."}`) + tool + partial, disconnect: true},
		agentExchange{path: testRunPath + "/events?after=2", reply: tool + agentFrame(3, "message", `{"text":"Ready."}`) + agentFrame(4, "done", `{"response":"Ready."}`)},
	)
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	c.Links = map[string]*link{dir: {ProjectID: "p", EnvironmentID: "e", ServiceID: "s"}}
	out := captureStdout(t, func() { cmdAgent(c, []string{"-p", "inspect"}) })
	if want := "Checking.\n  ↳ list_services\nReady.\n"; out != want {
		t.Fatalf("stdout = %q, want %q", out, want)
	}
}

func TestAgentDoneAfterToolPrintsFinalReply(t *testing.T) {
	c := serveAgent(t,
		agentExchange{path: "/ai/runs", post: `{"prompt":"check"}`, reply: testRunning},
		agentExchange{path: testRunPath + "/events?after=0", reply: agentFrame(1, "message", `{"text":"Same reply."}`) + agentFrame(2, "tool", testTool) + agentFrame(3, "done", `{"response":"Same reply."}`)},
	)
	out, notes, err := testAgentCLI(t, c, "", false, "-p", "check")
	if err != nil || out != "Same reply.\n  ↳ list_services\nSame reply.\n" || !strings.Contains(notes, "running") {
		t.Fatalf("stdout=%q stderr=%q err=%v", out, notes, err)
	}
}

func TestAgentJSONKeepsToolOutcomeOnInterruptedRun(t *testing.T) {
	if base := os.Getenv("AVEN_AGENT_TEST_RUN_URL"); base != "" {
		cmdAgent(&config{URL: base}, []string{"--json", "-p", "check"})
		return
	}
	c := serveAgent(t,
		agentExchange{path: "/ai/runs", post: `{"prompt":"check"}`, reply: testRunning},
		agentExchange{path: testRunPath + "/events?after=0", reply: agentFrame(1, "tool", `{"call_id":"call_1","name":"restart_service","is_error":false,"declined":true,"result":{"status":"declined"}}`), disconnect: true},
		agentExchange{path: testRunPath + "/events?after=1"},
		agentExchange{path: testRunPath + "/events?after=1"},
	)
	cmd := exec.Command(os.Args[0], "-test.run=^TestAgentJSONKeepsToolOutcomeOnInterruptedRun$")
	cmd.Env = append(os.Environ(), "AVEN_AGENT_TEST_RUN_URL="+c.URL)
	out, err := cmd.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("exit=%v stdout=%s", err, out)
	}
	var result struct {
		RunID, ThreadID, Status, Response, Error string
		ToolCalls                                []agentToolCall
	}
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("stdout=%q: %v", out, err)
	}
	if !clientRunIDPattern.MatchString(result.RunID) || result.ThreadID != "agt_1" || result.Status != "running" || result.Response != "" || !strings.Contains(result.Error, "unexpected EOF") || len(result.ToolCalls) != 1 {
		t.Fatalf("result = %s", out)
	}
	tool := result.ToolCalls[0]
	var data struct{ Status string }
	if json.Unmarshal(tool.Result, &data) != nil || data.Status != "declined" || tool.CallID != "call_1" || tool.ToolName != "restart_service" || tool.IsError || !tool.Declined {
		t.Fatalf("tool = %+v", tool)
	}
}

func TestAgentRejectsMalformedCommittedEvents(t *testing.T) {
	for _, tc := range []struct{ event, data string }{
		{"message", `{"text":3}`}, {"tool", `{"name":"x"}`}, {"confirmation_required", `{"name":"restart_service"}`},
		{"done", `null`}, {"done", `{}`}, {"error", `{"message":null}`}, {"cancelled", `{`},
	} {
		t.Run(tc.event+"/"+tc.data, func(t *testing.T) {
			w := agentWatch{}
			stream := agentFrame(1, "tool", testTool) + agentFrame(2, tc.event, tc.data) + agentFrame(3, "done", `{"response":"wrong"}`)
			_, err := w.readEvents(strings.NewReader(stream), io.Discard)
			if !errors.Is(err, errAgentEvent) || w.cursor != 1 || len(w.tools) != 1 || w.Status == "completed" {
				t.Fatalf("watch=%+v err=%v", w, err)
			}
		})
	}
	w := agentWatch{}
	if _, err := w.readEvents(strings.NewReader("event: done\ndata: {}\n\n"), io.Discard); !errors.Is(err, errAgentEvent) {
		t.Errorf("missing cursor: %v", err)
	}
}

func TestAgentEventGapKeepsCursorAndPriorOutcome(t *testing.T) {
	w := agentWatch{}
	stream := agentFrame(1, "tool", testTool) + agentFrame(3, "done", `{"response":"skipped event 2"}`)
	var out bytes.Buffer
	_, err := w.readEvents(strings.NewReader(stream), &out)
	if !errors.Is(err, errAgentEvent) || w.cursor != 1 || w.Status == "completed" || len(w.tools) != 1 {
		t.Fatalf("watch=%+v err=%v", w, err)
	}
	if out.String() != "  ↳ list_services\n" {
		t.Fatalf("stdout = %q", out.String())
	}
	_, err = w.readEvents(strings.NewReader(agentFrame(2, "done", `{"response":"recovered"}`)), &out)
	if err != nil || w.cursor != 2 || w.Response != "recovered" {
		t.Fatalf("replay from retained cursor: watch=%+v err=%v", w, err)
	}
}

func TestAgentReadsLargeEscapedAssistantMessage(t *testing.T) {
	// The provider's 2 MiB of text occupies 12 MiB in a durable JSON frame.
	message := strings.Repeat("<", 2<<20)
	payload, err := json.Marshal(map[string]string{"text": message})
	if err != nil {
		t.Fatal(err)
	}
	stream := io.MultiReader(strings.NewReader("id: 1\nevent: message\ndata: "), bytes.NewReader(payload),
		strings.NewReader("\n\n"+agentFrame(2, "done", `{"response":"finished"}`)))
	w := agentWatch{}
	if _, err := w.readEvents(stream, io.Discard); err != nil || w.cursor != 2 || w.lastMessage != message {
		t.Fatalf("read %d bytes at cursor %d: %v", len(w.lastMessage), w.cursor, err)
	}
}

func TestAgentThreadResumesApprovalBeforeNextPrompt(t *testing.T) {
	c := serveAgent(t,
		agentExchange{path: "/ai/threads/agt_1", reply: `{"id":"agt_1","messages":[{"role":"user","content":"Restart it"},{"role":"assistant","content":"Checking web."}],"active_run_id":"run_1","active_run_cursor":4,"pending_action":{"call_id":"call_2","name":"restart_service","summary":"Restart web?"}}`},
		agentExchange{path: testRunPath, reply: testPending},
		agentExchange{path: testRunPath + "/decision", post: `{"call_id":"call_2","approve":true}`, reply: testRunning},
		agentExchange{path: testRunPath + "/events?after=4", reply: agentFrame(5, "tool", `{"call_id":"call_2","name":"restart_service","is_error":false}`) + agentFrame(6, "done", `{"response":"Restarted."}`)},
		agentExchange{path: "/ai/runs", post: `{"thread_id":"agt_1","prompt":"check again"}`, reply: testRunning},
		agentExchange{path: testRunPath + "/events?after=0", reply: agentFrame(1, "done", `{"response":"Healthy."}`)},
	)
	out, notes, err := testAgentCLI(t, c, "yes\ncheck again\nexit\n", true, "--thread-id", "agt_1")
	if err != nil || strings.Count(notes, "Restart web?") != 1 || strings.Count(notes, "[y/N]") != 1 {
		t.Fatalf("stderr=%q err=%v", notes, err)
	}
	for _, want := range []string{"Checking web.", "Restarted.", "Healthy.", "↳ restart_service"} {
		if strings.Count(out, want) != 1 {
			t.Errorf("stdout=%q, want %q once", out, want)
		}
	}
}

func TestAgentThreadRunningUsesHistoryCursor(t *testing.T) {
	c := serveAgent(t,
		agentExchange{path: "/ai/threads/agt_1", reply: `{"id":"agt_1","active_run_id":"run_1","active_run_cursor":12,"messages":[{"role":"tool","tool":"restart_service","declined":true},{"role":"assistant","content":"Already displayed."}]}`},
		agentExchange{path: testRunPath + "/events?after=12", reply: agentFrame(13, "done", `{"response":"Already displayed."}`)},
	)
	out, _, err := testAgentCLI(t, c, "exit\n", true, "--thread-id", "agt_1")
	if err != nil || strings.Count(out, "Already displayed.") != 1 || strings.Count(out, "restart_service (거절됨)") != 1 {
		t.Fatalf("stdout=%q err=%v", out, err)
	}
}

func TestAgentThreadJSONShowsLatestTerminalRun(t *testing.T) {
	c := serveAgent(t, agentExchange{path: "/ai/threads/agt_1", reply: `{
		"id":"agt_1", "messages":[{"role":"user","content":"old"},{"role":"tool","tool":"old_tool"},
		{"role":"user","content":"restart"},{"role":"tool","tool":"restart_service","declined":true}],
		"latest_run":{"id":"run_1","thread_id":"agt_1","status":"failed","error":"model offline"}
	}`})
	out, _, err := testAgentCLI(t, c, "", false, "--thread-id", "agt_1", "--json")
	var result struct {
		RunID, Status, Error string
		ToolCalls            []agentToolCall
	}
	if err == nil || json.Unmarshal([]byte(out), &result) != nil || result.RunID != "run_1" || result.Status != "failed" || result.Error != "model offline" {
		t.Fatalf("stdout=%q err=%v", out, err)
	}
	if len(result.ToolCalls) != 1 || result.ToolCalls[0].ToolName != "restart_service" || !result.ToolCalls[0].Declined {
		t.Fatalf("tools = %+v", result.ToolCalls)
	}
}

func TestAgentReplayOnlyDecidesCurrentCall(t *testing.T) {
	old := agentFrame(1, "confirmation_required", `{"call_id":"old","name":"previous","summary":"Old approval"}`)
	current := agentFrame(3, "confirmation_required", `{"call_id":"call_2","name":"restart_service","summary":"Restart web?"}`)
	c := serveAgent(t,
		agentExchange{path: testRunPath, reply: testPending},
		agentExchange{path: testRunPath + "/events?after=0", reply: old},
		agentExchange{path: testRunPath, reply: testPending},
		agentExchange{path: testRunPath + "/events?after=1", reply: agentFrame(2, "tool", `{"call_id":"old","name":"previous","is_error":true}`) + current},
		agentExchange{path: testRunPath, reply: testPending},
		agentExchange{path: testRunPath + "/decision", post: `{"call_id":"call_2","approve":false}`, reply: testRunning},
		agentExchange{path: testRunPath + "/events?after=3", reply: current + agentFrame(4, "tool", `{"call_id":"call_2","name":"restart_service","is_error":false,"declined":true}`) + agentFrame(5, "done", `{"response":"Declined."}`)},
	)
	out, notes, err := testAgentCLI(t, c, "", false, "--run-id", "run_1", "--json")
	var result struct {
		Status, Response string
		ToolCalls        []agentToolCall
	}
	if err != nil || json.Unmarshal([]byte(out), &result) != nil || result.Status != "completed" || result.Response != "Declined." || len(result.ToolCalls) != 2 || !result.ToolCalls[0].IsError || !result.ToolCalls[1].Declined || result.ToolCalls[1].IsError {
		t.Fatalf("stdout=%q err=%v", out, err)
	}
	if strings.Contains(notes, "Old approval") || strings.Count(notes, "확인 필요") != 1 || !strings.Contains(notes, "Restart web?") {
		t.Fatalf("stderr = %q", notes)
	}
}

func TestAgentLostDecisionResponseLeavesRunRecoverable(t *testing.T) {
	c := serveAgent(t,
		agentExchange{path: "/ai/runs", post: `{"prompt":"restart"}`, reply: testRunning},
		agentExchange{path: testRunPath + "/events?after=0", reply: agentFrame(1, "tool", testTool) + agentFrame(2, "confirmation_required", `{"call_id":"call_2","name":"restart_service"}`)},
		agentExchange{path: testRunPath, reply: testPending},
		agentExchange{path: testRunPath + "/decision", post: `{"call_id":"call_2","approve":true}`, reply: `{"id":`, disconnect: true},
		agentExchange{path: testRunPath, reply: testPending},
	)
	out, _, err := testAgentCLI(t, c, "", false, "-p", "restart", "-y", "--json")
	var result struct {
		RunID, ThreadID, Error string
		ToolCalls              []agentToolCall
	}
	if err == nil || json.Unmarshal([]byte(out), &result) != nil || !clientRunIDPattern.MatchString(result.RunID) || result.ThreadID != "agt_1" || result.Error == "" || len(result.ToolCalls) != 1 || result.ToolCalls[0].CallID != "call_1" {
		t.Fatalf("stdout=%q err=%v", out, err)
	}
}

func TestAgentLostCreateResponseKeepsThreadWithoutRepeatingPrompt(t *testing.T) {
	c := serveAgent(t,
		agentExchange{path: "/ai/threads/agt_1", reply: `{"id":"agt_1","messages":[]}`},
		agentExchange{path: "/ai/runs", post: `{"thread_id":"agt_1","prompt":"restart"}`, reply: `{"id":`, disconnect: true},
		agentExchange{path: testRunPath, status: http.StatusNotFound, reply: `{"error":"run unavailable"}`},
	)
	out, notes, err := testAgentCLI(t, c, "", false, "--thread-id", "agt_1", "-p", "restart", "--json")
	var result struct{ RunID, ThreadID, Error string }
	if err == nil || json.Unmarshal([]byte(out), &result) != nil || !clientRunIDPattern.MatchString(result.RunID) || result.ThreadID != "agt_1" {
		t.Fatalf("stdout=%q err=%v", out, err)
	}
	if !strings.Contains(result.Error, "GET /ai/runs/"+result.RunID+": 404") || !strings.Contains(notes, "aven agent --run-id "+result.RunID) {
		t.Fatalf("JSON error=%q stderr=%q", result.Error, notes)
	}
}

func TestAgentReconcilesCreateByClientRunID(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		reply      string
		disconnect bool
	}{
		{"accepted with lost response", http.StatusCreated, `{"id":`, true},
		{"gateway error", http.StatusBadGateway, `{"error":"upstream unavailable"}`, false},
		{"duplicate ID", http.StatusConflict, `{"error":"run already exists"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := serveAgent(t,
				agentExchange{path: "/ai/runs", post: `{"prompt":"check"}`, status: tc.status, reply: tc.reply, disconnect: tc.disconnect},
				agentExchange{path: testRunPath, reply: testRunning},
				agentExchange{path: testRunPath + "/events?after=0", reply: agentFrame(1, "tool", testTool) + agentFrame(2, "done", `{"response":"Finished {run_id}"}`)},
			)
			out, _, err := testAgentCLI(t, c, "", false, "-p", "check", "--json")
			var result struct {
				RunID, ThreadID, Status, Response string
				ToolCalls                         []agentToolCall
			}
			if err != nil || json.Unmarshal([]byte(out), &result) != nil || !clientRunIDPattern.MatchString(result.RunID) || result.ThreadID != "agt_1" {
				t.Fatalf("stdout=%q err=%v", out, err)
			}
			if result.Status != "completed" || result.Response != "Finished "+result.RunID || len(result.ToolCalls) != 1 || result.ToolCalls[0].CallID != "call_1" {
				t.Fatalf("replayed run = %+v", result)
			}
		})
	}
}

func TestAgentCreateRejectionReturnsWithoutLookup(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			c := serveAgent(t, agentExchange{path: "/ai/runs", post: `{"prompt":"check"}`, status: status, reply: `{"error":"request rejected"}`})
			_, _, err := testAgentCLI(t, c, "", false, "-p", "check")
			var apiErr *apiError
			if !errors.As(err, &apiErr) || apiErr.Status != status || apiErr.Msg != "request rejected" {
				t.Fatalf("create error = %v", err)
			}
		})
	}
}

func TestAgentEachPromptCreatesFreshRunID(t *testing.T) {
	c := serveAgent(t,
		agentExchange{path: "/ai/runs", post: `{"prompt":"first"}`, reply: testRunning},
		agentExchange{path: testRunPath + "/events?after=0", reply: agentFrame(1, "done", `{"response":"First."}`)},
		agentExchange{path: "/ai/runs", post: `{"prompt":"second","thread_id":"agt_1"}`, reply: testRunning},
		agentExchange{path: testRunPath + "/events?after=0", reply: agentFrame(1, "done", `{"response":"Second."}`)},
	)
	if _, _, err := testAgentCLI(t, c, "first\nsecond\nexit\n", true); err != nil {
		t.Fatal(err)
	}
}

func TestAgentLostDecisionResponseFollowsClaimedCall(t *testing.T) {
	c := serveAgent(t,
		agentExchange{path: "/ai/threads/agt_1", reply: `{"id":"agt_1","active_run_id":"run_1","active_run_cursor":2,"pending_action":{"call_id":"call_2"}}`},
		agentExchange{path: testRunPath, reply: testPending},
		agentExchange{path: testRunPath + "/decision", post: `{"call_id":"call_2","approve":true}`, reply: `{"id":`, disconnect: true},
		agentExchange{path: testRunPath, reply: testRunning},
		agentExchange{path: testRunPath + "/events?after=2", reply: agentFrame(3, "tool", `{"call_id":"call_2","name":"restart_service","is_error":false}`) + agentFrame(4, "done", `{"response":"Restarted."}`)},
	)
	out, notes, err := testAgentCLI(t, c, "", false, "--thread-id", "agt_1", "-y", "--json")
	var result struct {
		Status, Response string
		ToolCalls        []agentToolCall
	}
	if err != nil || json.Unmarshal([]byte(out), &result) != nil || result.Status != "completed" || result.Response != "Restarted." {
		t.Fatalf("stdout=%q err=%v", out, err)
	}
	if len(result.ToolCalls) != 1 || result.ToolCalls[0].CallID != "call_2" || strings.Count(notes, "확인 필요") != 1 {
		t.Fatalf("tools=%+v stderr=%q", result.ToolCalls, notes)
	}
}

func TestAgentCancelAndTerminalErrors(t *testing.T) {
	c := serveAgent(t, agentExchange{path: testRunPath + "/cancel", post: `{}`, reply: `{"id":"run_1","thread_id":"agt_1","status":"cancelled"}`})
	out, _, err := testAgentCLI(t, c, "", false, "--run-id", "run_1", "--cancel", "--json")
	var cancel struct{ Status, Error string }
	if err != nil || json.Unmarshal([]byte(out), &cancel) != nil || cancel.Status != "cancelled" || cancel.Error != "" {
		t.Fatalf("stdout=%q err=%v", out, err)
	}
	for _, tc := range []struct{ event, data, status, reason string }{{"cancelled", `{}`, "cancelled", "run cancelled"}, {"error", `{"message":"model unavailable"}`, "failed", "model unavailable"}} {
		t.Run(tc.event, func(t *testing.T) {
			c := serveAgent(t, agentExchange{path: testRunPath, reply: testRunning}, agentExchange{path: testRunPath + "/events?after=0", reply: agentFrame(1, tc.event, tc.data)})
			out, _, err := testAgentCLI(t, c, "", false, "--run-id", "run_1", "--json")
			var result struct{ Status, Error string }
			if err == nil || json.Unmarshal([]byte(out), &result) != nil || result.Status != tc.status || result.Error != tc.reason {
				t.Fatalf("stdout=%q err=%v", out, err)
			}
		})
	}
}

func TestAgentLostCancelResponseChecksSnapshot(t *testing.T) {
	c := serveAgent(t,
		agentExchange{path: testRunPath + "/cancel", post: `{}`, reply: `{`, disconnect: true},
		agentExchange{path: testRunPath, reply: `{"id":"run_1","thread_id":"agt_1","status":"cancelled"}`},
	)
	out, _, err := testAgentCLI(t, c, "", false, "--run-id", "run_1", "--cancel")
	if err != nil || out != "Run run_1: cancelled\n" {
		t.Fatalf("stdout=%q err=%v", out, err)
	}
}
