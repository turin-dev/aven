package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/ghstatus"
	"github.com/turin-dev/aven/internal/store"
)

// CI 대기(wait_for_ci)의 판정이다. 웹훅은 실행 하나가 끝난 것만 알려 주므로, 커밋의 모든 check suite와 workflow run을
// GitHub API에서 읽어 전부 실패 없이 끝났을 때만 통과로 본다.
//   - 일시적인 오류(네트워크, 5xx, rate limit): 계속 기다리며 다시 확인한다.
//   - 읽을 권한이 없거나 github.com이 아님: 웹훅으로 알게 된 실행(store.CIRun)으로 판정한다.
//   - GitLab·Gitea 연결의 배포: 그 프로젝트의 연결이 받은 실행만 본다. GitHub API와 토큰은 쓰지 않는다.

// CIState는 커밋의 CI 판정이다.
type CIState string

const (
	CIPending CIState = "pending"
	CIPass    CIState = "passed"
	CIFail    CIState = "failed"
)

const (
	githubActionsApp = "github-actions"
	// idleSuiteAfter: GitHub은 설치된 모든 앱에 check suite를 만들고, 아무 검사도 하지 않는 앱의 suite는 끝나지 않는다.
	// 만든 지 이만큼 지나도 검사가 하나도 없으면 기다리지 않는다.
	idleSuiteAfter = 2 * time.Minute
	ciPollToken    = 2 * time.Minute
	ciPollNoToken  = 10 * time.Minute // 인증하지 않은 요청은 시간당 60번뿐이다
	ciMaxPages     = 10
)

// CIOutcome은 끝난 실행의 conclusion을 나눈다. 그 밖(stale 등)은 판단하지 않는다("").
func CIOutcome(conclusion string) CIState {
	switch conclusion {
	case "success", "neutral", "skipped":
		return CIPass
	case "failure", "timed_out", "cancelled", "action_required", "startup_failure":
		return CIFail
	}
	return ""
}

// errCINoAccess는 다시 시도해도 읽을 수 없는 경우다(토큰 없음, 권한 부족, 저장소가 보이지 않음).
var errCINoAccess = errors.New("GitHub checks are not readable")

func (m *Manager) githubClient() *http.Client {
	if m.GitHubHTTP != nil {
		return m.GitHubHTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

func (m *Manager) githubAPIBase() string {
	if b := strings.TrimRight(m.Cfg.GitHubAPIBase, "/"); b != "" {
		return b
	}
	return ghstatus.DefaultAPIBase
}

// githubGet은 GitHub API의 JSON 한 쪽을 읽는다.
func (m *Manager) githubGet(ctx context.Context, token, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.githubAPIBase()+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := m.githubClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		// rate limit도 403으로 온다. 잠시 뒤 다시 읽을 수 있다.
		if resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "" {
			return fmt.Errorf("GitHub API rate limit (HTTP %d)", resp.StatusCode)
		}
		return fmt.Errorf("%w (HTTP %d)", errCINoAccess, resp.StatusCode)
	}
	return fmt.Errorf("GitHub API: HTTP %d", resp.StatusCode)
}

func (m *Manager) githubWorkflowRuns(ctx context.Context, token, repoPath, sha string) ([]store.CIRun, error) {
	type run struct {
		ID         int64  `json:"id"`
		WorkflowID int64  `json:"workflow_id"`
		Name       string `json:"name"`
		Event      string `json:"event"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	}
	// 같은 workflow를 같은 이벤트로 다시 돌렸으면 마지막 실행만 본다.
	latest := map[string]run{}
	for page := 1; ; page++ {
		if page > ciMaxPages {
			return nil, errors.New("too many workflow runs for this commit")
		}
		var body struct {
			Runs []run `json:"workflow_runs"`
		}
		if err := m.githubGet(ctx, token, fmt.Sprintf("/repos/%s/actions/runs?head_sha=%s&per_page=100&page=%d", repoPath, sha, page), &body); err != nil {
			return nil, err
		}
		for _, r := range body.Runs {
			key := strconv.FormatInt(r.WorkflowID, 10) + "/" + r.Event
			if prev, ok := latest[key]; !ok || r.ID > prev.ID {
				latest[key] = r
			}
		}
		if len(body.Runs) < 100 {
			break
		}
	}
	out := make([]store.CIRun, 0, len(latest))
	for _, r := range latest {
		out = append(out, store.CIRun{Kind: store.CIWorkflowRun, RunID: r.ID, Name: r.Name, Status: r.Status, Conclusion: r.Conclusion})
	}
	slices.SortFunc(out, func(a, b store.CIRun) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// githubCheckSuites는 커밋의 check suite다. 시작하지 않는 앱의 빈 suite는 뺀다(idleSuiteAfter).
func (m *Manager) githubCheckSuites(ctx context.Context, token, repoPath, sha string, now time.Time) ([]store.CIRun, error) {
	var out []store.CIRun
	for page := 1; ; page++ {
		if page > ciMaxPages {
			return nil, errors.New("too many check suites for this commit")
		}
		var body struct {
			Suites []struct {
				ID         int64     `json:"id"`
				Status     string    `json:"status"`
				Conclusion string    `json:"conclusion"`
				CreatedAt  time.Time `json:"created_at"`
				Checks     *int      `json:"latest_check_runs_count"`
				App        struct {
					Slug string `json:"slug"`
				} `json:"app"`
			} `json:"check_suites"`
		}
		if err := m.githubGet(ctx, token, fmt.Sprintf("/repos/%s/commits/%s/check-suites?per_page=100&page=%d", repoPath, sha, page), &body); err != nil {
			return nil, err
		}
		for _, cs := range body.Suites {
			idle := cs.Status == "queued" && cs.Checks != nil && *cs.Checks == 0 && now.Sub(cs.CreatedAt) > idleSuiteAfter
			if idle && cs.App.Slug != githubActionsApp {
				continue
			}
			out = append(out, store.CIRun{Kind: store.CICheckSuite, RunID: cs.ID, Name: cs.App.Slug, Status: cs.Status, Conclusion: cs.Conclusion})
		}
		if len(body.Suites) < 100 {
			return out, nil
		}
	}
}

// judgeCI는 실행 목록을 판정한다. 하나라도 실패했으면 실패, 모두 통과로 끝났으면 통과, 아니면 대기다.
func judgeCI(runs []store.CIRun) (CIState, string) {
	if len(runs) == 0 {
		return CIPending, ""
	}
	var pending []string
	passed := 0
	for _, r := range runs {
		if r.Status == "completed" && r.Conclusion == "stale" {
			continue // GitHub이 오래 끝나지 않아 버린 실행이다. 통과도 실패도 아니다
		}
		outcome := CIState("")
		if r.Status == "completed" {
			outcome = CIOutcome(r.Conclusion)
		}
		switch outcome {
		case CIFail:
			return CIFail, r.Name
		case CIPass:
			passed++
		default:
			pending = append(pending, r.Name)
		}
	}
	if len(pending) == 0 && passed > 0 {
		return CIPass, ""
	}
	slices.Sort(pending)
	pending = slices.DeleteFunc(slices.Compact(pending), func(s string) bool { return s == "" })
	return CIPending, strings.Join(pending, ", ")
}

// CIRepo는 실행 기록(store.CIRun.Repo)의 저장소 key다. github.com은 owner/name, 다른 서버는 host[:port]/경로라서
// 이름이 같은 다른 서버의 실행과 섞이지 않는다. 주소를 알아볼 수 없으면 ""이다.
func CIRepo(repoURL string) string {
	if owner, repo, ok := ghstatus.OwnerRepo(repoURL); ok {
		return owner + "/" + repo
	}
	return RepoKey(repoURL)
}

// ForgeCIRepo는 Git 연결(GitLab·Gitea)이 받은 실행의 저장소 key다. 연결의 비밀은 그 프로젝트에서만 통하므로 프로젝트를 넣어,
// 다른 프로젝트의 연결이 보낸 결과로 배포가 풀리지 않게 한다.
func ForgeCIRepo(projectID, provider, repoURL string) string {
	key := RepoKey(repoURL)
	if key == "" {
		return ""
	}
	return projectID + "/" + provider + "/" + key
}

// githubCI는 CI를 GitHub API로 확인하는 배포의 저장소다. 아니면 ok=false이고 웹훅으로 받은 기록만 본다.
func githubCI(d *store.Deployment) (owner, repo string, ok bool) {
	if d.Spec.RepoURL == nil || store.ValidGitProvider(d.Trigger) {
		return "", "", false
	}
	return ghstatus.OwnerRepo(*d.Spec.RepoURL)
}

// checkCI는 배포 커밋의 CI를 지금 판정한다. detail은 기다리는 실행이나 확인하지 못한 이유다.
func (m *Manager) checkCI(ctx context.Context, d *store.Deployment, now time.Time) (CIState, string) {
	if d.CommitSHA == nil || d.Spec.RepoURL == nil {
		return CIPending, "the deployment has no commit"
	}
	sha, key := *d.CommitSHA, CIRepo(*d.Spec.RepoURL)
	if store.ValidGitProvider(d.Trigger) {
		svc, err := m.Store.GetService(ctx, d.ServiceID)
		if err != nil {
			return CIPending, err.Error()
		}
		key = ForgeCIRepo(svc.ProjectID, d.Trigger, *d.Spec.RepoURL)
	}
	known, err := m.Store.ListCIRuns(ctx, key, sha)
	if err != nil {
		return CIPending, err.Error()
	}
	kind := func(k string) (out []store.CIRun) {
		for _, r := range known {
			if r.Kind == k {
				out = append(out, r)
			}
		}
		return out
	}
	owner, repo, ok := githubCI(d)
	if !ok { // github.com이 아니면 API를 모른다
		return judgeCI(known)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	token := m.DeploymentGitHubToken(ctx, d)
	path := url.PathEscape(owner) + "/" + url.PathEscape(repo)
	runs, runsErr := m.githubWorkflowRuns(ctx, token, path, sha)
	suites, suitesErr := m.githubCheckSuites(ctx, token, path, sha, now)
	var retry error
	if runsErr != nil {
		if !errors.Is(runsErr, errCINoAccess) {
			retry = runsErr
		}
		runs = kind(store.CIWorkflowRun)
	} else {
		// 방금 만들어져 API 목록에 아직 없는 실행도 기다린다.
		for _, r := range kind(store.CIWorkflowRun) {
			listed := slices.ContainsFunc(runs, func(x store.CIRun) bool { return x.RunID >= r.RunID })
			if !listed && r.Status != "completed" && now.Sub(r.UpdatedAt) < 10*time.Minute {
				runs = append(runs, r)
			}
		}
	}
	if suitesErr != nil {
		if !errors.Is(suitesErr, errCINoAccess) {
			retry = suitesErr
		}
		suites = kind(store.CICheckSuite)
	}
	if runsErr == nil { // Actions의 suite는 workflow run과 같은 것이다
		suites = slices.DeleteFunc(suites, func(r store.CIRun) bool { return r.Name == githubActionsApp })
	}
	all := append(runs, suites...)
	if len(all) == 0 {
		all = known
	}
	state, detail := judgeCI(all)
	if retry != nil && state != CIFail {
		return CIPending, "GitHub could not be reached, retrying: " + retry.Error()
	}
	return state, detail
}

// ciDue는 기다리는 배포의 CI를 다시 물어볼 때가 됐는지다(웹훅을 놓쳤거나 API가 실패했을 때를 위한 확인이다).
func (m *Manager) ciDue(ctx context.Context, d *store.Deployment, g *store.DeployGate, now time.Time) bool {
	if _, _, ok := githubCI(d); !ok || g.CICheckedAt == nil {
		return true // 받아 둔 기록만 읽으므로 매번 본다
	}
	every := ciPollNoToken
	if m.DeploymentGitHubToken(ctx, d) != "" {
		every = ciPollToken
	}
	return now.Sub(*g.CICheckedAt) >= every
}
