package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestFormatApproval(t *testing.T) {
	plainOutput(t)
	sha, msg := strings.Repeat("a", 40), "fix login\nbody"
	until := time.Date(2026, 1, 5, 7, 0, 0, 0, time.UTC)
	v := &approvalView{ServiceName: "web", Environment: "production", Changes: []string{"port", "variables.API_URL"},
		Deployment: pendingDeployment{ID: "dep_1", Status: "waiting", Trigger: "github", CommitSHA: &sha, CommitMessage: &msg,
			Gate: &gateView{RequestedBy: "GitHub @alice", WaitingFor: []string{"approval", "freeze"}, FrozenUntil: &until}}}
	got := formatApproval(v)
	for _, want := range []string{"GitHub @alice (github)", sha + " fix login\n", "port, variables.API_URL",
		"approval by a project admin, the end of a freeze window (2026-01-05 07:00 UTC)"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestNoteWaiting(t *testing.T) {
	var b bytes.Buffer
	noteWaiting(&b, "dep_1", "queued", &gateView{WaitingFor: []string{"approval"}})
	noteWaiting(&b, "dep_1", "waiting", nil) // older server without a gate
	if b.Len() != 0 {
		t.Fatalf("unexpected note: %q", b.String())
	}
	noteWaiting(&b, "dep_1", "waiting", &gateView{WaitingFor: []string{"ci"}, CIDetail: "build"})
	if s := b.String(); !strings.Contains(s, "CI (build)") || strings.Contains(s, "aven approve") {
		t.Fatalf("CI note: %q", s)
	}
}

func TestMatchCommit(t *testing.T) {
	sha := strings.Repeat("ab", 20)
	for want, ok := range map[string]bool{"": true, "abababa": true, sha: true, "ababab": false, "abababc": false} {
		if err := matchCommit(want, &sha); (err == nil) != ok {
			t.Errorf("%q: %v", want, err)
		}
	}
	if matchCommit("abababa", nil) == nil {
		t.Error("--commit matched a deployment without a commit")
	}
}
