package node

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
)

var remoteHeadRe = regexp.MustCompile("^([0-9a-f]{40}(?:[0-9a-f]{24})?)\\s+(refs/(?:heads|tags)/\\S+)$")

// RemoteHead는 clone하지 않고 원격 브랜치(또는 태그)가 가리키는 커밋을 읽는다.
func RemoteHead(ctx context.Context, repo, branch, token string) (string, error) {
	return remoteHead(ctx, GitEnv(token), repo, branch)
}

// RemoteHeadSSH는 deploy key로 RemoteHead를 한다. 새로 기록된 known_hosts 전체를 함께 돌려준다.
func RemoteHeadSSH(ctx context.Context, repo, branch, keyPEM, knownHosts string) (string, string, error) {
	env, khPath, cleanup, err := SSHEnv(keyPEM, knownHosts)
	if err != nil {
		return "", "", err
	}
	defer cleanup()
	sha, err := remoteHead(ctx, env, repo, branch)
	kh, _ := os.ReadFile(khPath)
	return sha, string(kh), err
}

func remoteHead(ctx context.Context, env []string, repo, branch string) (string, error) {
	heads, tags := "refs/heads/"+branch, "refs/tags/"+branch
	out, err := run(ctx, env, nil, "git", "ls-remote", "--", repo, heads, tags, tags+"^{}")
	if err != nil {
		return "", err
	}
	found := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if m := remoteHeadRe.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			found[m[2]] = m[1]
		}
	}
	for _, ref := range []string{heads, tags + "^{}", tags} { // 주석 태그는 태그 객체가 아니라 커밋을 쓴다
		if sha := found[ref]; sha != "" {
			return sha, nil
		}
	}
	return "", fmt.Errorf("branch %s not found in the repository", branch)
}
