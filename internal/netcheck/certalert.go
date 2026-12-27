package netcheck

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"
)

// 인증서 알림. 확인할 때마다 노드가 실제로 내주는 인증서를 보고, 만료가 가까운데 갱신되지 않았거나 계속 잘못된 상태면
// OnCertAlert를 부른다. 같은 인증서의 같은 단계는 한 번만 알리고, 그 기록은 DB에 있어 서버를 다시 시작해도 되풀이하지 않는다.
//
// 정상적인 ACME 갱신을 알리지 않으려고 두 가지를 지킨다.
//   - Caddy는 수명의 1/3이 남으면 갱신한다(90일 인증서면 30일 전). 남은 기간이 수명의 1/4 이하일 때만 만료를 알리므로,
//     수명이 짧은 인증서(45일, 6일)는 갱신이 늦은 것이 분명한 단계만 쓴다.
//   - 새 도메인은 DNS가 붙은 뒤 발급까지 시간이 걸린다. 잘못된 상태가 CertInvalidGrace 동안 이어져야 알린다.

// 인증서 알림 종류.
const (
	CertAlertExpiring = "expiring"
	CertAlertInvalid  = "invalid"
)

// 인증서가 잘못된 이유(CertAlert.Reason).
const (
	CertReasonMissing   = "missing"   // 서버가 이 이름의 인증서를 내주지 않는다(발급 실패)
	CertReasonExpired   = "expired"   // 만료됐거나 아직 유효하지 않다
	CertReasonHostname  = "hostname"  // 다른 이름의 인증서다
	CertReasonUntrusted = "untrusted" // 신뢰할 수 없는 발급자다
)

// CertExpiryDays는 만료를 알리는 단계(남은 일수)다. 급한 단계부터 본다.
var CertExpiryDays = []int{1, 7, 14}

const (
	// CertInvalidGrace는 인증서가 잘못된 상태로 이만큼 이어져야 알리는 시간이다.
	CertInvalidGrace = time.Hour
	// certInvalidChecks는 그 사이에 필요한 최소 확인 수다.
	certInvalidChecks = 3
)

// caddyLocalCA는 Caddy 내부 CA(tls=internal) 발급자 이름의 앞부분이다.
const caddyLocalCA = "Caddy Local Authority"

// CertAlert는 알릴 인증서 문제 하나다.
type CertAlert struct {
	Kind       string // CertAlertExpiring | CertAlertInvalid
	Host       string
	InstanceID string
	Days       int       // expiring: 넘은 단계(14, 7, 1)
	NotAfter   time.Time // 인증서 만료 시각(인증서가 없으면 영)
	Reason     string    // invalid: CertReason*
}

// certInfo는 TLS 연결 한 번에서 본 인증서다.
type certInfo struct {
	status      string // valid | invalid | ""(연결 못 함)
	reason      string // invalid의 이유. 비면 일시적인 오류일 수 있어 알리지 않는다
	fingerprint string // leaf의 SHA-256. 인증서를 받지 못했으면 ""
	notBefore   time.Time
	notAfter    time.Time
}

// inspectCert는 raw 위에서 TLS handshake를 하고 host의 인증서를 검증한다.
func inspectCert(ctx context.Context, raw net.Conn, host string, roots *x509.CertPool, now time.Time) certInfo {
	// 검증에 실패한 인증서도 읽어야 이유와 fingerprint를 알 수 있다. 그래서 handshake는 검증 없이 하고 아래에서 직접 검증한다
	// (이 연결로는 아무 데이터도 주고받지 않는다).
	conn := tls.Client(raw, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: true})
	if err := conn.HandshakeContext(ctx); err != nil {
		// 서버가 TLS alert로 거절했으면 이 이름의 인증서가 없는 것이다. 그 밖(시간 초과, 끊김)은 일시적일 수 있다.
		var oe *net.OpError
		if errors.As(err, &oe) && oe.Op == "remote error" {
			return certInfo{status: "invalid", reason: CertReasonMissing}
		}
		return certInfo{status: "invalid"}
	}
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return certInfo{status: "invalid", reason: CertReasonMissing}
	}
	leaf := certs[0]
	sum := sha256.Sum256(leaf.Raw)
	info := certInfo{status: "valid", fingerprint: hex.EncodeToString(sum[:]), notBefore: leaf.NotBefore.UTC(), notAfter: leaf.NotAfter.UTC()}
	inter := x509.NewCertPool()
	for _, c := range certs[1:] {
		inter.AddCert(c)
	}
	_, err := leaf.Verify(x509.VerifyOptions{DNSName: host, Roots: roots, Intermediates: inter, CurrentTime: now})
	if err == nil {
		return info
	}
	info.status = "invalid"
	var inv x509.CertificateInvalidError
	var hn x509.HostnameError
	var sys x509.SystemRootsError
	switch {
	case errors.As(err, &sys): // 이 서버에 루트 인증서가 없다: 도메인 문제가 아니다
	case errors.As(err, &hn):
		info.reason = CertReasonHostname
	case strings.HasPrefix(leaf.Issuer.CommonName, caddyLocalCA): // tls=internal로 일부러 쓴 인증서
	case errors.As(err, &inv) && inv.Reason == x509.Expired:
		info.reason = CertReasonExpired
	default:
		info.reason = CertReasonUntrusted
	}
	return info
}

// expiryStage는 지금 알릴 만료 단계(일)다. 없으면 0이다.
func expiryStage(notBefore, notAfter, now time.Time) int {
	left, life := notAfter.Sub(now), notAfter.Sub(notBefore)
	for _, d := range CertExpiryDays {
		limit := time.Duration(d) * 24 * time.Hour
		if left <= limit && limit <= life/4 {
			return d
		}
	}
	return 0
}

func (c *Checker) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// alertCert는 확인 결과를 보고 필요하면 OnCertAlert를 부른다. 알린 기록을 먼저 남기므로 중간에 서버가 죽어도 두 번 알리지 않는다.
func (c *Checker) alertCert(ctx context.Context, t Target, info certInfo) {
	if c.OnCertAlert == nil || c.Store == nil || !t.CertAlerts {
		return
	}
	now := c.now()
	a := CertAlert{Host: normName(t.Host), InstanceID: t.InstanceID, NotAfter: info.notAfter}
	stage := ""
	var err error
	switch {
	case info.status == "valid":
		if err = c.Store.ClearCertInvalid(ctx, t.Host); err != nil {
			break
		}
		if a.Days = expiryStage(info.notBefore, info.notAfter, now); a.Days == 0 {
			return
		}
		a.Kind, stage = CertAlertExpiring, strconv.Itoa(a.Days)
	case info.status == "invalid" && info.reason != "":
		var since time.Time
		var checks int
		if since, checks, err = c.Store.MarkCertInvalid(ctx, t.Host, t.InstanceID, now, 3*c.maxInterval()); err != nil {
			break
		}
		if now.Sub(since) < CertInvalidGrace || checks < certInvalidChecks {
			return
		}
		a.Kind, a.Reason, stage = CertAlertInvalid, info.reason, CertAlertInvalid
	default:
		return
	}
	first := false
	if err == nil {
		first, err = c.Store.ClaimCertAlert(ctx, t.Host, t.InstanceID, info.fingerprint, stage, now)
	}
	if err != nil {
		if c.Log != nil {
			c.Log.Warn("certificate alert", "host", t.Host, "err", err)
		}
		return
	}
	if first {
		c.OnCertAlert(ctx, a)
	}
}
