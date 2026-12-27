package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/turin-dev/aven/internal/agentchat"
	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/metrics"
	"github.com/turin-dev/aven/internal/redact"
	"github.com/turin-dev/aven/internal/store"
)

func (s *Server) agentAccess(ctx context.Context, p *principal, projectID, environmentID string, required int) error {
	level, err := s.projectLevel(ctx, p, projectID, environmentID)
	if err != nil {
		return err
	}
	if level == lvNone {
		return errors.New("project not found or not accessible")
	}
	if level < required {
		return errors.New("permission denied: your role cannot do this in this project/environment")
	}
	return nil
}

type agentToolDefinition struct {
	spec    agentchat.Tool
	execute func(*Server, context.Context, *principal, string, json.RawMessage) (any, error)
	prepare func(*Server, context.Context, *principal, string, json.RawMessage) (string, error)
}

func agentSpec(name, desc, params string) agentchat.Tool {
	return agentchat.Tool{Type: "function", Function: agentchat.ToolFunction{Name: name, Description: desc, Parameters: json.RawMessage(params)}}
}

func agentRead(name, desc, params string) agentToolDefinition {
	return agentToolDefinition{spec: agentSpec(name, desc, params), execute: (*Server).readAgentTool}
}

func agentAction(name, desc, params string) agentToolDefinition {
	return agentToolDefinition{spec: agentSpec(name, desc, params), execute: (*Server).runAgentAction, prepare: (*Server).prepareAgentAction}
}

const svcEnvParams = `{"type":"object","properties":{"service_id":{"type":"string"},"environment_id":{"type":"string"}},"required":["service_id","environment_id"],"additionalProperties":false}`

var agentCatalog = []agentToolDefinition{
	agentRead("list_projects", "List projects visible to the current user, with their environments.", `{"type":"object","properties":{},"additionalProperties":false}`),
	agentRead("list_services", "List services in a project. With environment_id, also returns each service's status and current deployment in that environment.",
		`{"type":"object","properties":{"project_id":{"type":"string"},"environment_id":{"type":"string"}},"required":["project_id"],"additionalProperties":false}`),
	agentRead("list_deployments", "List the 20 most recent deployments of a service in an environment (status, trigger, commit, error).", svcEnvParams),
	agentRead("get_logs", "Read recent logs of a service in an environment. kind=runtime (default) reads the current (or given) deployment's container logs; kind=build reads build logs of the given or latest deployment.",
		`{"type":"object","properties":{"service_id":{"type":"string"},"environment_id":{"type":"string"},"deployment_id":{"type":"string"},"kind":{"type":"string","enum":["runtime","build"]},"lines":{"type":"integer","minimum":1,"maximum":200}},"required":["service_id","environment_id"],"additionalProperties":false}`),
	agentRead("get_metrics", "Read recent CPU, memory and network metrics of a service in an environment.",
		`{"type":"object","properties":{"service_id":{"type":"string"},"environment_id":{"type":"string"},"range":{"type":"string","enum":["1h","6h","24h","7d"]}},"required":["service_id","environment_id"],"additionalProperties":false}`),
	agentRead("list_variables", "List variable NAMES (never values) of a service in an environment.", svcEnvParams),
	agentAction("restart_service", "Restart the running containers of a service without rebuilding. Requires user confirmation.", svcEnvParams),
	agentAction("redeploy_service", "Start a new deployment of a service with its current configuration and variables. Requires user confirmation.", svcEnvParams),
	agentAction("set_variables", "Set and/or unset service variables (saved, applied on the next deploy). Requires user confirmation.",
		`{"type":"object","properties":{"service_id":{"type":"string"},"environment_id":{"type":"string"},"set":{"type":"object","additionalProperties":{"type":"string"}},"unset":{"type":"array","items":{"type":"string"}}},"required":["service_id","environment_id"],"additionalProperties":false}`),
	agentAction("rollback_deployment", "Roll a service back to a previous successful deployment (its image and variables). Requires user confirmation.",
		`{"type":"object","properties":{"deployment_id":{"type":"string"}},"required":["deployment_id"],"additionalProperties":false}`),
}

type agentToolbox struct {
	server *Server
	user   *principal
}

func lookupAgentTool(name string) *agentToolDefinition {
	for i := range agentCatalog {
		if agentCatalog[i].spec.Function.Name == name {
			return &agentCatalog[i]
		}
	}
	return nil
}

func (t agentToolbox) NeedsApproval(name string) bool {
	tool := lookupAgentTool(name)
	return tool != nil && tool.prepare != nil
}

func (t agentToolbox) Prepare(ctx context.Context, c agentchat.ToolCall) (string, error) {
	tool := lookupAgentTool(c.Function.Name)
	if tool == nil {
		return "", fmt.Errorf("unknown tool %q", c.Function.Name)
	}
	if tool.prepare == nil {
		return "", fmt.Errorf("tool %q does not require approval", c.Function.Name)
	}
	p, err := agentCaller(ctx, t.server.Store, t.user, agentTokenID(t.user))
	if err != nil {
		return "", err
	}
	return tool.prepare(t.server, ctx, p, c.Function.Name, json.RawMessage(c.Function.Arguments))
}

func (t agentToolbox) Execute(ctx context.Context, c agentchat.ToolCall) (any, error) {
	tool := lookupAgentTool(c.Function.Name)
	if tool == nil {
		return nil, fmt.Errorf("unknown tool %q", c.Function.Name)
	}
	p, err := agentCaller(ctx, t.server.Store, t.user, agentTokenID(t.user))
	if err != nil {
		return nil, err
	}
	return tool.execute(t.server, ctx, p, c.Function.Name, json.RawMessage(c.Function.Arguments))
}

type agentArgs struct {
	ProjectID     string            `json:"project_id"`
	EnvironmentID string            `json:"environment_id"`
	ServiceID     string            `json:"service_id"`
	DeploymentID  string            `json:"deployment_id"`
	Kind          string            `json:"kind"`
	Lines         int               `json:"lines"`
	Range         string            `json:"range"`
	Set           map[string]string `json:"set"`
	Unset         []string          `json:"unset"`
}

func parseAgentArgs(raw json.RawMessage) (agentArgs, error) {
	var args agentArgs
	if len(raw) == 0 || string(raw) == "null" {
		return args, nil
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, errors.New("invalid tool arguments (expected a JSON object)")
	}
	return args, nil
}

// readAgentTool은 읽기 전용 도구다(viewer 이상).
func (s *Server) readAgentTool(ctx context.Context, p *principal, name string, raw json.RawMessage) (any, error) {
	args, err := parseAgentArgs(raw)
	if err != nil {
		return nil, err
	}
	switch name {
	case "list_projects":
		projects, err := s.Store.ListProjects(ctx)
		if err != nil {
			return nil, err
		}
		type envItem struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		type item struct {
			ID           string    `json:"id"`
			Name         string    `json:"name"`
			Description  string    `json:"description,omitempty"`
			Environments []envItem `json:"environments"`
		}
		out := []item{}
		for _, project := range projects {
			level, err := s.projectLevel(ctx, p, project.ID, "")
			if err != nil {
				return nil, err
			}
			if level < lvViewer {
				continue
			}
			v := item{ID: project.ID, Name: project.Name, Description: project.Description, Environments: []envItem{}}
			envs, err := s.Store.ListEnvironments(ctx, project.ID)
			if err != nil {
				return nil, err
			}
			for _, env := range envs {
				level, err := s.projectLevel(ctx, p, project.ID, env.ID)
				if err != nil {
					return nil, err
				}
				if level >= lvViewer {
					v.Environments = append(v.Environments, envItem{env.ID, env.Name})
				}
			}
			out = append(out, v)
		}
		return out, nil
	case "list_services":
		if args.ProjectID == "" {
			return nil, errors.New("project_id is required")
		}
		if err := s.agentAccess(ctx, p, args.ProjectID, args.EnvironmentID, lvViewer); err != nil {
			return nil, err
		}
		if args.EnvironmentID != "" {
			env, err := s.Store.GetEnvironment(ctx, args.EnvironmentID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
			if env == nil || env.ProjectID != args.ProjectID {
				return nil, errors.New("environment not found in project")
			}
		}
		services, err := s.Store.ListServices(ctx, args.ProjectID)
		if err != nil {
			return nil, err
		}
		type item struct {
			ID                  string `json:"id"`
			Name                string `json:"name"`
			SourceType          string `json:"source_type"`
			Status              string `json:"status,omitempty"`
			CurrentDeploymentID string `json:"current_deployment_id,omitempty"`
		}
		out := make([]item, 0, len(services))
		for _, service := range services {
			v := item{ID: service.ID, Name: service.Name, SourceType: service.SourceType}
			if args.EnvironmentID != "" {
				if instance, err := s.Store.GetInstanceFor(ctx, service.ID, args.EnvironmentID); err == nil {
					v.Status, v.CurrentDeploymentID = instance.Status, valueString(instance.CurrentDeploymentID)
				} else if !errors.Is(err, store.ErrNotFound) {
					return nil, err
				}
			}
			out = append(out, v)
		}
		return out, nil
	case "list_deployments", "get_logs", "get_metrics", "list_variables":
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
	t, err := s.agentInstance(ctx, p, args.ServiceID, args.EnvironmentID, lvViewer)
	if err != nil {
		return nil, err
	}
	switch name {
	case "list_deployments":
		deps, err := s.Store.ListDeployments(ctx, t.instance.ID, 20)
		if err != nil {
			return nil, err
		}
		type item struct {
			ID            string             `json:"id"`
			Status        store.DeployStatus `json:"status"`
			Trigger       string             `json:"trigger"`
			CreatedAt     string             `json:"created_at"`
			Current       bool               `json:"current,omitempty"`
			CommitSHA     *string            `json:"commit_sha,omitempty"`
			CommitMessage *string            `json:"commit_message,omitempty"`
			Error         *string            `json:"error,omitempty"`
		}
		out := make([]item, 0, len(deps))
		for _, dep := range deps {
			out = append(out, item{dep.ID, dep.Status, dep.Trigger, dep.CreatedAt.UTC().Format(agentTimeFmt),
				dep.ID == valueString(t.instance.CurrentDeploymentID), dep.CommitSHA, dep.CommitMessage, dep.Error})
		}
		return out, nil
	case "list_variables":
		return map[string]any{"service": t.svc.Name, "environment": t.env.Name, "names": sortedAgentKeys(t.instance.Variables)}, nil
	case "get_metrics":
		rangeName := args.Range
		if rangeName == "" {
			rangeName = "1h"
		}
		if _, _, ok := metrics.RangeStep(rangeName); !ok {
			return nil, errors.New("range must be 1h, 6h, 24h or 7d")
		}
		points, step, replicas, err := metrics.Query(ctx, s.Store, t.instance.ID, rangeName)
		if err != nil {
			return nil, err
		}
		// 7d 같은 긴 범위는 점이 많으니 최근 60개만 보낸다.
		if len(points) > 60 {
			points = points[len(points)-60:]
		}
		return map[string]any{"service": t.svc.Name, "environment": t.env.Name, "points": points, "step_s": step, "replicas": replicas}, nil
	}
	// get_logs
	limit := args.Lines
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	var dep *store.Deployment
	switch {
	case args.DeploymentID != "":
		dep, err = s.Store.GetDeployment(ctx, args.DeploymentID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if dep == nil || dep.ServiceID != t.svc.ID || dep.EnvironmentID != t.env.ID {
			return nil, errors.New("deployment not found for this service and environment")
		}
	case args.Kind == "build":
		deps, err := s.Store.ListDeployments(ctx, t.instance.ID, 1)
		if err != nil {
			return nil, err
		}
		if len(deps) == 0 {
			return map[string]any{"deployment_id": "", "lines": []string{}}, nil
		}
		dep = deps[0]
	case t.instance.CurrentDeploymentID != nil:
		dep, err = s.Store.GetDeployment(ctx, *t.instance.CurrentDeploymentID)
		if err != nil {
			return nil, err
		}
	default:
		return map[string]any{"deployment_id": "", "lines": []string{}, "note": "no deployment is running"}, nil
	}
	if s.Deploy == nil {
		return nil, errors.New("deployment manager is unavailable")
	}
	if args.Kind == "build" {
		if s.Deploy.Logs == nil {
			return nil, errors.New("build logs are unavailable")
		}
		lines, _, cancel := s.Deploy.Logs.Subscribe(dep.ID)
		cancel()
		if len(lines) > limit {
			lines = lines[len(lines)-limit:]
		}
		if lines == nil {
			lines = []string{}
		}
		return map[string]any{"deployment_id": dep.ID, "status": dep.Status, "lines": lines}, nil
	}
	logs := []deploy.LogEntry{}
	err = s.Deploy.StreamDeployLogs(ctx, dep, limit, false, func(entry deploy.LogEntry) { logs = append(logs, entry) })
	if err != nil {
		return nil, err
	}
	return map[string]any{"deployment_id": dep.ID, "status": dep.Status, "logs": logs}, nil
}

// prepareAgentAction은 확인을 묻기 전에 인자와 권한(member 이상)을 검사하고, 확인 창에 보일 설명을 만든다.
func (s *Server) prepareAgentAction(ctx context.Context, p *principal, name string, raw json.RawMessage) (string, error) {
	args, err := parseAgentArgs(raw)
	if err != nil {
		return "", err
	}
	if name == "rollback_deployment" {
		t, dep, err := s.agentRollbackTarget(ctx, p, args.DeploymentID)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s (%s) 서비스를 %s 배포로 롤백합니다. 그 배포의 변수도 복원됩니다.", t.svc.Name, t.env.Name, dep.ID), nil
	}
	t, err := s.agentInstance(ctx, p, args.ServiceID, args.EnvironmentID, lvMember)
	if err != nil {
		return "", err
	}
	switch name {
	case "restart_service":
		return fmt.Sprintf("%s (%s) 서비스의 컨테이너를 재시작합니다.", t.svc.Name, t.env.Name), nil
	case "redeploy_service":
		if err := sourceErr(t.svc, t.instance); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s (%s) 서비스를 현재 설정으로 다시 배포합니다.", t.svc.Name, t.env.Name), nil
	case "set_variables":
		if len(args.Set) == 0 && len(args.Unset) == 0 {
			return "", errors.New("set or unset at least one variable")
		}
		if _, _, err := nextAgentVars(ctx, s.Deploy, t.instance, args); err != nil {
			return "", err
		}
		var parts []string
		if len(args.Set) > 0 {
			parts = append(parts, "설정: "+strings.Join(sortedAgentKeys(args.Set), ", "))
		}
		if len(args.Unset) > 0 {
			parts = append(parts, "삭제: "+strings.Join(args.Unset, ", "))
		}
		return fmt.Sprintf("%s (%s) 서비스의 변수를 바꿉니다 (%s). 다음 배포부터 적용됩니다.", t.svc.Name, t.env.Name, strings.Join(parts, " / ")), nil
	}
	return "", fmt.Errorf("unknown action %q", name)
}

func nextAgentVars(ctx context.Context, resolver *deploy.Manager, instance *store.Instance, args agentArgs) (map[string]string, []string, error) {
	if resolver == nil {
		return nil, nil, errors.New("deployment manager is unavailable")
	}
	// 모델이 본 가린 글자가 진짜 비밀을 덮어쓰지 않게 한다.
	for _, key := range sortedAgentKeys(args.Set) {
		if redact.Contains(args.Set[key]) {
			return nil, nil, fmt.Errorf("the value for %s is a redaction placeholder, not the real secret; ask the user to set it on the service's variables page", key)
		}
	}
	sealed, err := resolver.Store.SealedKeys(ctx, instance.ID, instance.Variables)
	if err != nil {
		return nil, nil, err
	}
	next := copyMap(instance.Variables)
	for key, value := range args.Set {
		next[key] = value
	}
	for _, key := range args.Unset {
		delete(next, key)
	}
	// 봉인된 변수를 가린 값 그대로 다시 쓰면 원래 값을 유지한다. 지운 키는 정말 지운다.
	keepSealed(instance.Variables, next, sealed, false)
	if err := validateVars(next); err != nil {
		return nil, nil, err
	}
	if _, err := resolver.Resolve(ctx, instance, &deploy.Override{InstanceID: instance.ID, Vars: next, Spec: &instance.Spec}); err != nil {
		return nil, nil, err
	}
	return next, resealKeys(sealed, nil), nil
}

func saveAgentVariables(ctx context.Context, st *store.Store, cfg deploy.Config, instanceID string, args agentArgs) error {
	return st.Tx(ctx, func(tx *store.Store) error {
		// Another approved call may have changed the vars, their seals, or the rest of the spec.
		in, err := tx.GetInstance(ctx, instanceID)
		if err != nil {
			return err
		}
		resolver := &deploy.Manager{Store: tx, Cfg: cfg}
		next, sealed, err := nextAgentVars(ctx, resolver, in, args)
		if err != nil {
			return err
		}
		if err := tx.SealVariables(ctx, in.ID, next, sealed); err != nil {
			return err
		}
		in.Variables = next
		return tx.UpdateInstanceConfig(ctx, in)
	})
}

// runAgentAction은 사용자가 확인한 작업을 실행한다. 확인 사이에 권한이 바뀌었을 수 있으니 다시 검사한다.
func (s *Server) runAgentAction(ctx context.Context, p *principal, name string, raw json.RawMessage) (any, error) {
	if _, err := s.prepareAgentAction(ctx, p, name, raw); err != nil {
		return nil, err
	}
	if s.Deploy == nil {
		return nil, errors.New("deployment manager is unavailable")
	}
	args, _ := parseAgentArgs(raw)
	if name == "rollback_deployment" {
		_, dep, err := s.agentRollbackTarget(ctx, p, args.DeploymentID)
		if err != nil {
			return nil, err
		}
		lt, err := s.Deploy.Load(ctx, dep.InstanceID)
		if err != nil {
			return nil, err
		}
		rollback, err := s.Deploy.EnqueueRollback(ctx, lt.Instance, dep)
		if err != nil {
			return nil, err
		}
		s.agentEvent(ctx, lt.Project.ID, lt.Env.ID, lt.Service.ID, "deploy.rollback", fmt.Sprintf("%s (%s): Aven Agent로 %s 배포로 롤백합니다 (변수 복원)", lt.Service.Name, lt.Env.Name, dep.ID))
		return map[string]string{"status": "queued", "deployment_id": rollback.ID}, nil
	}
	t, err := s.agentInstance(ctx, p, args.ServiceID, args.EnvironmentID, lvMember)
	if err != nil {
		return nil, err
	}
	switch name {
	case "restart_service":
		if err := s.Deploy.SuspendedErr(ctx, t.instance); err != nil {
			return nil, err
		}
		if err := s.Deploy.Restart(ctx, t.instance); err != nil {
			return nil, err
		}
		s.agentEvent(ctx, t.project.ID, t.env.ID, t.svc.ID, "service.restarted", fmt.Sprintf("%s (%s): Aven Agent로 재시작했습니다", t.svc.Name, t.env.Name))
		return map[string]string{"status": "restarted"}, nil
	case "redeploy_service":
		dep, err := s.Deploy.Enqueue(ctx, t.instance, deploy.EnqueueOpts{Trigger: s.deployTrigger(ctx, t.instance)})
		if err != nil {
			return nil, err
		}
		s.agentEvent(ctx, t.project.ID, t.env.ID, t.svc.ID, "deploy.requested", fmt.Sprintf("%s (%s): Aven Agent로 %s 배포를 요청했습니다 (%s)", t.svc.Name, t.env.Name, dep.ID, dep.Trigger))
		return map[string]string{"status": "queued", "deployment_id": dep.ID}, nil
	case "set_variables":
		if err := saveAgentVariables(ctx, s.Store, s.Deploy.Cfg, t.instance.ID, args); err != nil {
			return nil, err
		}
		s.agentEvent(ctx, t.project.ID, t.env.ID, t.svc.ID, "variables.updated", fmt.Sprintf("%s (%s): Aven Agent로 변수를 변경했습니다", t.svc.Name, t.env.Name))
		unset := args.Unset
		if unset == nil {
			unset = []string{}
		}
		return map[string]any{"status": "updated", "set": sortedAgentKeys(args.Set), "unset": unset, "note": "saved; redeploy the service to apply"}, nil
	}
	return nil, fmt.Errorf("unknown action %q", name)
}

type agentTarget struct {
	svc      *store.Service
	env      *store.Environment
	instance *store.Instance
	project  *store.Project
}

func (s *Server) agentInstance(ctx context.Context, p *principal, serviceID, environmentID string, level int) (*agentTarget, error) {
	if serviceID == "" || environmentID == "" {
		return nil, errors.New("service_id and environment_id are required")
	}
	svc, err := s.Store.GetService(ctx, serviceID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if svc == nil {
		return nil, errors.New("service not found")
	}
	projectLevel, err := s.projectLevel(ctx, p, svc.ProjectID, "")
	if err != nil {
		return nil, err
	}
	if projectLevel < lvViewer {
		return nil, errors.New("service not found")
	}
	env, err := s.Store.GetEnvironment(ctx, environmentID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if env == nil || env.ProjectID != svc.ProjectID {
		return nil, errors.New("environment not found in the service's project")
	}
	if err := s.agentAccess(ctx, p, svc.ProjectID, env.ID, level); err != nil {
		return nil, err
	}
	instance, err := s.Store.GetInstanceFor(ctx, svc.ID, env.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if instance == nil {
		return nil, errors.New("service is not deployed in this environment")
	}
	project, err := s.Store.GetProject(ctx, svc.ProjectID)
	if err != nil {
		return nil, err
	}
	return &agentTarget{svc, env, instance, project}, nil
}

func (s *Server) agentRollbackTarget(ctx context.Context, p *principal, deploymentID string) (*agentTarget, *store.Deployment, error) {
	if deploymentID == "" {
		return nil, nil, errors.New("deployment_id is required")
	}
	dep, err := s.Store.GetDeployment(ctx, deploymentID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, nil, err
	}
	if dep == nil {
		return nil, nil, errors.New("deployment not found")
	}
	t, err := s.agentInstance(ctx, p, dep.ServiceID, dep.EnvironmentID, lvMember)
	if err != nil {
		return nil, nil, err
	}
	if dep.Image == nil || !dep.Status.Succeeded() {
		return nil, nil, errors.New("only deployments that went live can be rolled back to")
	}
	return t, dep, nil
}

func (s *Server) agentEvent(ctx context.Context, projectID, envID, serviceID, kind, message string) {
	if s.Events != nil {
		s.Events.Emit(ctx, projectID, &envID, &serviceID, kind, message)
	}
}

func valueString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func sortedAgentKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
