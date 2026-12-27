package deploy

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/cronx"
	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

// 복원 검증: 성공한 논리 백업을 격리된 임시 데이터베이스에 복원해 보고 읽히는지 확인한다. 운영 데이터베이스의 컨테이너와
// 볼륨은 쓰지 않는다(백업 파일과 DB 이미지만 쓴다). 서버 자원을 아끼려고 한 번에 하나씩 하고 나머지는 차례를 기다린다.
//
// 임시 컨테이너와 볼륨을 만들기 전에 cleanup_pending을 기록하고, 지운 것을 확인한 뒤에만 푼다. 서버가 도중에 멈추거나
// Docker가 응답하지 않아 못 지운 것은 다음 시작 때와 매 분 다시 지운다.

// verifyTimeout은 검증 하나의 최대 시간이다(차례를 기다린 시간은 빼고).
const verifyTimeout = 3 * time.Hour

var (
	ErrVerifyRemote      = errors.New("restore verification runs only for databases on the main server; this database runs on a remote node")
	ErrVerifyUnsupported = errors.New("restore verification is not available for this service")
	ErrVerifyNoBackup    = errors.New("there is no successful backup to verify yet")
	ErrVerifyBusy        = errors.New("a restore verification of this database is already queued or running")
)

var verifyJobs = struct {
	sync.Mutex
	active  map[string]string // instanceID → 검증하는 백업 ID
	runs    map[string]bool   // 이 프로세스가 돌리는 검증 ID(주기 정리가 건드리지 않는다)
	slot    chan struct{}
	cleanup sync.Mutex
}{active: map[string]string{}, runs: map[string]bool{}, slot: make(chan struct{}, 1)}

func reserveVerify(instanceID, backupID string) bool {
	verifyJobs.Lock()
	defer verifyJobs.Unlock()
	if _, ok := verifyJobs.active[instanceID]; ok {
		return false
	}
	verifyJobs.active[instanceID] = backupID
	return true
}

func releaseVerify(instanceID string) {
	verifyJobs.Lock()
	delete(verifyJobs.active, instanceID)
	verifyJobs.Unlock()
}

func setVerifyRun(id string, on bool) {
	verifyJobs.Lock()
	defer verifyJobs.Unlock()
	if on {
		verifyJobs.runs[id] = true
	} else {
		delete(verifyJobs.runs, id)
	}
}

func verifyRunActive(id string) bool {
	verifyJobs.Lock()
	defer verifyJobs.Unlock()
	return verifyJobs.runs[id]
}

// backupInUse는 이 백업을 복원하거나 검증하는 작업이 진행 중인지 알려준다(그동안 파일을 지우지 않는다).
func backupInUse(backupID string) bool {
	if restoreRunning(backupID) {
		return true
	}
	verifyJobs.Lock()
	defer verifyJobs.Unlock()
	for _, id := range verifyJobs.active {
		if id == backupID {
			return true
		}
	}
	return false
}

// DBVerifySupport는 인스턴스의 백업을 검증할 수 있는지 알려준다(nil이면 할 수 있다).
func (m *Manager) DBVerifySupport(ctx context.Context, svc *store.Service, in *store.Instance) error {
	if svc.SourceType != "database" || svc.DatabaseKind == nil || !IsDBKind(*svc.DatabaseKind) {
		return ErrVerifyUnsupported
	}
	if !isLocal(m.homeNode(ctx, in)) {
		return ErrVerifyRemote
	}
	if m.Docker == nil {
		return fmt.Errorf("%w: docker is not configured", ErrVerifyUnsupported)
	}
	return nil
}

// verifyBackup은 검증할 백업을 고른다: backupID가 비면 가장 최근에 성공한 백업이다.
func (m *Manager) verifyBackup(ctx context.Context, in *store.Instance, backupID string) (*store.DBBackup, error) {
	bs, err := m.Store.ListDBBackups(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	for _, b := range bs {
		if b.Status == "done" && (backupID == "" || b.ID == backupID) {
			return b, nil
		}
	}
	if backupID != "" {
		return nil, errors.New("backup_id is not a successful backup of this database")
	}
	return nil, ErrVerifyNoBackup
}

// StartDBVerification은 백업의 복원 검증을 시작한다(비동기).
func (m *Manager) StartDBVerification(ctx context.Context, in *store.Instance, trigger, backupID string) (*store.DBVerification, error) {
	svc, err := m.Store.GetService(ctx, in.ServiceID)
	if err != nil {
		return nil, err
	}
	if err := m.DBVerifySupport(ctx, svc, in); err != nil {
		return nil, err
	}
	b, err := m.verifyBackup(ctx, in, backupID)
	if err != nil {
		return nil, err
	}
	dt, err := m.dbTargetFor(ctx, in)
	if err != nil {
		return nil, err
	}
	if !reserveVerify(in.ID, b.ID) {
		return nil, ErrVerifyBusy
	}
	v := &store.DBVerification{ServiceID: in.ServiceID, EnvironmentID: in.EnvironmentID, InstanceID: in.ID, BackupID: b.ID, Kind: b.Kind,
		Trigger: trigger, Status: store.VerifyQueued}
	if err := m.Store.CreateDBVerification(ctx, v); err != nil {
		releaseVerify(in.ID)
		return nil, err
	}
	// 서버가 끝날 때 임시 컨테이너를 바로 멈추도록 서버의 ctx를 따른다.
	parent := m.streamCtx
	if parent == nil {
		parent = context.Background()
	}
	parent = events.WithActor(parent, events.ActorFrom(ctx))
	job := *v // 돌려준 v는 호출자가 직렬화한다
	go func() {
		defer releaseVerify(in.ID)
		m.runDBVerification(parent, dt, &job, b)
	}()
	return v, nil
}

// verifyOutcome은 검증 결과다. 오류가 비어 있지 않은 것은 passed가 아닐 때뿐이다.
type verifyOutcome struct {
	status, step, err string
	counts            map[string]int64
}

func (m *Manager) runDBVerification(ctx context.Context, dt *dbTarget, v *store.DBVerification, b *store.DBBackup) {
	// DB 기록은 서버가 끝나는 중이어도 남긴다.
	bg := context.WithoutCancel(ctx)
	setVerifyRun(v.ID, true)
	defer setVerifyRun(v.ID, false)
	finish := func(o verifyOutcome) {
		now := time.Now().UTC()
		v.Status, v.Step, v.Counts, v.FinishedAt = o.status, o.step, o.counts, &now
		if o.err != "" {
			v.Error = &o.err
		}
		if err := m.Store.UpdateDBVerification(bg, v); err != nil {
			m.log().Warn("db verification", "verification", v.ID, "err", err)
		}
		m.emitVerification(bg, dt, v, b)
	}
	select {
	case verifyJobs.slot <- struct{}{}:
		defer func() { <-verifyJobs.slot }()
	case <-ctx.Done():
		finish(verifyOutcome{status: store.VerifyInterrupted, err: "server stopped before the verification started"})
		return
	}
	now := time.Now().UTC()
	v.Status, v.StartedAt, v.CleanupPending = store.VerifyRunning, &now, true
	if err := m.Store.UpdateDBVerification(bg, v); err != nil {
		// 정리할 것을 기록하지 못하면 임시 자원을 만들지 않는다.
		v.CleanupPending = false
		finish(verifyOutcome{status: store.VerifyFailed, err: "record the verification: " + err.Error()})
		return
	}
	o := m.execDBVerification(ctx, dt, v, b)
	if err := m.removeVerifyResources(bg, v.ID); err != nil {
		m.log().Warn("db verification cleanup; retrying every minute", "verification", v.ID, "err", err)
	} else {
		v.CleanupPending = false
	}
	finish(o)
}

func (m *Manager) emitVerification(ctx context.Context, dt *dbTarget, v *store.DBVerification, b *store.DBBackup) {
	name := dt.t.Service.Name
	switch v.Status {
	case store.VerifyPassed:
		m.emitDB(ctx, dt, "dbbackup.verified", fmt.Sprintf("%s: 백업 %s의 복원 검증에 성공했습니다", name, b.FileName))
	case store.VerifyFailed:
		m.emitDB(ctx, dt, "dbbackup.verify_failed", fmt.Sprintf("%s: 백업 %s의 복원 검증 실패: %s", name, b.FileName, *v.Error))
	case store.VerifySkipped:
		m.emitDB(ctx, dt, "dbbackup.verify_skipped", fmt.Sprintf("%s: 백업 %s의 복원 검증을 건너뛰었습니다: %s", name, b.FileName, *v.Error))
	}
}

// verifySource는 임시 컨테이너에 넣는 백업 스트림이다. 읽기 오류(잘림, 손상, 저장소)와 끝까지 읽었는지를 기억한다.
type verifySource struct {
	r   io.Reader
	mu  sync.Mutex
	err error
}

func (s *verifySource) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil {
		s.mu.Lock()
		s.err = err
		s.mu.Unlock()
	}
	return n, err
}

func (s *verifySource) result() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (m *Manager) execDBVerification(parent context.Context, dt *dbTarget, v *store.DBVerification, b *store.DBBackup) verifyOutcome {
	ctx, cancel := context.WithTimeout(parent, verifyTimeout)
	defer cancel()
	fail := func(err error) verifyOutcome {
		if parent.Err() != nil {
			return verifyOutcome{status: store.VerifyInterrupted, err: "server stopped during verification"}
		}
		return verifyOutcome{status: store.VerifyFailed, err: verifyMessage(dt, err)}
	}
	tool, spec, err := verifySpec(v, dt.image, dt.vars, b.SizeBytes)
	if err != nil {
		return fail(err)
	}
	src, err := m.OpenDBBackup(ctx, b)
	if err != nil {
		return fail(fmt.Errorf("open backup: %w", err))
	}
	defer src.Close()
	in := &verifySource{r: src}
	if b.SizeBytes > 0 {
		in.r = &exactReader{r: src, want: b.SizeBytes}
	}
	if tool.Gzip {
		gz, err := gzip.NewReader(in.r)
		if err != nil {
			return fail(fmt.Errorf("backup is not gzip: %w", err))
		}
		defer gz.Close()
		in = &verifySource{r: gz}
	}
	if err := m.Docker.EnsureVolume(ctx, verifyName(v.ID), map[string]string{node.LabelRole: node.RoleHelper}); err != nil {
		return fail(fmt.Errorf("create the temporary volume: %w", err))
	}
	var out bytes.Buffer
	tail := &tailBuf{}
	code, err := m.Docker.RunStream(ctx, spec, in, &out, tail.add)
	if ctx.Err() != nil && parent.Err() == nil {
		return fail(fmt.Errorf("verification did not finish within %s", verifyTimeout))
	}
	if err != nil {
		return fail(fmt.Errorf("run the temporary database: %w", err))
	}
	o := verifyOutcome{}
	o.step, o.counts = parseVerifyOutput(out.String())
	srcErr := in.result()
	switch {
	case parent.Err() != nil:
		return fail(parent.Err())
	case code == verifyExitResources || code == verifyExitOOM || code == verifyExitUnsupported:
		o.status, o.err = store.VerifySkipped, verifyMessage(dt, errors.New(tail.String()))
	case o.step == "" && code >= 125 && code <= 127:
		// docker가 컨테이너나 셸을 시작하지 못했다(이미지를 받지 못함 등): 백업은 읽지도 않았다.
		o.status, o.err = store.VerifySkipped, verifyMessage(dt, fmt.Errorf("the temporary database could not be started: %s", tail.String()))
	case code == verifyExitKilled:
		o.status, o.err = store.VerifySkipped, "the temporary database was killed (out of memory or stopped from outside)"
	case srcErr != nil && srcErr != io.EOF:
		o.status, o.err = store.VerifyFailed, verifyMessage(dt, fmt.Errorf("read backup: %w", srcErr))
	case code != 0:
		o.status, o.err = store.VerifyFailed, verifyMessage(dt, fmt.Errorf("exit code %d: %s", code, tail.String()))
	case o.step != "done" || srcErr != io.EOF:
		o.status, o.err = store.VerifyFailed, "the verification ended without checking the whole backup"
	default:
		o.status = store.VerifyPassed
	}
	return o
}

// verifyMessage는 비밀번호를 가리고 길이를 줄인 오류다.
func verifyMessage(dt *dbTarget, err error) string {
	r := []rune(dt.scrub(err).Error())
	if len(r) > 1000 {
		return string(r[:1000]) + "…"
	}
	return string(r)
}

// removeVerifyResources는 검증의 임시 컨테이너와 볼륨을 지운다. 이름은 검증 ID로만 만든다.
func (m *Manager) removeVerifyResources(ctx context.Context, id string) error {
	if m.Docker == nil {
		return errors.New("docker is not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	// RemoveVolume은 조회가 실패하면 없는 것으로 본다. Docker가 응답하는지 먼저 확인해야 "지웠다"고 말할 수 있다.
	if err := m.Docker.Ping(ctx); err != nil {
		return err
	}
	if err := m.Docker.Remove(ctx, verifyName(id), 1); err != nil {
		return err
	}
	return m.Docker.RemoveVolume(ctx, verifyName(id))
}

// cleanVerifications는 전에 지우지 못한 임시 자원을 지운다.
func (m *Manager) cleanVerifications(ctx context.Context) {
	if !verifyJobs.cleanup.TryLock() {
		return
	}
	defer verifyJobs.cleanup.Unlock()
	if m.Docker == nil {
		return
	}
	vs, err := m.Store.ListDBVerificationsToClean(ctx)
	if err != nil {
		return
	}
	for _, v := range vs {
		if verifyRunActive(v.ID) {
			continue
		}
		if err := m.removeVerifyResources(ctx, v.ID); err != nil {
			m.log().Warn("db verification cleanup", "verification", v.ID, "err", err)
			return // Docker가 응답하지 않으면 나머지도 다음에 한다
		}
		m.Store.ClearDBVerificationCleanup(ctx, v.ID)
	}
}

// dbVerifyTick은 정기 검증이 켜진 인스턴스 중 지금이 일정에 맞는 것을 검증하고, 남은 임시 자원을 지운다.
func (m *Manager) dbVerifyTick(ctx context.Context, now time.Time) {
	go m.cleanVerifications(ctx)
	cfgs, err := m.Store.ListEnabledDBVerifyConfigs(ctx)
	if err != nil {
		return
	}
	for id, c := range cfgs {
		s, err := cronx.Parse(c.Cron)
		if err != nil || !s.Match(now) {
			continue
		}
		in, err := m.Store.GetInstance(ctx, id)
		if err != nil {
			continue
		}
		if _, err := m.StartDBVerification(ctx, in, "schedule", ""); errors.Is(err, ErrVerifyBusy) {
			m.log().Info("scheduled db verification", "instance", id, "err", err)
		} else if err != nil {
			m.skipVerification(ctx, in, err)
		}
	}
}

// skipVerification은 시작하지 못한 정기 검증을 기록한다. 같은 이유가 이어지면 이벤트는 처음 한 번만 낸다.
func (m *Manager) skipVerification(ctx context.Context, in *store.Instance, cause error) {
	t, err := m.Load(ctx, in.ID)
	if err != nil {
		return
	}
	kind := ""
	if t.Service.DatabaseKind != nil {
		kind = *t.Service.DatabaseKind
	}
	msg := cause.Error()
	prev, _ := m.Store.ListDBVerifications(ctx, in.ID)
	now := time.Now().UTC()
	v := &store.DBVerification{ServiceID: in.ServiceID, EnvironmentID: in.EnvironmentID, InstanceID: in.ID, Kind: kind, Trigger: "schedule",
		Status: store.VerifySkipped, Error: &msg, FinishedAt: &now}
	if err := m.Store.CreateDBVerification(ctx, v); err != nil {
		m.log().Warn("scheduled db verification", "instance", in.ID, "err", err)
		return
	}
	if len(prev) > 0 && prev[0].Status == store.VerifySkipped && prev[0].Error != nil && *prev[0].Error == msg {
		return
	}
	m.emit(ctx, t, "dbbackup.verify_skipped", fmt.Sprintf("%s: 정기 복원 검증을 건너뛰었습니다: %s", t.Service.Name, msg))
}
