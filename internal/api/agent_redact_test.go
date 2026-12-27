package api

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/agentchat"
	"github.com/turin-dev/aven/internal/agentrun"
	"github.com/turin-dev/aven/internal/logbook"
	"github.com/turin-dev/aven/internal/redact"
	"github.com/turin-dev/aven/internal/secret"
	"github.com/turin-dev/aven/internal/store"
)

func redactedText(t *testing.T, f toolTestFixture, p *principal, deploymentID, text string) string {
	t.Helper()
	r, err := f.box.server.agentRedactor(t.Context(), p, "", deploymentID)
	if err != nil {
		t.Fatal(err)
	}
	return r.Text(text)
}

func TestAgentRedactorCollectsScopedSecrets(t *testing.T) {
	f := newToolTestFixture(t)
	ctx, s, in := t.Context(), f.box.server, f.instance
	st := s.Store
	box, err := secret.LoadOrCreate(filepath.Join(t.TempDir(), "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetSecretBox(box)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	in.Variables = map[string]string{"STRIPE_SECRET": "service-value-1", "NOTE": "plainwordsealed", "LOG_LEVEL": "debug", "PORT": "8080"}
	must(st.UpdateInstanceConfig(ctx, in))
	must(st.SealVariables(ctx, in.ID, in.Variables, []string{"NOTE"}))
	must(st.SetSharedVars(ctx, in.EnvironmentID, map[string]string{"SHARED_TOKEN": "shared-value-2", "SHARED_NOTE": "sharedplainsealed"}))
	must(st.SealVariables(ctx, store.SharedSealOwner(in.EnvironmentID), map[string]string{"SHARED_NOTE": "sharedplainsealed"}, []string{"SHARED_NOTE"}))
	must(st.SetRegistries(ctx, f.project.ID, []store.Registry{{Host: "ghcr.io", Username: "u", Password: "registry-value-3"}}))
	must(st.CreateChannel(ctx, &store.NotificationChannel{ProjectID: &f.project.ID, Kind: store.ChannelWebhook, Name: "hook", Config: store.ChannelConfig{URL: "https://hook.example.com/in/value-4", Secret: "channel-value-5"}}))
	must(st.SetGitHubConnection(ctx, store.BuiltinUserID, "github-value-6", "me", "repo"))
	must(st.CreateChannel(ctx, &store.NotificationChannel{ProjectID: &f.project.ID, Kind: store.ChannelTelegram, Name: "tg", Config: store.ChannelConfig{BotToken: "123456789:AAprojectbottokenvalue", ChatID: "-1001"}}))
	must(st.CreateChannel(ctx, &store.NotificationChannel{Kind: store.ChannelTelegram, Name: "all", Config: store.ChannelConfig{BotToken: "987654321:AAserverbottokenvalue1", ChatID: "-1002"}}))
	must(st.SetCloudflareSettings(ctx, store.CloudflareSettings{Token: "cloudflare-api-value-10"}))
	must(st.CreateGitConnection(ctx, &store.GitConnection{ProjectID: f.project.ID, Provider: store.GitProviderGitLab, BaseURL: "https://git.example.com"}, "gitconnection-value-11"))
	db := &store.Service{ProjectID: f.project.ID, Name: "db", SourceType: "image"}
	must(st.CreateService(ctx, db))
	must(st.CreateInstance(ctx, &store.Instance{ServiceID: db.ID, EnvironmentID: in.EnvironmentID, Variables: map[string]string{
		"POSTGRES_PASSWORD": "database-value-7", "DATABASE_URL": "postgres://app:database-value-8@db:5432/app"}}))
	// The first deployment ran with values that were rotated since.
	oldest := &store.Deployment{ServiceID: in.ServiceID, EnvironmentID: in.EnvironmentID, InstanceID: in.ID, Trigger: "manual", Status: store.DepRemoved,
		VarsRaw: map[string]string{"STRIPE_SECRET": "rotated-value-9"}, Env: map[string]string{"NOTE": "oldsealedwords"}}
	must(st.CreateDeployment(ctx, oldest))
	for i := range agentRedactDeployments {
		must(st.CreateDeployment(ctx, &store.Deployment{ServiceID: in.ServiceID, EnvironmentID: in.EnvironmentID, InstanceID: in.ID, Trigger: "manual", Status: store.DepRemoved,
			Env: map[string]string{"RESOLVED_KEY": fmt.Sprintf("resolved-value-%d-x", i)}}))
	}

	owner := f.box.user
	for _, v := range []string{"service-value-1", "plainwordsealed", "shared-value-2", "sharedplainsealed", "registry-value-3", "https://hook.example.com/in/value-4",
		"channel-value-5", "github-value-6", "database-value-7", "database-value-8", "resolved-value-0-x", "resolved-value-19-x",
		"123456789:AAprojectbottokenvalue", "987654321:AAserverbottokenvalue1", "cloudflare-api-value-10", "gitconnection-value-11"} {
		if got := redactedText(t, f, owner, "", "log "+v+" end"); got != "log [redacted] end" {
			t.Errorf("%s: %q", v, got)
		}
	}
	if keep := "debug 8080 " + in.ID + " " + f.project.ID + " " + in.ServiceID; redactedText(t, f, owner, "", keep) != keep {
		t.Errorf("ordinary values masked: %q", redactedText(t, f, owner, "", keep))
	}
	// Reading the logs of an older deployment brings in the values it ran with.
	if got := redactedText(t, f, owner, oldest.ID, "rotated-value-9 oldsealedwords"); got != "[redacted] [redacted]" {
		t.Errorf("old deployment: %q", got)
	}

	// Another user must not learn from masking whether a guessed value exists.
	outsider := &principal{User: testUser(t, st, "outsider@example.com", store.RoleMember)}
	guess := "service-value-1 shared-value-2 registry-value-3 github-value-6 database-value-7 gitconnection-value-11"
	if got := redactedText(t, f, outsider, oldest.ID, guess); got != guess {
		t.Errorf("another user's scope masked project values: %q", got)
	}
}

func TestAgentRedactorFailsClosed(t *testing.T) {
	for _, table := range []string{"shared_variables", "sealed_variables", "deployments", "git_connections", "notification_channels", "backup_destinations"} {
		t.Run(table, func(t *testing.T) {
			f := newToolTestFixture(t)
			if _, err := f.db.ExecContext(t.Context(), "ALTER TABLE "+table+" RENAME TO unavailable"); err != nil {
				t.Fatal(err)
			}
			if r, err := f.box.server.agentRedactor(t.Context(), f.box.user, "", ""); err == nil || r != nil {
				t.Fatalf("redactor without %s: %v, %v", table, r, err)
			}
		})
	}
}

// One credential that no longer decrypts must not leave the readable ones next to it unmasked.
func TestAgentRedactorSkipsOnlyUnreadableCredentials(t *testing.T) {
	f := newToolTestFixture(t)
	ctx, st := t.Context(), f.box.server.Store
	newBox := func() *secret.Box {
		b, err := secret.LoadOrCreate(filepath.Join(t.TempDir(), "master.key"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	box, lost := newBox(), newBox()
	for i, b := range []*secret.Box{lost, box} {
		st.SetSecretBox(b)
		c := &store.NotificationChannel{ProjectID: &f.project.ID, Kind: store.ChannelWebhook, Name: "hook", Config: store.ChannelConfig{Secret: fmt.Sprintf("channel-secret-%d", i)}}
		if err := st.CreateChannel(ctx, c); err != nil {
			t.Fatal(err)
		}
		d := &store.BackupDestination{Name: fmt.Sprintf("d%d", i), Type: store.DestS3, SecretKey: fmt.Sprintf("destination-secret-%d", i)}
		if err := st.CreateBackupDestination(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	regs, _ := json.Marshal([]store.Registry{{Host: "a", Password: lost.Seal("registry-secret-0")}, {Host: "b", Password: box.Seal("registry-secret-1")}})
	if _, err := f.db.ExecContext(ctx, "UPDATE projects SET registries=? WHERE id=?", string(regs), f.project.ID); err != nil {
		t.Fatal(err)
	}
	const want = "[redacted] [redacted] [redacted]"
	if got := redactedText(t, f, f.box.user, "", "channel-secret-1 destination-secret-1 registry-secret-1"); got != want {
		t.Fatalf("got %q", got)
	}
}

func TestAgentToolRejectsRedactedVariableValue(t *testing.T) {
	f := newToolTestFixture(t)
	for _, v := range []string{redact.Placeholder, "postgres://app:" + redact.Placeholder + "@db/x"} {
		call := f.variables(t, map[string]string{"SECRET": v})
		if _, err := f.box.Prepare(t.Context(), call); err == nil || !strings.Contains(err.Error(), "SECRET") {
			t.Fatalf("prepare accepted %q: %v", v, err)
		}
		// An approval saved before the check existed is refused too.
		if _, err := f.box.Execute(t.Context(), call); err == nil {
			t.Fatalf("execute accepted %q", v)
		}
	}
	in, err := f.box.server.Store.GetInstance(t.Context(), f.instance.ID)
	if err != nil || in.Variables["SECRET"] != "initial" {
		t.Fatalf("variable was overwritten: %v, %v", in.Variables, err)
	}
}

// The real tools, redactor and checkpoints, with the model replaced by a function.
func TestAgentWorkRedactsLogsAndSavedThread(t *testing.T) {
	f := newToolTestFixture(t)
	ctx, s, in := t.Context(), f.box.server, f.instance
	const known, token = "sealed words 77", "unknown-token-1"
	in.Variables = map[string]string{"NOTE": known}
	if err := s.Store.UpdateInstanceConfig(ctx, in); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SealVariables(ctx, in.ID, in.Variables, []string{"NOTE"}); err != nil {
		t.Fatal(err)
	}
	dep := &store.Deployment{ServiceID: in.ServiceID, EnvironmentID: in.EnvironmentID, InstanceID: in.ID, Trigger: "manual", Status: store.DepFailed}
	if err := s.Store.CreateDeployment(ctx, dep); err != nil {
		t.Fatal(err)
	}
	logs, err := logbook.NewRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.Deploy.Logs = logs
	book, err := logs.Open(dep.ID)
	if err != nil {
		t.Fatal(err)
	}
	book.Printf("step 1 using %s", known)
	book.Printf("step 2 api_token=%s", token)
	book.Close("failed")

	// A thread saved by an earlier version, with a raw result.
	history := []agentchat.Message{{Role: "system", Content: "s"}, {Role: "user", Content: "look at " + known},
		{Role: "assistant", ToolCalls: []agentchat.ToolCall{{ID: "old", Type: "function", Function: agentchat.Function{Name: "get_logs", Arguments: "{}"}}}},
		{Role: "tool", ToolCallID: "old", Content: `{"lines":["was ` + known + `"]}`}, {Role: "user", Content: "again"}}
	raw, _ := json.Marshal(history)
	thread := store.AgentThread{UserID: f.box.user.User.ID, Title: "t", Messages: string(raw)}
	if err := s.Store.CreateAgentThread(ctx, &thread); err != nil {
		t.Fatal(err)
	}
	row := store.AgentRun{ThreadID: thread.ID, Status: agentrun.Running}
	if err := s.Store.CreateAgentRun(ctx, thread.UserID, &row); err != nil {
		t.Fatal(err)
	}
	w := &agentWork{server: s, caller: f.box.user, row: row, thread: thread}
	var sent [][]agentchat.Message
	r := agentrun.Runner{Tools: f.box, Redact: w.redactor,
		Save: func(st agentrun.State, e ...agentrun.Event) error { return w.checkpoint(ctx, st, e) },
		Complete: func(_ context.Context, m []agentchat.Message) (agentchat.Message, error) {
			sent = append(sent, m)
			if len(sent) == 1 {
				return agentchat.Message{Role: "assistant", ToolCalls: []agentchat.ToolCall{testToolCall(t, "get_logs", map[string]any{
					"service_id": in.ServiceID, "environment_id": in.EnvironmentID, "kind": "build"})}}, nil
			}
			return agentchat.Message{Role: "assistant", Content: "done"}, nil
		}}
	if err := r.Advance(ctx, agentrun.State{Status: agentrun.Running, Messages: history}, nil); err != nil {
		t.Fatal(err)
	}
	saved, err := s.Store.GetAgentThread(ctx, thread.UserID, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	events, err := s.Store.AgentRunEvents(ctx, thread.UserID, row.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	wire, _ := json.Marshal(sent)
	for name, text := range map[string]string{"model": string(wire), "thread": saved.Messages, "events": fmt.Sprint(events)} {
		if strings.Contains(text, known) || strings.Contains(text, token) {
			t.Errorf("%s has a secret: %s", name, text)
		}
	}
	if !strings.Contains(string(wire), "step 1 using [redacted]") || !strings.Contains(string(wire), in.ServiceID) {
		t.Errorf("useful output was lost: %s", wire)
	}
}

func TestAgentModelErrorsHideTheKey(t *testing.T) {
	const key = "provider-key-abcdef"
	if got := redactModelError(key, "agent model returned 401: bad key "+key); strings.Contains(got, key) || !strings.Contains(got, "401") {
		t.Fatal(got)
	}
}

func TestAgentPromptIsSavedRedacted(t *testing.T) {
	f := newToolTestFixture(t)
	s := f.box.server
	t.Cleanup(s.StopAgentRuns)
	if err := s.Store.SetSharedVars(t.Context(), f.instance.EnvironmentID, map[string]string{"SHARED_TOKEN": "prompt-value-1"}); err != nil {
		t.Fatal(err)
	}
	// Nothing listens here. The thread is saved before the model request fails.
	model := store.AgentModelSettings{Endpoint: "http://127.0.0.1:1/v1", Model: "m"}
	run, err := s.startAgentRun(t.Context(), f.box.user, model, agentChatRequest{Prompt: "prompt-value-1 fails with password=hunter2"})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := s.Store.GetAgentThread(t.Context(), f.box.user.User.ID, run.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	const want = "[redacted] fails with password=[redacted]"
	if thread.Title != want || !strings.Contains(thread.Messages, want) || strings.Contains(thread.Messages, "prompt-value-1") {
		t.Fatalf("thread = %q %s", thread.Title, thread.Messages)
	}

	// Without the secrets, the run does not start and nothing is saved. The first run may still be writing through the
	// store's connection, so wait for it like the store does.
	f.db.SetMaxOpenConns(1)
	if _, err := f.db.ExecContext(t.Context(), "PRAGMA busy_timeout=5000"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ExecContext(t.Context(), "ALTER TABLE shared_variables RENAME TO unavailable"); err != nil {
		t.Fatal(err)
	}
	if run, err := s.startAgentRun(t.Context(), f.box.user, model, agentChatRequest{Prompt: "again"}); err == nil {
		t.Fatalf("run started without redaction: %+v", run)
	}
	threads, err := s.Store.ListAgentThreads(t.Context(), f.box.user.User.ID, 50, "", "")
	if err != nil || len(threads) != 1 {
		t.Fatalf("threads = %d, %v", len(threads), err)
	}
}

// Through the HTTP API, including the wire format.
func TestAgentRunRedactsPrompt(t *testing.T) {
	llm := newFakeLLM(t, map[string]any{"content": "ok"})
	f := newAgentFixture(t, llm)
	if err := f.st.SetSharedVars(t.Context(), f.env.ID, map[string]string{"SHARED_TOKEN": "prompt-value-1"}); err != nil {
		t.Fatal(err)
	}
	w := req(f.h, "POST", "/api/ai/runs", `{"prompt":"prompt-value-1 fails with password=hunter2"}`, withCookie(f.admin))
	if w.Code != 201 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	run := decodeBody[agentRunView](t, w)
	req(f.h, "GET", "/api/ai/runs/"+run.ID+"/events", "", withCookie(f.admin))
	thread := req(f.h, "GET", "/api/ai/threads/"+run.ThreadID, "", withCookie(f.admin)).Body.String()
	sent, _ := json.Marshal(llm.request(0))
	for _, text := range []string{thread, string(sent)} {
		if strings.Contains(text, "prompt-value-1") || strings.Contains(text, "hunter2") || !strings.Contains(text, "[redacted] fails with password=[redacted]") {
			t.Errorf("prompt: %s", text)
		}
	}
}
