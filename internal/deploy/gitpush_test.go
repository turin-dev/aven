package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/config"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

func TestForgeCheckoutSHA(t *testing.T) {
	pin, long := strings.Repeat("a", 40), strings.Repeat("b", 64)
	for _, trigger := range []string{store.GitProviderGitLab, store.GitProviderGitea, store.GitProviderForgejo} {
		for _, sha := range []string{pin, long} {
			if got, err := checkoutSHA(&store.Deployment{Trigger: trigger, CommitSHA: &sha}); err != nil || got != sha {
				t.Errorf("%s: %q %v", trigger, got, err)
			}
		}
		// SHA가 없거나 불완전하면 브랜치 HEAD를 배포하지 않고 실패한다.
		for _, sha := range []string{"", "abcdef0", strings.Repeat("0", 40), strings.Repeat("g", 40)} {
			if got, err := checkoutSHA(&store.Deployment{Trigger: trigger, CommitSHA: strPtr(sha)}); err == nil {
				t.Errorf("%s accepted %q as %q", trigger, sha, got)
			}
		}
	}
	if got, err := checkoutSHA(&store.Deployment{Trigger: TriggerWebhook}); err != nil || got != "" {
		t.Errorf("deploy hook: %q %v", got, err)
	}
}

// TestForgePushBuildsPushedCommit은 push 뒤 브랜치가 앞서 나가도 push된 커밋을 받는지 실제 git으로 확인한다.
func TestForgePushBuildsPushedCommit(t *testing.T) {
	f := newRegionFixture(t)
	ctx := t.Context()
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(msg string) string {
		if err := os.WriteFile(filepath.Join(repo, "Dockerfile"), []byte("FROM scratch\n# "+msg+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", ".")
		git("commit", "-m", msg)
		return git("rev-parse", "HEAD")
	}
	git("init", "-b", "main")
	pin := commit("pushed")
	head := commit("later")

	in := f.t.Instance
	url := "file://" + repo
	in.RepoURL, in.Branch, in.Builder = &url, "main", "dockerfile"
	if err := f.st.UpdateInstanceConfig(ctx, in); err != nil {
		t.Fatal(err)
	}
	f.m.WorkDir, f.m.Timeouts = t.TempDir(), DefaultTimeouts
	docker := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(docker, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.m.Docker = &node.Docker{Bin: docker}
	run := func(trigger string, c *node.Commit) *store.Deployment {
		t.Helper()
		d, err := f.m.Enqueue(ctx, in, EnqueueOpts{Trigger: trigger, Commit: c})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.m.run(ctx, f.t, d, book(t), &stoppedContainers{}); err == nil {
			t.Fatal("the fake build should fail after the clone")
		}
		got, err := f.st.GetDeployment(ctx, d.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, trigger := range []string{store.GitProviderGitLab, store.GitProviderGitea, store.GitProviderForgejo} {
		if d := run(trigger, &node.Commit{SHA: pin}); d.CommitSHA == nil || *d.CommitSHA != pin || d.CommitMessage == nil || *d.CommitMessage != "pushed" {
			t.Errorf("%s built %v, want %s", trigger, d.CommitSHA, pin)
		}
		if d := run(trigger, nil); d.CommitSHA != nil {
			t.Errorf("%s without a commit cloned %s", trigger, *d.CommitSHA)
		}
	}
	if d := run(TriggerWebhook, nil); d.CommitSHA == nil || *d.CommitSHA != head {
		t.Errorf("deploy hook built %v, want the branch head %s", d.CommitSHA, head)
	}
}

func TestForgePushHonoursConfigWatchPatterns(t *testing.T) {
	f := newRegionFixture(t)
	cfg, err := config.Parse("aven.json", []byte(`{"build":{"watchPatterns":["web/**"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		trigger string
		changed []string
		skip    bool
	}{
		{"gitlab", []string{"docs/a.md"}, true},
		{"gitea", []string{"docs/a.md"}, true},
		{"forgejo", []string{"web/a.ts"}, false},
		{"gitlab", nil, false}, // 변경 파일을 모른다
		{TriggerWebhook, nil, false},
	} {
		d := f.deployment(t)
		d.Trigger, d.ChangedFiles = tc.trigger, tc.changed
		if err := f.m.applyConfig(t.Context(), f.t, d, book(t), "aven.json", cfg); (err == errSkipped) != tc.skip {
			t.Errorf("%s %v: %v", tc.trigger, tc.changed, err)
		}
	}
}
