package serverbackup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/agentpki"
	"github.com/turin-dev/aven/internal/platform"
	"github.com/turin-dev/aven/internal/secret"
	"github.com/turin-dev/aven/internal/store"
)

// RestoredEnvName은 복원한 aven.env의 이름이다. 새 서버의 설정을 말없이 덮어쓰지 않도록 데이터 디렉터리에만 둔다.
const RestoredEnvName = "restored-aven.env"

const (
	restoreStagePrefix = ".restore-"
	previousPrefix     = "pre-restore-"
)

var (
	// ErrExisting은 데이터 디렉터리에 이미 설치가 있는데 교체하라는 지시가 없을 때다.
	ErrExisting = errors.New("the data directory already holds an Aven installation")
	// ErrServerRunning은 실행 중인 서버의 데이터를 바꾸려 할 때다. 교체를 지시해도 허용하지 않는다.
	ErrServerRunning = errors.New("aven-server is running on this data directory; stop it first")
)

// RestoreOptions는 오프라인 복원의 입력이다.
type RestoreOptions struct {
	DataDir string
	Keys    Keys
	// Replace면 있던 설치를 pre-restore-<시각>/으로 옮기고 복원한다.
	Replace bool
	// VerifyOnly면 확인만 하고 데이터 디렉터리의 기존 파일을 건드리지 않는다(실행 중인 서버에서도 된다).
	VerifyOnly bool
	Now        func() time.Time
	Warn       func(string)
}

// RestoreResult는 복원 결과다.
type RestoreResult struct {
	Header      *Header
	Manifest    *Manifest
	PreviousDir string // 이전 데이터를 옮긴 곳(없었으면 "")
	EnvFile     string // 복원한 aven.env(없었으면 "")
	HasAgentCA  bool
}

// installFiles는 교체 대상이다. aven.db를 마지막에 둔다: 도중에 죽으면 DB가 없는 상태가 되어, 키가 없는 DB로 서버가 뜨는 일이 없다.
var installFiles = []string{fileMasterKey, fileSessionKey, fileAgentKey, fileAgentCert, fileWakeKey, RestoredEnvName, platform.DBName}

// existing은 dir에 있는 설치 파일이다. 복원에 쓸 master.key를 먼저 갖다 둔 것은 설치로 보지 않는다
// (keyID를 아직 모르면 ""이고, 그때는 master.key만으로 판단하지 않는다).
func existing(dir, keyID string) ([]string, bool, error) {
	var found []string
	installed := false
	for _, name := range append([]string{platform.DBName + "-wal", platform.DBName + "-shm"}, installFiles...) {
		if _, err := os.Lstat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, false, err
		}
		found = append(found, name)
		switch name {
		case fileMasterKey:
			box, _, err := readMasterKey(filepath.Join(dir, name))
			installed = installed || keyID != "" && (err != nil || MasterKeyID(box) != keyID)
		case RestoredEnvName:
		default:
			installed = true
		}
	}
	return found, installed, nil
}

// preflight는 교체해도 되는지 확인하고 옮길 파일을 돌려준다.
func (o *RestoreOptions) preflight(ctx context.Context, keyID string) ([]string, error) {
	found, installed, err := existing(o.DataDir, keyID)
	if err != nil {
		return nil, err
	}
	if slices.Contains(found, platform.DBName) {
		switch err := store.CheckDatabaseUnused(ctx, platform.DBPath(o.DataDir)); {
		case errors.Is(err, store.ErrDatabaseInUse):
			return nil, ErrServerRunning
		case err != nil:
			// 깨진 DB는 복원하려는 이유일 수 있다. 실행 중인지 알 수 없다고 알리고 --replace에 맡긴다.
			o.warn(fmt.Sprintf("the existing database could not be opened, so a running server cannot be ruled out: %v", err))
		}
		// 확인하면서 WAL이 합쳐졌을 수 있다.
		if found, _, err = existing(o.DataDir, keyID); err != nil {
			return nil, err
		}
	}
	if installed && !o.Replace {
		return nil, fmt.Errorf("%w: %s", ErrExisting, o.DataDir)
	}
	return found, nil
}

func (o *RestoreOptions) warn(msg string) {
	if o.Warn != nil {
		o.Warn(msg)
	}
}

func (o *RestoreOptions) now() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}

// Restore는 r의 아카이브를 풀어 모두 확인한 다음에만 데이터 디렉터리의 파일을 바꾼다. 네트워크나 Docker를 쓰지 않는다.
func Restore(ctx context.Context, r io.Reader, o RestoreOptions) (*RestoreResult, error) {
	h, aad, err := readHeader(r)
	if err != nil {
		return nil, err
	}
	body, err := openBody(r, h, aad, o.Keys)
	if err != nil {
		return nil, err
	}
	res := &RestoreResult{Header: h}
	parent := o.DataDir
	if o.VerifyOnly {
		if _, err := os.Stat(parent); err != nil {
			parent = os.TempDir()
		}
	} else {
		// 큰 파일을 내려받기 전에 먼저 거부한다.
		if _, err := o.preflight(ctx, h.MasterKeyID); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(parent, 0o700); err != nil {
			return nil, err
		}
	}
	stage, err := os.MkdirTemp(parent, restoreStagePrefix) // 0700, 바꿀 파일과 같은 파일 시스템
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)

	m, err := readBody(ctxReader{ctx, body}, stage)
	if err != nil {
		return nil, err
	}
	res.Manifest = m
	box, err := o.verifyStage(ctx, stage, h, m)
	if err != nil {
		return nil, err
	}
	res.HasAgentCA = slices.Contains(m.names(), fileAgentKey) && slices.Contains(m.names(), fileAgentCert)
	if o.VerifyOnly {
		return res, nil
	}

	now := o.now()
	mark, _ := json.Marshal(restoredMark{At: now, BackupCreatedAt: m.CreatedAt})
	audit := &store.AuditEntry{Actor: "aven-server restore", Kind: "owner.server_backup_restored", Target: "instance",
		Message: fmt.Sprintf("%s에 만든 서버 백업(%s)에서 제어 평면을 복원했습니다", m.CreatedAt.Format("2006-01-02 15:04 UTC"), m.Hostname)}
	if err := store.MarkServerRestored(ctx, filepath.Join(stage, platform.DBName), settingRestored, string(mark), audit); err != nil {
		return nil, fmt.Errorf("mark the restored database: %w", err)
	}
	if slices.Contains(m.names(), fileEnv) {
		if err := os.Rename(filepath.Join(stage, fileEnv), filepath.Join(stage, RestoredEnvName)); err != nil {
			return nil, err
		}
		res.EnvFile = filepath.Join(o.DataDir, RestoredEnvName)
	}
	if err := syncFile(filepath.Join(stage, platform.DBName)); err != nil {
		return nil, err
	}
	// 푸는 동안 서버가 시작됐을 수 있다.
	old, err := o.preflight(ctx, MasterKeyID(box))
	if err != nil {
		return nil, err
	}
	res.PreviousDir, err = swap(o.DataDir, stage, old, now)
	return res, err
}

// verifyStage는 푼 파일을 확인하고, master.key가 아카이브에 없으면 받은 키를 써 둔다.
func (o *RestoreOptions) verifyStage(ctx context.Context, stage string, h *Header, m *Manifest) (*secret.Box, error) {
	keyPath := filepath.Join(stage, fileMasterKey)
	if h.KeyMode == ModeMasterKey {
		if slices.Contains(m.names(), fileMasterKey) {
			return nil, ErrDamaged
		}
		if err := writeSynced(keyPath, o.Keys.MasterKey.raw); err != nil {
			return nil, err
		}
	}
	box, _, err := readMasterKey(keyPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	if id := MasterKeyID(box); id != h.MasterKeyID || id != m.MasterKeyID {
		return nil, ErrWrongMasterKey
	}
	v, err := store.InspectSnapshot(ctx, filepath.Join(stage, platform.DBName), box, true)
	if errors.Is(err, store.ErrSnapshotValues) && !o.VerifyOnly {
		// 백업할 때 이미 읽을 수 없던 값이다. 그것 때문에 나머지까지 복원하지 못하게 하지는 않는다.
		o.warn(err.Error() + "; set these variables again after the restore")
	} else if err != nil {
		return nil, err
	}
	if v != m.SchemaVersion {
		return nil, fmt.Errorf("%w: schema version %d, the manifest says %d", ErrDamaged, v, m.SchemaVersion)
	}
	hasKey, hasCert := slices.Contains(m.names(), fileAgentKey), slices.Contains(m.names(), fileAgentCert)
	if hasKey != hasCert {
		return nil, fmt.Errorf("%w: only one of %s and %s is present", ErrDamaged, fileAgentKey, fileAgentCert)
	}
	if hasKey {
		if _, err := agentpki.LoadOrCreateCA(stage); err != nil {
			return nil, fmt.Errorf("agent CA: %w", err)
		}
	}
	return box, nil
}

func writeSynced(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	err = f.Sync()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// syncDir은 이름 바꾸기를 디스크에 남긴다(지원하지 않는 OS에서는 아무 일도 없다).
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// swap은 old를 pre-restore-<시각>/으로 옮기고 stage의 파일을 제자리에 놓는다. 실패하면 원래대로 되돌린다.
func swap(dataDir, stage string, old []string, now time.Time) (prev string, err error) {
	var undo []func() error
	defer func() {
		if err == nil {
			return
		}
		for i := len(undo) - 1; i >= 0; i-- {
			if uerr := undo[i](); uerr != nil {
				err = fmt.Errorf("%w (and putting the previous files back failed: %v; they are in %s)", err, uerr, prev)
				return
			}
		}
		if prev != "" {
			os.Remove(prev)
		}
		prev = ""
	}()
	move := func(from, to string) error {
		if err := os.Rename(from, to); err != nil {
			return err
		}
		undo = append(undo, func() error { return os.Rename(to, from) })
		return nil
	}
	if len(old) > 0 {
		prev, err = os.MkdirTemp(dataDir, previousPrefix+now.Format("20060102T150405Z")+"-")
		if err != nil {
			return "", err
		}
		for _, name := range old {
			if err := move(filepath.Join(dataDir, name), filepath.Join(prev, name)); err != nil {
				return prev, err
			}
		}
		syncDir(prev)
	}
	for _, name := range installFiles {
		from := filepath.Join(stage, name)
		if _, err := os.Lstat(from); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := move(from, filepath.Join(dataDir, name)); err != nil {
			return prev, err
		}
	}
	syncDir(dataDir)
	return prev, nil
}

// ctxReader는 ctx가 끝나면(Ctrl+C) 읽기를 멈춘다.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// LoadMasterKey는 복원에 쓸 마스터 키 파일을 읽는다.
func LoadMasterKey(path string) (*MasterKey, error) {
	box, raw, err := readMasterKey(path)
	if err != nil {
		return nil, err
	}
	return &MasterKey{box: box, raw: raw}, nil
}

// Describe는 아카이브의 머리말을 읽는다(키 없이). 본문을 이어 읽을 수 없으므로 확인용으로만 쓴다.
func Describe(r io.Reader) (*Header, error) {
	h, _, err := readHeader(r)
	return h, err
}

// Latest는 keys(버킷 전체 키) 중 가장 최근 서버 백업을 고른다. 여러 서버의 백업이 섞여 있으면 고르지 않고 오류를 낸다.
func Latest(keys []string) (string, error) {
	best, server := "", ""
	for _, k := range keys {
		if !strings.HasSuffix(k, objectExt) {
			continue
		}
		dir, name := filepath.ToSlash(filepath.Dir(k)), filepath.Base(k)
		if server != "" && dir != server {
			return "", errors.New("the bucket holds backups of more than one server; choose one with --object (see --list)")
		}
		server = dir
		if best == "" || name > filepath.Base(best) {
			best = k
		}
	}
	if best == "" {
		return "", errors.New("no server backup found under this prefix")
	}
	return best, nil
}
