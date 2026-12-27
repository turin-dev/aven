package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/store"
)

// 프로젝트의 GitLab·Gitea·Forgejo 연결 관리(프로젝트 admin). 웹훅 수신은 gitforge_webhook.go다.
// 연결은 프로젝트에 속하므로 비밀을 아는 사람도 그 프로젝트의 서비스만 배포할 수 있다.

const maxGitConnections = 50 // 프로젝트당

var gitProviderNames = map[string]string{store.GitProviderGitLab: "GitLab", store.GitProviderGitea: "Gitea", store.GitProviderForgejo: "Forgejo"}

type gitConnectionView struct {
	*store.GitConnection
	WebhookURL string `json:"webhook_url"`
	Secret     string `json:"secret,omitempty"` // 만들거나 교체한 응답에만 있다
}

func (s *Server) gitConnectionView(r *http.Request, c *store.GitConnection, secret string) gitConnectionView {
	return gitConnectionView{GitConnection: c, WebhookURL: s.publicBase(r) + "/api/webhooks/git/" + c.ID, Secret: secret}
}

// normalizeForgeBase는 인스턴스 주소를 scheme://host[:port][/하위 경로] 꼴로 맞춘다(기본 포트와 끝의 /는 뺀다).
func normalizeForgeBase(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return "", errors.New("base_url must be an http:// or https:// address")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("base_url must not contain credentials, a query or a fragment")
	}
	if len(raw) > 500 || strings.ContainsAny(u.Path, "\\ \t\r\n") {
		return "", errors.New("base_url is not valid")
	}
	host := forgeHost(u)
	if host == "github.com" || host == "www.github.com" {
		return "", errors.New("GitHub repositories use the GitHub webhook")
	}
	p := path.Clean("/" + u.Path)
	if p == "/" {
		p = ""
	}
	return u.Scheme + "://" + host + p, nil
}

// normalizeSSHHost는 SSH 주소의 host[:port]를 맞춘다. 비어 있으면 base_url과 같은 호스트라는 뜻이다.
func normalizeSSHHost(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse("ssh://" + raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" ||
		strings.HasPrefix(u.Hostname(), "-") || len(raw) > 260 || strings.ContainsAny(raw, " \t\r\n") {
		return "", errors.New("ssh_host must be host or host:port")
	}
	return forgeHost(u), nil
}

// forgeHost는 소문자 host[:port]다. scheme의 기본 포트는 뺀다.
func forgeHost(u *url.URL) string { return deploy.RepoHost(u) }

// forgeRepoKey는 저장소 주소를 비교용 key로 바꾼다. NormalizeRepo와 달리 기본 포트를 빼고
// (ssh://git@host:22/a/b = git@host:a/b) git이 아닌 SSH 사용자도 받는다.
func forgeRepoKey(repo string) string { return deploy.RepoKey(repo) }

// forgeRepoKeys는 연결의 인스턴스에 있는 저장소 fullName을 가리키는 주소 key들이다.
// HTTP 주소는 payload를 믿지 않고 연결의 base_url로 만든다. SSH 주소는 payload의 것을 쓰되 연결의 호스트(또는 ssh_host)이고
// 경로가 fullName일 때만 받는다: 연결의 비밀로 다른 서버의 저장소를 쓰는 서비스를 배포할 수 없게 한다.
func forgeRepoKeys(c *store.GitConnection, fullName, sshURL string) map[string]bool {
	keys := map[string]bool{}
	name := strings.ToLower(strings.Trim(fullName, "/"))
	if name == "" || path.Clean(name) != name || strings.HasPrefix(name, "..") || !strings.Contains(name, "/") {
		return keys
	}
	keys[NormalizeRepo(c.BaseURL+"/"+name)] = true
	allowed := map[string]bool{}
	if u, err := url.Parse(c.BaseURL); err == nil {
		allowed[strings.ToLower(u.Hostname())] = true
	}
	if c.SSHHost != "" {
		keys[NormalizeRepo("https://"+c.SSHHost+"/"+name)] = true
		if u, err := url.Parse("ssh://" + c.SSHHost); err == nil {
			allowed[strings.ToLower(u.Hostname())] = true
		}
	}
	if key := forgeRepoKey(sshURL); key != "" {
		u, err := url.Parse("ssh://" + key)
		if err == nil && allowed[u.Hostname()] && strings.Trim(u.Path, "/") == strings.TrimSuffix(name, ".git") {
			keys[key] = true
		}
	}
	return keys
}

// projectGitConnection은 경로의 연결을 찾는다. 다른 프로젝트의 연결은 없는 것으로 답한다.
func (s *Server) projectGitConnection(w http.ResponseWriter, r *http.Request) (*store.GitConnection, bool) {
	c, err := s.Store.GetGitConnection(r.Context(), r.PathValue("cid"))
	if err == nil && c.ProjectID != r.PathValue("pid") {
		err = store.ErrNotFound
	}
	if err != nil {
		s.storeErr(w, err)
		return nil, false
	}
	return c, true
}

func (s *Server) listGitConnections(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListGitConnections(r.Context(), r.PathValue("pid"))
	if err != nil {
		s.storeErr(w, err)
		return
	}
	out := make([]gitConnectionView, 0, len(list))
	for _, c := range list {
		out = append(out, s.gitConnectionView(r, c, ""))
	}
	writeJSON(w, 200, out)
}

func (s *Server) createGitConnection(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		Provider string `json:"provider"`
		BaseURL  string `json:"base_url"`
		SSHHost  string `json:"ssh_host"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !store.ValidGitProvider(in.Provider) {
		writeErr(w, 400, "provider must be gitlab, gitea or forgejo")
		return
	}
	base, err := normalizeForgeBase(in.BaseURL)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	sshHost, err := normalizeSSHHost(in.SSHHost)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	p, err := s.Store.GetProject(ctx, r.PathValue("pid"))
	if err != nil {
		s.storeErr(w, err)
		return
	}
	list, err := s.Store.ListGitConnections(ctx, p.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if len(list) >= maxGitConnections {
		writeErr(w, 409, fmt.Sprintf("a project can have at most %d Git connections", maxGitConnections))
		return
	}
	c := &store.GitConnection{ProjectID: p.ID, Provider: in.Provider, BaseURL: base, SSHHost: sshHost, CreatedBy: actorName(r)}
	secret := store.RandomSecret(48)
	if err := s.Store.CreateGitConnection(ctx, c, secret); errors.Is(err, store.ErrConflict) {
		writeErr(w, 409, "이 프로젝트에 같은 주소의 연결이 이미 있습니다")
		return
	} else if err != nil {
		s.storeErr(w, err)
		return
	}
	s.recordGitConnection(r, c, "gitconnection.created", "연결을 만들었습니다")
	writeJSON(w, 201, s.gitConnectionView(r, c, secret))
}

func (s *Server) rotateGitConnection(w http.ResponseWriter, r *http.Request) {
	c, ok := s.projectGitConnection(w, r)
	if !ok {
		return
	}
	secret := store.RandomSecret(48)
	if err := s.Store.RotateGitConnectionSecret(r.Context(), c.ID, secret); err != nil {
		s.storeErr(w, err)
		return
	}
	fresh, err := s.Store.GetGitConnection(r.Context(), c.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	s.recordGitConnection(r, c, "gitconnection.rotated", "연결의 웹훅 비밀을 교체했습니다")
	writeJSON(w, 200, s.gitConnectionView(r, fresh, secret))
}

func (s *Server) deleteGitConnection(w http.ResponseWriter, r *http.Request) {
	c, ok := s.projectGitConnection(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteGitConnection(r.Context(), c.ID); err != nil {
		s.storeErr(w, err)
		return
	}
	s.recordGitConnection(r, c, "gitconnection.deleted", "연결을 지웠습니다")
	w.WriteHeader(204)
}

// recordGitConnection은 연결 변경을 프로젝트 활동과 감사 기록에 남긴다(비밀은 넣지 않는다).
func (s *Server) recordGitConnection(r *http.Request, c *store.GitConnection, kind, what string) {
	msg := fmt.Sprintf("%s(%s) %s", gitProviderNames[c.Provider], c.BaseURL, what)
	s.Events.Emit(r.Context(), c.ProjectID, nil, nil, kind, msg)
	s.audit(r, kind, c.ProjectID, msg)
}
