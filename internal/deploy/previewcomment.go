package deploy

import (
	"context"
	"errors"

	"github.com/turin-dev/aven/internal/store"
)

// PreviewCommentToken은 PR 미리보기 댓글에 쓸 토큰이다(prcomment.Commenter.Token). commit status와 같이 프로젝트의 토큰을 쓴다.
// 프로젝트가 지워졌으면 지울 때 지정돼 있던 사용자(lastUserID)의 연결로 마지막 상태를 올린다. 다른 사용자의 연결로는 넘어가지 않는다.
func (m *Manager) PreviewCommentToken(ctx context.Context, projectID, lastUserID string) string {
	if m.Store != nil && lastUserID != "" {
		if _, err := m.Store.GetProject(ctx, projectID); errors.Is(err, store.ErrNotFound) {
			if t := m.UserGitHubToken(ctx, lastUserID); t != "" {
				return t
			}
		}
	}
	return m.ProjectGitHubToken(ctx, projectID)
}
