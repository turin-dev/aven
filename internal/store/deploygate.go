package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // 배포 정지 시간대는 호스트에 tz 데이터가 없어도 계산할 수 있어야 한다
)

// 배포를 waiting으로 두는 이유다. 이유마다 따로 기록하고, 모두 풀려야 큐에 넣는다(deploy/gate.go).
const (
	WaitCI       = "ci"
	WaitApproval = "approval"
	WaitFreeze   = "freeze"
	// WaitDependency는 같은 스택에서 먼저 떠야 하는 서비스의 배포를 기다리는 것이다.
	WaitDependency = "dependency"
	// WaitStatusCheck는 저장소 오류로 시작 조건을 확인하지 못해 다시 확인하는 것이다. 자세한 오류는 서버 로그에만 남긴다.
	WaitStatusCheck = "status_check"
)

// DeployGate.CI와 DeployGate.Approval의 값이다("" = 필요 없음).
const (
	GatePending  = "pending"
	GatePassed   = "passed"
	GateApproved = "approved"
	GateRejected = "rejected"
)

// migrateDeployGates는 환경 배포 보호 설정, 배포별 대기 이유, 커밋별 CI 실행 기록 표를 만든다.
func migrateDeployGates(ctx context.Context, tx *Store) error {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS environment_protection (
			environment_id TEXT PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
			require_approval INTEGER NOT NULL DEFAULT 0,
			timezone TEXT NOT NULL DEFAULT 'UTC',
			freeze_windows TEXT NOT NULL DEFAULT '[]',
			updated_at TEXT NOT NULL,
			updated_by TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS deployment_gates (
			deployment_id TEXT PRIMARY KEY REFERENCES deployments(id) ON DELETE CASCADE,
			requested_by TEXT NOT NULL DEFAULT '',
			salt TEXT NOT NULL DEFAULT '',
			ci TEXT NOT NULL DEFAULT '',
			ci_detail TEXT NOT NULL DEFAULT '',
			ci_checked_at TEXT,
			approval TEXT NOT NULL DEFAULT '',
			approved_fingerprint TEXT NOT NULL DEFAULT '',
			decided_by TEXT NOT NULL DEFAULT '',
			decided_at TEXT,
			comment TEXT NOT NULL DEFAULT '',
			freeze_exempt INTEGER NOT NULL DEFAULT 0,
			freeze_override_until TEXT,
			freeze_override_by TEXT NOT NULL DEFAULT '',
			freeze_override_reason TEXT NOT NULL DEFAULT '',
			restore_variables INTEGER NOT NULL DEFAULT 0,
			depends_on TEXT NOT NULL DEFAULT '[]'
		)`,
		// repo는 저장소 key다(deploy.CIRepo, deploy.ForgeCIRepo). 웹훅으로 알게 된 실행만 남긴다(GitHub API를 읽을 수 없을 때 쓴다).
		`CREATE TABLE IF NOT EXISTS ci_runs (
			repo TEXT NOT NULL,
			sha TEXT NOT NULL,
			kind TEXT NOT NULL,
			run_id INTEGER NOT NULL,
			attempt INTEGER NOT NULL DEFAULT 0,
			name TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			conclusion TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL,
			PRIMARY KEY (repo, sha, kind, run_id)
		)`,
		`CREATE INDEX IF NOT EXISTS ci_runs_updated ON ci_runs(updated_at)`,
		// 업그레이드 전에 만든 waiting 배포는 모두 CI를 기다리던 것이다. salt가 비면 화면에 나가는 지문으로 변수 값을 맞혀 볼 수 있다.
		`INSERT OR IGNORE INTO deployment_gates (deployment_id, ci, salt) SELECT id, 'pending', lower(hex(randomblob(32))) FROM deployments WHERE status='waiting'`,
	} {
		if _, err := tx.q.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// ---------------- 환경 배포 보호 ----------------

// FreezeWindow는 매주 반복하는 배포 정지 시간이다. Days는 시작하는 요일이고, End가 Start보다 이르거나 같으면 다음 날 끝난다
// (같으면 24시간). 시각은 EnvironmentProtection.Timezone의 현지 시각이다.
type FreezeWindow struct {
	Name  string `json:"name"`
	Days  []int  `json:"days"`  // 0(일)–6(토)
	Start string `json:"start"` // HH:MM
	End   string `json:"end"`   // HH:MM
}

// EnvironmentProtection은 환경의 배포 보호 설정이다. 저장한 적이 없으면 보호하지 않는 기본값이다.
type EnvironmentProtection struct {
	EnvironmentID   string         `json:"environment_id"`
	RequireApproval bool           `json:"require_approval"`
	Timezone        string         `json:"timezone"`
	FreezeWindows   []FreezeWindow `json:"freeze_windows"`
	UpdatedAt       *time.Time     `json:"updated_at"`
	UpdatedBy       string         `json:"updated_by"`
}

const (
	maxFreezeWindows = 20
	freezeHorizon    = 15 // 이어진 정지 시간을 합쳐 볼 날 수
)

var clockRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)

// Normalize는 설정을 검사하고 정리한다(요일 정렬·중복 제거, 기본 시간대 UTC).
func (p *EnvironmentProtection) Normalize() error {
	p.Timezone = strings.TrimSpace(p.Timezone)
	if p.Timezone == "" {
		p.Timezone = "UTC"
	}
	// "Local"은 서버 설정에 따라 뜻이 달라지므로 받지 않는다.
	if _, err := time.LoadLocation(p.Timezone); err != nil || p.Timezone == "Local" {
		return fmt.Errorf("unknown timezone %q (use an IANA name such as Europe/Berlin)", p.Timezone)
	}
	if p.FreezeWindows == nil {
		p.FreezeWindows = []FreezeWindow{}
	}
	if len(p.FreezeWindows) > maxFreezeWindows {
		return fmt.Errorf("at most %d freeze windows are allowed", maxFreezeWindows)
	}
	for i := range p.FreezeWindows {
		w := &p.FreezeWindows[i]
		w.Name = strings.TrimSpace(w.Name)
		if len([]rune(w.Name)) > 60 || strings.ContainsAny(w.Name, "\r\n") {
			return fmt.Errorf("freeze window %d: name must be one line of at most 60 characters", i+1)
		}
		if len(w.Days) == 0 {
			return fmt.Errorf("freeze window %d: choose at least one day", i+1)
		}
		for _, d := range w.Days {
			if d < 0 || d > 6 {
				return fmt.Errorf("freeze window %d: days must be 0 (Sunday) to 6 (Saturday)", i+1)
			}
		}
		w.Days = slices.Clone(w.Days)
		slices.Sort(w.Days)
		w.Days = slices.Compact(w.Days)
		if !clockRe.MatchString(w.Start) || !clockRe.MatchString(w.End) {
			return fmt.Errorf("freeze window %d: start and end must be HH:MM", i+1)
		}
	}
	// 한 주를 모두 덮으면 아무것도 배포할 수 없다.
	now := time.Now()
	if until, frozen, err := p.FrozenAt(now); err != nil {
		return err
	} else if frozen && until.Sub(now) > 8*24*time.Hour {
		return errors.New("the freeze windows cover the whole week, so nothing could ever be deployed")
	}
	return nil
}

// FrozenAt은 now가 정지 시간 안인지와, 이어지거나 겹치는 정지까지 합쳐서 언제 끝나는지다.
func (p *EnvironmentProtection) FrozenAt(now time.Time) (until time.Time, frozen bool, err error) {
	if len(p.FreezeWindows) == 0 {
		return time.Time{}, false, nil
	}
	loc, err := time.LoadLocation(p.Timezone)
	if err != nil {
		return time.Time{}, false, err
	}
	type span struct{ from, to time.Time }
	var spans []span
	y, mo, d := now.In(loc).Date()
	for _, w := range p.FreezeWindows {
		s, err1 := time.Parse("15:04", w.Start)
		e, err2 := time.Parse("15:04", w.End)
		if err := errors.Join(err1, err2); err != nil {
			return time.Time{}, false, err
		}
		for off := -2; off <= freezeHorizon; off++ {
			// 정오로 요일을 구해 서머타임이 바뀌는 날에도 날짜가 밀리지 않게 한다.
			if !slices.Contains(w.Days, int(time.Date(y, mo, d+off, 12, 0, 0, 0, loc).Weekday())) {
				continue
			}
			endDay := d + off
			if w.End <= w.Start {
				endDay++
			}
			spans = append(spans, span{time.Date(y, mo, d+off, s.Hour(), s.Minute(), 0, 0, loc), time.Date(y, mo, endDay, e.Hour(), e.Minute(), 0, 0, loc)})
		}
	}
	slices.SortFunc(spans, func(a, b span) int { return a.from.Compare(b.from) })
	until = now
	for _, sp := range spans {
		if !sp.from.After(until) && sp.to.After(until) {
			until, frozen = sp.to, true
		}
	}
	return until.UTC(), frozen, nil
}

// GetEnvironmentProtection은 환경의 배포 보호 설정이다(없으면 보호하지 않는 기본값).
func (s *Store) GetEnvironmentProtection(ctx context.Context, envID string) (*EnvironmentProtection, error) {
	p := &EnvironmentProtection{EnvironmentID: envID, Timezone: "UTC", FreezeWindows: []FreezeWindow{}}
	var windows, at string
	err := s.q.QueryRowContext(ctx, `SELECT require_approval, timezone, freeze_windows, updated_at, updated_by FROM environment_protection WHERE environment_id=?`, envID).
		Scan(&p.RequireApproval, &p.Timezone, &windows, &at, &p.UpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	// 읽지 못한 설정을 "정지 없음"으로 보지 않는다.
	if err := json.Unmarshal([]byte(windows), &p.FreezeWindows); err != nil {
		return nil, fmt.Errorf("environment %s freeze windows: %w", envID, err)
	}
	t := parseTS(at)
	p.UpdatedAt = &t
	return p, nil
}

// SetEnvironmentProtection은 Normalize를 거친 설정을 저장한다.
func (s *Store) SetEnvironmentProtection(ctx context.Context, p *EnvironmentProtection) error {
	now := time.Now().UTC()
	p.UpdatedAt = &now
	_, err := s.q.ExecContext(ctx, `INSERT INTO environment_protection (environment_id, require_approval, timezone, freeze_windows, updated_at, updated_by) VALUES (?,?,?,?,?,?)
		ON CONFLICT(environment_id) DO UPDATE SET require_approval=excluded.require_approval, timezone=excluded.timezone,
			freeze_windows=excluded.freeze_windows, updated_at=excluded.updated_at, updated_by=excluded.updated_by`,
		p.EnvironmentID, boolInt(p.RequireApproval), p.Timezone, jsonStr(p.FreezeWindows), ts(now), p.UpdatedBy)
	return err
}

// ---------------- 배포별 대기 이유 ----------------

// DeployGate는 배포를 요청한 사람과, 배포를 시작하기 전에 풀려야 하는 조건의 상태다.
type DeployGate struct {
	DeploymentID string     `json:"-"`
	RequestedBy  string     `json:"requested_by"`
	Salt         string     `json:"-"`
	CI           string     `json:"ci"` // "" | pending | passed
	CIDetail     string     `json:"ci_detail"`
	CICheckedAt  *time.Time `json:"-"`

	Approval            string     `json:"approval"` // "" | pending | approved | rejected
	ApprovedFingerprint string     `json:"-"`
	DecidedBy           string     `json:"decided_by"`
	DecidedAt           *time.Time `json:"decided_at"`
	Comment             string     `json:"comment"`

	// FreezeExempt면 정지 시간을 보지 않는다(롤백, 이미 시작한 작업의 다음 단계).
	FreezeExempt         bool       `json:"freeze_exempt"`
	FreezeOverrideUntil  *time.Time `json:"freeze_override_until"` // 무시하기로 한 그 정지가 끝나는 때까지만 유효하다
	FreezeOverrideBy     string     `json:"freeze_override_by"`
	FreezeOverrideReason string     `json:"freeze_override_reason"`
	// RestoreVariables면 큐에 넣을 때 인스턴스 변수를 배포 스냅샷으로 되돌린다(승인을 기다리는 롤백).
	RestoreVariables bool `json:"-"`
	// DependsOn은 먼저 live가 되어야 하는 배포다(compose 스택의 depends_on).
	DependsOn []GateDependency `json:"-"`

	// 저장하지 않고 읽을 때 계산한다(deploy.DescribeGates).
	WaitingFor  []string   `json:"waiting_for"`
	FrozenUntil *time.Time `json:"frozen_until"`
	Fingerprint string     `json:"fingerprint,omitempty"`
}

// GateDependency는 기다리는 배포와 그 서비스의 compose 이름이다.
type GateDependency struct {
	Name         string `json:"name"`
	DeploymentID string `json:"deployment_id"`
}

// DependencyStatus는 의존하는 배포의 상태다. 다른 배포로 대체됐으면(removed) 그 뒤의 배포로 판단한다: live가 있으면 live,
// 진행 중이면 waiting. 지워진 배포는 removed다.
func (s *Store) DependencyStatus(ctx context.Context, deploymentID string) (DeployStatus, error) {
	var st DeployStatus
	var instance, created string
	err := s.q.QueryRowContext(ctx, `SELECT status, instance_id, created_at FROM deployments WHERE id=?`, deploymentID).Scan(&st, &instance, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return DepRemoved, nil
	}
	if err != nil || st != DepRemoved {
		return st, err
	}
	rows, err := s.q.QueryContext(ctx, `SELECT DISTINCT status FROM deployments WHERE instance_id=? AND created_at>=? AND id<>?`, instance, created, deploymentID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var next DeployStatus
		if err := rows.Scan(&next); err != nil {
			return "", err
		}
		if next == DepLive {
			st = DepLive
		} else if !next.Terminal() && st != DepLive {
			st = DepWaiting
		}
	}
	return st, rows.Err()
}

const deployGateCols = `deployment_id, requested_by, salt, ci, ci_detail, ci_checked_at, approval, approved_fingerprint, decided_by, decided_at, comment,
	freeze_exempt, freeze_override_until, freeze_override_by, freeze_override_reason, restore_variables, depends_on`

func (s *Store) scanDeployGate(r scanner) (*DeployGate, error) {
	g := DeployGate{WaitingFor: []string{}}
	var checked, decided, until sql.NullString
	var deps string
	if err := r.Scan(&g.DeploymentID, &g.RequestedBy, &g.Salt, &g.CI, &g.CIDetail, &checked, &g.Approval, &g.ApprovedFingerprint, &g.DecidedBy, &decided, &g.Comment,
		&g.FreezeExempt, &until, &g.FreezeOverrideBy, &g.FreezeOverrideReason, &g.RestoreVariables, &deps); err != nil {
		return nil, notFound(err)
	}
	err := json.Unmarshal([]byte(deps), &g.DependsOn)
	if err != nil {
		return nil, fmt.Errorf("dependencies of deployment %s: %w", g.DeploymentID, err)
	}
	if g.Salt, err = s.openVars("approval salt of deployment "+g.DeploymentID, g.Salt); err != nil {
		return nil, err
	}
	g.CICheckedAt, g.DecidedAt, g.FreezeOverrideUntil = parseNullTS(checked), parseNullTS(decided), parseNullTS(until)
	return &g, nil
}

func (s *Store) GetDeployGate(ctx context.Context, deploymentID string) (*DeployGate, error) {
	return s.scanDeployGate(s.q.QueryRowContext(ctx, `SELECT `+deployGateCols+` FROM deployment_gates WHERE deployment_id=?`, deploymentID))
}

// ListDeployGates는 배포 ID별 기록이다(이 기능이 생기기 전의 배포에는 없다).
func (s *Store) ListDeployGates(ctx context.Context, ids []string) (map[string]*DeployGate, error) {
	out := map[string]*DeployGate{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.q.QueryContext(ctx, `SELECT `+deployGateCols+` FROM deployment_gates WHERE deployment_id IN (?`+strings.Repeat(",?", len(ids)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		g, err := s.scanDeployGate(rows)
		if err != nil {
			return nil, err
		}
		out[g.DeploymentID] = g
	}
	return out, rows.Err()
}

// SaveDeployGate는 게이트를 저장한다. salt는 암호화한다: approved_fingerprint 옆에 평문으로 두면 DB만 가진 사람이 변수 값을 대입해 맞혀 볼 수 있다.
func (s *Store) SaveDeployGate(ctx context.Context, g *DeployGate) error {
	deps := "[]"
	if len(g.DependsOn) > 0 {
		deps = jsonStr(g.DependsOn)
	}
	_, err := s.q.ExecContext(ctx, `INSERT OR REPLACE INTO deployment_gates (`+deployGateCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		g.DeploymentID, g.RequestedBy, s.sealVars(g.Salt), g.CI, g.CIDetail, nullTS(g.CICheckedAt), g.Approval, g.ApprovedFingerprint, g.DecidedBy, nullTS(g.DecidedAt), g.Comment,
		boolInt(g.FreezeExempt), nullTS(g.FreezeOverrideUntil), g.FreezeOverrideBy, g.FreezeOverrideReason, boolInt(g.RestoreVariables), deps)
	return err
}

// SetDeployGateCI는 CI 상태만 바꾼다(동시에 저장되는 승인을 덮어쓰지 않는다).
func (s *Store) SetDeployGateCI(ctx context.Context, deploymentID, state, detail string, at time.Time) error {
	return affected(s.q.ExecContext(ctx, `UPDATE deployment_gates SET ci=?, ci_detail=?, ci_checked_at=? WHERE deployment_id=?`, state, detail, ts(at), deploymentID))
}

// SetWaitingCommit은 승인 전에 브랜치 HEAD를 확인해 고정한 커밋을 기록한다.
func (s *Store) SetWaitingCommit(ctx context.Context, deploymentID, sha string) (bool, error) {
	res, err := s.q.ExecContext(ctx, `UPDATE deployments SET commit_sha=? WHERE id=? AND status='waiting' AND commit_sha IS NULL`, sha, deploymentID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ListWaitingIDs는 조건을 기다리는 모든 배포의 id다(오래된 것부터).
func (s *Store) ListWaitingIDs(ctx context.Context) ([]string, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT id FROM deployments WHERE status='waiting' ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) ListWaitingByEnv(ctx context.Context, envID string) ([]*Deployment, error) {
	return s.queryDeps(ctx, `WHERE status='waiting' AND environment_id=? ORDER BY created_at`, envID)
}

// HasNewerDeployment는 d보다 나중에 만든(건너뛴 것 제외) 배포가 같은 인스턴스에 있는지다.
func (s *Store) HasNewerDeployment(ctx context.Context, d *Deployment) (bool, error) {
	var n int
	err := s.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM deployments WHERE instance_id=? AND created_at>? AND status<>'skipped'`, d.InstanceID, ts(d.CreatedAt)).Scan(&n)
	return n > 0, err
}

// ---------------- CI 실행 기록 ----------------

const (
	CIWorkflowRun = "workflow_run"
	CICheckSuite  = "check_suite"
	CIPipeline    = "pipeline" // GitLab
)

// CIRun은 커밋에서 돈 check suite, workflow run, GitLab pipeline 하나다.
type CIRun struct {
	Repo       string // 저장소 key(deploy.CIRepo, deploy.ForgeCIRepo)
	SHA        string
	Kind       string
	RunID      int64
	Attempt    int
	Name       string
	Status     string // completed가 아니면 진행 중이다
	Conclusion string
	UpdatedAt  time.Time
}

// ciRunRetention이 지난 기록은 새 기록을 쓸 때 지운다. 아직 기다리는 배포의 커밋은 풀기 직전에 다시 확인하므로 남긴다.
const ciRunRetention = 14 * 24 * time.Hour

// SaveCIRun은 웹훅으로 받은 실행 상태를 기록한다. 순서가 뒤바뀌어 늦게 온 "진행 중"이 같은 시도의 "완료"를 되돌리지 않는다.
func (s *Store) SaveCIRun(ctx context.Context, r *CIRun) error {
	now := time.Now().UTC()
	if _, err := s.q.ExecContext(ctx, `DELETE FROM ci_runs WHERE updated_at<?
		AND sha NOT IN (SELECT commit_sha FROM deployments WHERE status='waiting' AND commit_sha IS NOT NULL)`, ts(now.Add(-ciRunRetention))); err != nil {
		return err
	}
	_, err := s.q.ExecContext(ctx, `INSERT INTO ci_runs (repo, sha, kind, run_id, attempt, name, status, conclusion, updated_at) VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(repo, sha, kind, run_id) DO UPDATE SET attempt=excluded.attempt, name=excluded.name, status=excluded.status,
			conclusion=excluded.conclusion, updated_at=excluded.updated_at
		WHERE excluded.attempt>ci_runs.attempt OR (excluded.attempt=ci_runs.attempt AND (ci_runs.status<>'completed' OR excluded.status='completed'))`,
		strings.ToLower(r.Repo), r.SHA, r.Kind, r.RunID, r.Attempt, r.Name, r.Status, r.Conclusion, ts(now))
	return err
}

func (s *Store) ListCIRuns(ctx context.Context, repo, sha string) ([]CIRun, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT repo, sha, kind, run_id, attempt, name, status, conclusion, updated_at FROM ci_runs WHERE repo=? AND sha=? ORDER BY kind, run_id`, strings.ToLower(repo), sha)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CIRun
	for rows.Next() {
		var r CIRun
		var at string
		if err := rows.Scan(&r.Repo, &r.SHA, &r.Kind, &r.RunID, &r.Attempt, &r.Name, &r.Status, &r.Conclusion, &at); err != nil {
			return nil, err
		}
		r.UpdatedAt = parseTS(at)
		out = append(out, r)
	}
	return out, rows.Err()
}
