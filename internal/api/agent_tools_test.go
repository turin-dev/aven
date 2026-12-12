package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/agentchat"
	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/store"
)

type toolTestFixture struct {
	box      agentToolbox
	db       *sql.DB
	project  *store.Project
	instance *store.Instance
}

func newToolTestFixture(t *testing.T) toolTestFixture {
	t.Helper()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "tools.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	project := &store.Project{Name: "agent-tools"}
	env, err := st.CreateProject(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	svc := &store.Service{ProjectID: project.ID, Name: "web", SourceType: "repo"}
	if err := st.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	in := &store.Instance{ServiceID: svc.ID, EnvironmentID: env.ID, Variables: map[string]string{"KEEP": "original", "REMOVE": "old", "SECRET": "initial"}}
	if err := st.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	if err := st.SealVariables(ctx, in.ID, in.Variables, []string{"SECRET"}); err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st, Deploy: &deploy.Manager{Store: st}}
	p := &principal{User: &store.User{ID: store.BuiltinUserID, Role: store.RoleOwner}}
	return toolTestFixture{box: agentToolbox{s, p}, db: db, project: project, instance: in}
}

func testToolCall(t *testing.T, name string, args map[string]any) agentchat.ToolCall {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return agentchat.ToolCall{ID: "call", Type: "function", Function: agentchat.Function{Name: name, Arguments: string(raw)}}
}

func (f toolTestFixture) variables(t *testing.T, set map[string]string, unset ...string) agentchat.ToolCall {
	t.Helper()
	args := map[string]any{"service_id": f.instance.ServiceID, "environment_id": f.instance.EnvironmentID, "set": set}
	if len(unset) > 0 {
		args["unset"] = unset
	}
	return testToolCall(t, "set_variables", args)
}

func TestAgentToolCatalogPolicy(t *testing.T) {
	want := map[string]bool{
		"list_projects": false, "list_services": false, "list_deployments": false, "get_logs": false, "get_metrics": false, "list_variables": false,
		"restart_service": true, "redeploy_service": true, "set_variables": true, "rollback_deployment": true,
	}
	var box agentToolbox
	for _, tool := range agentCatalog {
		name := tool.spec.Function.Name
		approval, ok := want[name]
		if !ok || box.NeedsApproval(name) != approval || tool.spec.Type != "function" || !json.Valid(tool.spec.Function.Parameters) {
			t.Fatalf("unexpected catalog entry for %q", name)
		}
		delete(want, name)
		if !approval {
			if _, err := box.Prepare(t.Context(), agentchat.ToolCall{Function: agentchat.Function{Name: name}}); err == nil || !strings.Contains(err.Error(), "approval") {
				t.Fatalf("approval gate for read tool %q: %v", name, err)
			}
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing tools: %v", want)
	}
	unknown := agentchat.ToolCall{Function: agentchat.Function{Name: "unknown"}}
	if _, err := box.Execute(t.Context(), unknown); err == nil {
		t.Fatal("unknown tool was executable")
	}
	if _, err := box.Prepare(t.Context(), unknown); err == nil {
		t.Fatal("unknown tool could request approval")
	}
}

func TestAgentToolConcurrentVariableMerge(t *testing.T) {
	f := newToolTestFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	want := map[string]string{"KEEP": "original", "SECRET": "rotated"}
	var calls []agentchat.ToolCall
	for i := range 8 {
		key := fmt.Sprintf("PATCH_%d", i)
		set := map[string]string{key: "new", "SECRET": SealedValue}
		var unset []string
		if i == 0 {
			set["SECRET"] = "rotated"
			unset = []string{"REMOVE"}
		}
		call := f.variables(t, set, unset...)
		if _, err := f.box.Prepare(ctx, call); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, call)
		want[key] = "new"
	}
	start := make(chan struct{})
	errs := make(chan error, len(calls))
	for _, call := range calls {
		go func() {
			<-start
			_, err := f.box.Execute(ctx, call)
			errs <- err
		}()
	}
	close(start)
	for range calls {
		if err := <-errs; err != nil {
			t.Errorf("approved save: %v", err)
		}
	}
	st := f.box.server.Store
	in, err := st.GetInstance(ctx, f.instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(in.Variables, want) {
		t.Fatalf("merged variables = %v, want %v", in.Variables, want)
	}
	sealed, err := st.SealedKeys(ctx, in.ID, in.Variables)
	if err != nil || !maps.Equal(sealed, map[string]bool{"SECRET": true}) {
		t.Fatalf("sealed keys = %v, %v", sealed, err)
	}
}

func TestAgentToolVariableSaveRollsBackSeal(t *testing.T) {
	f := newToolTestFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	call := f.variables(t, map[string]string{"SECRET": "rotated"}, "REMOVE")
	if _, err := f.box.Prepare(ctx, call); err != nil {
		t.Fatal(err)
	}
	// Fail the config write after the new value's seal has been inserted.
	if _, err := f.db.ExecContext(ctx, `CREATE TRIGGER reject_variables BEFORE UPDATE OF variables ON instances
		BEGIN SELECT RAISE(ABORT, 'injected variable write failure'); END`); err != nil {
		t.Fatal(err)
	}
	if result, err := f.box.Execute(ctx, call); result != nil || err == nil || !strings.Contains(err.Error(), "injected variable write failure") {
		t.Fatalf("save returned %v, %v", result, err)
	}
	st := f.box.server.Store
	in, err := st.GetInstance(ctx, f.instance.ID)
	if err != nil || !maps.Equal(in.Variables, f.instance.Variables) {
		t.Fatalf("persisted instance = %+v, %v", in, err)
	}
	seals, err := st.SealedRecords(ctx, in.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !seals.Sealed(in.ID, in.Variables)["SECRET"] || seals.Sealed(in.ID, map[string]string{"SECRET": "rotated"})["SECRET"] {
		t.Fatal("failed save changed the seal records")
	}
}

func TestAgentToolRollbackKeepsVariablesWhenEnqueueFails(t *testing.T) {
	f := newToolTestFixture(t)
	ctx := t.Context()
	st, in := f.box.server.Store, f.instance
	image := "ghcr.io/acme/web@sha256:" + strings.Repeat("a", 64)
	target := &store.Deployment{
		ServiceID: in.ServiceID, EnvironmentID: in.EnvironmentID, InstanceID: in.ID,
		Trigger: "manual", Status: store.DepLive, Image: &image, Spec: in.Spec, ReqSpec: in.Spec,
		VarsRaw: map[string]string{"KEEP": "previous", "OLD_ONLY": "previous"},
	}
	if err := st.CreateDeployment(ctx, target); err != nil {
		t.Fatal(err)
	}
	call := testToolCall(t, "rollback_deployment", map[string]any{"deployment_id": target.ID})
	if _, err := f.box.Prepare(ctx, call); err != nil {
		t.Fatal(err)
	}
	in.NodeID = "node_gone"
	if err := st.UpdateInstanceConfig(ctx, in); err != nil {
		t.Fatal(err)
	}
	if got, err := f.box.Execute(ctx, call); got != nil || !errors.Is(err, deploy.ErrNodeUnavailable) {
		t.Fatalf("approved rollback to an unavailable node returned %v, %v", got, err)
	}
	current, err := st.GetInstance(ctx, in.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(current.Variables, in.Variables) {
		t.Errorf("variables after rejected rollback = %v, want %v", current.Variables, in.Variables)
	}
	deps, err := st.ListDeployments(ctx, in.ID, 2)
	if err != nil || len(deps) != 1 || deps[0].ID != target.ID {
		t.Errorf("deployments after rejected rollback = %v, %v", deps, err)
	}
}

func TestAgentToolReadFailures(t *testing.T) {
	for _, tc := range []struct{ tool, table string }{
		{"list_projects", "environments"},
		{"list_services", "instances"},
		{"get_logs", "deployments"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			f := newToolTestFixture(t)
			ctx := t.Context()
			args := map[string]any{}
			switch tc.tool {
			case "list_services":
				args["project_id"], args["environment_id"] = f.project.ID, f.instance.EnvironmentID
			case "get_logs":
				args["service_id"], args["environment_id"], args["kind"] = f.instance.ServiceID, f.instance.EnvironmentID, "build"
			}
			call := testToolCall(t, tc.tool, args)
			if _, err := f.box.Execute(ctx, call); err != nil {
				t.Fatalf("healthy read: %v", err)
			}
			if _, err := f.db.ExecContext(ctx, "ALTER TABLE "+tc.table+" RENAME TO unavailable"); err != nil {
				t.Fatal(err)
			}
			if got, err := f.box.Execute(ctx, call); got != nil || err == nil {
				t.Fatalf("failed lookup returned %v, %v", got, err)
			}
		})
	}
}
