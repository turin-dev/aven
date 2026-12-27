package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"sort"
	"strings"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/watch"
)

// GitLab·Gitea·Forgejo 웹훅(POST /api/webhooks/git/{연결 ID}). 연결의 비밀로 확인한 요청만 처리한다.

// 연결에 남기는 마지막 요청의 처리 결과(git_connections.last_delivery).
const (
	deliveryDeployed    = "deployed"
	deliverySkipped     = "skipped"  // watch paths에 맞지 않음
	deliveryNoMatch     = "no_match" // 저장소·브랜치가 맞는 자동 배포 서비스가 없음
	deliveryBlocked     = "blocked"  // 정책, 정지, 노드 때문에 하나도 배포하지 못함
	deliveryDuplicate   = "duplicate"
	deliveryIgnored     = "ignored" // 태그, 브랜치 삭제, 다루지 않는 이벤트
	deliveryTest        = "test"
	deliveryCI          = "ci"
	deliveryMaintenance = "maintenance"
	deliveryBadSecret   = "invalid_signature"
	deliveryInvalid     = "invalid_payload"
)

// verifyForge는 요청이 연결의 비밀을 아는 쪽에서 왔는지 상수 시간 비교로 확인한다.
// GitLab은 비밀을 X-Gitlab-Token에 그대로 보내고, Gitea와 Forgejo는 본문의 HMAC-SHA256을 보낸다.
func verifyForge(provider, secret string, h http.Header, body []byte) bool {
	if secret == "" {
		return false
	}
	if provider == store.GitProviderGitLab {
		return ctEqual(h.Get("X-Gitlab-Token"), secret)
	}
	for _, name := range []string{"X-Forgejo-Signature", "X-Gitea-Signature"} {
		if sig := h.Get(name); sig != "" {
			return VerifySignature(secret, body, "sha256="+sig)
		}
	}
	return VerifySignature(secret, body, h.Get("X-Hub-Signature-256"))
}

type forgeCommitInfo struct {
	ID      string `json:"id"`
	Message string `json:"message"`
	Author  struct {
		Name string `json:"name"`
	} `json:"author"`
	Added    []string `json:"added"`
	Removed  []string `json:"removed"`
	Modified []string `json:"modified"`
}

// forgeEvent는 세 제공자의 push와 CI payload에서 쓰는 필드를 모은 것이다.
type forgeEvent struct {
	ObjectKind string            `json:"object_kind"` // GitLab
	Ref        string            `json:"ref"`
	Before     string            `json:"before"`
	After      string            `json:"after"`
	Commits    []forgeCommitInfo `json:"commits"`
	HeadCommit *forgeCommitInfo  `json:"head_commit"`
	// 제공자는 큰 push의 commits를 잘라 보낸다(GitLab 20개, Gitea는 설정값). 전체 수와 다르면 변경 파일을 모르는 것이다.
	TotalGitLab *int `json:"total_commits_count"`
	TotalGitea  *int `json:"total_commits"`
	Project     struct {
		Path   string `json:"path_with_namespace"`
		SSHURL string `json:"git_ssh_url"`
	} `json:"project"`
	Repository struct {
		FullName string `json:"full_name"`
		SSHURL   string `json:"ssh_url"`
	} `json:"repository"`
	// push한 사용자: GitLab은 user_username, Gitea와 Forgejo는 sender다.
	UserName string `json:"user_username"`
	Sender   struct {
		Login string `json:"login"`
	} `json:"sender"`
	Pipeline struct {
		ID     int64  `json:"id"`
		SHA    string `json:"sha"`
		Status string `json:"status"`
	} `json:"object_attributes"`
	Action   string `json:"action"`
	Workflow struct {
		Name string `json:"name"`
	} `json:"workflow"`
	WorkflowRun *struct {
		ID         int64   `json:"id"`
		Path       string  `json:"path"`
		HeadSHA    string  `json:"head_sha"`
		RunAttempt int     `json:"run_attempt"`
		Conclusion *string `json:"conclusion"`
	} `json:"workflow_run"`
}

// kind는 처리할 이벤트 종류다: push | ci | ""(무시).
func (ev *forgeEvent) kind(provider string, h http.Header) string {
	name := ev.ObjectKind
	if provider != store.GitProviderGitLab {
		if name = h.Get("X-Forgejo-Event"); name == "" {
			name = h.Get("X-Gitea-Event")
		}
	}
	switch {
	case name == "push":
		return "push"
	case provider == store.GitProviderGitLab && name == "pipeline", provider == store.GitProviderGitea && name == "workflow_run":
		return "ci"
	}
	return ""
}

func (ev *forgeEvent) repoKeys(c *store.GitConnection) map[string]bool {
	if c.Provider == store.GitProviderGitLab {
		return forgeRepoKeys(c, ev.Project.Path, ev.Project.SSHURL)
	}
	return forgeRepoKeys(c, ev.Repository.FullName, ev.Repository.SSHURL)
}

// changedFiles는 push가 바꾼 파일이다. commits가 없거나 잘렸거나 파일 정보가 없으면 nil(모름)이고,
// 모르면 watch paths로 건너뛰지 않고 배포한다(바뀐 서비스를 놓치지 않게).
func (ev *forgeEvent) changedFiles() []string {
	total := ev.TotalGitLab
	if total == nil {
		total = ev.TotalGitea
	}
	if total == nil || *total != len(ev.Commits) {
		return nil
	}
	set := map[string]bool{}
	for _, c := range ev.Commits {
		for _, l := range [][]string{c.Added, c.Removed, c.Modified} {
			for _, f := range l {
				set[f] = true
			}
		}
	}
	var out []string
	for f := range set {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

// requester는 push한 사용자의 표시다("GitLab @kim").
func (ev *forgeEvent) requester(provider string) string {
	login := ev.Sender.Login
	if provider == store.GitProviderGitLab {
		login = ev.UserName
	}
	if login == "" {
		return gitProviderNames[provider]
	}
	return gitProviderNames[provider] + " @" + login
}

// commit은 push가 가리키는 커밋이다. 메시지와 작성자는 payload에 있을 때만 채운다(clone할 때 다시 채운다).
func (ev *forgeEvent) commit() *nodeCommit {
	c := &nodeCommit{SHA: ev.After}
	all := ev.Commits
	if ev.HeadCommit != nil {
		all = append([]forgeCommitInfo{*ev.HeadCommit}, all...)
	}
	for _, x := range all {
		if x.ID == ev.After {
			c.Message, c.Author = firstLine(x.Message), x.Author.Name
			break
		}
	}
	return c
}

// forgeDeliveryKey는 같은 전달을 알아보는 key다. Gitea와 Forgejo는 전달 ID 헤더가 서명에 들어 있지 않으므로 서명된 본문만 쓴다
// (가로챈 요청을 헤더만 바꿔 다시 보내지 못한다). GitLab은 재시도에도 같은 전달 ID를 본문과 함께 쓴다.
func forgeDeliveryKey(provider string, h http.Header, body []byte) string {
	id := ""
	if provider == store.GitProviderGitLab {
		if id = h.Get("Idempotency-Key"); id == "" {
			id = h.Get("X-Gitlab-Event-UUID")
		}
	}
	sum := sha256.New()
	io.WriteString(sum, id+"\x00")
	sum.Write(body)
	return hex.EncodeToString(sum.Sum(nil))
}

func (s *Server) gitForgeWebhook(w http.ResponseWriter, r *http.Request) {
	c, err := s.Store.GetGitConnection(r.Context(), r.PathValue("cid"))
	if err != nil {
		s.storeErr(w, err)
		return
	}
	secret, err := s.Store.GitConnectionSecret(c)
	if err != nil || secret == "" {
		s.Log.Error("git webhook secret", "connection", c.ID, "err", err)
		writeErr(w, 500, "internal error")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBody+1))
	if err != nil {
		writeErr(w, 400, "read body")
		return
	}
	if len(body) > maxWebhookBody {
		writeErr(w, http.StatusRequestEntityTooLarge, "payload too large")
		return
	}
	// 제공자는 몇 초 뒤 연결을 끊는다. 배포 등록이 중간에 끊기지 않도록 요청 취소와 분리한다.
	ctx := context.WithoutCancel(r.Context())
	if !verifyForge(c.Provider, secret, r.Header, body) {
		key := c.ID + " " + limitKey(s.clientIP(r))
		if wait := s.lim().hookIP.wait(key); wait > 0 {
			tooMany(w, wait, "잘못된 웹훅 요청이 너무 많습니다")
			return
		}
		s.lim().hookIP.fail(key)
		s.Log.Warn("git webhook rejected: invalid signature", "connection", c.ID, "provider", c.Provider)
		s.noteDelivery(ctx, c, deliveryBadSecret)
		writeErr(w, 401, "invalid signature")
		return
	}
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct == "application/x-www-form-urlencoded" {
		s.noteDelivery(ctx, c, deliveryInvalid)
		writeErr(w, http.StatusUnsupportedMediaType, "set the webhook content type to application/json")
		return
	}
	var ev forgeEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		s.noteDelivery(ctx, c, deliveryInvalid)
		writeErr(w, 400, "invalid json")
		return
	}
	kind := ev.kind(c.Provider, r.Header)
	if kind == "" {
		s.noteDelivery(ctx, c, deliveryIgnored)
		writeJSON(w, 202, map[string]any{"ignored": "event"})
		return
	}
	if m := s.maintenance(ctx); m.Enabled && m.PauseWebhooks {
		// CI 결과는 기록만 한다: 놓치면 점검 뒤에 실패한 커밋을 배포하거나 끝없이 기다린다.
		if kind == "ci" {
			if _, err := s.saveForgeCI(ctx, c, &ev); err != nil {
				s.storeErr(w, err)
				return
			}
		}
		// 중복 기록을 남기지 않으므로 점검이 끝난 뒤 제공자에서 다시 보내면 배포된다.
		s.Log.Info("git webhook skipped: maintenance", "connection", c.ID)
		s.noteDelivery(ctx, c, deliveryMaintenance)
		writeJSON(w, 202, map[string]any{"skipped": "maintenance"})
		return
	}
	if kind == "ci" {
		s.gitForgeCI(ctx, w, c, &ev)
		return
	}
	s.gitForgePush(ctx, w, c, &ev, forgeDeliveryKey(c.Provider, r.Header, body))
}

func (s *Server) noteDelivery(ctx context.Context, c *store.GitConnection, result string) {
	if err := s.Store.SetGitConnectionDelivery(ctx, c.ID, result); err != nil {
		s.Log.Warn("git webhook", "connection", c.ID, "err", err)
	}
}

type blockedDeploy struct {
	ServiceID     string `json:"service_id"`
	EnvironmentID string `json:"environment_id"`
	Reason        string `json:"reason"` // source_policy | suspended(정지, 배포 차단) | node_unavailable | resource_limit | error
}

func blockReason(err error) string {
	switch {
	case errors.Is(err, store.ErrDeploymentSourceRestricted):
		return "source_policy"
	case errors.Is(err, deploy.ErrProjectSuspended):
		return "suspended"
	case errors.Is(err, deploy.ErrNodeUnavailable):
		return "node_unavailable"
	case errors.Is(err, store.ErrResourceLimit):
		return "resource_limit"
	}
	return "error"
}

// gitForgePush는 push된 브랜치를 쓰는 연결 프로젝트의 auto_deploy 인스턴스를 정확히 그 커밋으로 배포한다.
func (s *Server) gitForgePush(ctx context.Context, w http.ResponseWriter, c *store.GitConnection, ev *forgeEvent, key string) {
	reply := func(result string, v map[string]any) {
		s.noteDelivery(ctx, c, result)
		v["result"] = result
		writeJSON(w, 202, v)
	}
	none := map[string]any{"deployments": []deployResult{}}
	branch, isBranch := strings.CutPrefix(ev.Ref, "refs/heads/")
	if !isBranch || (ev.After != "" && strings.Trim(ev.After, "0") == "") { // 태그, 브랜치 삭제
		reply(deliveryIgnored, none)
		return
	}
	if !deploy.ValidCommitPin(ev.After) {
		// 커밋을 모르면 브랜치 HEAD를 대신 배포하지 않는다.
		s.noteDelivery(ctx, c, deliveryInvalid)
		writeErr(w, 400, "push payload has no full commit SHA")
		return
	}
	if ev.Before == ev.After { // Gitea·Forgejo의 "Test delivery"
		reply(deliveryTest, none)
		return
	}
	insts, err := s.projectPushTargets(ctx, c, branch, ev.repoKeys(c))
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if len(insts) == 0 {
		reply(deliveryNoMatch, none)
		return
	}
	changed := ev.changedFiles()
	out, blocked, skipped, duplicates := []deployResult{}, []blockedDeploy{}, 0, 0
	for _, in := range insts {
		// 인스턴스마다 따로 기록한다. 일부만 배포됐으면 원인을 고친 뒤 같은 전달을 다시 보내 나머지만 배포할 수 있다.
		claim := key + ":" + in.ID
		if first, err := s.Store.ClaimGitDelivery(ctx, c.ID, claim); err != nil {
			s.storeErr(w, err)
			return
		} else if !first {
			duplicates++
			continue
		}
		o := deploy.EnqueueOpts{Trigger: c.Provider, ChangedFiles: changed, Commit: ev.commit(), RequestedBy: ev.requester(c.Provider)}
		switch {
		case changed != nil && !watch.Match(in.WatchPaths, changed):
			o.Status = store.DepSkipped
		case in.WaitForCI && c.Provider == store.GitProviderForgejo:
			// CI 결과를 받을 방법이 없다. 확인하지 않은 커밋을 배포하거나 끝없이 기다리지 않고 이유를 남긴다.
			o.Status, o.Error = store.DepSkipped, "Forgejo 연결은 CI 대기를 지원하지 않습니다. CI 대기를 끄거나 CI에서 배포 웹훅을 부르세요"
		case in.WaitForCI:
			o.Status = store.DepWaiting
		}
		d, err := s.Deploy.Enqueue(ctx, in, o)
		if err != nil {
			s.Log.Warn("git push deploy", "connection", c.ID, "instance", in.ID, "err", err)
			blocked = append(blocked, blockedDeploy{ServiceID: in.ServiceID, EnvironmentID: in.EnvironmentID, Reason: blockReason(err)})
			if err := s.Store.ReleaseGitDelivery(ctx, c.ID, claim); err != nil {
				s.Log.Warn("git webhook", "connection", c.ID, "err", err)
			}
			continue
		}
		if d.Status == store.DepSkipped {
			skipped++
		}
		out = append(out, deployResult{ID: d.ID, Status: d.Status})
	}
	result := deliveryDeployed
	switch {
	case duplicates == len(insts):
		result = deliveryDuplicate
	case len(out) == skipped && len(blocked) > 0:
		result = deliveryBlocked
	case len(out) == skipped:
		result = deliverySkipped
	}
	v := map[string]any{"deployments": out}
	if len(blocked) > 0 {
		v["blocked"] = blocked
	}
	reply(result, v)
}

// projectPushTargets는 연결의 프로젝트에서 저장소와 브랜치가 맞는 자동 배포 인스턴스다.
// 중지한 서비스, 미리보기 환경(GitHub PR 이벤트로 배포한다), self 서비스는 뺀다.
func (s *Server) projectPushTargets(ctx context.Context, c *store.GitConnection, branch string, repos map[string]bool) ([]*store.Instance, error) {
	envs, err := s.Store.ListEnvironments(ctx, c.ProjectID)
	if err != nil {
		return nil, err
	}
	var out []*store.Instance
	for _, env := range envs {
		if env.Kind == store.EnvPreview {
			continue
		}
		insts, err := s.Store.ListInstancesByEnv(ctx, env.ID)
		if err != nil {
			return nil, err
		}
		for _, in := range insts {
			if in.AutoDeploy && in.Status != store.InstOffline && in.Branch == branch && in.RepoURL != nil && repos[forgeRepoKey(*in.RepoURL)] {
				out = append(out, in)
			}
		}
	}
	return s.githubDeployTargets(out), nil
}

// gitlabConclusion은 끝난 GitLab pipeline 상태를 CI 결론(deploy.CIOutcome)으로 바꾼다. 아직 끝나지 않았으면 ""이다.
func gitlabConclusion(status string) string {
	switch status {
	case "success", "skipped":
		return status
	case "failed":
		return "failure"
	case "canceled":
		return "cancelled"
	}
	return ""
}

// ciRun은 이벤트가 알려 준 pipeline이나 workflow run이다. ID나 커밋을 모르면 nil.
func (ev *forgeEvent) ciRun(provider string) *store.CIRun {
	var r *store.CIRun
	if provider == store.GitProviderGitLab {
		p := ev.Pipeline
		r = &store.CIRun{Kind: store.CIPipeline, RunID: p.ID, SHA: p.SHA, Name: fmt.Sprintf("pipeline #%d", p.ID), Status: p.Status}
		if r.Conclusion = gitlabConclusion(p.Status); r.Conclusion != "" {
			r.Status = "completed"
		}
	} else if x := ev.WorkflowRun; x != nil {
		r = &store.CIRun{Kind: store.CIWorkflowRun, RunID: x.ID, SHA: x.HeadSHA, Attempt: x.RunAttempt, Name: ev.Workflow.Name, Status: ev.Action}
		if r.Name == "" {
			r.Name = x.Path
		}
		if ev.Action == "completed" && x.Conclusion != nil {
			r.Conclusion = *x.Conclusion
		}
	}
	if r == nil || r.RunID <= 0 || !deploy.ValidCommitPin(r.SHA) {
		return nil
	}
	return r
}

// saveForgeCI는 실행을 연결의 프로젝트에 기록한다. 실행이나 저장소를 알 수 없으면 nil.
func (s *Server) saveForgeCI(ctx context.Context, c *store.GitConnection, ev *forgeEvent) (*store.CIRun, error) {
	run, repos := ev.ciRun(c.Provider), map[string]bool{}
	for key := range ev.repoKeys(c) {
		repos[deploy.ForgeCIRepo(c.ProjectID, c.Provider, "https://"+key)] = true
	}
	if run == nil || len(repos) == 0 {
		return nil, nil
	}
	return run, s.saveCIRun(ctx, run, repos)
}

// gitForgeCI는 커밋의 실행 상태를 기록하고, 연결의 프로젝트에서 그 커밋의 CI를 기다리던 배포를 다시 확인한다. 알려진 실행이 모두
// 실패 없이 끝났고 다른 대기 이유도 없으면 큐에 넣고, 실패했으면 건너뛴다(deploy/gate.go). push보다 먼저 온 결과도 기록에 남아 쓰인다.
func (s *Server) gitForgeCI(ctx context.Context, w http.ResponseWriter, c *store.GitConnection, ev *forgeEvent) {
	run, err := s.saveForgeCI(ctx, c, ev)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if run == nil {
		s.noteDelivery(ctx, c, deliveryIgnored)
		writeJSON(w, 202, map[string]any{"ignored": "ci"})
		return
	}
	deps, err := s.Store.ListWaitingBySHA(ctx, run.SHA)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	s.Deploy.DescribeGates(ctx, deps...)
	repos := ev.repoKeys(c)
	released, skipped, waiting := []string{}, []string{}, []string{}
	for _, d := range deps {
		if d.Trigger != c.Provider || d.Spec.RepoURL == nil || !repos[forgeRepoKey(*d.Spec.RepoURL)] {
			continue
		}
		if d.Gate != nil && d.Gate.CI == "" {
			continue // CI가 아니라 승인이나 정지 시간만 기다린다
		}
		svc, err := s.Store.GetService(ctx, d.ServiceID)
		if err != nil || svc.ProjectID != c.ProjectID {
			continue // 연결은 자기 프로젝트의 배포만 다룬다
		}
		if ok, err := s.Deploy.ReleaseWaiting(ctx, d.ID); err != nil {
			s.Log.Warn("release waiting deployment", "deployment", d.ID, "err", err)
		} else if ok {
			released = append(released, d.ID)
			continue
		}
		if cur, err := s.Store.GetDeployment(ctx, d.ID); err == nil && cur.Status == store.DepSkipped {
			skipped = append(skipped, d.ID)
		} else {
			waiting = append(waiting, d.ID)
		}
	}
	s.noteDelivery(ctx, c, deliveryCI)
	writeJSON(w, 202, map[string]any{"released": released, "skipped": skipped, "waiting": waiting})
}
