package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/store"
)

func TestAgentRunKeepsTokenScopeWhenReopenedInDashboard(t *testing.T) {
	llm := newFakeLLM(t, map[string]any{"content": "dashboard"}, map[string]any{"content": "token"}, toolCallDelta("projects", "list_projects", "{}"), map[string]any{"content": "finished"})
	f := newAgentFixture(t, llm)
	secret := apiTokenPrefix + randomToken(24)
	token := &store.APIToken{UserID: store.BuiltinUserID, Scope: store.ScopeProject, ProjectID: &f.project.ID, Role: store.RoleViewer, Name: "agent-test"}
	if err := f.st.CreateAPIToken(t.Context(), token, hashSecret(secret)); err != nil {
		t.Fatal(err)
	}
	start := func(auth func(*http.Request), body string) agentRunView {
		t.Helper()
		w := req(f.h, "POST", "/api/ai/runs", body, auth)
		if w.Code != 201 {
			t.Fatalf("create: %d %s", w.Code, w.Body.String())
		}
		run := decodeBody[agentRunView](t, w)
		w = req(f.h, "GET", "/api/ai/runs/"+run.ID+"/events", "", auth)
		if w.Code != 200 || findEvent(parseSSE(t, w.Body.String()), "done") == nil {
			t.Fatalf("journal: %d %s", w.Code, w.Body.String())
		}
		return run
	}
	dashboard := start(withCookie(f.admin), `{"prompt":"dashboard thread"}`)
	scoped := start(withBearer(secret), `{"prompt":"token thread"}`)
	threads := decodeBody[[]agentThreadItem](t, req(f.h, "GET", "/api/ai/threads", "", withBearer(secret)))
	if len(threads) != 1 || threads[0].ID != scoped.ThreadID {
		t.Fatalf("scoped thread list = %+v", threads)
	}
	for _, path := range []string{"/api/ai/threads/" + dashboard.ThreadID, "/api/ai/runs/" + dashboard.ID, "/api/ai/runs/" + dashboard.ID + "/events"} {
		if w := req(f.h, "GET", path, "", withBearer(secret)); w.Code != 404 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	start(withCookie(f.admin), fmt.Sprintf(`{"thread_id":%q,"prompt":"list projects"}`, scoped.ThreadID))
	messages := llm.request(3)
	last := messages[len(messages)-1]
	var projects []struct{ ID string }
	if err := json.Unmarshal([]byte(last.Content), &projects); err != nil || last.Role != "tool" || len(projects) != 1 || projects[0].ID != f.project.ID {
		t.Fatalf("scoped project result = %s", last.Content)
	}
}

func TestAgentRunClientCanRecoverLostCreateResponse(t *testing.T) {
	llm := newFakeLLM(t, map[string]any{"content": "finished"})
	f := newAgentFixture(t, llm)
	const id = "run_5db8578bc9d75a22c94bc6173e2dfc15"
	const body = `{"prompt":"status","run_id":"` + id + `"}`
	if w := req(f.h, http.MethodPost, "/api/ai/runs", body, withCookie(f.admin)); w.Code != 201 {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	// Discard the create response. The ID is already known to this client.
	path := "/api/ai/runs/" + id
	w := req(f.h, http.MethodGet, path+"/events", "", withCookie(f.admin))
	if w.Code != 200 || findEvent(parseSSE(t, w.Body.String()), "done") == nil {
		t.Fatalf("replay = %d %s", w.Code, w.Body.String())
	}
	if w := req(f.h, http.MethodPost, "/api/ai/runs", body, withCookie(f.admin)); w.Code != 409 {
		t.Fatalf("duplicate start = %d %s", w.Code, w.Body.String())
	}
	run := decodeBody[agentRunView](t, req(f.h, http.MethodGet, path, "", withCookie(f.admin)))
	threads := decodeBody[[]agentThreadItem](t, req(f.h, http.MethodGet, "/api/ai/threads", "", withCookie(f.admin)))
	if run.Status != "completed" || len(threads) != 1 || threads[0].ID != run.ThreadID || llm.count() != 1 {
		t.Fatalf("after retry: run=%+v threads=%+v provider requests=%d", run, threads, llm.count())
	}
	if w := req(f.h, http.MethodPost, "/api/ai/runs", strings.ReplaceAll(body, id, "run_invalid"), withCookie(f.admin)); w.Code != 400 {
		t.Fatalf("invalid run ID = %d", w.Code)
	}
}
