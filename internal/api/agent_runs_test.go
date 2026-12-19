package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/store"
)

const runTestTimeout = 8 * time.Second
const runTestPath = "/api/ai/runs"

type runTestAPI struct {
	*agentFixture
	llm    *fakeLLM
	server *httptest.Server
	cookie string
}

func newRunTestAPI(t *testing.T, replies ...map[string]any) *runTestAPI {
	t.Helper()
	llm := newFakeLLM(t, replies...)
	f := newAgentFixture(t, llm)
	f.s.Events = &events.Bus{Store: f.st, Log: f.s.Log}
	a := &runTestAPI{agentFixture: f, llm: llm, cookie: f.admin}
	a.serve(t)
	return a
}

func (a *runTestAPI) serve(t *testing.T) {
	t.Helper()
	a.server = httptest.NewServer(a.h)
	a.server.Client().Timeout = runTestTimeout
	t.Cleanup(a.s.StopAgentRuns)
	t.Cleanup(a.server.Close)
}

// Start a fresh API server against the same SQLite store and session keys.
func (a *runTestAPI) reopen(t *testing.T) {
	t.Helper()
	a.server.Close()
	a.s.StopAgentRuns()
	a.s = &Server{Store: a.st, Deploy: a.s.Deploy, Events: a.s.Events, Log: a.s.Log,
		AdminPassword: a.s.AdminPassword, SessionKey: a.s.SessionKey}
	a.h = a.s.Handler()
	a.serve(t)
}

func (a *runTestAPI) request(t *testing.T, method, path string, body any, want ...int) *http.Response {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(t.Context(), method, a.server.URL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if reader != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	withCookie(a.cookie)(r)
	resp, err := a.server.Client().Do(r)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	if !slices.Contains(want, resp.StatusCode) {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		t.Fatalf("%s %s = %d, want %v: %s", method, path, resp.StatusCode, want, b)
	}
	return resp
}

func (a *runTestAPI) json(t *testing.T, method, path string, body, dst any, want ...int) int {
	t.Helper()
	resp := a.request(t, method, path, body, want...)
	defer resp.Body.Close()
	if dst != nil {
		if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return resp.StatusCode
}

type runTestAction struct {
	CallID    string         `json:"call_id"`
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
	Summary   string         `json:"summary"`
}

type runTestDecision struct {
	CallID  string `json:"call_id"`
	Approve bool   `json:"approve"`
}

type runTestSnapshot struct {
	ID       string         `json:"id"`
	ThreadID string         `json:"thread_id"`
	Status   string         `json:"status"`
	Pending  *runTestAction `json:"pending_action"`
	Response string         `json:"response"`
	Error    string         `json:"error"`
}

func (r runTestSnapshot) path() string { return runTestPath + "/" + r.ID }

func (a *runTestAPI) start(t *testing.T, input map[string]string) runTestSnapshot {
	t.Helper()
	var run runTestSnapshot
	a.json(t, "POST", runTestPath, input, &run, 201)
	threadID := input["thread_id"]
	if run.ID == "" || run.ThreadID == "" || run.Status != "running" || (threadID != "" && run.ThreadID != threadID) {
		t.Fatalf("created run = %+v, requested thread %q", run, threadID)
	}
	return run
}

func (a *runTestAPI) run(t *testing.T, r runTestSnapshot, method, suffix string, body any) runTestSnapshot {
	t.Helper()
	var got runTestSnapshot
	a.json(t, method, r.path()+suffix, body, &got, 200)
	if got.ID != r.ID || got.ThreadID != r.ThreadID || got.Status == "" {
		t.Fatalf("%s %s returned %+v for run %s on thread %s", method, suffix, got, r.ID, r.ThreadID)
	}
	return got
}

type runTestOutcome struct {
	Tool     string `json:"tool"`
	IsError  bool   `json:"is_error"`
	Declined bool   `json:"declined"`
}

type runTestThread struct {
	ActiveRunID string         `json:"active_run_id"`
	Cursor      int            `json:"active_run_cursor"`
	Pending     *runTestAction `json:"pending_action"`
	Messages    []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
		runTestOutcome
	} `json:"messages"`
}

func (a *runTestAPI) thread(t *testing.T, r runTestSnapshot) runTestThread {
	t.Helper()
	var thread runTestThread
	a.json(t, "GET", "/api/ai/threads/"+r.ThreadID, nil, &thread, 200)
	return thread
}

func (a *runTestAPI) settled(t *testing.T, r runTestSnapshot, status, response, message string) runTestThread {
	t.Helper()
	if got := a.run(t, r, "GET", "", nil); got.Status != status || got.Response != response || got.Error != message || got.Pending != nil {
		t.Fatalf("settled run = %+v, want %s, response %q, error %q", got, status, response, message)
	}
	thread := a.thread(t, r)
	if thread.ActiveRunID != "" || thread.Pending != nil {
		t.Fatalf("thread after run %s = %+v", status, thread)
	}
	return thread
}

func (v runTestThread) checkTools(t *testing.T, want ...runTestOutcome) {
	t.Helper()
	var got []runTestOutcome
	for _, m := range v.Messages {
		if m.Role == "tool" {
			got = append(got, m.runTestOutcome)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("thread tool outcomes = %+v, want %+v; messages = %+v", got, want, v.Messages)
	}
}

type runTestEvent struct {
	ID int
	sseEvent
}

// Close the subscription at the requested event, or read to EOF when until is empty.
func (a *runTestAPI) events(t *testing.T, r runTestSnapshot, after int, until string) []runTestEvent {
	t.Helper()
	path := fmt.Sprintf("%s/events?after=%d", r.path(), after)
	resp := a.request(t, "GET", path, nil, 200)
	defer resp.Body.Close()
	if ct, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";"); ct != "text/event-stream" {
		t.Fatalf("GET %s content type = %q", path, ct)
	}
	var got []runTestEvent
	var event runTestEvent
	var data []string
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if line != "" {
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "id":
				id, err := strconv.Atoi(value)
				if err != nil {
					t.Fatalf("GET %s invalid SSE id %q", path, value)
				}
				event.ID = id
			case "event":
				event.Name = value
			case "data":
				data = append(data, value)
			}
			continue
		}
		if len(data) == 0 { // A keepalive comment has no data.
			continue
		}
		if event.ID <= after || event.Name == "" {
			t.Fatalf("GET %s event %q id %d after %d", path, event.Name, event.ID, after)
		}
		if err := json.Unmarshal([]byte(strings.Join(data, "\n")), &event.Data); err != nil || event.Data == nil {
			t.Fatalf("GET %s event %s data = %q, want JSON object: %v", path, event.Name, data, err)
		}
		got = append(got, event)
		if event.Name == until {
			return got
		}
		switch event.Name {
		case "done", "error", "cancelled":
			if until != "" {
				t.Fatalf("GET %s ended before %s: %+v", path, until, got)
			}
		}
		after, event, data = event.ID, runTestEvent{}, nil
	}
	if until == "" && scanner.Err() == nil && len(data) == 0 {
		return got
	}
	t.Fatalf("GET %s closed before %s: events=%+v, err=%v", path, until, got, scanner.Err())
	return nil
}

func (a *runTestAPI) checkPending(t *testing.T, r runTestSnapshot, event runTestEvent, callID, key string) runTestThread {
	t.Helper()
	snapshot := a.run(t, r, "GET", "", nil)
	p := snapshot.Pending
	if snapshot.Status != "requires_action" || p == nil || p.CallID != callID || p.Name != "set_variables" || p.Summary == "" ||
		p.Arguments["service_id"] != a.svc.ID || p.Arguments["environment_id"] != a.env.ID {
		t.Fatalf("pending run = %+v, action = %+v, want %s", snapshot, p, callID)
	}
	set, _ := p.Arguments["set"].(map[string]any)
	if _, ok := set[key]; !ok || !strings.Contains(p.Summary, key) {
		t.Fatalf("approval for %s does not identify variable %s: %+v", callID, key, p)
	}
	if event.Name != "confirmation_required" || event.Data["call_id"] != p.CallID || event.Data["name"] != p.Name ||
		event.Data["summary"] != p.Summary || !reflect.DeepEqual(event.Data["arguments"], p.Arguments) {
		t.Fatalf("confirmation event %+v differs from pending action %+v", event, p)
	}
	thread := a.thread(t, r)
	if thread.ActiveRunID != r.ID || thread.Cursor != event.ID || !reflect.DeepEqual(thread.Pending, p) {
		t.Fatalf("thread at confirmation %d = %+v, want run %s with %+v", event.ID, thread, r.ID, p)
	}
	return thread
}

func (a *runTestAPI) checkEdits(t *testing.T, count int, enabled ...string) {
	t.Helper()
	var instance struct {
		Variables map[string]string `json:"variables"`
	}
	a.json(t, "GET", "/api/services/"+a.svc.ID+"/instances/"+a.env.ID, nil, &instance, 200)
	want := map[string]string{"EXISTING": "keep", "OLD": "x"}
	for _, key := range enabled {
		want[key] = "enabled"
	}
	if !maps.Equal(instance.Variables, want) {
		t.Fatalf("service variables = %v, want %v", instance.Variables, want)
	}
	var activity []struct {
		Kind string `json:"kind"`
	}
	a.json(t, "GET", "/api/projects/"+a.project.ID+"/events?environment_id="+a.env.ID, nil, &activity, 200)
	var recorded int
	for _, e := range activity {
		if e.Kind == "variables.updated" {
			recorded++
		}
	}
	if recorded != count {
		t.Fatalf("project recorded %d variable edits, want %d: %+v", recorded, count, activity)
	}
}

type runTestCall struct{ id, name, args string }

func runTestBatch(calls ...runTestCall) map[string]any {
	var batch []map[string]any
	for i, c := range calls {
		batch = append(batch, map[string]any{"index": i, "id": c.id, "type": "function",
			"function": map[string]string{"name": c.name, "arguments": c.args}})
	}
	return map[string]any{"tool_calls": batch}
}

func (a *runTestAPI) edit(callID, key string) runTestCall {
	return runTestCall{callID, "set_variables", fmt.Sprintf(`{"service_id":%q,"environment_id":%q,"set":{%q:"enabled"}}`, a.svc.ID, a.env.ID, key)}
}

func checkRunTool(t *testing.T, event runTestEvent, id, name string, isError, declined bool) {
	t.Helper()
	flag, hasFlag := event.Data["declined"]
	if event.Name != "tool" || event.Data["call_id"] != id || event.Data["name"] != name || event.Data["is_error"] != isError ||
		(hasFlag && flag != declined) || (!hasFlag && declined) {
		t.Fatalf("tool event = %+v, want call %s (%s), is_error=%t, declined=%t", event, id, name, isError, declined)
	}
}

// Validate the messages sent over the provider wire, including after a
// cancellation that interrupted a batch before every tool had a result.
func (a *runTestAPI) providerResults(t *testing.T, rounds int, prompts ...string) map[string]string {
	t.Helper()
	if n := a.llm.count(); n != rounds {
		t.Fatalf("provider received %d requests, want %d", n, rounds)
	}
	messages := a.llm.request(rounds - 1)
	pending := map[string]bool{}
	results := map[string]string{}
	var users []string
	for _, m := range messages {
		if m.Role == "tool" {
			if !pending[m.ToolCallID] {
				t.Fatalf("unexpected result for %s in provider history %+v", m.ToolCallID, messages)
			}
			delete(pending, m.ToolCallID)
			results[m.ToolCallID] = m.Content
			continue
		}
		if len(pending) != 0 {
			t.Fatalf("provider history is missing results for %v before %s: %+v", pending, m.Role, messages)
		}
		for _, call := range m.ToolCalls {
			if m.Role != "assistant" || call.ID == "" || pending[call.ID] {
				t.Fatalf("invalid provider tool call %+v in %+v", call, messages)
			}
			pending[call.ID] = true
		}
		if m.Role == "user" {
			users = append(users, m.Content)
		}
	}
	if len(pending) != 0 || !slices.Equal(users, prompts) {
		t.Fatalf("provider history pending=%v user prompts=%q, want %q", pending, users, prompts)
	}
	return results
}

func TestAgentRunBatchDecisionsAndCursorReplay(t *testing.T) {
	a := newRunTestAPI(t)
	const prompt = "Apply both edits and inspect the service."
	const reply = "Both edits are saved."
	a.llm.replies = []map[string]any{
		runTestBatch(a.edit("first", "FIRST"),
			runTestCall{"read", "list_variables", fmt.Sprintf(`{"service_id":%q,"environment_id":%q}`, a.svc.ID, a.env.ID)},
			a.edit("second", "SECOND"), runTestCall{"bad_read", "list_services", "{}"}),
		{"content": reply},
	}
	run := a.start(t, map[string]string{"prompt": prompt, "project_id": a.project.ID, "environment_id": a.env.ID, "service_id": a.svc.ID})
	opening := a.events(t, run, 0, "confirmation_required")
	if len(opening) != 1 || opening[0].ID != 1 {
		t.Fatalf("events before first approval = %+v", opening)
	}
	first := a.checkPending(t, run, opening[0], "first", "FIRST")
	first.checkTools(t)
	if len(first.Messages) != 1 || first.Messages[0].Role != "user" || first.Messages[0].Content != prompt {
		t.Fatalf("messages before first approval = %+v", first.Messages)
	}
	a.checkEdits(t, 0)
	// An out-of-order approval cannot consume the pending call.
	a.json(t, "POST", run.path()+"/decision", runTestDecision{"second", true}, nil, 404, 409)

	// Two tabs approve the same call. Only one request may claim it.
	var codes [2]int
	t.Run("two tabs approve", func(t *testing.T) {
		for i := range codes {
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				t.Parallel()
				var got runTestSnapshot
				codes[i] = a.json(t, "POST", run.path()+"/decision", runTestDecision{"first", true}, &got, 200, 404, 409)
				if codes[i] == 200 && (got.ID != run.ID || got.ThreadID != run.ThreadID || got.Status == "") {
					t.Fatalf("approved run = %+v", got)
				}
			})
		}
	})
	if (codes[0] == 200) == (codes[1] == 200) {
		t.Fatalf("concurrent approval statuses = %v, want one success", codes)
	}
	middle := a.events(t, run, first.Cursor, "confirmation_required")
	if len(middle) != 3 {
		t.Fatalf("events between approvals = %+v", middle)
	}
	checkRunTool(t, middle[0], "first", "set_variables", false, false)
	checkRunTool(t, middle[1], "read", "list_variables", false, false)
	a.reopen(t)
	second := a.checkPending(t, run, middle[2], "second", "SECOND")
	edit := runTestOutcome{Tool: "set_variables"}
	read := runTestOutcome{Tool: "list_variables"}
	second.checkTools(t, edit, read)
	a.checkEdits(t, 1, "FIRST")
	if n := a.llm.count(); n != 1 {
		t.Fatalf("provider received %d requests before the batch completed", n)
	}
	// The old call ID cannot decline the second edit, even though the tools have the same name.
	a.json(t, "POST", run.path()+"/decision", runTestDecision{"first", false}, nil, 404, 409)
	a.run(t, run, "POST", "/decision", runTestDecision{"second", true})
	tail := a.events(t, run, second.Cursor, "done")
	if len(tail) < 4 {
		t.Fatalf("events after second approval = %+v", tail)
	}
	checkRunTool(t, tail[0], "second", "set_variables", false, false)
	checkRunTool(t, tail[1], "bad_read", "list_services", true, false)
	var message strings.Builder
	for _, event := range tail[2 : len(tail)-1] {
		text, ok := event.Data["text"].(string)
		if event.Name != "message" || !ok {
			t.Fatalf("expected a message event, got %+v", event)
		}
		message.WriteString(text)
	}
	if message.String() != reply || tail[len(tail)-1].Data["response"] != reply {
		t.Fatalf("final message and done response = %+v", tail)
	}
	thread := a.settled(t, run, "completed", reply, "")
	thread.checkTools(t, edit, read, edit, runTestOutcome{Tool: "list_services", IsError: true})
	if last := thread.Messages[len(thread.Messages)-1]; last.Role != "assistant" || last.Content != reply {
		t.Fatalf("completed thread = %+v", thread)
	}

	a.json(t, "POST", run.path()+"/decision", runTestDecision{"second", true}, nil, 404, 409)
	wantReplay := slices.Concat(middle, tail)
	if got := a.events(t, run, first.Cursor, ""); !reflect.DeepEqual(got, wantReplay) {
		t.Fatalf("replay from first confirmation = %+v, want %+v", got, wantReplay)
	}
	if got := a.events(t, run, tail[len(tail)-1].ID, ""); len(got) != 0 {
		t.Fatalf("replay after the done event returned %+v", got)
	}
	a.checkEdits(t, 2, "FIRST", "SECOND")
	results := a.providerResults(t, 2, prompt)
	initial := a.llm.request(0)
	if len(initial) == 0 || initial[0].Role != "system" {
		t.Fatalf("initial provider messages = %+v", initial)
	}
	for _, id := range []string{a.project.ID, a.env.ID, a.svc.ID} {
		if !strings.Contains(initial[0].Content, id) {
			t.Fatalf("provider context is missing %s: %s", id, initial[0].Content)
		}
	}
	if len(results) != 4 || !strings.Contains(results["first"], "updated") || !strings.Contains(results["second"], "updated") ||
		!strings.Contains(results["read"], "FIRST") || strings.Contains(results["read"], "SECOND") || !strings.Contains(results["bad_read"], "error") {
		t.Fatalf("provider results after batch = %+v", results)
	}
}

func TestAgentRunOwnershipAndDecline(t *testing.T) {
	owner := newRunTestAPI(t)
	user := testUser(t, owner.st, "agent-member@example.com", store.RoleMember)
	if err := owner.st.SetMember(t.Context(), owner.project.ID, user.ID, store.RoleMember); err != nil {
		t.Fatal(err)
	}
	member := *owner
	member.cookie = testSessionCookie(t, member.s, user)
	member.llm.replies = []map[string]any{runTestBatch(member.edit("member_edit", "MEMBER_FLAG")), {"content": "Edit declined."}}
	const prompt = "Enable the member flag."
	run := member.start(t, map[string]string{"prompt": prompt, "project_id": member.project.ID})
	opening := member.events(t, run, 0, "confirmation_required")
	pending := member.checkPending(t, run, opening[len(opening)-1], "member_edit", "MEMBER_FLAG")

	// The workspace owner can administer this project. The run belongs to the member.
	owner.json(t, "GET", run.path(), nil, nil, 403, 404)
	owner.json(t, "GET", run.path()+"/events?after=0", nil, nil, 403, 404)
	owner.json(t, "GET", "/api/ai/threads/"+run.ThreadID, nil, nil, 403, 404)
	owner.json(t, "POST", run.path()+"/decision", runTestDecision{"member_edit", true}, nil, 403, 404)
	owner.json(t, "POST", run.path()+"/cancel", struct{}{}, nil, 403, 404)
	owner.json(t, "POST", runTestPath, map[string]string{"thread_id": run.ThreadID, "prompt": "Take over."}, nil, 403, 404)
	member.checkPending(t, run, opening[len(opening)-1], "member_edit", "MEMBER_FLAG")

	member.run(t, run, "POST", "/decision", runTestDecision{"member_edit", false})
	tail := member.events(t, run, pending.Cursor, "done")
	checkRunTool(t, tail[0], "member_edit", "set_variables", false, true)
	member.settled(t, run, "completed", "Edit declined.", "").checkTools(t, runTestOutcome{Tool: "set_variables", Declined: true})
	owner.checkEdits(t, 0)
	if result := member.providerResults(t, 2, prompt)["member_edit"]; !strings.Contains(result, "declined") {
		t.Fatalf("provider received %q for declined edit", result)
	}
}

const runTestFollowup = "The thread is usable."

func (a *runTestAPI) cancel(t *testing.T, r runTestSnapshot, cursor int) {
	t.Helper()
	a.run(t, r, "POST", "/cancel", struct{}{})
	stream := a.events(t, r, cursor, "cancelled")
	if last := stream[len(stream)-1]; len(last.Data) != 0 {
		t.Fatalf("cancelled event = %+v, want an empty object", last)
	}
	a.settled(t, r, "cancelled", "", "")
}

func (a *runTestAPI) continueAfterCancel(t *testing.T, r runTestSnapshot, prompt, readID string) {
	t.Helper()
	const followup = "Continue on this thread."
	next := a.start(t, map[string]string{"thread_id": r.ThreadID, "prompt": followup})
	if next.ID == r.ID {
		t.Fatalf("follow-up reused cancelled run %s", r.ID)
	}
	stream := a.events(t, next, 0, "done")
	if got := stream[len(stream)-1].Data["response"]; got != runTestFollowup {
		t.Fatalf("follow-up response = %v", got)
	}
	prior := a.providerResults(t, 2, prompt, followup)
	if !strings.Contains(prior[readID], a.project.ID) {
		t.Fatalf("follow-up provider history lost the completed read: %v", prior)
	}
	if got := a.run(t, r, "GET", "", nil); got.Status != "cancelled" || got.Response != "" {
		t.Fatalf("previous run after follow-up = %+v", got)
	}
}

func TestAgentRunCancelWhileWaiting(t *testing.T) {
	a := newRunTestAPI(t)
	a.llm.replies = []map[string]any{
		runTestBatch(runTestCall{"already_read", "list_projects", "{}"}, a.edit("waiting", "WAITING"), a.edit("queued", "QUEUED")),
		{"content": runTestFollowup},
	}
	const prompt = "List projects and make two edits."
	run := a.start(t, map[string]string{"prompt": prompt})
	opening := a.events(t, run, 0, "confirmation_required")
	checkRunTool(t, opening[0], "already_read", "list_projects", false, false)
	thread := a.checkPending(t, run, opening[len(opening)-1], "waiting", "WAITING")
	thread.checkTools(t, runTestOutcome{Tool: "list_projects"})
	a.cancel(t, run, thread.Cursor)
	a.json(t, "POST", run.path()+"/decision", runTestDecision{"waiting", true}, nil, 404, 409)
	a.continueAfterCancel(t, run, prompt, "already_read")
	a.checkEdits(t, 0)
}

func TestAgentRunCancelWhileProviderIsWorking(t *testing.T) {
	a := newRunTestAPI(t, toolCallDelta("prior_read", "list_projects", "{}"), map[string]any{"content": runTestFollowup})
	started, stopped, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	// Hold the second provider request open. The first and the follow-up use the ordinary fake.
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) != 2 {
			a.llm.srv.Config.Handler.ServeHTTP(w, r)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-release:
		}
	}))
	t.Cleanup(gate.Close)
	t.Cleanup(func() { close(release) })
	a.json(t, "PUT", "/api/ai/settings", map[string]string{"endpoint": gate.URL + "/v1", "model": "fake-model"}, nil, 200)
	const prompt = "List projects and summarize."
	run := a.start(t, map[string]string{"prompt": prompt})
	select {
	case <-started:
	case <-time.After(runTestTimeout):
		t.Fatal("provider did not receive the in-flight request")
	}
	// Disconnect the event subscriber after the read. The provider is still working until explicit cancellation.
	opening := a.events(t, run, 0, "tool")
	read := opening[len(opening)-1]
	checkRunTool(t, read, "prior_read", "list_projects", false, false)
	if got := a.run(t, run, "GET", "", nil); got.Status != "running" || got.Pending != nil {
		t.Fatalf("run after subscriber disconnected = %+v", got)
	}
	thread := a.thread(t, run)
	thread.checkTools(t, runTestOutcome{Tool: "list_projects"})
	if thread.ActiveRunID != run.ID || thread.Cursor != read.ID {
		t.Fatalf("working thread = %+v; last event = %+v", thread, read)
	}
	a.cancel(t, run, read.ID)
	select {
	case <-stopped:
	case <-time.After(runTestTimeout):
		t.Fatal("explicit cancellation left the provider request in flight")
	}
	a.continueAfterCancel(t, run, prompt, "prior_read")
	if got := calls.Load(); got != 3 {
		t.Fatalf("provider requests including cancellation = %d, want 3", got)
	}
}

func TestAgentRunEightRoundBudgetSpansDecisions(t *testing.T) {
	a := newRunTestAPI(t)
	for round := 1; round <= 8; round++ {
		id := fmt.Sprintf("round_%d", round)
		if round == 2 || round == 5 {
			a.llm.replies = append(a.llm.replies, runTestBatch(a.edit(id, "FLAG")))
		} else {
			a.llm.replies = append(a.llm.replies, toolCallDelta(id, "list_projects", "{}"))
		}
	}
	// A reset at either decision would allow a ninth request and a successful completion.
	a.llm.replies = append(a.llm.replies, map[string]any{"content": "Unexpected ninth round."})
	run := a.start(t, map[string]string{"prompt": "Keep inspecting the project."})
	cursor := 0
	for _, round := range []int{2, 5} {
		stream := a.events(t, run, cursor, "confirmation_required")
		id := fmt.Sprintf("round_%d", round)
		thread := a.checkPending(t, run, stream[len(stream)-1], id, "FLAG")
		if n := a.llm.count(); n != round {
			t.Fatalf("provider requests at %s = %d", id, n)
		}
		a.run(t, run, "POST", "/decision", runTestDecision{id, true})
		cursor = thread.Cursor
	}
	tail := a.events(t, run, cursor, "error")
	message, ok := tail[len(tail)-1].Data["message"].(string)
	if n := a.llm.count(); !ok || message == "" || n != 8 || len(tail) < 2 {
		t.Fatalf("run ended after %d provider rounds: %+v", n, tail)
	}
	checkRunTool(t, tail[len(tail)-2], "round_8", "list_projects", false, false)
	a.settled(t, run, "failed", "", message)
}
