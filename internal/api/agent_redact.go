package api

import (
	"context"
	"errors"
	"fmt"

	"github.com/turin-dev/aven/internal/agentchat"
	"github.com/turin-dev/aven/internal/redact"
	"github.com/turin-dev/aven/internal/store"
)

// agentRedactDeployments는 인스턴스마다 변수 값을 읽을 최근 배포 수다(list_deployments가 보여 주는 수와 같다).
const agentRedactDeployments = 20

// agentRedactor는 p가 볼 수 있는 프로젝트·환경의 비밀 값을 모은다. 볼 수 없는 곳의 값은 넣지 않는다: 가려졌는지로
// 남의 값을 추측해 확인할 수 있기 때문이다. 변수를 읽지 못하면 오류이고, 호출자는 모델에 아무것도 보내지 않는다.
// deploymentID는 도구가 읽은 배포다(최근 배포보다 오래된 것일 수 있다).
func (s *Server) agentRedactor(ctx context.Context, p *principal, modelKey, deploymentID string) (*redact.Redactor, error) {
	r := redact.New()
	// 서버 전체의 토큰은 추측해 확인할 수 없는 길이일 때만 넣는다.
	server := func(values ...string) {
		for _, v := range values {
			if len(v) >= 16 {
				r.AddSecret(v)
			}
		}
	}
	server(modelKey, s.APIToken, s.GitHubSecret, s.GitHubClientSecret)
	if s.Deploy != nil {
		server(s.Deploy.Cfg.GitHubToken)
	}
	skipped := func(what, id string) func(error) {
		return func(err error) { s.agentRedactSkipped(what, id, err) }
	}
	dests, err := s.Store.ReadableBackupDestinations(ctx, skipped("backup destination", ""))
	if err != nil {
		return nil, err
	}
	for _, d := range dests {
		server(d.SecretKey)
	}
	channels, err := s.Store.ReadableChannels(ctx, "", skipped("server notification channel", ""))
	if err != nil {
		return nil, err
	}
	for _, c := range channels {
		server(c.Config.Secret, c.Config.BotToken)
	}
	if cf, err := s.Store.CloudflareSettings(ctx); err == nil {
		server(cf.Token)
	} else {
		s.agentRedactSkipped("cloudflare token", "", err)
	}
	users := map[string]bool{}
	addUser := func(id string) {
		if id == "" || users[id] {
			return
		}
		users[id] = true
		c, err := s.Store.GetGitHubConnection(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return
		}
		if err != nil {
			s.agentRedactSkipped("github connection", id, err)
			return
		}
		for _, sealed := range []string{c.Token, c.RefreshToken} {
			if v, err := s.Store.Unseal(sealed); err == nil {
				r.AddSecret(v)
			}
		}
	}
	if p.User != nil {
		addUser(p.User.ID)
	}
	projects, err := s.Store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, project := range projects {
		level, err := s.projectLevel(ctx, p, project.ID, "")
		if err != nil {
			return nil, err
		}
		if level < lvViewer {
			continue
		}
		if uid, err := s.Store.ProjectGitHubUser(ctx, project.ID); err == nil {
			addUser(uid)
		}
		if err := s.addProjectSecrets(ctx, r, project.ID); err != nil {
			return nil, err
		}
		envs, err := s.Store.ListEnvironments(ctx, project.ID)
		if err != nil {
			return nil, err
		}
		for _, env := range envs {
			level, err := s.projectLevel(ctx, p, project.ID, env.ID)
			if err != nil {
				return nil, err
			}
			if level < lvViewer {
				continue
			}
			if err := s.addEnvironmentSecrets(ctx, r, env.ID, deploymentID); err != nil {
				return nil, err
			}
		}
	}
	return r, nil
}

// addProjectSecrets는 변수가 아닌 프로젝트 자격 증명을 넣는다. 복호화하지 못하는 값은 서버도 쓸 수 없어 출력에 나오지
// 않으므로, 하나가 깨졌다고 어시스턴트를 멈추지 않고 건너뛴다.
func (s *Server) addProjectSecrets(ctx context.Context, r *redact.Redactor, projectID string) error {
	regs, err := s.Store.ReadableRegistries(ctx, projectID, func(err error) { s.agentRedactSkipped("registry", projectID, err) })
	if err != nil {
		return err
	}
	for _, g := range regs {
		r.AddSecret(g.Password)
	}
	channels, err := s.Store.ReadableChannels(ctx, projectID, func(err error) { s.agentRedactSkipped("notification channel", projectID, err) })
	if err != nil {
		return err
	}
	for _, c := range channels {
		r.AddSecret(c.Config.URL)
		r.AddSecret(c.Config.Secret)
		r.AddSecret(c.Config.BotToken)
	}
	conns, err := s.Store.ListGitConnections(ctx, projectID)
	if err != nil {
		return err
	}
	for _, c := range conns {
		if v, err := s.Store.GitConnectionSecret(c); err == nil {
			r.AddSecret(v)
		} else {
			s.agentRedactSkipped("git connection", c.ID, err)
		}
	}
	services, err := s.Store.ListServices(ctx, projectID)
	if err != nil {
		return err
	}
	for _, svc := range services {
		key, err := s.Store.GetDeployKey(ctx, svc.ID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		var pem string
		if err == nil {
			pem, err = s.Store.DeployKeyPrivate(key)
		}
		if err != nil {
			s.agentRedactSkipped("deploy key", svc.ID, err)
			continue
		}
		r.AddSecret(pem)
	}
	return ctx.Err()
}

func (s *Server) addEnvironmentSecrets(ctx context.Context, r *redact.Redactor, envID, deploymentID string) error {
	shared, err := s.Store.GetSharedVars(ctx, envID)
	if err != nil {
		return err
	}
	instances, err := s.Store.ListInstancesByEnv(ctx, envID)
	if err != nil {
		return err
	}
	sharedOwner := store.SharedSealOwner(envID)
	owners := []string{sharedOwner}
	for _, in := range instances {
		owners = append(owners, in.ID)
	}
	seals, err := s.Store.SealedRecords(ctx, owners...)
	if err != nil {
		return err
	}
	// 봉인 기록이 있는 이름이면 이전 배포의 다른 값도 비밀로 본다.
	add := func(owner string, vars map[string]string) {
		for k, v := range vars {
			r.AddVariable(k, v, seals.HasKey(owner, k))
		}
	}
	add(sharedOwner, shared)
	for _, in := range instances {
		add(in.ID, in.Variables)
		// 추적 토큰은 컨테이너를 만들 때 넣으므로 배포의 변수 기록에는 없다.
		t, err := s.Store.GetTracingSetting(ctx, in.ID)
		if err == nil {
			r.AddSecret(t.Token)
		} else if !errors.Is(err, store.ErrNotFound) {
			s.agentRedactSkipped("tracing token", in.ID, err)
		}
	}
	deployed, err := s.Store.RecentDeploymentVariables(ctx, envID, agentRedactDeployments, deploymentID)
	if err != nil {
		return err
	}
	for _, d := range deployed {
		add(d.InstanceID, d.Raw)
		add(d.InstanceID, d.Env)
	}
	return nil
}

func (s *Server) agentRedactSkipped(what, id string, err error) {
	if s.Log != nil {
		s.Log.Warn("agent redaction could not read stored credentials", "kind", what, "id", id, "err", err)
	}
}

// redactor는 실행 중인 스레드의 범위로 비밀을 읽는다. 실행 중에 변수나 권한이 바뀔 수 있어 매번 새로 읽는다.
func (w *agentWork) redactor(ctx context.Context, call *agentchat.ToolCall) (*redact.Redactor, error) {
	p, err := agentCaller(ctx, w.server.Store, w.caller, w.thread.TokenID)
	if err != nil {
		// 이미 실행한 도구의 결과를 기록해야 한다. 다음 모델 요청은 Complete가 따로 거부한다.
		p = w.caller
	}
	deploymentID := ""
	if call != nil {
		args, _ := parseAgentArgs([]byte(call.Function.Arguments))
		deploymentID = args.DeploymentID
	}
	r, err := w.server.agentRedactor(ctx, p, w.model.APIKey, deploymentID)
	if err != nil {
		return nil, fmt.Errorf("read the secrets to redact: %w", err)
	}
	return r, nil
}

// redactModelError는 모델 제공자의 오류 글을 가린다. 제공자가 요청이나 API 키를 오류에 되풀이하기도 한다.
func redactModelError(modelKey, msg string) string {
	r := redact.New()
	r.AddSecret(modelKey)
	return r.Text(msg)
}
