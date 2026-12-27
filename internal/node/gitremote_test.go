package node

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

func TestRemoteHead(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "one")
	git("tag", "-a", "v1", "-m", "release")
	first := git("rev-parse", "HEAD")
	git("commit", "-q", "--allow-empty", "-m", "two")
	second := git("rev-parse", "HEAD")
	for ref, want := range map[string]string{"main": second, "v1": first} {
		if got, err := RemoteHead(context.Background(), "file://"+dir, ref, ""); err != nil || got != want {
			t.Errorf("%s: %s %v, want %s", ref, got, err, want)
		}
	}
	if _, err := RemoteHead(context.Background(), "file://"+dir, "missing", ""); err == nil {
		t.Error("a missing branch resolved to a commit")
	}
}

func TestRemoteHeadSHA256(t *testing.T) {
	sha := strings.Repeat("a1", 32)
	if m := remoteHeadRe.FindStringSubmatch(sha + "\trefs/heads/main"); m == nil || m[1] != sha {
		t.Errorf("SHA-256 commit not recognised: %v", m)
	}
}
