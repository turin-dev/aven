package deploy

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/logbook"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/vars"
)

// 배포 게이트: 새 배포는 모두 Enqueue를 지나고, CI·승인·정지 시간 중 하나라도 풀리지 않았으면 waiting으로 남는다.
// 큐에 넣는 길은 advance 하나뿐이다. advance는 이유마다 따로 저장된 상태와 Enqueue가 하는 검사(정지, 배포 차단, 출처, 노드)를
// 모두 다시 확인하므로 CI 성공이 승인되지 않은 배포를 풀 수 없다. 대기 상태는 DB에만 있어 재시작 뒤에도 GateLoop가 이어서 확인한다.
//
// 예외(FreezeExempt)는 셋이다.
//   - 롤백: 정지 시간을 보지 않는다. 승인은 대상 배포가 이 환경에서 승인됐을 때만 물려받는다.
//   - EnqueueOpts.Operation: 시작할 때 이미 권한과 정지 시간을 확인한 여러 단계 작업(DB 업그레이드, HA)의 배포다.
//   - deploy.region으로 노드를 옮기며 다시 만든 배포: 이미 시작한 배포의 연속이다.

var (
	ErrNotWaiting       = errors.New("this deployment is not waiting")
	ErrNothingToApprove = errors.New("this deployment does not need an approval or a freeze override")
	ErrApprovalChanged  = errors.New("the commit or settings of this deployment changed since you reviewed it. Review it again")
	ErrCommitUnresolved = errors.New("the commit to deploy could not be determined, so it cannot be approved")
	// errReferencesChanged는 승인한 배포를 빌드하는 동안 참조하는 변수가 바뀌었을 때다.
	errReferencesChanged = errors.New("a shared variable or another service's variable that this deployment references changed after it was approved. Deploy again and have it approved")
)

// operationApproval은 여러 단계 작업(EnqueueOpts.Operation)의 ApprovedFingerprint다. 작업은 시작할 때 한 번만 확인하고 스스로
// 배선 변수를 바꾸며 진행하므로, 내용이 바뀌었다고(또는 그사이 승인 설정을 켰다고) 중간에 멈추면 안 된다.
const operationApproval = "operation"

// GateInterval은 대기 중인 배포를 다시 확인하는 주기다.
const GateInterval = 30 * time.Second

// GateLoop는 시작할 때와 GateInterval마다 대기 중인 배포를 다시 확인한다(정지 시간 종료, 놓친 CI 웹훅, 서버 재시작).
func (m *Manager) GateLoop(ctx context.Context) {
	t := time.NewTicker(GateInterval)
	defer t.Stop()
	for {
		m.GateOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// GateOnce는 대기 중인 모든 배포를 한 번 확인한다.
func (m *Manager) GateOnce(ctx context.Context) {
	m.holdStuck(ctx)
	ws, err := m.Store.ListWaitingIDs(ctx) // id만 읽는다: 변수를 복호화하지 못하는 배포 하나가 나머지를 막지 않게 한다
	if err != nil {
		m.log().Warn("list waiting deployments", "err", err)
		return
	}
	m.startRetry.keepWaiting(ws)
	paused := len(ws) > 0 && m.webhooksPaused(ctx)
	for _, id := range ws {
		if ctx.Err() != nil {
			return
		}
		if paused {
			if d, err := m.Store.GetDeployment(ctx, id); err == nil && (gitPushTrigger(d.Trigger) || d.Trigger == TriggerWebhook) {
				continue // 점검이 끝난 뒤 다시 확인한다
			}
		}
		if _, err := m.advance(ctx, id, false); err != nil {
			m.log().Warn("release waiting deployment", "deployment", id, "err", err)
		}
	}
}

// SettingMaintenance는 점검 모드 설정의 key다(settings 표, api의 maintenanceState).
const SettingMaintenance = "owner.maintenance"

// webhooksPaused는 웹훅 배포를 멈춘 점검 모드인지다. 그동안에는 점검 전에 받은 웹훅 배포도 저절로 시작하지 않는다.
func (m *Manager) webhooksPaused(ctx context.Context) bool {
	raw, err := m.Store.GetSetting(ctx, SettingMaintenance)
	if err != nil {
		return !errors.Is(err, store.ErrNotFound)
	}
	var s struct {
		Enabled       bool `json:"enabled"`
		PauseWebhooks bool `json:"pause_webhooks"`
	}
	return json.Unmarshal([]byte(raw), &s) == nil && s.Enabled && s.PauseWebhooks
}

// newGate는 새 배포의 대기 이유를 정한다. o.Status가 waiting이면 CI를 기다린다는 뜻이다.
func (m *Manager) newGate(ctx context.Context, in *store.Instance, o EnqueueOpts, now time.Time) (*store.DeployGate, error) {
	p, err := m.Store.GetEnvironmentProtection(ctx, in.EnvironmentID)
	if err != nil {
		return nil, err
	}
	g := &store.DeployGate{Salt: store.RandomSecret(32), RequestedBy: requesterOf(ctx, o), WaitingFor: []string{},
		FreezeExempt: o.Operation || o.rollbackOf != "" || o.continues != "", DependsOn: o.DependsOn}
	if o.Operation {
		g.ApprovedFingerprint = operationApproval
	}
	if o.Status == store.DepWaiting {
		g.CI = store.GatePending
	}
	if prev := cmpOr(o.continues, o.rollbackOf); prev != "" {
		old, err := m.Store.GetDeployGate(ctx, prev)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if old != nil {
			if o.continues != "" {
				g.RequestedBy, g.DependsOn = old.RequestedBy, old.DependsOn
				if old.ApprovedFingerprint == operationApproval {
					g.ApprovedFingerprint = operationApproval
				}
			}
			if old.Approval == store.GateApproved {
				g.Approval, g.DecidedBy, g.DecidedAt, g.Comment = old.Approval, old.DecidedBy, old.DecidedAt, old.Comment
			}
		}
	}
	if p.RequireApproval && g.Approval == "" {
		g.Approval = store.GatePending
		if o.Operation {
			g.Approval, g.DecidedBy, g.DecidedAt = store.GateApproved, g.RequestedBy, &now
		}
	}
	g.WaitingFor, err = m.gateReasons(ctx, m.Store, nil, g, p, now)
	return g, err
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// requesterOf는 화면에 보일 요청자다: 웹훅이 알려 준 GitHub 사용자, API 요청의 사용자, 없으면 aven 자신(이미지 업데이트 등).
func requesterOf(ctx context.Context, o EnqueueOpts) string {
	if o.RequestedBy != "" {
		return o.RequestedBy
	}
	if a := events.ActorFrom(ctx); a != "" {
		return a
	}
	return "aven (" + o.Trigger + ")"
}

// gateReasons는 배포가 지금 기다려야 하는 이유다. d가 nil이면 아직 만들기 전이라 승인 내용은 비교하지 않는다.
// 승인을 기다리기 시작한 배포는 나중에 승인 설정을 꺼도 사람이 결정할 때까지 기다린다. 정지 시간은 항상 지금 설정으로 본다.
func (m *Manager) gateReasons(ctx context.Context, st *store.Store, d *store.Deployment, g *store.DeployGate, p *store.EnvironmentProtection, now time.Time) ([]string, error) {
	out := []string{}
	if g.CI == store.GatePending {
		out = append(out, store.WaitCI)
	}
	switch {
	case g.ApprovedFingerprint == operationApproval:
	case g.Approval == store.GateApproved:
		if d != nil {
			fp, err := m.fingerprint(ctx, st, d, g)
			if err != nil {
				return nil, err
			}
			if !hmac.Equal([]byte(fp), []byte(g.ApprovedFingerprint)) {
				out = append(out, store.WaitApproval)
			}
		}
	case g.Approval != "" || p.RequireApproval:
		out = append(out, store.WaitApproval)
	}
	for _, dep := range g.DependsOn {
		s, err := st.DependencyStatus(ctx, dep.DeploymentID)
		if err != nil {
			return nil, err
		}
		if s != store.DepLive {
			out = append(out, store.WaitDependency)
			break
		}
	}
	g.FrozenUntil = nil
	if !g.FreezeExempt {
		until, frozen, err := p.FrozenAt(now)
		if err != nil {
			return nil, err
		}
		if frozen && (g.FreezeOverrideUntil == nil || !now.Before(*g.FreezeOverrideUntil)) {
			g.FrozenUntil = &until
			out = append(out, store.WaitFreeze)
		}
	}
	return out, nil
}

// failedDependency는 의존하는 배포 중 live가 되지 못하고 끝난 것이 있으면 이 배포를 건너뛸 이유다.
func (m *Manager) failedDependency(ctx context.Context, d *store.Deployment) (string, error) {
	g, err := gateOf(ctx, m.Store, d)
	if err != nil {
		return "", err
	}
	for _, dep := range g.DependsOn {
		s, err := m.Store.DependencyStatus(ctx, dep.DeploymentID)
		if err != nil {
			return "", err
		}
		if s.Terminal() && s != store.DepLive {
			return fmt.Sprintf("dependency %s did not become live (%s)", dep.Name, s), nil
		}
	}
	return "", nil
}

// fingerprint는 승인하는 내용(커밋, 이미지, 업로드, 설정, 변수, 변수가 참조하는 공유 변수와 다른 서비스의 변수)의 지문이다.
// 배포마다 다른 비밀 salt로 HMAC을 만들어, 지문만 보고 변수 값을 추측할 수 없게 한다.
// "전체.참조" 두 부분이다. 실행 중인 배포는 이미지와 설정이 채워져 전체 지문이 달라지므로 참조 부분만 다시 비교한다(checkApprovedReferences).
func (m *Manager) fingerprint(ctx context.Context, st *store.Store, d *store.Deployment, g *store.DeployGate) (string, error) {
	refs, err := referencedValues(ctx, st, d)
	if err != nil {
		return "", err
	}
	in := map[string]any{"commit": d.CommitSHA, "branch": d.Branch, "image": d.Image, "source": d.Source, "spec": d.Spec, "vars": d.VarsRaw,
		"force_build": d.ForceBuild, "references": refs}
	if p, ok := strings.CutPrefix(d.Source, "upload:"); ok {
		in["upload"] = "missing" // 파일이 사라졌으면 승인이 맞지 않게 되고, 배포는 소스를 풀 때 실패한다
		if fi, err := os.Stat(p); err == nil {
			in["upload"] = fmt.Sprint(fi.Size(), fi.ModTime().UnixNano())
		}
	}
	all, err := gateMAC(g, "deployment", in)
	if err != nil {
		return "", err
	}
	ref, err := gateMAC(g, "references", refs)
	return all + "." + ref, err
}

func gateMAC(g *store.DeployGate, purpose string, v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(g.Salt))
	mac.Write([]byte(purpose + ":"))
	mac.Write(b)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// checkApprovedReferences는 실행 중인 배포가 참조하는 변수가 승인할 때와 같은지 본다. 참조는 빌드가 끝난 뒤에 지금 값으로
// 해석하므로, 시작할 때(startable)만 확인하면 빌드하는 동안 바꾼 값이 승인 없이 배포된다.
func (m *Manager) checkApprovedReferences(ctx context.Context, d *store.Deployment) error {
	g, err := gateOf(ctx, m.Store, d)
	if err != nil {
		return err
	}
	if g.Approval != store.GateApproved || g.ApprovedFingerprint == operationApproval {
		return nil
	}
	refs, err := referencedValues(ctx, m.Store, d)
	if err != nil {
		return err
	}
	got, err := gateMAC(g, "references", refs)
	if err != nil {
		return err
	}
	if _, want, _ := strings.Cut(g.ApprovedFingerprint, "."); !hmac.Equal([]byte(got), []byte(want)) {
		return errReferencesChanged
	}
	return nil
}

// referencedValues는 배포 변수가 (다른 참조를 거쳐서라도) 가리키는 공유 변수와 다른 서비스 변수의 원본 값이다.
// 배포 스냅샷 밖에 있어 승인 뒤에 바뀔 수 있는 값이다. aven이 만드는 값(주소, 포트)은 넣지 않는다.
func referencedValues(ctx context.Context, st *store.Store, d *store.Deployment) (map[string]string, error) {
	out := map[string]string{}
	var queue []string
	push := func(self, value string) {
		for _, r := range vars.References(value) {
			if !strings.Contains(r, ".") {
				if self == "" {
					continue // 같은 배포의 변수는 이미 스냅샷에 있다
				}
				r = self + "." + r
			}
			queue = append(queue, r)
		}
	}
	for _, v := range d.VarsRaw {
		push("", v)
	}
	if len(queue) == 0 {
		return out, nil
	}
	shared, err := st.GetSharedVars(ctx, d.EnvironmentID)
	if err != nil {
		return nil, err
	}
	svc, err := st.GetService(ctx, d.ServiceID)
	if err != nil {
		return nil, err
	}
	svcs, err := st.ListServices(ctx, svc.ProjectID)
	if err != nil {
		return nil, err
	}
	loaded := map[string]map[string]string{"shared": shared, svc.Name: d.VarsRaw}
	for len(queue) > 0 {
		ref := queue[0]
		queue = queue[1:]
		if _, seen := out[ref]; seen {
			continue
		}
		scope, name, _ := strings.Cut(ref, ".")
		vs, ok := loaded[scope]
		if !ok {
			if i := slices.IndexFunc(svcs, func(s *store.Service) bool { return s.Name == scope }); i >= 0 {
				in, err := st.GetInstanceFor(ctx, svcs[i].ID, d.EnvironmentID)
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					return nil, err
				}
				if in != nil {
					vs = in.Variables
				}
			}
			loaded[scope] = vs
		}
		v, ok := vs[name]
		if !ok {
			out[ref] = ""
			continue
		}
		out[ref] = "=" + v
		if scope == "shared" {
			push("shared", v)
		} else {
			push(scope, v)
		}
	}
	return out, nil
}

// saveGate는 새 배포와 같은 트랜잭션에서 게이트를 저장한다. 만들 때 이미 승인된 배포(롤백, 작업)는 저장된 내용의 지문을 남긴다.
func (m *Manager) saveGate(ctx context.Context, tx *store.Store, d *store.Deployment, g *store.DeployGate) error {
	g.DeploymentID = d.ID
	if g.Approval == store.GateApproved && g.ApprovedFingerprint != operationApproval {
		saved, err := tx.GetDeployment(ctx, d.ID)
		if err != nil {
			return err
		}
		if g.ApprovedFingerprint, err = m.fingerprint(ctx, tx, saved, g); err != nil {
			return err
		}
	}
	return tx.SaveDeployGate(ctx, g)
}

// gateOf는 배포의 게이트다. 기록이 없는 배포는 CI를 기다리던 것으로 본다(이유를 모른 채 풀지 않는다).
func gateOf(ctx context.Context, st *store.Store, d *store.Deployment) (*store.DeployGate, error) {
	g, err := st.GetDeployGate(ctx, d.ID)
	if !errors.Is(err, store.ErrNotFound) {
		return g, err
	}
	g = &store.DeployGate{DeploymentID: d.ID, Salt: store.RandomSecret(32), WaitingFor: []string{}}
	if d.Status == store.DepWaiting {
		g.CI = store.GatePending
	}
	return g, nil
}

// DescribeGates는 배포들에 요청자와 대기 이유를 채운다. 대기 중이면 지금 기준으로 이유와 승인할 내용의 지문을 계산한다.
func (m *Manager) DescribeGates(ctx context.Context, deps ...*store.Deployment) {
	ids := make([]string, 0, len(deps))
	for _, d := range deps {
		ids = append(ids, d.ID)
	}
	gates, err := m.Store.ListDeployGates(ctx, ids)
	if err != nil {
		m.log().Warn("deployment gates", "err", err)
		return
	}
	now := time.Now().UTC()
	for _, d := range deps {
		d.Gate = gates[d.ID]
		if d.Status != store.DepWaiting || d.Gate == nil {
			continue
		}
		p, err := m.Store.GetEnvironmentProtection(ctx, d.EnvironmentID)
		if err == nil {
			d.Gate.WaitingFor, err = m.gateReasons(ctx, m.Store, d, d.Gate, p, now)
		}
		if err == nil {
			d.Gate.Fingerprint, err = m.fingerprint(ctx, m.Store, d, d.Gate)
		}
		if err != nil {
			m.log().Warn("deployment gate", "deployment", d.ID, "err", err)
		}
		if d.Gate.WaitingFor == nil {
			d.Gate.WaitingFor = []string{}
		}
		if err != nil || m.startRetry.isUnchecked(d.ID) {
			d.Gate.WaitingFor = append(d.Gate.WaitingFor, store.WaitStatusCheck)
		}
	}
}

// ReleaseWaiting은 CI 실행의 상태가 바뀌었을 때 그 커밋을 기다리던 배포를 다시 확인한다. 큐에 넣었으면 true.
func (m *Manager) ReleaseWaiting(ctx context.Context, depID string) (bool, error) {
	return m.advance(context.WithoutCancel(ctx), depID, true)
}

// advance는 tryAdvance를 하고, 저장소 오류로 확인하지 못했는지를 화면에 보일 대기 이유로 기억한다.
func (m *Manager) advance(parent context.Context, depID string, ciNow bool) (bool, error) {
	released, err := m.tryAdvance(parent, depID, ciNow)
	m.startRetry.setUnchecked(depID, err != nil && !errors.Is(err, store.ErrNotFound))
	return released, err
}

// tryAdvance는 대기 중인 배포의 모든 조건을 다시 확인하고, 다 풀렸으면 큐에 넣는다. ciNow면 CI를 주기와 상관없이 바로 묻는다.
// parent가 끝나면(서버 종료) CI를 묻다가 멈추고 배포는 그대로 기다리게 둔다. 그 밖의 단계는 끝까지 한다.
func (m *Manager) tryAdvance(parent context.Context, depID string, ciNow bool) (bool, error) {
	ctx := context.WithoutCancel(parent)
	now := time.Now().UTC()
	d, err := m.Store.GetDeployment(ctx, depID)
	if err != nil || d.Status != store.DepWaiting {
		return false, err
	}
	if reason, err := m.failedDependency(ctx, d); err != nil {
		return false, err
	} else if reason != "" {
		_, err := m.SkipWaiting(ctx, depID, reason)
		return false, err
	}
	g, reasons, err := m.refreshGate(ctx, d, now)
	if err != nil {
		return false, err
	}
	others := slices.DeleteFunc(slices.Clone(reasons), func(r string) bool { return r == store.WaitCI })
	// 통과한 CI는 배포 직전에 한 번 더 확인한다: 승인을 기다리는 동안 다시 돌린 CI가 실패했을 수 있다.
	if g.CI == store.GatePending && (ciNow || m.ciDue(ctx, d, g, now)) || g.CI == store.GatePassed && (ciNow || len(others) == 0) {
		state, detail := m.checkCI(parent, d, now)
		if parent.Err() != nil {
			return false, nil
		}
		if state == CIFail {
			reason := "CI 실패"
			if detail != "" {
				reason += ": " + detail
			}
			_, err := m.SkipWaiting(ctx, depID, reason)
			return false, err
		}
		if err := m.Store.SetDeployGateCI(ctx, depID, string(state), detail, now); err != nil {
			return false, err
		}
		if state != CIPass {
			return false, nil
		}
	} else if g.CI == store.GatePending {
		return false, nil
	}
	if len(others) > 0 {
		return false, nil
	}
	if err := m.recheckEnqueue(ctx, d); err != nil {
		if !rejectsDeploy(err) {
			return false, err
		}
		// Enqueue였다면 만들지 않았을 배포다. 풀린 뒤에 오래된 코드가 갑자기 나가지 않게 여기서 끝낸다.
		_, serr := m.SkipWaiting(ctx, depID, err.Error())
		return false, serr
	}
	queued, newer := false, false
	err = m.Store.Tx(ctx, func(tx *store.Store) error {
		cur, err := tx.GetDeployment(ctx, depID)
		if err != nil || cur.Status != store.DepWaiting {
			return err
		}
		g, err := gateOf(ctx, tx, cur)
		if err != nil {
			return err
		}
		p, err := tx.GetEnvironmentProtection(ctx, cur.EnvironmentID)
		if err != nil {
			return err
		}
		if reasons, err := m.gateReasons(ctx, tx, cur, g, p, time.Now().UTC()); err != nil || len(reasons) > 0 {
			return err
		}
		if newer, err = tx.HasNewerDeployment(ctx, cur); err != nil || newer {
			return err
		}
		if g.RestoreVariables {
			in, err := tx.GetInstance(ctx, cur.InstanceID)
			if err != nil {
				return err
			}
			in.Variables = cur.VarsRaw
			if err := tx.UpdateInstanceConfig(ctx, in); err != nil {
				return err
			}
		}
		queued, err = tx.TransitionDeployment(ctx, depID, store.DepWaiting, store.DepQueued, nil)
		d = cur
		return err
	})
	if err != nil {
		return false, err
	}
	if newer {
		m.finishFrom(ctx, d, store.DepWaiting, store.DepRemoved, supersededMsg)
		return false, nil
	}
	if !queued {
		return false, nil
	}
	d.Status = store.DepQueued
	m.notifyStatus(d)
	m.dispatch(d.InstanceID, d.ID)
	return true, nil
}

const supersededMsg = "superseded by a newer deployment"

// refreshGate는 게이트를 지금 설정에 맞춘다: 나중에 켠 승인 설정을 적용하고, 승인한 내용이 바뀌었으면 승인을 취소한다.
func (m *Manager) refreshGate(ctx context.Context, d *store.Deployment, now time.Time) (*store.DeployGate, []string, error) {
	var g *store.DeployGate
	var reasons []string
	ask := ""
	err := m.Store.Tx(ctx, func(tx *store.Store) error {
		var err error
		if g, err = gateOf(ctx, tx, d); err != nil {
			return err
		}
		p, err := tx.GetEnvironmentProtection(ctx, d.EnvironmentID)
		if err != nil {
			return err
		}
		if reasons, err = m.gateReasons(ctx, tx, d, g, p, now); err != nil {
			return err
		}
		if !slices.Contains(reasons, store.WaitApproval) || g.Approval == store.GatePending {
			return nil
		}
		ask = "승인이 필요합니다"
		if g.Approval == store.GateApproved {
			ask = "승인한 뒤 설정이 바뀌어 다시 승인해야 합니다"
		}
		g.Approval, g.ApprovedFingerprint, g.DecidedBy, g.DecidedAt, g.Comment = store.GatePending, "", "", nil, ""
		return tx.SaveDeployGate(ctx, g)
	})
	if err == nil && ask != "" {
		m.emitDeploy(ctx, d, "deploy.approval_required", ask)
	}
	return g, reasons, err
}

// recheckEnqueue는 Enqueue가 하는 검사를 저장된 배포로 다시 한다.
func (m *Manager) recheckEnqueue(ctx context.Context, d *store.Deployment) error {
	in, err := m.Store.GetInstance(ctx, d.InstanceID)
	if err != nil {
		return err
	}
	if d.Image == nil {
		in.Spec = d.Spec // 빌드하거나 받을 소스는 지금 인스턴스 설정이 아니라 배포 스냅샷이다(출처 제한 검사)
	}
	return m.checkEnqueue(ctx, in, EnqueueOpts{Trigger: d.Trigger, Spec: &d.Spec, Source: d.Source}, d.NodeID)
}

// rejectsDeploy는 err가 배포를 거절하는 결정인지다(아니면 DB 오류 같은 일시적인 실패라 다시 시도한다).
func rejectsDeploy(err error) bool {
	return errors.Is(err, ErrProjectSuspended) || errors.Is(err, ErrNodeUnavailable) || errors.Is(err, store.ErrDeploymentSourceRestricted) || errors.Is(err, store.ErrNotFound)
}

// startable은 worker가 배포를 시작하기 직전의 확인이다. 앞선 배포를 기다리는 동안 정지 시간이 시작됐거나, 배포가 차단됐거나,
// 승인한 설정이 바뀌었으면 시작하지 않는다. 저장소 오류로 확인하지 못했으면 waiting으로 돌려 GateLoop가 다시 확인하게 한다.
func (m *Manager) startable(ctx context.Context, d *store.Deployment) bool {
	in, err := m.Store.GetInstance(ctx, d.InstanceID)
	if errors.Is(err, store.ErrNotFound) {
		return true // 지운 서비스는 execute가 처리한다
	}
	if err == nil {
		err = m.checkSuspended(ctx, in)
	}
	if err == nil {
		err = m.checkDeployBlocked(ctx, in)
	}
	var reasons []string
	if err == nil {
		_, reasons, err = m.refreshGate(ctx, d, time.Now().UTC())
	}
	if err != nil && rejectsDeploy(err) {
		if m.finishQueued(ctx, d, store.DepSkipped, err.Error()) {
			m.emitDeploy(ctx, d, "deploy.skipped", err.Error()+" — 배포하지 않습니다")
		}
		return false
	}
	if err != nil {
		m.log().Warn("check deployment before start", "deployment", d.ID, "err", err)
	} else if len(reasons) == 0 {
		return true
	}
	if newer, err := m.Store.HasNewerDeployment(ctx, d); err == nil && newer {
		m.finishQueued(ctx, d, store.DepRemoved, supersededMsg)
		return false
	}
	if err != nil {
		if m.holdForRetry(ctx, d.ID) {
			d.Status = store.DepWaiting
			if d.Gate == nil {
				d.Gate = &store.DeployGate{WaitingFor: []string{store.WaitStatusCheck}}
			}
			m.notifyStatus(d)
			m.emitWaiting(ctx, d, []string{store.WaitStatusCheck})
		}
		return false
	}
	ok, err := m.Store.TransitionDeployment(ctx, d.ID, store.DepQueued, store.DepWaiting, nil)
	if err != nil {
		ok = m.holdForRetry(ctx, d.ID)
	}
	if ok {
		d.Status = store.DepWaiting
		m.notifyStatus(d)
		m.emitWaiting(ctx, d, reasons)
	}
	return false
}

// emitWaiting은 기다리는 이유마다 이벤트를 하나씩 낸다(CI는 deploy.waiting, 승인과 정지는 따로 구독할 수 있다).
func (m *Manager) emitWaiting(ctx context.Context, d *store.Deployment, reasons []string) {
	by := ""
	if d.Gate != nil && d.Gate.RequestedBy != "" {
		by = " (요청: " + d.Gate.RequestedBy + ")"
	}
	for _, r := range reasons {
		switch r {
		case store.WaitCI:
			m.emitDeploy(ctx, d, "deploy.waiting", "CI 결과를 기다립니다")
		case store.WaitDependency:
			m.emitDeploy(ctx, d, "deploy.waiting", "의존하는 서비스의 배포가 끝나기를 기다립니다")
		case store.WaitStatusCheck:
			m.emitDeploy(ctx, d, "deploy.waiting", "배포 상태를 확인하지 못해 다시 시도합니다")
		case store.WaitApproval:
			m.emitDeploy(ctx, d, "deploy.approval_required", "배포 승인을 기다립니다"+by)
		case store.WaitFreeze:
			m.emitDeploy(ctx, d, "deploy.frozen", "배포 정지 시간이라 끝날 때까지 기다립니다"+by)
		}
	}
}

func (m *Manager) emitDeploy(ctx context.Context, d *store.Deployment, kind, msg string) {
	if t, err := m.Load(ctx, d.InstanceID); err == nil {
		m.emit(events.WithDeployment(ctx, d.ID), t, kind, fmt.Sprintf("%s (%s): %s%s", t.Service.Name, t.Env.Name, msg, commitSuffix(d)))
	}
}

// Decision은 대기 중인 배포에 대한 프로젝트 admin의 결정이다. 권한은 API가 확인한다.
type Decision struct {
	By             string // 표시 이름
	Fingerprint    string // 검토한 내용의 지문(DeployGate.Fingerprint)
	Comment        string
	OverrideFreeze bool // 지금 정지 시간을 이 배포만 무시한다. Comment(이유)가 있어야 한다
}

// Approve는 검토한 내용 그대로를 승인하거나(그리고) 지금 정지 시간을 무시하게 한다. 남은 이유가 없으면 바로 큐에 넣는다.
// overrode는 정지 시간을 무시하기로 기록했는지, released는 큐에 넣었는지다.
func (m *Manager) Approve(ctx context.Context, depID string, dec Decision) (approved, overrode, released bool, err error) {
	d, err := m.Store.GetDeployment(ctx, depID)
	if err != nil {
		return false, false, false, err
	}
	if d.Status != store.DepWaiting {
		return false, false, false, ErrNotWaiting
	}
	// 차단·정지된 서비스는 승인하지 않고 그대로 둔다(풀린 뒤에 승인할 수 있다).
	if err := m.recheckEnqueue(ctx, d); err != nil {
		return false, false, false, err
	}
	if m.needsCommit(ctx, d) {
		sha, err := m.remoteHead(ctx, d.ServiceID, &d.Spec)
		if err != nil {
			return false, false, false, fmt.Errorf("%w: %v", ErrCommitUnresolved, err)
		}
		if _, err := m.Store.SetWaitingCommit(ctx, depID, sha); err != nil {
			return false, false, false, err
		}
		return false, false, false, ErrApprovalChanged // 승인하는 사람이 커밋을 아직 보지 못했다
	}
	now := time.Now().UTC()
	err = m.Store.Tx(ctx, func(tx *store.Store) error {
		cur, err := tx.GetDeployment(ctx, depID)
		if err != nil {
			return err
		}
		if cur.Status != store.DepWaiting {
			return ErrNotWaiting
		}
		g, err := gateOf(ctx, tx, cur)
		if err != nil {
			return err
		}
		p, err := tx.GetEnvironmentProtection(ctx, cur.EnvironmentID)
		if err != nil {
			return err
		}
		reasons, err := m.gateReasons(ctx, tx, cur, g, p, now)
		if err != nil {
			return err
		}
		fp, err := m.fingerprint(ctx, tx, cur, g)
		if err != nil {
			return err
		}
		if !hmac.Equal([]byte(fp), []byte(dec.Fingerprint)) {
			return ErrApprovalChanged
		}
		if slices.Contains(reasons, store.WaitApproval) {
			g.Approval, g.ApprovedFingerprint, g.DecidedBy, g.DecidedAt, g.Comment = store.GateApproved, fp, dec.By, &now, dec.Comment
			approved = true
		}
		if dec.OverrideFreeze && slices.Contains(reasons, store.WaitFreeze) {
			g.FreezeOverrideUntil, g.FreezeOverrideBy, g.FreezeOverrideReason = g.FrozenUntil, dec.By, dec.Comment
			overrode = true
		}
		if !approved && !overrode {
			return ErrNothingToApprove
		}
		return tx.SaveDeployGate(ctx, g)
	})
	if err != nil {
		return false, false, false, err
	}
	d, _ = m.Store.GetDeployment(ctx, depID)
	note := ""
	if dec.Comment != "" {
		note = " — " + dec.Comment
	}
	if approved {
		m.emitDeploy(ctx, d, "deploy.approved", dec.By+"이(가) 배포를 승인했습니다"+note)
	}
	if overrode {
		m.emitDeploy(ctx, d, "deploy.freeze_overridden", dec.By+"이(가) 배포 정지 시간을 무시하고 배포하게 했습니다"+note)
	}
	released, err = m.advance(context.WithoutCancel(ctx), depID, false)
	if err != nil { // 결정은 저장됐다. GateLoop가 다시 시도한다
		m.log().Warn("release approved deployment", "deployment", depID, "err", err)
	}
	return approved, overrode, released, nil
}

// Reject는 대기 중인 배포를 거절하고 취소로 끝낸다.
func (m *Manager) Reject(ctx context.Context, depID string, dec Decision) error {
	d, err := m.Store.GetDeployment(ctx, depID)
	if err != nil {
		return err
	}
	msg := "배포가 거절되었습니다"
	if dec.Comment != "" {
		msg += ": " + dec.Comment
	}
	now := time.Now().UTC()
	err = m.Store.Tx(ctx, func(tx *store.Store) error {
		g, err := gateOf(ctx, tx, d)
		if err != nil {
			return err
		}
		ok, err := tx.TransitionDeployment(ctx, depID, store.DepWaiting, store.DepCancelled, &msg)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotWaiting
		}
		g.Approval, g.ApprovedFingerprint, g.DecidedBy, g.DecidedAt, g.Comment = store.GateRejected, "", dec.By, &now, dec.Comment
		return tx.SaveDeployGate(ctx, g)
	})
	if err != nil {
		return err
	}
	// 거절한 이미지 버전은 "건너뛰기"로 남겨 자동 업데이트가 같은 승인을 계속 요청하지 않게 한다.
	m.closeImageUpdate(ctx, d.ID, "skipped", msg, nil)
	d.Status, d.Error, d.FinishedAt = store.DepCancelled, &msg, &now
	m.afterFinish(ctx, d, msg, now)
	m.emitDeploy(ctx, d, "deploy.rejected", dec.By+"이(가) "+msg)
	return nil
}

// closeImageUpdate는 시작하지 못한 이미지 업데이트 배포의 기록을 끝내고 설정한 이미지를 되돌린다.
// 대신 들어온 배포(by)가 같은 이미지를 배포하면 되돌리지 않는다.
func (m *Manager) closeImageUpdate(ctx context.Context, depID, status, msg string, by *store.Deployment) {
	u, err := m.Store.CompleteImageUpdate(ctx, depID, status, msg)
	if err != nil || u == nil || u.CurrentImage == u.TargetImage {
		return
	}
	if by != nil && by.Spec.Image != nil && *by.Spec.Image == u.TargetImage {
		return
	}
	if err := m.Store.RestoreImageIf(ctx, u.InstanceID, u.TargetImage, u.CurrentImage); err != nil {
		m.log().Warn("restore image", "instance", u.InstanceID, "err", err)
	}
}

// afterFinish는 시작하지 않은 배포가 끝났을 때의 뒷정리다(이미지 업데이트 기록, 업로드 파일, 상태 알림).
func (m *Manager) afterFinish(ctx context.Context, d *store.Deployment, errMsg string, now time.Time) {
	m.finishImageUpdate(ctx, d, d.Status, errMsg, now)
	if p, ok := strings.CutPrefix(d.Source, "upload:"); ok && d.StartedAt == nil {
		os.Remove(p)
	}
	m.notifyStatus(d)
}

// ---- 커밋 고정 ----

// needsCommit은 저장소에서 빌드하는데 아직 커밋이 정해지지 않은 배포인지다. 승인은 정확한 커밋에 하므로 먼저 정해야 한다.
func (m *Manager) needsCommit(ctx context.Context, d *store.Deployment) bool {
	if d.CommitSHA != nil && *d.CommitSHA != "" || d.Image != nil || d.Source != "" {
		return false
	}
	svc, err := m.Store.GetService(ctx, d.ServiceID)
	return err == nil && svc.SourceType == "repo"
}

const remoteHeadTimeout = 15 * time.Second

// remoteHead는 서비스 저장소 브랜치의 지금 커밋이다.
func (m *Manager) remoteHead(ctx context.Context, serviceID string, sp *store.Spec) (string, error) {
	if sp.RepoURL == nil || *sp.RepoURL == "" {
		return "", errors.New("repo_url is not set")
	}
	ctx, cancel := context.WithTimeout(ctx, remoteHeadTimeout)
	defer cancel()
	if m.RemoteHead != nil {
		return m.RemoteHead(ctx, *sp.RepoURL, sp.Branch)
	}
	if key, kh := m.sshKeyFor(ctx, serviceID, *sp.RepoURL, &logbook.Book{}); key != "" {
		sha, newKH, err := node.RemoteHeadSSH(ctx, *sp.RepoURL, sp.Branch, key, kh)
		m.saveKnownHosts(ctx, newKH)
		return sha, err
	}
	return node.RemoteHead(ctx, *sp.RepoURL, sp.Branch, m.githubTokenFor(ctx, serviceID, *sp.RepoURL))
}

// gatePin은 clone할 커밋이다. 승인을 거친 배포는 트리거와 상관없이 승인한 커밋을 그대로 받는다.
func (m *Manager) gatePin(ctx context.Context, d *store.Deployment, pin string) (string, error) {
	if pin != "" || d.CommitSHA == nil {
		return pin, nil
	}
	g, err := gateOf(ctx, m.Store, d)
	if err != nil {
		return "", err
	}
	if g.Approval == store.GateApproved && pinnedCommitSHA.MatchString(*d.CommitSHA) {
		return strings.ToLower(*d.CommitSHA), nil
	}
	return "", nil
}

// ---- 여러 단계 작업 ----

// OperationBlocked는 환경에서 여러 단계 작업(DB 업그레이드, HA 전환)을 시작할 수 없는 이유다. 이런 작업은 중간에 멈춰 기다리면
// 데이터베이스가 내려간 채로 남으므로, 시작할 때 한 번 확인하고 그 뒤의 배포는 EnqueueOpts.Operation으로 바로 진행한다.
func (m *Manager) OperationBlocked(ctx context.Context, envID string) (needsAdmin bool, frozenUntil *time.Time, err error) {
	p, err := m.Store.GetEnvironmentProtection(ctx, envID)
	if err != nil {
		return false, nil, err
	}
	until, frozen, err := p.FrozenAt(time.Now())
	if frozen {
		frozenUntil = &until
	}
	return p.RequireApproval, frozenUntil, err
}
