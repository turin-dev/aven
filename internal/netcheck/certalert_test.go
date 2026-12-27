package netcheck

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/store"
)

const day = 24 * time.Hour

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	n    int64
}

func newTestCA(t *testing.T, name string) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, NotBefore: time.Unix(0, 0), NotAfter: time.Now().Add(100 * 365 * day),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return &testCA{cert: c, key: key, n: 1}
}

func (ca *testCA) issue(t *testing.T, host string, from time.Time, life time.Duration) *tls.Certificate {
	t.Helper()
	ca.n++
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(ca.n), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host}, NotBefore: from, NotAfter: from.Add(life),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// certBench는 net.Pipe로 만든 TLS 서버와 직접 움직이는 시계로 확인기를 돌린다.
type certBench struct {
	c      *Checker
	tg     Target
	now    time.Time
	cert   *tls.Certificate // nil이면 서버가 TLS alert로 거절한다
	down   bool             // 연결 실패
	broken bool             // handshake 중에 끊는다
	alerts []CertAlert
}

const benchHost = "app.example.com"

func newCertBench(t *testing.T, st *store.Store, instanceID string, ca *testCA, now time.Time) *certBench {
	b := &certBench{now: now}
	b.tg = Target{Host: benchHost, InstanceID: instanceID, IPv4: []string{"192.0.2.154"}, CertAlerts: true}
	roots := x509.NewCertPool()
	roots.AddCert(ca.cert)
	b.c = &Checker{Store: st, CheckCerts: true, Roots: roots, Now: func() time.Time { return b.now },
		Resolver:    &fakeResolver{ips: map[string][]string{benchHost: {"192.0.2.154"}}},
		OnCertAlert: func(_ context.Context, a CertAlert) { b.alerts = append(b.alerts, a) },
		CertDial: func(context.Context, string, string) (net.Conn, error) {
			if b.down {
				return nil, errors.New("connection refused")
			}
			cl, sv := net.Pipe()
			if b.broken {
				go func() { sv.Read(make([]byte, 1)); sv.Close() }()
				return cl, nil
			}
			cert := b.cert
			go func() {
				defer sv.Close()
				sv.SetDeadline(time.Now().Add(5 * time.Second))
				tls.Server(sv, &tls.Config{GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
					if cert == nil {
						return nil, errors.New("no certificate available")
					}
					return cert, nil
				}}).Handshake()
				sv.Read(make([]byte, 1)) // 클라이언트가 닫을 때까지
			}()
			return cl, nil
		}}
	return b
}

func (b *certBench) check() Result { return b.c.CheckAndRecord(context.Background(), b.tg) }

// run은 d 동안 step 간격으로 확인한다.
func (b *certBench) run(d, step time.Duration) {
	for end := b.now.Add(d); b.now.Before(end); b.now = b.now.Add(step) {
		b.check()
	}
}

func certStore(t *testing.T) (*store.Store, *store.Instance, string) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "aven.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	p := &store.Project{Name: "n"}
	env, err := st.CreateProject(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	svc := &store.Service{ProjectID: p.ID, Name: "web", SourceType: "image"}
	if err := st.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	in := &store.Instance{ServiceID: svc.ID, EnvironmentID: env.ID, Spec: store.Spec{Domains: []store.Domain{{Host: benchHost, Kind: "custom"}}}}
	if err := st.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	return st, in, path
}

func TestExpiryStage(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		life, left time.Duration
		want       int
	}{
		{90 * day, 30 * day, 0}, // Caddy가 갱신하기 시작하는 때
		{90 * day, 14*day + time.Hour, 0},
		{90 * day, 14 * day, 14},
		{90 * day, 7*day + time.Hour, 14},
		{90 * day, 7 * day, 7},
		{90 * day, 20 * time.Hour, 1},
		{45 * day, 14 * day, 0}, // 15일 전에 갱신하므로 14일은 정상 범위다
		{45 * day, 7 * day, 7},
		{160 * time.Hour, 50 * time.Hour, 0}, // 6일 인증서
		{160 * time.Hour, 23 * time.Hour, 1},
		{12 * time.Hour, time.Hour, 0},
	} {
		na := now.Add(tc.left)
		if got := expiryStage(na.Add(-tc.life), na, now); got != tc.want {
			t.Errorf("life %v left %v: %d, want %d", tc.life, tc.left, got, tc.want)
		}
	}
}

func TestCertExpiringOncePerThresholdAcrossRestart(t *testing.T) {
	st, in, path := certStore(t)
	ca := newTestCA(t, "Test CA")
	start := time.Now().Truncate(time.Second)
	b := newCertBench(t, st, in.ID, ca, start)
	b.cert = ca.issue(t, benchHost, start, 90*day)
	b.run(74*day, 12*time.Hour) // 갱신 시점(30일 전)을 지나도 14일 전까지는 조용하다
	if len(b.alerts) != 0 {
		t.Fatalf("early alerts: %+v", b.alerts)
	}
	b.run(4*day, 6*time.Hour)
	if len(b.alerts) != 1 || b.alerts[0].Days != 14 || b.alerts[0].Kind != CertAlertExpiring || b.alerts[0].InstanceID != in.ID {
		t.Fatalf("14 days: %+v", b.alerts)
	}
	// 서버를 다시 시작해도 같은 단계를 되풀이하지 않는다
	st.Close()
	st2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	b2 := newCertBench(t, st2, in.ID, ca, b.now)
	b2.cert = b.cert
	b2.check()
	if len(b2.alerts) != 0 {
		t.Fatalf("repeated after restart: %+v", b2.alerts)
	}
	b2.run(11*day+20*time.Hour, 4*time.Hour)
	if len(b2.alerts) != 2 || b2.alerts[0].Days != 7 || b2.alerts[1].Days != 1 {
		t.Fatalf("7 and 1 days: %+v", b2.alerts)
	}
	// 갱신된 인증서는 조용하고, 그 인증서가 또 갱신되지 않으면 다시 알린다
	b2.alerts = nil
	renewed := b2.now
	b2.cert = ca.issue(t, benchHost, renewed, 90*day)
	b2.run(2*day, 12*time.Hour)
	if len(b2.alerts) != 0 {
		t.Fatalf("after renewal: %+v", b2.alerts)
	}
	b2.now = renewed.Add(84 * day) // 오래 꺼져 있었으면 가장 급한 단계 하나만
	b2.check()
	b2.check()
	if len(b2.alerts) != 1 || b2.alerts[0].Days != 7 {
		t.Fatalf("next certificate: %+v", b2.alerts)
	}
}

func TestCertInvalidNeedsGraceAndAlertsOnce(t *testing.T) {
	st, in, _ := certStore(t)
	ca, other := newTestCA(t, "Test CA"), newTestCA(t, "Other CA")
	start := time.Now().Truncate(time.Second)
	b := newCertBench(t, st, in.ID, ca, start)

	// 새 도메인: 발급이 끝나기 전 50분 동안은 알리지 않는다
	b.run(50*time.Minute, 5*time.Minute)
	if st, _ := st.GetDomainState(context.Background(), benchHost); st.CertStatus != "invalid" {
		t.Fatalf("state: %+v", st)
	}
	b.cert = ca.issue(t, benchHost, start.Add(-time.Hour), 90*day)
	b.run(3*time.Hour, 10*time.Minute)
	if len(b.alerts) != 0 {
		t.Fatalf("issuance alerted: %+v", b.alerts)
	}
	// 인증서가 없는 상태가 이어지면 한 번, 복구된 뒤 다시 생기면 또 한 번
	for i := 1; i <= 2; i++ {
		good := b.cert
		b.cert = nil
		b.run(5*time.Hour, 10*time.Minute)
		if len(b.alerts) != i || b.alerts[i-1].Kind != CertAlertInvalid || b.alerts[i-1].Reason != CertReasonMissing {
			t.Fatalf("missing #%d: %+v", i, b.alerts)
		}
		b.cert = good
		b.check()
	}
	// 연결 실패나 끊김은 인증서 문제로 보지 않는다
	b.alerts = nil
	b.down = true
	b.run(3*time.Hour, 10*time.Minute)
	b.down, b.broken = false, true
	b.run(3*time.Hour, 10*time.Minute)
	b.broken = false
	if len(b.alerts) != 0 {
		t.Fatalf("network failure alerted: %+v", b.alerts)
	}
	for _, tc := range []struct {
		cert   *tls.Certificate
		reason string
	}{
		{ca.issue(t, "other.example.com", start, 90*day), CertReasonHostname},
		{other.issue(t, benchHost, start, 90*day), CertReasonUntrusted},
		{ca.issue(t, benchHost, start.Add(-90*day), 90*day), CertReasonExpired},
	} {
		b.alerts, b.cert = nil, tc.cert
		b.run(4*time.Hour, 10*time.Minute)
		if len(b.alerts) != 1 || b.alerts[0].Reason != tc.reason || b.alerts[0].NotAfter.IsZero() {
			t.Errorf("%s: %+v", tc.reason, b.alerts)
		}
	}
}

func TestCertInvalidRestartsAfterGap(t *testing.T) {
	st, in, _ := certStore(t)
	b := newCertBench(t, st, in.ID, newTestCA(t, "Test CA"), time.Now())
	b.run(30*time.Minute, 5*time.Minute)
	b.now = b.now.Add(48 * time.Hour) // 서버가 꺼져 있었다
	b.run(50*time.Minute, 5*time.Minute)
	if len(b.alerts) != 0 {
		t.Fatalf("alerted from a stale window: %+v", b.alerts)
	}
	b.run(30*time.Minute, 5*time.Minute)
	if len(b.alerts) != 1 {
		t.Fatalf("alerts: %+v", b.alerts)
	}
}

func TestCertAlertsSkipped(t *testing.T) {
	st, in, _ := certStore(t)
	now := time.Now()
	caddy := newTestCA(t, "Caddy Local Authority - ECC Intermediate")
	b := newCertBench(t, st, in.ID, newTestCA(t, "Test CA"), now)
	b.cert = caddy.issue(t, benchHost, now, 12*time.Hour) // tls=internal인 원격 노드
	b.run(3*time.Hour, 10*time.Minute)
	b.cert = nil
	b.tg.CertAlerts = false // 멈춘 서비스 등
	b.run(3*time.Hour, 10*time.Minute)
	b.tg.CertAlerts, b.tg.InstanceID = true, "ins_other" // 다른 인스턴스로 옮겨진 호스트의 늦은 결과
	b.run(3*time.Hour, 10*time.Minute)
	if len(b.alerts) != 0 {
		t.Fatalf("alerts: %+v", b.alerts)
	}
}
