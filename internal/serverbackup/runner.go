package serverbackup

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/platform"
	"github.com/turin-dev/aven/internal/secret"
	"github.com/turin-dev/aven/internal/store"
)

const (
	// ObjectDir은 목적지 접두어 아래에서 서버 백업이 놓이는 곳이다. 그 아래는 마스터 키 지문별 디렉터리라
	// 여러 서버가 같은 버킷을 써도 섞이지 않는다.
	ObjectDir = "aven-server-backups"
	objectExt = ".avenbak"

	KindDone   = "serverbackup.done"
	KindFailed = "serverbackup.failed"
	KindStale  = "serverbackup.stale"

	runTimeout  = 3 * time.Hour
	failedKept  = 20
	stagePrefix = ".server-backup-"
)

var (
	ErrBusy    = errors.New("서버 백업이 이미 진행 중입니다")
	ErrRunning = errors.New("진행 중인 백업은 지울 수 없습니다")
	ErrNotDone = errors.New("완료된 백업만 내려받을 수 있습니다")
	errNoKey   = errors.New("the server has no master key loaded")
	errUnread  = errors.New("backup storage stopped reading the archive")
)

// Storage는 원격 저장소다(deploy.BackupStorage와 같은 모양).
type Storage interface {
	Put(ctx context.Context, key string, r io.Reader) (int64, error)
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}

// Runner는 실행 중인 서버에서 제어 평면 백업을 만든다.
type Runner struct {
	Store   *store.Store
	DataDir string
	EnvFile string // aven.env(읽을 수 없으면 경고만 남기고 뺀다)
	Version string
	// Storage는 목적지 ID에 맞는 원격 저장소다.
	Storage func(ctx context.Context, destID string) (Storage, error)
	// Notify는 서버 owner와 전체 알림 채널에 알린다(nil이면 알리지 않는다).
	Notify func(kind, message string)
	Log    *slog.Logger
	Now    func() time.Time // 테스트용

	cfgMu sync.Mutex
	mu    sync.Mutex
	busy  bool
	base  context.Context // Loop가 도는 동안의 context. 서버가 멈추면 진행 중인 백업도 멈춘다
	wg    sync.WaitGroup
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *Runner) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

// Wait는 진행 중인 백업이 끝날 때까지 기다린다.
func (r *Runner) Wait() { r.wg.Wait() }

// Loop는 일정에 따라 백업하고 오래된 상태를 알린다. 서버가 꺼져 있어 놓친 백업은 켜진 뒤 바로 만든다.
func (r *Runner) Loop(ctx context.Context) {
	if err := r.Store.FailRunningServerBackups(ctx); err != nil {
		r.log().Warn("server backup: recover history", "err", err)
	}
	r.removeStaging()
	r.mu.Lock()
	r.base = ctx
	r.mu.Unlock()
	defer r.wg.Wait() // DB를 닫기 전에 진행 중인 백업이 결과를 기록하게 한다
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		r.Tick(ctx)
	}
}

// removeStaging은 서버가 백업 도중에 죽어 남은 임시 디렉터리(DB 사본과 키)를 지운다.
func (r *Runner) removeStaging() {
	dirs, _ := filepath.Glob(filepath.Join(r.DataDir, stagePrefix+"*"))
	for _, d := range dirs {
		os.RemoveAll(d)
	}
}

// Tick은 일정을 한 번 확인한다.
func (r *Runner) Tick(ctx context.Context) {
	c, err := r.config(ctx)
	if err != nil {
		r.log().Error("server backup schedule", "err", err)
		return
	}
	if !c.Enabled {
		return
	}
	runs, err := r.Store.ListServerBackups(ctx)
	if err != nil {
		r.log().Error("server backup schedule", "err", err)
		return
	}
	st, err := r.status(ctx, c, runs)
	if err != nil {
		r.log().Error("server backup schedule", "err", err)
		return
	}
	if st.due {
		_, err := r.Start(ctx, "schedule")
		if err == nil || errors.Is(err, ErrBusy) {
			return // 밀린 백업을 지금 만들고 있다. 실패하면 다음 확인 때 알린다
		}
		r.log().Error("scheduled server backup", "err", err)
	}
	if st.Running {
		return
	}
	r.reportStale(ctx, st)
}

func (r *Runner) reportStale(ctx context.Context, st *Status) {
	var told string
	if _, err := r.setting(ctx, settingStale, &told); err != nil || told == st.marker {
		return
	}
	if err := r.saveSetting(ctx, settingStale, st.marker); err != nil || !st.Stale {
		return
	}
	msg := "서버 백업이 예정대로 만들어지지 않고 있습니다. 마지막 성공: 없음"
	if st.LastSuccessAt != nil {
		msg = "서버 백업이 예정대로 만들어지지 않고 있습니다. 마지막 성공: " + st.LastSuccessAt.Format("2006-01-02 15:04 UTC")
	}
	if st.StaleReason == "restored" {
		msg = "백업에서 복원한 서버라 정기 서버 백업을 멈춰 두었습니다. 어드민의 DB 백업에서 설정을 확인하고 저장하세요"
	}
	r.event(ctx, KindStale, msg)
}

// event는 감사 기록과 알림을 남긴다.
func (r *Runner) event(ctx context.Context, kind, msg string) {
	a := &store.AuditEntry{Actor: "system", Kind: kind, Target: "instance", Message: msg}
	if err := r.Store.CreateAudit(context.WithoutCancel(ctx), a); err != nil {
		r.log().Warn("audit", "err", err)
	}
	if r.Notify != nil {
		r.Notify(kind, msg)
	}
}

// Start는 백업을 시작하고 바로 돌아온다. 한 번에 하나만 돈다.
func (r *Runner) Start(ctx context.Context, trigger string) (*store.ServerBackup, error) {
	c, err := r.config(ctx)
	if err != nil {
		return nil, err
	}
	if c.DestinationID == "" {
		return nil, fmt.Errorf("%w: 먼저 백업 저장소와 복구 방식을 저장하세요", ErrConfig)
	}
	box := r.Store.SecretBox()
	if box == nil {
		return nil, errNoKey
	}
	r.mu.Lock()
	if r.busy {
		r.mu.Unlock()
		return nil, ErrBusy
	}
	r.busy = true
	base := r.base
	r.wg.Add(1)
	r.mu.Unlock()
	finish := func() {
		r.mu.Lock()
		r.busy = false
		r.mu.Unlock()
		r.wg.Done()
	}
	if base == nil {
		base = context.WithoutCancel(ctx)
	}
	b := &store.ServerBackup{ID: store.NewID("sbk"), Status: "running", Trigger: trigger, DestinationID: c.DestinationID, KeyMode: c.KeyMode,
		MasterKeyID: MasterKeyID(box), CreatedAt: r.now()}
	b.ObjectKey = path.Join(ObjectDir, b.MasterKeyID, b.CreatedAt.Format("20060102T150405Z")+"-"+strings.TrimPrefix(b.ID, "sbk_")+objectExt)
	if err := r.Store.CreateServerBackup(ctx, b); err != nil {
		finish()
		return nil, err
	}
	job := *b // 돌려준 b는 호출자가 직렬화한다
	go func() {
		defer finish()
		r.run(base, c, box, &job)
	}()
	return b, nil
}

func (r *Runner) run(ctx context.Context, c *config, box *secret.Box, b *store.ServerBackup) {
	keep := context.WithoutCancel(ctx) // 결과 기록은 서버가 멈추는 중에도 남긴다
	defer func() {
		if v := recover(); v != nil {
			r.fail(keep, b, fmt.Errorf("panic: %v", v))
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	if err := r.create(ctx, c, box, b); err != nil {
		if ctx.Err() == context.Canceled {
			err = errors.New("the server stopped during the backup")
		}
		r.fail(keep, b, err)
		return
	}
	now := r.now()
	b.Status, b.FinishedAt = "done", &now
	if err := r.Store.UpdateServerBackup(keep, b); err != nil {
		r.log().Error("server backup: record result", "id", b.ID, "err", err)
		return
	}
	// 복원한 서버의 기록에는 원래 서버의 백업이 들어 있다. owner가 설정을 다시 저장할 때까지는 직접 만든 백업도 그것을 지우지 않는다.
	retention := c.Retention
	if restored, err := r.setting(keep, settingRestored, &restoredMark{}); err != nil || restored {
		retention = 0
	}
	if n := r.prune(ctx, b.ID, retention); n > 0 {
		b.Warning = joinWarning(b.Warning, fmt.Sprintf("오래된 백업 %d개를 저장소에서 지우지 못했습니다. 다음 백업 때 다시 시도합니다", n))
		r.Store.UpdateServerBackup(keep, b)
	}
	r.log().Info("server backup done", "id", b.ID, "bytes", b.SizeBytes, "object", b.ObjectKey)
	if r.Notify != nil {
		r.Notify(KindDone, fmt.Sprintf("서버 백업 완료 (%d bytes)", b.SizeBytes))
	}
}

func (r *Runner) fail(ctx context.Context, b *store.ServerBackup, err error) {
	now := r.now()
	b.Status, b.Error, b.FinishedAt = "failed", err.Error(), &now
	if uerr := r.Store.UpdateServerBackup(ctx, b); uerr != nil {
		r.log().Error("server backup: record result", "id", b.ID, "err", uerr)
	}
	r.log().Error("server backup failed", "id", b.ID, "err", err)
	r.event(ctx, KindFailed, "서버 백업 실패: "+err.Error())
	r.prune(ctx, b.ID, 0)
}

func joinWarning(a, b string) string {
	if a == "" {
		return b
	}
	return a + "\n" + b
}

// create는 스냅숏을 만들고 확인한 뒤 암호화해 올리고, 올린 객체를 다시 읽어 같은지 본다.
func (r *Runner) create(ctx context.Context, c *config, box *secret.Box, b *store.ServerBackup) error {
	st, err := r.Storage(ctx, b.DestinationID)
	if err != nil {
		return err
	}
	h := &Header{Version: formatVersion, KeyMode: c.KeyMode, MasterKeyID: b.MasterKeyID, CreatedAt: b.CreatedAt, AvenVersion: r.Version}
	var kek []byte
	if c.KeyMode == ModePassphrase {
		raw, _, err := box.Open(c.SealedKey)
		if err != nil {
			return fmt.Errorf("recovery passphrase key: %w", err)
		}
		if kek, err = base64.StdEncoding.DecodeString(raw); err != nil || len(kek) != 32 || c.KDF == nil {
			return errors.New("the stored recovery key is invalid; set the recovery passphrase again")
		}
		h.KDF = c.KDF
	} else {
		h.Salt = make([]byte, 16)
		if _, err := rand.Read(h.Salt); err != nil {
			return err
		}
		kek = masterKEK(box, h.Salt)
	}

	stage, err := os.MkdirTemp(r.DataDir, stagePrefix) // 0700
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	m := &Manifest{CreatedAt: b.CreatedAt, AvenVersion: r.Version, MasterKeyID: b.MasterKeyID}
	m.Hostname, _ = os.Hostname()
	names, warning, err := r.collect(ctx, stage, c.KeyMode, box, m)
	if err != nil {
		return err
	}
	b.Files, b.Warning = names, warning

	pr, pw := io.Pipe()
	produced := make(chan error, 1)
	sum := sha256.New()
	go func() {
		produced <- func() (err error) {
			defer func() { pw.CloseWithError(err) }() // nil이면 EOF
			s, err := newSealer(io.MultiWriter(pw, sum), h, kek)
			if err != nil {
				return err
			}
			if err := writeBody(s, stage, names, m); err != nil {
				return err
			}
			return s.Close()
		}()
	}()
	size, err := st.Put(ctx, b.ObjectKey, pr)
	pr.CloseWithError(errUnread) // Put이 끝까지 읽지 않고 돌아왔으면 쓰는 쪽을 풀어 준다
	if perr := <-produced; err == nil {
		err = perr
	}
	if err == nil {
		b.SizeBytes, b.SHA256 = size, hex.EncodeToString(sum.Sum(nil))
		if err = verifyObject(ctx, st, b); err != nil {
			err = fmt.Errorf("verify the uploaded backup: %w", err)
		}
	}
	if err != nil {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if derr := st.Delete(dctx, b.ObjectKey); derr != nil {
			r.log().Warn("server backup: delete incomplete object", "object", b.ObjectKey, "err", derr)
		}
	}
	return err
}

// verifyObject는 저장소의 객체를 다시 읽어 올린 것과 같은지 본다. 읽을 수 없는 백업은 성공으로 치지 않는다.
func verifyObject(ctx context.Context, st Storage, b *store.ServerBackup) error {
	rc, err := st.Get(ctx, b.ObjectKey)
	if err != nil {
		return err
	}
	defer rc.Close()
	h := sha256.New()
	n, err := io.Copy(h, rc)
	if err != nil {
		return err
	}
	if n != b.SizeBytes || hex.EncodeToString(h.Sum(nil)) != b.SHA256 {
		return fmt.Errorf("the stored object differs (%d of %d bytes)", n, b.SizeBytes)
	}
	return nil
}

// collect는 백업할 파일을 stage에 모은다. master.key는 passphrase 방식에서만 넣는다.
func (r *Runner) collect(ctx context.Context, stage, mode string, box *secret.Box, m *Manifest) ([]string, string, error) {
	// 디스크의 키가 메모리의 키와 다르면(파일을 바꿔 놓고 재시작하지 않음) 복원할 수 없는 백업이 된다.
	disk, raw, err := readMasterKey(filepath.Join(r.DataDir, fileMasterKey))
	if err != nil {
		return nil, "", fmt.Errorf("master key: %w", err)
	}
	if !hmac.Equal([]byte(MasterKeyID(disk)), []byte(m.MasterKeyID)) {
		return nil, "", errors.New("master.key on disk is not the key this server is running with")
	}
	db := filepath.Join(stage, platform.DBName)
	if err := r.Store.SnapshotTo(ctx, db); err != nil {
		return nil, "", fmt.Errorf("database snapshot: %w", err)
	}
	if err := os.Chmod(db, 0o600); err != nil {
		return nil, "", err
	}
	if m.SchemaVersion, err = store.InspectSnapshot(ctx, db, box, false); err != nil {
		return nil, "", err
	}
	names := []string{platform.DBName}
	warning := ""
	add := func(name string, data []byte) error {
		names = append(names, name)
		return os.WriteFile(filepath.Join(stage, name), data, 0o600)
	}
	if mode == ModePassphrase {
		if err := add(fileMasterKey, raw); err != nil {
			return nil, "", err
		}
	}
	for _, f := range []struct {
		name, path string
		optional   bool
	}{
		{fileSessionKey, filepath.Join(r.DataDir, fileSessionKey), false},
		{fileAgentKey, filepath.Join(r.DataDir, fileAgentKey), false},
		{fileAgentCert, filepath.Join(r.DataDir, fileAgentCert), false},
		{fileWakeKey, filepath.Join(r.DataDir, fileWakeKey), true},
		{fileEnv, r.EnvFile, false},
	} {
		if f.path == "" {
			continue
		}
		data, err := os.ReadFile(f.path)
		if err != nil {
			if !f.optional || !errors.Is(err, os.ErrNotExist) {
				warning = joinWarning(warning, fmt.Sprintf("%s을(를) 읽을 수 없어 백업에 넣지 못했습니다", f.path))
			}
			continue
		}
		if err := add(f.name, data); err != nil {
			return nil, "", err
		}
	}
	// 둘 중 하나만 있는 아카이브는 복원할 수 없다. 성공으로 남기면 오래된 정상 백업을 밀어낸다.
	if slices.Contains(names, fileAgentKey) != slices.Contains(names, fileAgentCert) {
		return nil, "", fmt.Errorf("only one of %s and %s could be read: %s", fileAgentKey, fileAgentCert, warning)
	}
	return names, warning, nil
}

// readMasterKey는 마스터 키 파일을 만들거나 고치지 않고 읽는다.
func readMasterKey(path string) (*secret.Box, []byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, nil, fmt.Errorf("%s is not a master key file", path)
	}
	box, err := secret.NewBox(key)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return box, raw, nil
}

// prune은 성공한 백업을 최신 retention개만 남기고(0이면 건드리지 않는다) 저장소에서도 지운다. 실패 기록은 failedKept개만
// 남긴다. 이 서버의 기록에 있는 객체만 지우므로 같은 버킷의 다른 서버 백업은 그대로다. 지우지 못한 수를 돌려준다.
func (r *Runner) prune(ctx context.Context, current string, retention int) int {
	runs, err := r.Store.ListServerBackups(ctx)
	if err != nil {
		return 0
	}
	done, failed, left := 0, 0, 0
	for _, b := range runs {
		switch b.Status {
		case "done":
			if done++; retention < 1 || done <= retention || b.ID == current {
				continue
			}
			if err := r.deleteObject(ctx, b); err != nil {
				r.log().Warn("server backup: delete old object", "object", b.ObjectKey, "err", err)
				left++ // 기록을 남겨 다음에 다시 지운다
				continue
			}
		case "failed":
			if failed++; failed <= failedKept {
				continue
			}
		default:
			continue
		}
		r.Store.DeleteServerBackup(ctx, b.ID)
	}
	return left
}

func (r *Runner) deleteObject(ctx context.Context, b *store.ServerBackup) error {
	st, err := r.Storage(ctx, b.DestinationID)
	if errors.Is(err, store.ErrNotFound) {
		return nil // 목적지가 지워졌으면 찾을 수 없다
	}
	if err != nil {
		return err
	}
	return st.Delete(ctx, b.ObjectKey)
}

// Delete는 백업 하나를 저장소와 기록에서 지운다.
func (r *Runner) Delete(ctx context.Context, b *store.ServerBackup) error {
	if b.Status == "running" {
		return ErrRunning
	}
	if b.Status == "done" {
		if err := r.deleteObject(ctx, b); err != nil {
			return err
		}
	}
	return r.Store.DeleteServerBackup(ctx, b.ID)
}

// Open은 저장소의 암호화된 아카이브를 그대로 연다(내려받기).
func (r *Runner) Open(ctx context.Context, b *store.ServerBackup) (io.ReadCloser, error) {
	if b.Status != "done" {
		return nil, ErrNotDone
	}
	st, err := r.Storage(ctx, b.DestinationID)
	if err != nil {
		return nil, err
	}
	return st.Get(ctx, b.ObjectKey)
}
