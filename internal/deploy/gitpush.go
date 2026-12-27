package deploy

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"

	"github.com/turin-dev/aven/internal/store"
)

// TriggerWebhook은 배포 웹훅(비밀 URL)이 요청한 배포다. 커밋을 받지 않으므로 현재 설정의 브랜치 HEAD를 배포한다.
const TriggerWebhook = "webhook"

// pinnedCommitSHA는 정확한 커밋으로 인정하는 전체 SHA다(SHA-1 40자리, SHA-256 저장소 64자리).
var pinnedCommitSHA = regexp.MustCompile(`^([0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`)

// ValidCommitPin은 sha가 배포를 고정할 수 있는 전체 커밋 SHA인지다(브랜치 삭제를 뜻하는 0은 아니다).
func ValidCommitPin(sha string) bool {
	return pinnedCommitSHA.MatchString(sha) && strings.Trim(sha, "0") != ""
}

// gitPushTrigger는 Git push 웹훅이 만든 배포인지다(변경 파일로 watch patterns를 판정한다).
func gitPushTrigger(trigger string) bool {
	return trigger == "github" || store.ValidGitProvider(trigger)
}

// forgeCommit은 GitLab·Gitea·Forgejo push 배포가 checkout할 커밋이다. SHA가 없으면 브랜치 HEAD로 넘어가지 않고 실패한다.
func forgeCommit(trigger, sha string) (string, error) {
	if !ValidCommitPin(sha) {
		return "", errors.New(trigger + " push deployment requires a full Git commit SHA")
	}
	return strings.ToLower(sha), nil
}

var defaultPorts = map[string]string{"https": "443", "http": "80", "ssh": "22", "git": "9418"}

// RepoHost는 소문자 host[:port]다. scheme의 기본 포트는 뺀다.
func RepoHost(u *url.URL) string {
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "" || port == defaultPorts[u.Scheme] {
		if strings.Contains(host, ":") {
			return "[" + host + "]"
		}
		return host
	}
	return net.JoinHostPort(host, port)
}

// RepoKey는 저장소 주소를 비교용 key(host[:port]/경로)로 바꾼다. 대소문자, scheme, 사용자, 기본 포트, .git, 끝의 /는 무시한다
// (ssh://git@host:22/a/b = git@host:a/b). 저장소 주소가 아니면 ""이다.
func RepoKey(repo string) string {
	host, p := "", ""
	if repo = strings.TrimSpace(repo); strings.Contains(repo, "://") {
		u, err := url.Parse(repo)
		if err != nil || u.Hostname() == "" {
			return ""
		}
		host, p = RepoHost(u), u.Path
	} else {
		var ok bool
		if host, p, ok = strings.Cut(repo, ":"); !ok || strings.Contains(host, "/") {
			return ""
		}
		if host = host[strings.LastIndex(host, "@")+1:]; host == "" {
			return ""
		}
	}
	key := strings.TrimSpace(strings.ToLower(host + "/" + strings.TrimLeft(p, "/")))
	return strings.TrimSuffix(strings.TrimRight(key, "/"), ".git")
}
