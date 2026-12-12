package deploy

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/config"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/selfhost"
	"github.com/turin-dev/aven/internal/store"
)

func TestSelfUpdateBuildsReviewedRelease(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell Docker build recorder")
	}
	ctx := t.Context()
	f := newRegionFixture(t)
	repo := t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "user.name=Release Test", "-c", "user.email=release@example.invalid"}, args...)...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "--initial-branch=main", "--object-format=sha1")
	write(filepath.Join(repo, "Dockerfile"), "FROM scratch\nARG VERSION\n", 0o600)
	git("add", "Dockerfile")
	git("commit", "-m", "base")
	git("checkout", "-b", "releases")
	write(filepath.Join(repo, "revision"), "reviewed contents\n", 0o600)
	git("add", "revision")
	git("commit", "-m", "reviewed release")
	pin := git("rev-parse", "HEAD")
	const tag = "v1.2.3"
	git("tag", "-a", tag, "-m", "published")

	in := f.t.Instance
	repoURL := (&url.URL{Scheme: "file", Path: repo}).String() // exercise shallow Git transport
	in.RepoURL, in.Branch = &repoURL, "main"
	in.Variables = map[string]string{"VERSION": "service-version"}
	in.BuildSecrets = []string{"VERSION"}
	if err := f.st.UpdateInstanceConfig(ctx, in); err != nil {
		t.Fatal(err)
	}
	spec := in.Spec
	spec.Branch = tag
	f.m.Cfg.SelfServiceID = in.ServiceID
	d, err := f.m.Enqueue(ctx, in, EnqueueOpts{Trigger: TriggerSelfUpdate, Spec: &spec, ReqSpec: &in.Spec, Commit: &node.Commit{SHA: pin}})
	if err != nil {
		t.Fatal(err)
	}
	git("checkout", "main")
	write(filepath.Join(repo, "revision"), "new head\n", 0o600)
	git("add", "revision")
	git("commit", "-m", "advanced branch")
	git("tag", "-f", tag) // even the tag now names a different commit
	head := git("rev-parse", "HEAD")

	d, err = f.st.GetDeployment(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Branch == nil || *d.Branch != tag || d.ReqSpec.Branch != "main" || d.CommitSHA == nil || *d.CommitSHA != pin {
		t.Fatalf("queued deployment: %+v", d)
	}
	f.m.WorkDir, f.m.Timeouts = t.TempDir(), DefaultTimeouts
	record := filepath.Join(t.TempDir(), "build-inputs")
	t.Setenv("AVEN_TEST_BUILD_RECORD", record)
	t.Setenv("VERSION", "")
	docker := filepath.Join(t.TempDir(), "docker")
	write(docker, `#!/bin/sh
set -eu
[ "$1" = build ]
for root do :; done
{
  printf '%s\n' "$VERSION"
  git -C "$root" rev-parse HEAD
  cat "$root/revision"
  printf '%s\n' "$@"
} > "$AVEN_TEST_BUILD_RECORD"
`, 0o700)
	f.m.Docker = &node.Docker{Bin: docker}
	f.m.selfDrv = &fakeSelfDocker{}
	t.Setenv(selfhost.EnvActive, "") // stop at the handoff, with no host or container
	build := func(d *store.Deployment) string {
		t.Helper()
		err := f.m.run(ctx, f.t, d, book(t), &stoppedContainers{})
		if err == nil || !strings.Contains(err.Error(), "스스로 교체할 수 없습니다") {
			t.Fatalf("expected to finish building and reach self handoff, got %v", err)
		}
		out, err := os.ReadFile(record)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	args := build(d)
	if !strings.HasPrefix(args, tag+"\n"+pin+"\nreviewed contents\n") || !strings.Contains(args, "\n--build-arg\nVERSION\n") || strings.Contains(args, "--secret") {
		t.Fatalf("Docker build received:\n%s", args)
	}
	got, err := f.st.GetDeployment(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CommitSHA == nil || *got.CommitSHA != pin || got.Branch == nil || *got.Branch != tag || got.BuildCacheKey == "" || got.VarsRaw["VERSION"] != "service-version" {
		t.Fatalf("built deployment: %+v", got)
	}

	// Unusual Git tag names are still valid checkout targets. Leave VERSION to the Dockerfile's SHA fallback.
	quoted := spec
	quoted.Branch = "maintainer's-preview"
	git("tag", quoted.Branch, pin)
	preview, err := f.m.Enqueue(ctx, in, EnqueueOpts{Trigger: TriggerSelfUpdate, Spec: &quoted, ReqSpec: &in.Spec, Commit: &node.Commit{SHA: pin}})
	if err != nil {
		t.Fatal(err)
	}
	if args := build(preview); !strings.HasPrefix(args, "\n"+pin+"\nreviewed contents\n") || strings.Contains(args, "\nVERSION\n") {
		t.Fatalf("unexpected version for quoted tag: %s", args)
	}

	ordinary, err := f.m.Enqueue(ctx, in, EnqueueOpts{Trigger: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	args = build(ordinary)
	if !strings.HasPrefix(args, "\n"+head+"\nnew head\n") || strings.Contains(args, "\n--build-arg\nVERSION\n") || !strings.Contains(args, "\n--secret\nid=VERSION,env=AVEN_SECRET_VERSION\n") {
		t.Fatalf("ordinary branch build received:\n%s", args)
	}

	missing := strings.Repeat("f", 40)
	d, err = f.m.Enqueue(ctx, in, EnqueueOpts{Trigger: TriggerSelfUpdate, Spec: &spec, ReqSpec: &in.Spec, Commit: &node.Commit{SHA: missing}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if err := f.m.run(ctx, f.t, d, book(t), &stoppedContainers{}); err == nil || d.CommitSHA == nil || *d.CommitSHA != missing {
		t.Fatalf("unavailable pin: deployment=%+v err=%v", d, err)
	}
	if _, err := os.Stat(record); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unavailable pin reached the builder: %v", err)
	}
}

func TestCheckoutSHA(t *testing.T) {
	pin := strings.Repeat("a", 40)
	for _, tc := range []struct {
		trigger, sha, want string
		invalid            bool
	}{
		{TriggerSelfUpdate, pin, pin, false},
		{TriggerSelfUpdate, "", "", true},
		{TriggerSelfUpdate, "abcdef0", "", true},
		{TriggerSelfUpdate, strings.Repeat("0", 40), "", true},
		{TriggerSelfUpdate, strings.Repeat("g", 40), "", true},
		{"github", pin, pin, false},
		{"github", "", "", false},
		{"manual", pin, "", false},
	} {
		got, err := checkoutSHA(&store.Deployment{Trigger: tc.trigger, CommitSHA: strPtr(tc.sha)})
		if (err != nil) != tc.invalid || got != tc.want {
			t.Errorf("%s with SHA %q: got %q, %v", tc.trigger, tc.sha, got, err)
		}
	}
}

func TestSelfUpdateRequiresCurrentSelfServiceAndLocalPlacement(t *testing.T) {
	ctx := t.Context()
	f := newRegionFixture(t)
	d := f.deployment(t)
	d.Trigger = TriggerSelfUpdate
	if err := f.m.SetSelfService(ctx, d.ServiceID); err != nil {
		t.Fatal(err)
	}
	for _, placement := range []string{
		`{"deploy":{"region":"eu-west"}}`,
		`{"deploy":{"multiRegionConfig":{"eu-west":{"numReplicas":1},"nowhere":{"numReplicas":1}}}}`,
	} {
		cfg, err := config.Parse("aven.json", []byte(placement))
		if err != nil {
			t.Fatal(err)
		}
		if err := f.m.applyConfig(ctx, f.t, d, book(t), "aven.json", cfg); !errors.Is(err, errSelfPlacement) {
			t.Fatalf("remote placement %s: %v", placement, err)
		}
	}
	in, err := f.st.GetInstance(ctx, d.InstanceID)
	if err != nil || !isLocal(in.NodeID) || len(f.dispatched) != 0 {
		t.Fatalf("unexpected move: instance=%+v dispatch=%v err=%v", in, f.dispatched, err)
	}
	if err := f.m.SetSelfService(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err := f.m.run(ctx, f.t, d, book(t), &stoppedContainers{}); !errors.Is(err, errSelfUpdateTarget) {
		t.Fatalf("stale job: %v", err)
	}
	err = f.m.startSelfHandoff(d, func() error {
		t.Fatal("started stale self-update")
		return nil
	})
	if !errors.Is(err, errSelfUpdateTarget) {
		t.Fatalf("stale handoff: %v", err)
	}
}
