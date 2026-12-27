package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/store"
)

// 환경 배포 보호(승인, 정지 시간)와 대기 중인 배포의 승인·거절. 대기와 해제 규칙은 deploy/gate.go에 있다.

type protectionView struct {
	*store.EnvironmentProtection
	Frozen      bool       `json:"frozen"`
	FrozenUntil *time.Time `json:"frozen_until"`
}

func viewProtection(p *store.EnvironmentProtection) (protectionView, error) {
	v := protectionView{EnvironmentProtection: p}
	until, frozen, err := p.FrozenAt(time.Now())
	if frozen {
		v.Frozen, v.FrozenUntil = true, &until
	}
	return v, err
}

func (s *Server) getProtection(w http.ResponseWriter, r *http.Request) {
	env, err := s.Store.GetEnvironment(r.Context(), r.PathValue("eid"))
	if err != nil {
		s.storeErr(w, err)
		return
	}
	p, err := s.Store.GetEnvironmentProtection(r.Context(), env.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	v, err := viewProtection(p)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

// putProtection은 설정 전체를 바꾼다. 정지 시간을 없애면 그 이유로 기다리던 배포는 다음 확인 때 시작한다.
func (s *Server) putProtection(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	env, err := s.Store.GetEnvironment(ctx, r.PathValue("eid"))
	if err != nil {
		s.storeErr(w, err)
		return
	}
	var in struct {
		RequireApproval *bool                 `json:"require_approval"`
		Timezone        string                `json:"timezone"`
		FreezeWindows   *[]store.FreezeWindow `json:"freeze_windows"`
	}
	if !decode(w, r, &in) {
		return
	}
	// 빠진 필드를 "끔"으로 읽으면 실수로 보호가 풀린다.
	if in.RequireApproval == nil || in.FreezeWindows == nil {
		writeErr(w, 400, "require_approval and freeze_windows are required")
		return
	}
	p := &store.EnvironmentProtection{EnvironmentID: env.ID, RequireApproval: *in.RequireApproval, Timezone: in.Timezone, FreezeWindows: *in.FreezeWindows,
		UpdatedBy: actorName(r)}
	if err := p.Normalize(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.Store.SetEnvironmentProtection(ctx, p); err != nil {
		s.storeErr(w, err)
		return
	}
	approval := "승인 없음"
	if p.RequireApproval {
		approval = "승인 필요"
	}
	msg := fmt.Sprintf("환경 %s의 배포 보호를 바꿨습니다: %s, 정지 시간 %d개(%s)", env.Name, approval, len(p.FreezeWindows), p.Timezone)
	for _, fw := range p.FreezeWindows {
		msg += fmt.Sprintf(" · %s %s–%s", dayNames(fw.Days), fw.Start, fw.End)
	}
	s.audit(r, "environment.protection_updated", env.ID, msg)
	s.Events.Emit(ctx, env.ProjectID, &env.ID, nil, "environment.protection_updated", msg)
	v, err := viewProtection(p)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func dayNames(days []int) string {
	names := []string{"일", "월", "화", "수", "목", "금", "토"}
	var out []string
	for _, d := range days {
		out = append(out, names[d])
	}
	return strings.Join(out, "·")
}

func actorName(r *http.Request) string {
	if p := principalFrom(r); p != nil {
		return p.display()
	}
	return ""
}

// approvalView는 승인하는 사람이 검토할 내용이다. 변수는 값 없이 바뀐 이름만 보인다.
type approvalView struct {
	Deployment  *store.Deployment `json:"deployment"`
	ServiceName string            `json:"service_name"`
	Environment string            `json:"environment"`
	// FirstDeploy면 비교할 현재 배포가 없다(changes는 비어 있다).
	FirstDeploy bool     `json:"first_deploy"`
	Changes     []string `json:"changes"`
}

func (s *Server) viewApproval(ctx context.Context, d *store.Deployment) (*approvalView, error) {
	t, err := s.Deploy.Load(ctx, d.InstanceID)
	if err != nil {
		return nil, err
	}
	v := &approvalView{Deployment: d, ServiceName: t.Service.Name, Environment: t.Env.Name, FirstDeploy: true, Changes: []string{}}
	if t.Instance.CurrentDeploymentID != nil {
		if cur, err := s.Store.GetDeployment(ctx, *t.Instance.CurrentDeploymentID); err == nil {
			v.FirstDeploy = false
			v.Changes = PendingChanges(&store.Instance{Spec: d.ReqSpec, Variables: d.VarsRaw}, cur)
			// 코드는 배포를 만들 때 스냅샷으로 고정된다. 편집 중인 코드가 아니라 스냅샷끼리 비교한다.
			if t.Service.SourceType == "function" && s.Store.DeploymentFunctionSHA(ctx, d.ID) != s.Store.DeploymentFunctionSHA(ctx, cur.ID) {
				v.Changes = append(v.Changes, PendingFunctionCode)
				sort.Strings(v.Changes)
			}
		}
	}
	return v, nil
}

func (s *Server) listPendingDeployments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	deps, err := s.Store.ListWaitingByEnv(ctx, r.PathValue("eid"))
	if err != nil {
		s.storeErr(w, err)
		return
	}
	s.Deploy.DescribeGates(ctx, deps...)
	out := []*approvalView{}
	for _, d := range deps {
		v, err := s.viewApproval(ctx, d)
		if err != nil {
			s.storeErr(w, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, 200, out)
}

func (s *Server) getApproval(w http.ResponseWriter, r *http.Request) {
	d, ok := s.loadDeployment(w, r)
	if !ok {
		return
	}
	s.Deploy.DescribeGates(r.Context(), d)
	v, err := s.viewApproval(r.Context(), d)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

const maxApprovalComment = 500

func approvalComment(w http.ResponseWriter, c string) (string, bool) {
	c = strings.TrimSpace(c)
	if len([]rune(c)) > maxApprovalComment {
		writeErr(w, 400, fmt.Sprintf("comment is limited to %d characters", maxApprovalComment))
		return "", false
	}
	return c, true
}

func commentSuffix(c string) string {
	if c == "" {
		return ""
	}
	return " (" + c + ")"
}

// approveDeployment는 검토한 내용(fingerprint)을 승인하고, override_freeze면 지금 정지 시간도 이 배포만 무시한다.
func (s *Server) approveDeployment(w http.ResponseWriter, r *http.Request) {
	d, ok := s.loadDeployment(w, r)
	if !ok {
		return
	}
	var in struct {
		Fingerprint    string `json:"fingerprint"`
		Comment        string `json:"comment"`
		OverrideFreeze bool   `json:"override_freeze"`
	}
	if !decode(w, r, &in) {
		return
	}
	comment, ok := approvalComment(w, in.Comment)
	if !ok {
		return
	}
	if in.Fingerprint == "" {
		writeErr(w, 400, "fingerprint is required (GET /api/deployments/{id}/approval shows what you are approving)")
		return
	}
	if in.OverrideFreeze && comment == "" {
		writeErr(w, 400, "a reason (comment) is required to override a freeze window")
		return
	}
	approved, overrode, released, err := s.Deploy.Approve(r.Context(), d.ID, deploy.Decision{By: actorName(r), Fingerprint: in.Fingerprint, Comment: comment, OverrideFreeze: in.OverrideFreeze})
	if err != nil {
		s.approvalErr(w, err)
		return
	}
	label := s.deploymentLabel(r.Context(), d.ID)
	if approved {
		s.audit(r, "deploy.approved", d.ID, label+" 배포를 승인했습니다"+commentSuffix(comment))
	}
	if overrode {
		s.audit(r, "deploy.freeze_overridden", d.ID, label+" 배포에서 정지 시간을 무시했습니다"+commentSuffix(comment))
	}
	s.writeDecision(w, r, d.ID, map[string]any{"approved": approved, "freeze_overridden": overrode, "released": released})
}

func (s *Server) rejectDeployment(w http.ResponseWriter, r *http.Request) {
	d, ok := s.loadDeployment(w, r)
	if !ok {
		return
	}
	var in struct {
		Comment string `json:"comment"`
	}
	if !decode(w, r, &in) {
		return
	}
	comment, ok := approvalComment(w, in.Comment)
	if !ok {
		return
	}
	if err := s.Deploy.Reject(r.Context(), d.ID, deploy.Decision{By: actorName(r), Comment: comment}); err != nil {
		s.approvalErr(w, err)
		return
	}
	s.audit(r, "deploy.rejected", d.ID, s.deploymentLabel(r.Context(), d.ID)+" 배포를 거절했습니다"+commentSuffix(comment))
	s.writeDecision(w, r, d.ID, map[string]any{"rejected": true})
}

func (s *Server) writeDecision(w http.ResponseWriter, r *http.Request, id string, out map[string]any) {
	d, err := s.Store.GetDeployment(r.Context(), id)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	s.Deploy.DescribeGates(r.Context(), d)
	out["deployment"] = d
	writeJSON(w, 200, out)
}

func (s *Server) approvalErr(w http.ResponseWriter, err error) {
	for _, conflict := range []error{deploy.ErrNotWaiting, deploy.ErrNothingToApprove, deploy.ErrApprovalChanged, deploy.ErrCommitUnresolved} {
		if errors.Is(err, conflict) {
			writeErr(w, 409, err.Error())
			return
		}
	}
	s.storeErr(w, err)
}

// deploymentLabel은 감사 기록에 남길 "서비스 (환경) 배포 @ 커밋"이다.
func (s *Server) deploymentLabel(ctx context.Context, id string) string {
	d, err := s.Store.GetDeployment(ctx, id)
	if err != nil {
		return id
	}
	label := id
	if t, err := s.Deploy.Load(ctx, d.InstanceID); err == nil {
		label = fmt.Sprintf("%s (%s) %s", t.Service.Name, t.Env.Name, id)
	}
	if d.CommitSHA != nil && len(*d.CommitSHA) >= 7 {
		label += " @ " + (*d.CommitSHA)[:7]
	}
	return label
}

// blockProtectedOperation은 보호된 환경에서 여러 단계 데이터베이스 작업을 시작해도 되는지 본다(deploy.OperationBlocked).
// 승인이 필요한 환경에서는 프로젝트 admin만 시작할 수 있고(시작이 곧 승인이다), 정지 시간에는 아무도 시작할 수 없다. 막았으면 true.
func (s *Server) blockProtectedOperation(w http.ResponseWriter, r *http.Request, envID string) bool {
	if s.Deploy == nil {
		return false
	}
	needsAdmin, until, err := s.Deploy.OperationBlocked(r.Context(), envID)
	switch {
	case err != nil:
		s.storeErr(w, err)
	case needsAdmin && grantLevel(r) < lvAdmin:
		writeErr(w, 403, "이 환경은 배포 승인이 필요해서 프로젝트 관리자만 이 작업을 시작할 수 있습니다")
	case until != nil:
		writeErr(w, 409, "배포 정지 시간입니다. "+until.Format("2006-01-02 15:04 UTC")+" 이후에 시작하거나 환경의 배포 보호 설정을 바꾸세요")
	default:
		return false
	}
	return true
}
