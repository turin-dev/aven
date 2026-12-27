package store

import (
	"context"
	"testing"
	"time"
)

func TestPreviewCommentSettingDefaultsOff(t *testing.T) {
	ctx := context.Background()
	s, err := openMigratedCopy(t)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := &Project{Name: "p"}
	if _, err := s.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	// 업그레이드 전에 PR 환경을 켜 둔 프로젝트(comment 키가 없다)도 꺼진 채로 남는다
	if _, err := s.q.ExecContext(ctx, `UPDATE projects SET pr_settings='{"enabled":true,"auto_delete":true,"domain":true}' WHERE id=?`, p.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetProject(ctx, p.ID)
	if err != nil || !got.PREnvironments.Enabled || got.PREnvironments.Comment {
		t.Fatalf("existing project: %+v %v", got.PREnvironments, err)
	}
	got.PREnvironments.Comment = true
	if err := s.UpdateProject(ctx, got); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.GetProject(ctx, p.ID); !got.PREnvironments.Comment || !got.PREnvironments.Domain {
		t.Fatalf("round trip: %+v", got.PREnvironments)
	}
}

func TestPreviewCommentRecords(t *testing.T) {
	ctx := context.Background()
	s, err := openMigratedCopy(t)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	open := &PreviewComment{ProjectID: "prj_x", Repo: "github.com/a/b", PRNumber: 1, CommentID: 1 << 40, Marker: "m", CreateStartedAt: &now, BodyHash: "h",
		Failures: 2, LastError: "e", RetryAt: &now}
	done := &PreviewComment{ProjectID: "prj_x", Repo: "github.com/a/b", PRNumber: 2, Closed: true}
	for _, c := range []*PreviewComment{open, done, open} { // 두 번 저장하면 바뀐다
		if err := s.SavePreviewComment(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.GetPreviewComment(ctx, "prj_x", "github.com/a/b", 1)
	if err != nil || got.CommentID != 1<<40 || !got.CreateStartedAt.Equal(now) || !got.RetryAt.Equal(now) || got.Failures != 2 || got.LastError != "e" || got.Closed {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	if l, err := s.ListOpenPreviewComments(ctx); err != nil || len(l) != 1 || l[0].PRNumber != 1 {
		t.Fatalf("open: %+v %v", l, err)
	}
	if err := s.ReleasePreviewComments(ctx, "prj_x", "usr_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetPreviewComment(ctx, "prj_x", "github.com/a/b", 2); err != ErrNotFound {
		t.Fatalf("closed record kept: %v", err)
	}
	if got, _ = s.GetPreviewComment(ctx, "prj_x", "github.com/a/b", 1); got.GitHubUserID != "usr_1" || got.RetryAt != nil || got.Failures != 0 {
		t.Fatalf("released: %+v", got)
	}
}
