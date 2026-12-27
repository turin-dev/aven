package api

import (
	"context"
	"net/http"

	"github.com/turin-dev/aven/internal/store"
)

// previewCommenter는 PR 미리보기 댓글 worker다(prcomment.Commenter). 모든 메서드는 표시만 하고 바로 돌아온다.
type previewCommenter interface {
	Touch(projectID, repo string, number int)
	Refresh(ctx context.Context, projectID string)
	ProjectDeleted(ctx context.Context, p *store.Project)
}

// touchPreviewComment는 미리보기 환경의 PR 댓글을 지금 상태에 맞추게 한다(환경을 지운 뒤에 불러도 된다).
func (s *Server) touchPreviewComment(env *store.Environment) {
	if s.PreviewComments != nil && env.Kind == store.EnvPreview && env.PRRepo != nil && env.PRNumber != nil {
		s.PreviewComments.Touch(env.ProjectID, *env.PRRepo, *env.PRNumber)
	}
}

// previewCommentChanged는 PR 댓글 설정을 바꾼 것을 감사 기록에 남기고 열린 PR에 반영한다.
// 켜면 프로젝트에 지정된 GitHub 계정 이름으로 PR에 댓글이 올라가므로 누가 켰는지 남긴다.
func (s *Server) previewCommentChanged(r *http.Request, p *store.Project) {
	state := "껐습니다"
	if p.PREnvironments.Comment {
		state = "켰습니다"
	}
	s.audit(r, "project.preview_comment", p.ID, "프로젝트 "+p.Name+"의 PR 미리보기 댓글을 "+state)
}

func (s *Server) refreshPreviewComments(ctx context.Context, projectID string) {
	if s.PreviewComments != nil {
		s.PreviewComments.Refresh(ctx, projectID)
	}
}
