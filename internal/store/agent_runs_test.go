package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func openAgentRunTestDB(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newRunTestThread(t *testing.T, s *Store, userID, projectID string) *AgentThread {
	t.Helper()
	thread := &AgentThread{UserID: userID, ProjectID: projectID}
	if err := s.CreateAgentThread(t.Context(), thread); err != nil {
		t.Fatal(err)
	}
	return thread
}

func newTestAgentRun(t *testing.T, s *Store, thread *AgentThread, run AgentRun) *AgentRun {
	t.Helper()
	run.ThreadID = thread.ID
	if err := s.CreateAgentRun(t.Context(), thread.UserID, &run); err != nil {
		t.Fatal(err)
	}
	return &run
}

func TestAgentRunOwnershipAndDeletion(t *testing.T) {
	ctx, s := t.Context(), openTestStore(t)
	other := &User{Email: "other@example.com", Role: RoleMember}
	if err := s.CreateUser(ctx, other); err != nil {
		t.Fatal(err)
	}
	thread := newRunTestThread(t, s, BuiltinUserID, "")
	otherThread := newRunTestThread(t, s, other.ID, "")
	if _, err := s.LatestAgentRun(ctx, thread.UserID, thread.ID); err != ErrNotFound {
		t.Fatalf("latest for empty thread: %v", err)
	}
	if err := s.CreateAgentRun(ctx, other.ID, &AgentRun{ThreadID: thread.ID}); err != ErrNotFound {
		t.Fatalf("create on another user's thread: %v", err)
	}
	if err := s.CreateAgentRun(ctx, thread.UserID, &AgentRun{ThreadID: "missing"}); err != ErrNotFound {
		t.Fatalf("create on missing thread: %v", err)
	}
	run := newTestAgentRun(t, s, thread, AgentRun{Revision: 7, Cursor: 9})
	if run.ID == "" || run.Status != "running" || run.Revision != 0 || run.Cursor != 0 {
		t.Fatalf("created run = %+v", run)
	}
	if err := s.DeleteAgentThread(ctx, thread.UserID, thread.ID); err != ErrConflict {
		t.Fatalf("delete with running run: %v", err)
	}
	run.Status, run.Pending = "requires_action", `{"call_id":"one"}`
	event := AgentRunEvent{Kind: "confirmation_required", Data: run.Pending}
	if err := s.UpdateAgentRun(ctx, thread.UserID, run, event); err != nil {
		t.Fatal(err)
	}
	if active, err := s.ActiveAgentRun(ctx, thread.UserID, thread.ID); err != nil || *active != *run {
		t.Fatalf("active run = %+v, %v", active, err)
	}
	if _, err := s.GetAgentRun(ctx, other.ID, run.ID); err != ErrNotFound {
		t.Fatalf("foreign read: %v", err)
	}
	if _, err := s.ActiveAgentRun(ctx, other.ID, thread.ID); err != ErrNotFound {
		t.Fatalf("foreign active: %v", err)
	}
	if _, err := s.LatestAgentRun(ctx, other.ID, thread.ID); err != ErrNotFound {
		t.Fatalf("foreign latest: %v", err)
	}
	if events, err := s.AgentRunEvents(ctx, other.ID, run.ID, 0); err != ErrNotFound || len(events) != 0 {
		t.Fatalf("foreign replay = %v, %v", events, err)
	}
	for _, threadID := range []string{thread.ID, otherThread.ID} {
		forged := *run
		forged.ThreadID = threadID
		if err := s.UpdateAgentRun(ctx, other.ID, &forged, event); err != ErrNotFound {
			t.Fatalf("foreign update with thread %q: %v", threadID, err)
		}
	}
	if err := s.DeleteAgentThread(ctx, other.ID, thread.ID); err != ErrNotFound {
		t.Fatalf("foreign delete: %v", err)
	}
	if err := s.DeleteAgentThread(ctx, thread.UserID, thread.ID); err != ErrConflict {
		t.Fatalf("delete with pending approval: %v", err)
	}
	history := newTestAgentRun(t, s, thread, AgentRun{Status: "completed"})
	history.Status = "running"
	if err := s.UpdateAgentRun(ctx, thread.UserID, history); err != ErrConflict {
		t.Fatalf("second active run via update: %v", err)
	}
	run.Status, run.Pending = "cancelled", ""
	if err := s.UpdateAgentRun(ctx, thread.UserID, run); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ActiveAgentRun(ctx, thread.UserID, thread.ID); err != ErrNotFound {
		t.Fatalf("active after cancellation: %v", err)
	}
	if err := s.DeleteAgentThread(ctx, thread.UserID, thread.ID); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`SELECT count(*) FROM agent_runs`, `SELECT count(*) FROM agent_run_events`} {
		var n int
		if err := s.q.QueryRowContext(ctx, q).Scan(&n); err != nil || n != 0 {
			t.Fatalf("after cascading delete, %s = %d, %v", q, n, err)
		}
	}
}

func TestAgentRunConcurrentCreateAndCAS(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "runs.db")
	first, second := openAgentRunTestDB(t, path), openAgentRunTestDB(t, path)
	thread := newRunTestThread(t, first, BuiltinUserID, "")
	stores := []*Store{first, second}
	race := func(attempt func(i int) error) {
		t.Helper()
		start := make(chan struct{})
		results := make(chan error, len(stores))
		for i := range stores {
			go func() {
				<-start
				results <- attempt(i)
			}()
		}
		close(start)
		a, b := <-results, <-results
		if !(a == nil && b == ErrConflict || a == ErrConflict && b == nil) {
			t.Fatalf("competing writes returned %v and %v", a, b)
		}
	}
	race(func(i int) error {
		return stores[i].CreateAgentRun(ctx, thread.UserID, &AgentRun{ThreadID: thread.ID, Status: []string{"running", "requires_action"}[i]})
	})
	base, err := first.ActiveAgentRun(ctx, thread.UserID, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	race(func(i int) error {
		r := *base
		r.Response = fmt.Sprintf("writer-%d", i)
		return stores[i].UpdateAgentRun(ctx, thread.UserID, &r, AgentRunEvent{Kind: r.Response, Data: `{}`})
	})
	got, err := first.GetAgentRun(ctx, thread.UserID, base.ID)
	if err != nil || got.Revision != 1 || got.Cursor != 1 {
		t.Fatalf("winning run = %+v, %v", got, err)
	}
	events, err := second.AgentRunEvents(ctx, thread.UserID, base.ID, 0)
	if err != nil || len(events) != 1 || events[0] != (AgentRunEvent{Seq: 1, Kind: got.Response, Data: `{}`}) {
		t.Fatalf("winning event = %+v, %v", events, err)
	}
}

func TestAgentRunReplayPagesAndAtomicBatch(t *testing.T) {
	ctx, s := t.Context(), openTestStore(t)
	thread := newRunTestThread(t, s, BuiltinUserID, "")
	run := newTestAgentRun(t, s, thread, AgentRun{})
	if events, err := s.AgentRunEvents(ctx, thread.UserID, run.ID, 0); err != nil || len(events) != 0 {
		t.Fatalf("empty run events = %v, %v", events, err)
	}
	var want []AgentRunEvent
	for i := range AgentRunEventPageSize + 3 {
		want = append(want, AgentRunEvent{Seq: 500, Kind: "token", Data: fmt.Sprintf(`{"i": %d}`, i)})
	}
	for _, batch := range [][]AgentRunEvent{want[:2], want[2:]} {
		run.Cursor = -100
		if err := s.UpdateAgentRun(ctx, thread.UserID, run, batch...); err != nil {
			t.Fatal(err)
		}
	}
	if run.Cursor != int64(len(want)) || run.Revision != 2 {
		t.Fatalf("after two batches = %+v", run)
	}
	for i := range want {
		want[i].Seq = int64(i + 1)
	}
	for _, page := range []struct {
		after int64
		want  []AgentRunEvent
	}{{-1, want[:AgentRunEventPageSize]}, {AgentRunEventPageSize, want[AgentRunEventPageSize:]}, {run.Cursor, []AgentRunEvent{}}} {
		got, err := s.AgentRunEvents(ctx, thread.UserID, run.ID, page.after)
		if err != nil || !reflect.DeepEqual(got, page.want) {
			t.Fatalf("replay after %d = %+v, %v", page.after, got, err)
		}
	}
	saved := *run
	run.Status, run.Round, run.Response = "completed", 2, "done"
	bad := AgentRunEvent{Kind: "done", Data: "broken JSON"}
	if err := s.UpdateAgentRun(ctx, thread.UserID, run, want[0], bad); err == nil {
		t.Fatal("invalid event batch succeeded")
	}
	if run.Revision != saved.Revision || run.Cursor != saved.Cursor {
		t.Fatalf("failed append advanced caller to %+v", run)
	}
	if got, err := s.GetAgentRun(ctx, thread.UserID, run.ID); err != nil || *got != saved {
		t.Fatalf("failed append stored %+v, %v", got, err)
	}
	if events, err := s.AgentRunEvents(ctx, thread.UserID, run.ID, saved.Cursor); err != nil || len(events) != 0 {
		t.Fatalf("partial event batch = %v, %v", events, err)
	}
	if err := s.UpdateAgentRun(ctx, thread.UserID, run); err != nil || run.Revision != saved.Revision+1 || run.Cursor != saved.Cursor {
		t.Fatalf("update without events = %+v, %v", run, err)
	}
	retry := AgentRunEvent{Kind: "done", Data: `{}`}
	err := s.Tx(ctx, func(tx *Store) error {
		if err := tx.UpdateAgentRun(ctx, thread.UserID, run, want[0], bad); err == nil {
			return errors.New("invalid batch succeeded inside outer transaction")
		}
		return tx.UpdateAgentRun(ctx, thread.UserID, run, retry)
	})
	if err != nil {
		t.Fatalf("retry in the same transaction: %v", err)
	}
	retry.Seq = saved.Cursor + 1
	if got, err := s.AgentRunEvents(ctx, thread.UserID, run.ID, saved.Cursor); err != nil || len(got) != 1 || got[0] != retry {
		t.Fatalf("retried event batch = %+v, %v", got, err)
	}
}

func TestAgentRunAndTranscriptShareTransaction(t *testing.T) {
	ctx, s := t.Context(), openTestStore(t)
	thread := newRunTestThread(t, s, BuiltinUserID, "")
	const messages = `[{"role":"assistant","content":"done"}]`
	const runID = "run-tx"
	save := func(tx *Store) error {
		run := &AgentRun{ID: runID, ThreadID: thread.ID}
		if err := tx.CreateAgentRun(ctx, thread.UserID, run); err != nil {
			return err
		}
		run.Status, run.Response = "completed", "done"
		if err := tx.UpdateAgentRun(ctx, thread.UserID, run, AgentRunEvent{Kind: "done", Data: `{"response":"done"}`}); err != nil {
			return err
		}
		updated := *thread
		updated.Messages = messages
		return tx.SaveAgentThread(ctx, &updated)
	}
	abort := errors.New("abort outer transaction")
	err := s.Tx(ctx, func(tx *Store) error {
		if err := save(tx); err != nil {
			return err
		}
		return abort
	})
	if err != abort {
		t.Fatal(err)
	}
	if _, err := s.GetAgentRun(ctx, thread.UserID, runID); err != ErrNotFound {
		t.Fatalf("run survived rollback: %v", err)
	}
	if got, err := s.GetAgentThread(ctx, thread.UserID, thread.ID); err != nil || got.Messages != thread.Messages {
		t.Fatalf("transcript after rollback = %+v, %v", got, err)
	}
	if err := s.Tx(ctx, save); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetAgentThread(ctx, thread.UserID, thread.ID); err != nil || got.Messages != messages {
		t.Fatalf("committed transcript = %+v, %v", got, err)
	}
	if got, err := s.GetAgentRun(ctx, thread.UserID, runID); err != nil || got.Status != "completed" || got.Cursor != 1 || got.Revision != 1 {
		t.Fatalf("committed run = %+v, %v", got, err)
	}
	if events, err := s.AgentRunEvents(ctx, thread.UserID, runID, 0); err != nil || len(events) != 1 || events[0].Kind != "done" {
		t.Fatalf("committed events = %+v, %v", events, err)
	}
}

func TestAgentRunStartupRecoveryAndLatest(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "recovery.db")
	s := openAgentRunTestDB(t, path)
	thread := newRunTestThread(t, s, BuiltinUserID, "")
	history := newTestAgentRun(t, s, thread, AgentRun{ID: "z-old", Status: "completed"})
	running := newTestAgentRun(t, s, thread, AgentRun{ID: "a-new", Response: "partial", Round: 2})
	token := AgentRunEvent{Kind: "token", Data: `{"text":"partial"}`}
	if err := s.UpdateAgentRun(ctx, thread.UserID, running, token); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateAgentRun(ctx, thread.UserID, history); err != nil {
		t.Fatal(err)
	}
	otherThread := newRunTestThread(t, s, BuiltinUserID, "")
	failed := newTestAgentRun(t, s, otherThread, AgentRun{Status: "failed", Error: "original error"})
	cancelled := newTestAgentRun(t, s, otherThread, AgentRun{Status: "cancelled"})
	approvalThread := newRunTestThread(t, s, BuiltinUserID, "")
	pending := newTestAgentRun(t, s, approvalThread, AgentRun{Status: "requires_action", Pending: `{"call_id":"approval"}`})
	confirmation := AgentRunEvent{Kind: "confirmation_required", Data: pending.Pending}
	if err := s.UpdateAgentRun(ctx, thread.UserID, pending, confirmation); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openAgentRunTestDB(t, path)
	if got, err := s.LatestAgentRun(ctx, thread.UserID, thread.ID); err != nil || *got != *running {
		t.Fatalf("open before server startup = %+v, %v", got, err)
	}
	for range 2 {
		if err := s.InterruptAgentRuns(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openAgentRunTestDB(t, path)
	got, err := s.LatestAgentRun(ctx, thread.UserID, thread.ID)
	if err != nil || got.ID != running.ID || got.Status != "failed" || got.Revision != running.Revision+1 || got.Cursor != running.Cursor+1 || got.Response != running.Response || got.Round != running.Round {
		t.Fatalf("latest recovered run = %+v, %v", got, err)
	}
	for _, word := range []string{"restart", "external", "unknown"} {
		if !strings.Contains(got.Error, word) {
			t.Fatalf("recovery message %q missing %q", got.Error, word)
		}
	}
	events, err := s.AgentRunEvents(ctx, thread.UserID, got.ID, 0)
	token.Seq = 1
	if err != nil || len(events) != 2 || events[0] != token || events[1].Seq != 2 || events[1].Kind != "error" {
		t.Fatalf("recovery events = %+v, %v", events, err)
	}
	var data map[string]string
	if err := json.Unmarshal([]byte(events[1].Data), &data); err != nil || len(data) != 1 || data["message"] != got.Error {
		t.Fatalf("error event = %v, %v", data, err)
	}
	for _, want := range []*AgentRun{history, pending, failed, cancelled} {
		if got, err := s.GetAgentRun(ctx, thread.UserID, want.ID); err != nil || *got != *want {
			t.Fatalf("startup changed %+v to %+v, %v", want, got, err)
		}
	}
	if got, err := s.LatestAgentRun(ctx, thread.UserID, otherThread.ID); err != nil || *got != *cancelled {
		t.Fatalf("latest cancelled run = %+v, %v", got, err)
	}
	confirmation.Seq = 1
	if got, err := s.AgentRunEvents(ctx, thread.UserID, pending.ID, 0); err != nil || len(got) != 1 || got[0] != confirmation {
		t.Fatalf("approval replay after startup = %v, %v", got, err)
	}
}

func TestAgentRunMigrationImportsLegacyApproval(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "legacy.db")
	old := openAgentRunTestDB(t, path)
	const call = `{"id":"call_1","type":"function","function":{"name":"restart_service","arguments":"{\"service_id\":\"svc1\",\"environment_id\":\"env1\"}"}}`
	const next = `{"id":"call_2","type":"function","function":{"name":"list_services","arguments":"{\"project_id\":\"project\"}"}}`
	const pending = `{ "call":` + call + `, "remaining":[` + next + `], "summary":"Restart svc1" }`
	thread := &AgentThread{UserID: BuiltinUserID, Title: "restart", ProjectID: "project",
		Messages: `[{"role":"user","content":"restart svc1"},{"role":"assistant","tool_calls":[` + call + `,` + next + `]}]`}
	if err := old.CreateAgentThread(ctx, thread); err != nil {
		t.Fatal(err)
	}
	seed := func(thread *AgentThread, callID, action string) {
		t.Helper()
		if err := affected(old.q.ExecContext(ctx, `UPDATE agent_threads SET pending_call_id=?,pending_action=? WHERE id=? AND user_id=?`,
			callID, action, thread.ID, thread.UserID)); err != nil {
			t.Fatal(err)
		}
	}
	seed(thread, "call_1", pending)
	idle := newRunTestThread(t, old, BuiltinUserID, "")
	malformed := map[string]*AgentThread{}
	for _, tc := range []struct{ name, callID, raw string }{
		{"truncated JSON", "call_1", `{"call":`}, {"missing action", "call_1", ""}, {"missing ID", "", pending},
		{"mismatched ID", "call_2", pending}, {"missing call", "call_1", `{}`},
		{"invalid arguments", "call_1", `{"call":{"id":"call_1","function":{"name":"restart_service","arguments":"broken"}}}`},
		{"invalid remaining batch", "call_1", `{"call":` + call + `,"remaining":42}`},
	} {
		bad := newRunTestThread(t, old, BuiltinUserID, "")
		seed(bad, tc.callID, tc.raw)
		malformed[tc.name] = bad
	}
	const settings = `{"endpoint":"https://example.invalid","model":"old-model","api_key":"legacy-key"}`
	if err := old.SetSetting(ctx, "agent_model", settings); err != nil {
		t.Fatal(err)
	}
	// Reconstruct version 53 with populated threads predating the token_id column.
	for _, q := range []string{`DROP TABLE agent_run_events`, `DROP TABLE agent_runs`,
		`DROP INDEX agent_threads_user_project_updated`, `ALTER TABLE agent_threads DROP COLUMN token_id`,
		`UPDATE schema_version SET version=53`} {
		if _, err := old.q.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s := openAgentRunTestDB(t, path)
	got, err := s.GetAgentThread(ctx, thread.UserID, thread.ID)
	if err != nil || *got != *thread {
		t.Fatalf("migrated thread = %+v, %v", got, err)
	}
	var legacyRows int
	if err := s.q.QueryRowContext(ctx, `SELECT count(*) FROM agent_threads WHERE pending_call_id<>'' OR pending_action<>''`).Scan(&legacyRows); err != nil || legacyRows != 0 {
		t.Fatalf("remaining legacy approvals = %d, %v", legacyRows, err)
	}
	if got, err := s.GetSetting(ctx, "agent_model"); err != nil || got != settings {
		t.Fatalf("migrated settings = %q, %v", got, err)
	}
	if _, err := s.LatestAgentRun(ctx, idle.UserID, idle.ID); err != ErrNotFound {
		t.Fatalf("idle thread acquired a run: %v", err)
	}
	run, err := s.ActiveAgentRun(ctx, thread.UserID, thread.ID)
	if err != nil || run.Status != "requires_action" || run.Pending != pending || run.Cursor != 1 || run.ThreadID != thread.ID {
		t.Fatalf("migrated pending run = %+v, %v", run, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openAgentRunTestDB(t, path)
	if got, err := s.LatestAgentRun(ctx, thread.UserID, thread.ID); err != nil || *got != *run {
		t.Fatalf("migrated approval on reopen = %+v, %v", got, err)
	}
	events, err := s.AgentRunEvents(ctx, thread.UserID, run.ID, 0)
	if err != nil || len(events) != 1 || events[0].Seq != 1 || events[0].Kind != "confirmation_required" {
		t.Fatalf("migrated replay = %+v, %v", events, err)
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal([]byte(events[0].Data), &data); err != nil || len(data) != 4 ||
		string(data["call_id"]) != `"call_1"` || string(data["name"]) != `"restart_service"` ||
		string(data["summary"]) != `"Restart svc1"` || string(data["arguments"]) != `{"service_id":"svc1","environment_id":"env1"}` {
		t.Fatalf("confirmation payload = %s, %v", events[0].Data, err)
	}
	for name, bad := range malformed {
		t.Run(name, func(t *testing.T) {
			got, err := s.LatestAgentRun(ctx, bad.UserID, bad.ID)
			if err != nil || got.Status != "failed" || got.Pending != "" || got.Error == "" || got.Cursor != 1 {
				t.Fatalf("invalid approval = %+v, %v", got, err)
			}
			events, err := s.AgentRunEvents(ctx, bad.UserID, got.ID, 0)
			if err != nil || len(events) != 1 || events[0].Seq != 1 || events[0].Kind != "error" {
				t.Fatalf("migration error event = %v, %v", events, err)
			}
			var payload map[string]string
			if err := json.Unmarshal([]byte(events[0].Data), &payload); err != nil || payload["message"] != got.Error {
				t.Fatalf("migration error data = %s, %v", events[0].Data, err)
			}
			newTestAgentRun(t, s, bad, AgentRun{})
		})
	}
}

func TestAgentThreadTokenIDIsImmutable(t *testing.T) {
	ctx, s := t.Context(), openTestStore(t)
	for _, tokenID := range []string{"token-at-creation", ""} {
		thread := &AgentThread{UserID: BuiltinUserID, TokenID: tokenID}
		if err := s.CreateAgentThread(ctx, thread); err != nil {
			t.Fatal(err)
		}
		thread.TokenID, thread.Title = "replacement-token", "saved title"
		if err := s.SaveAgentThread(ctx, thread); err != nil {
			t.Fatal(err)
		}
		got, err := s.GetAgentThread(ctx, thread.UserID, thread.ID)
		if err != nil || got.TokenID != tokenID || got.Title != thread.Title {
			t.Fatalf("saved thread = %+v, %v; want original token %q and updated title", got, err, tokenID)
		}
		encoded, err := json.Marshal(got)
		if err != nil || (tokenID != "" && strings.Contains(string(encoded), tokenID)) {
			t.Fatalf("thread JSON = %s, %v", encoded, err)
		}
	}
}

func TestListAgentThreadsFiltersProjectAndTokenBeforeLimit(t *testing.T) {
	ctx, s := t.Context(), openTestStore(t)
	other := &User{Email: "another@example.com", Role: RoleMember}
	if err := s.CreateUser(ctx, other); err != nil {
		t.Fatal(err)
	}
	for i, thread := range []AgentThread{
		{ID: "first-a", UserID: BuiltinUserID, ProjectID: "first", TokenID: "a"},
		{ID: "first-b", UserID: BuiltinUserID, ProjectID: "first", TokenID: "b"},
		{ID: "second-a", UserID: BuiltinUserID, ProjectID: "second", TokenID: "a"},
		{ID: "unbound", UserID: BuiltinUserID},
		{ID: "foreign", UserID: other.ID, ProjectID: "first", TokenID: "a"},
	} {
		if err := s.CreateAgentThread(ctx, &thread); err != nil {
			t.Fatal(err)
		}
		if _, err := s.q.ExecContext(ctx, `UPDATE agent_threads SET updated_at=? WHERE id=?`, ts(time.Unix(int64(i), 0)), thread.ID); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, projectID, tokenID string
		want                     []string
	}{
		{"unfiltered", "", "", []string{"unbound"}},
		{"project", "first", "", []string{"first-b"}},
		{"token", "", "a", []string{"second-a"}},
		{"both", "first", "a", []string{"first-a"}},
		{"no intersection", "second", "b", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.ListAgentThreads(ctx, BuiltinUserID, 1, tc.projectID, tc.tokenID)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, thread := range got {
				ids = append(ids, thread.ID)
				if tc.tokenID != "" && thread.TokenID != tc.tokenID {
					t.Errorf("thread %s token = %q, want %q", thread.ID, thread.TokenID, tc.tokenID)
				}
			}
			if !reflect.DeepEqual(ids, tc.want) {
				t.Errorf("threads = %v, want %v", ids, tc.want)
			}
		})
	}
}
