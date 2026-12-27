package api

import (
	"context"
	"fmt"

	"github.com/turin-dev/aven/internal/netcheck"
	"github.com/turin-dev/aven/internal/proxy"
	"github.com/turin-dev/aven/internal/store"
)

// certAlertable은 이 도메인의 인증서 문제를 알릴지다. 공인 인증서를 기대할 수 없는 도메인은 뺀다.
//   - tls=off, tls=internal, 그리고 도메인에 값이 없을 때 로컬 노드의 AVEN_TLS가 그 둘인 경우
//   - 라우트가 없는 서비스(멈춤, 배포한 적 없음): proxy가 인증서를 갱신하지 않는다
func (s *Server) certAlertable(in *store.Instance, d store.Domain, nodes []nodeIP) bool {
	mode := proxy.TLSMode(d.TLS)
	if mode == "" {
		for _, n := range nodes {
			if n.id == store.LocalNodeID && s.ProxyTLS != "" {
				mode = s.ProxyTLS
			}
		}
	}
	if mode == proxy.TLSOff || mode == proxy.TLSInternal {
		return false
	}
	if d.Redirect != nil || d.Upstream != "" {
		return true // 배포 상태와 무관하게 라우팅한다
	}
	switch in.Status {
	case store.InstOnline, store.InstDeploying, store.InstCrashed, store.InstSleeping:
		return in.CurrentDeploymentID != nil
	}
	return false
}

// EmitCertAlert는 netcheck가 찾은 인증서 문제를 그 도메인의 서비스 이벤트로 낸다(netcheck.Checker.OnCertAlert).
func (s *Server) EmitCertAlert(ctx context.Context, a netcheck.CertAlert) {
	if s.Events == nil {
		return
	}
	in, err := s.Store.GetInstance(ctx, a.InstanceID)
	if err != nil {
		return
	}
	svc, err := s.Store.GetService(ctx, in.ServiceID)
	if err != nil {
		return
	}
	if a.Kind == netcheck.CertAlertExpiring {
		s.Events.Emit(ctx, svc.ProjectID, &in.EnvironmentID, &svc.ID, "domain.cert_expiring",
			fmt.Sprintf("도메인 %s의 인증서가 %d일 안에 만료됩니다 (%s). 자동 갱신이 되지 않고 있습니다. DNS와 80·443 포트를 확인하세요",
				a.Host, a.Days, a.NotAfter.UTC().Format("2006-01-02 15:04 UTC")))
		return
	}
	reason := "신뢰할 수 없는 발급자의 인증서입니다"
	switch a.Reason {
	case netcheck.CertReasonMissing:
		reason = "인증서가 발급되지 않았습니다"
	case netcheck.CertReasonExpired:
		reason = "인증서의 유효 기간이 아닙니다 (만료 " + a.NotAfter.UTC().Format("2006-01-02 15:04 UTC") + ")"
	case netcheck.CertReasonHostname:
		reason = "다른 이름의 인증서입니다"
	}
	s.Events.Emit(ctx, svc.ProjectID, &in.EnvironmentID, &svc.ID, "domain.cert_invalid",
		fmt.Sprintf("도메인 %s의 HTTPS 인증서가 올바르지 않습니다: %s. DNS와 80·443 포트를 확인하세요", a.Host, reason))
}
