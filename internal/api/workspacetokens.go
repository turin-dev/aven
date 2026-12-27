package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/turin-dev/aven/internal/store"
)

// GET    /api/workspaces/{wsid}/tokens        → 작업 공간에 묶인 모든 멤버의 토큰(workspace, project, environment 범위)
// DELETE /api/workspaces/{wsid}/tokens/{tid}  → 토큰 폐기
//
// 작업 공간 admin이 브라우저 세션(또는 AVEN_API_TOKEN)으로 쓴다. 범위 있는 API 토큰과 OAuth는 거부한다. 토큰 값은 저장하지 않으므로 앞부분(prefix)만 보인다.
// 인스턴스 토큰은 작업 공간에 묶이지 않아서 여기에 나오지 않는다.

type workspaceTokenView struct {
	*store.APIToken
	Email     string `json:"email"`
	UserName  string `json:"user_name"`
	CanRevoke bool   `json:"can_revoke"`
}

// canRevokeWorkspaceToken은 멤버 관리와 같은 규칙이다: 자기 토큰은 언제나, 남의 토큰은 만든 사람의 역할이 자기보다 높지 않을 때 폐기한다.
func (s *Server) canRevokeWorkspaceToken(r *http.Request, wsID string, lv int, owner *store.User) (bool, error) {
	p := principalFrom(r)
	if owner == nil || owner.ID == p.User.ID {
		return true, nil
	}
	if !s.canManageUser(p, owner) {
		return false, nil
	}
	role, err := s.Store.WorkspaceRole(r.Context(), wsID, owner)
	if err != nil {
		return false, err
	}
	return roleLevel(role) <= lv, nil
}

func (s *Server) listWorkspaceTokens(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ws, lv, ok := s.loadWorkspace(w, r, lvAdmin)
	if !ok {
		return
	}
	toks, err := s.Store.ListWorkspaceAPITokens(ctx, ws.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	users := map[string]*store.User{}
	out := make([]workspaceTokenView, 0, len(toks))
	for _, t := range toks {
		u, seen := users[t.UserID]
		if !seen {
			u, err = s.Store.GetUser(ctx, t.UserID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				s.storeErr(w, err)
				return
			}
			users[t.UserID] = u
		}
		v := workspaceTokenView{APIToken: t}
		if u != nil {
			v.Email, v.UserName = u.Email, u.Name
		}
		if v.CanRevoke, err = s.canRevokeWorkspaceToken(r, ws.ID, lv, u); err != nil {
			s.storeErr(w, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, 200, out)
}

func (s *Server) deleteWorkspaceToken(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ws, lv, ok := s.loadWorkspace(w, r, lvAdmin)
	if !ok {
		return
	}
	t, err := s.Store.GetAPIToken(ctx, r.PathValue("tid"))
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if t.Scope == store.ScopeInstance || t.WorkspaceID == nil || *t.WorkspaceID != ws.ID {
		writeErr(w, 404, "not found")
		return
	}
	u, err := s.Store.GetUser(ctx, t.UserID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.storeErr(w, err)
		return
	}
	allowed, err := s.canRevokeWorkspaceToken(r, ws.ID, lv, u)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if !allowed {
		writeErr(w, 403, "자기보다 높은 역할의 멤버가 만든 토큰은 폐기할 수 없습니다")
		return
	}
	if err := s.Store.DeleteAPIToken(ctx, t.ID); err != nil {
		s.storeErr(w, err)
		return
	}
	s.audit(r, "workspace.token_revoked", t.ID, fmt.Sprintf("작업 공간 %s의 토큰 %s(%s…)을 폐기했습니다", ws.Name, t.Name, t.Prefix))
	w.WriteHeader(204)
}
