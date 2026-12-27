package serverbackup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/agentpki"
	"github.com/turin-dev/aven/internal/secret"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
)

const testPass = "correct horse battery"

type memStorage struct {
	mu      sync.Mutex
	objects map[string][]byte
	putErr  error
	delErr  error
	corrupt bool
	short   bool          // 끝까지 읽지 않고 성공을 돌려준다
	block   chan struct{} // 닫힐 때까지 Put이 기다린다
}

func (m *memStorage) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	if m.block != nil {
		select {
		case <-m.block:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	if m.short {
		n, err := io.ReadFull(r, make([]byte, 8))
		return int64(n), err
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.putErr != nil {
		return 0, m.putErr
	}
	n := len(b)
	if m.corrupt {
		b[n/2] ^= 1
	}
	m.objects[key] = b
	return int64(n), nil
}

func (m *memStorage) Get(_ context.Context, key string) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.objects[key]
	if !ok {
		return nil, errors.New("no such key")
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (m *memStorage) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.delErr != nil {
		return m.delErr
	}
	delete(m.objects, key)
	return nil
}

type fixture struct {
	r      *Runner
	mem    *memStorage
	dest   *store.BackupDestination
	now    time.Time
	evMu   sync.Mutex
	events []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	st, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	dir := t.TempDir()
	box, err := secret.LoadOrCreate(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetSecretBox(box)
	if _, err := agentpki.LoadOrCreateCA(dir); err != nil {
		t.Fatal(err)
	}
	// 서버는 백업 일정을 돌리기 전에 항상 변수를 암호화한다.
	if err := st.EncryptVariables(context.Background(), filepath.Join(dir, "backups"), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(t.TempDir(), "aven.env")
	for p, v := range map[string]string{filepath.Join(dir, "session.key"): "session-key-bytes", env: "AVEN_ADMIN_PASSWORD=hunter22-plain\n"} {
		if err := os.WriteFile(p, []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d := &store.BackupDestination{Name: "offsite", Type: store.DestS3, Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "AK", SecretKey: "s3-secret"}
	if err := st.CreateBackupDestination(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	f := &fixture{mem: &memStorage{objects: map[string][]byte{}}, dest: d, now: time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)}
	f.r = &Runner{Store: st, DataDir: dir, EnvFile: env, Version: "test",
		Storage: func(context.Context, string) (Storage, error) { return f.mem, nil },
		Notify:  func(kind, _ string) { f.evMu.Lock(); f.events = append(f.events, kind); f.evMu.Unlock() },
		Now:     func() time.Time { return f.now }}
	return f
}

func (f *fixture) save(t *testing.T, mut func(*Input)) {
	t.Helper()
	in := Input{Enabled: true, Cron: DefaultCron, Retention: 3, DestinationID: f.dest.ID, KeyMode: ModePassphrase, Passphrase: testPass}
	if mut != nil {
		mut(&in)
	}
	if _, err := f.r.SaveConfig(context.Background(), in); err != nil {
		t.Fatal(err)
	}
}

func masterKeyMode(in *Input) { in.KeyMode, in.Passphrase, in.MasterKeySaved = ModeMasterKey, "", true }

// backup은 백업을 하나 만들고 끝난 기록을 돌려준다.
func (f *fixture) backup(t *testing.T) *store.ServerBackup {
	t.Helper()
	b, err := f.r.Start(context.Background(), "manual")
	if err != nil {
		t.Fatal(err)
	}
	f.r.Wait()
	b, err = f.r.Store.GetServerBackup(context.Background(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f *fixture) archive(t *testing.T) []byte {
	t.Helper()
	b := f.backup(t)
	if b.Status != "done" {
		t.Fatalf("backup: %+v", b)
	}
	return f.mem.objects[b.ObjectKey]
}

func (f *fixture) key(t *testing.T) *MasterKey {
	t.Helper()
	k, err := LoadMasterKey(filepath.Join(f.r.DataDir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func restore(data []byte, o RestoreOptions) (*RestoreResult, error) {
	return Restore(context.Background(), bytes.NewReader(data), o)
}

func TestSealRoundTripAndTampering(t *testing.T) {
	kek := bytes.Repeat([]byte{7}, 32)
	seal := func(plain []byte) []byte {
		var b bytes.Buffer
		s, err := newSealer(&b, &Header{Version: formatVersion, KeyMode: ModePassphrase}, kek)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Write(plain); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	open := func(data []byte) ([]byte, error) {
		r := bytes.NewReader(data)
		h, aad, err := readHeader(r)
		if err != nil {
			return nil, err
		}
		key, err := h.unwrap(kek)
		if err != nil {
			return nil, ErrDamaged
		}
		g, _ := newGCM(key)
		return io.ReadAll(&opener{r: r, g: g, aad: aad})
	}
	const sealed = chunkSize + 16
	for _, n := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1, 3 * chunkSize, 3*chunkSize + 5} {
		plain := bytes.Repeat([]byte("abcdefg"), n/7+1)[:n]
		data := seal(plain)
		if got, err := open(data); err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("n=%d: %d bytes, %v", n, len(got), err)
		}
		for name, bad := range map[string][]byte{
			"last byte flipped": func() []byte { b := slices.Clone(data); b[len(b)-1] ^= 1; return b }(),
			"one byte short":    data[:len(data)-1],
			"trailing data":     append(slices.Clone(data), 0),
		} {
			if _, err := open(bad); !errors.Is(err, ErrDamaged) {
				t.Errorf("n=%d %s: %v", n, name, err)
			}
		}
	}
	data := seal(make([]byte, 3*chunkSize))
	// 조각 경계에서 잘린 파일은 모든 조각이 온전해도 거부한다.
	if _, err := open(data[:len(data)-sealed]); !errors.Is(err, ErrDamaged) {
		t.Errorf("truncated at a chunk boundary: %v", err)
	}
	// 머리말을 고치면 본문이 열리지 않는다.
	if _, err := open(bytes.Replace(data, []byte(`"aven_version":""`), []byte(`"aven_versioN":""`), 1)); !errors.Is(err, ErrDamaged) {
		t.Errorf("edited header: %v", err)
	}
	for _, junk := range [][]byte{nil, []byte("AVEN"), []byte("SQLite format 3\x00 something else")} {
		if _, err := open(junk); !errors.Is(err, ErrNotArchive) {
			t.Errorf("%q: %v", junk, err)
		}
	}
}

func TestKDFRejectsHostileParameters(t *testing.T) {
	good, err := newKDF()
	if err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*KDF){
		"memory":  func(k *KDF) { k.MemoryKiB = 1 << 30 },
		"time":    func(k *KDF) { k.Time = 1 << 30 },
		"weak":    func(k *KDF) { k.MemoryKiB = 8 },
		"threads": func(k *KDF) { k.Threads = 0 },
		"salt":    func(k *KDF) { k.Salt = nil },
		"name":    func(k *KDF) { k.Name = "none" },
	} {
		k := *good
		mut(&k)
		if _, err := k.derive(testPass); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := (*KDF)(nil).derive(testPass); err == nil {
		t.Error("missing KDF accepted")
	}
}

func TestBackupAndRestoreWithPassphrase(t *testing.T) {
	f := newFixture(t)
	f.save(t, nil)
	b := f.backup(t)
	if b.Status != "done" || b.Warning != "" || b.SizeBytes == 0 || b.SHA256 == "" {
		t.Fatalf("backup: %+v", b)
	}
	if want := []string{"aven.db", "master.key", "session.key", "agent-ca.key", "agent-ca.crt", "aven.env"}; !slices.Equal(b.Files, want) {
		t.Errorf("files: %v", b.Files)
	}
	data := f.mem.objects[b.ObjectKey]
	masterRaw, _ := os.ReadFile(filepath.Join(f.r.DataDir, "master.key"))
	caKey, _ := os.ReadFile(filepath.Join(f.r.DataDir, "agent-ca.key"))
	for name, s := range map[string][]byte{"master.key": bytes.TrimSpace(masterRaw), "agent CA": []byte("PRIVATE KEY"), "database": []byte("SQLite format 3"),
		"env": []byte("hunter22"), "passphrase": []byte(testPass)} {
		if bytes.Contains(data, s) {
			t.Errorf("%s is readable in the archive", name)
		}
	}
	// 복구 암호는 어디에도 저장하지 않는다.
	raw, _ := f.r.Store.GetSetting(context.Background(), settingConfig)
	if strings.Contains(raw, testPass) || !strings.Contains(raw, secret.Prefix) {
		t.Errorf("stored config: %s", raw)
	}
	if left, _ := filepath.Glob(filepath.Join(f.r.DataDir, ".server-backup-*")); len(left) != 0 {
		t.Errorf("staging left: %v", left)
	}

	dir := filepath.Join(t.TempDir(), "new", "aven")
	if _, err := restore(data, RestoreOptions{DataDir: dir}); !errors.Is(err, ErrNeedPassphrase) {
		t.Fatalf("no passphrase: %v", err)
	}
	if _, err := restore(data, RestoreOptions{DataDir: dir, Keys: Keys{Passphrase: "wrong passphrase!"}}); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("wrong passphrase: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused restore created the data directory")
	}
	res, err := restore(data, RestoreOptions{DataDir: dir, Keys: Keys{Passphrase: testPass}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.HasAgentCA || res.PreviousDir != "" || res.EnvFile != filepath.Join(dir, RestoredEnvName) {
		t.Errorf("result: %+v", res)
	}
	for name, want := range map[string][]byte{"master.key": masterRaw, "agent-ca.key": caKey, "session.key": []byte("session-key-bytes")} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s differs: %v", name, err)
		}
		if fi, err := os.Stat(filepath.Join(dir, name)); err == nil && fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v", name, fi.Mode())
		}
	}
	// 복원한 디렉터리로 서버가 하는 대로 연다.
	st, err := store.Open(filepath.Join(dir, "aven.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	box, err := secret.LoadOrCreate(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetSecretBox(box)
	d, err := st.GetBackupDestination(context.Background(), f.dest.ID)
	if err != nil || d.SecretKey != "s3-secret" {
		t.Fatalf("destination: %+v %v", d, err)
	}
	audit, _ := st.ListAudit(context.Background(), 5)
	if len(audit) != 1 || audit[0].Kind != "owner.server_backup_restored" {
		t.Errorf("audit: %+v", audit)
	}
	runs, _ := st.ListServerBackups(context.Background())
	if len(runs) != 1 || runs[0].Status != "failed" {
		t.Errorf("the run that was in progress in the snapshot: %+v", runs)
	}

	// 복원한 서버는 owner가 설정을 다시 저장할 때까지 백업하지도, 원래 서버의 백업을 정리하지도 않는다.
	var kinds []string
	r2 := &Runner{Store: st, DataDir: dir, Storage: f.r.Storage, Now: func() time.Time { return f.now.Add(100 * 24 * time.Hour) },
		Notify: func(k, _ string) { kinds = append(kinds, k) }}
	r2.Tick(context.Background())
	r2.Tick(context.Background())
	r2.Wait()
	_, s, runs, err := r2.Overview(context.Background())
	if err != nil || len(runs) != 1 || !s.Stale || s.StaleReason != "restored" || s.NextRunAt != nil {
		t.Fatalf("restored status: %+v runs=%d %v", s, len(runs), err)
	}
	if !slices.Equal(kinds, []string{KindStale}) {
		t.Errorf("events: %v", kinds)
	}
	if _, err := r2.SaveConfig(context.Background(), Input{Enabled: true, Cron: DefaultCron, Retention: 3, DestinationID: f.dest.ID, KeyMode: ModePassphrase}); err != nil {
		t.Fatal(err)
	}
	if _, s, _, _ = r2.Overview(context.Background()); s.Stale || s.NextRunAt == nil {
		t.Errorf("after saving: %+v", s)
	}
}

func TestMasterKeyModeLeavesKeyOut(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	in := Input{Enabled: true, Cron: DefaultCron, Retention: 3, DestinationID: f.dest.ID, KeyMode: ModeMasterKey}
	if _, err := f.r.SaveConfig(ctx, in); !errors.Is(err, ErrConfig) {
		t.Fatalf("not confirmed that the key is saved: %v", err)
	}
	f.save(t, masterKeyMode)
	b := f.backup(t)
	if b.Status != "done" || slices.Contains(b.Files, "master.key") {
		t.Fatalf("backup: %+v", b)
	}
	data := f.mem.objects[b.ObjectKey]
	dir := t.TempDir()
	if _, err := restore(data, RestoreOptions{DataDir: dir}); !errors.Is(err, ErrNeedMasterKey) {
		t.Fatalf("no key: %v", err)
	}
	if _, err := secret.LoadOrCreate(filepath.Join(t.TempDir(), "k")); err != nil {
		t.Fatal(err)
	}
	otherPath := filepath.Join(t.TempDir(), "master.key")
	secret.LoadOrCreate(otherPath)
	other, err := LoadMasterKey(otherPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restore(data, RestoreOptions{DataDir: dir, Keys: Keys{MasterKey: other}}); !errors.Is(err, ErrWrongMasterKey) {
		t.Fatalf("other server's key: %v", err)
	}
	// 보관해 둔 키를 데이터 디렉터리에 먼저 놓은 것은 "이미 설치됨"이 아니다.
	raw, _ := os.ReadFile(filepath.Join(f.r.DataDir, "master.key"))
	os.WriteFile(filepath.Join(dir, "master.key"), raw, 0o600)
	if _, err := restore(data, RestoreOptions{DataDir: dir, Keys: Keys{MasterKey: f.key(t)}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "master.key")); !bytes.Equal(got, raw) {
		t.Error("master.key differs")
	}
}

func TestRestoreRefusesExistingAndRunning(t *testing.T) {
	f := newFixture(t)
	f.save(t, nil)
	data := f.archive(t)
	keys := Keys{Passphrase: testPass}

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "aven.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(context.Background(), "who", "previous"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "session.key"), []byte("old session"), 0o600)
	os.MkdirAll(filepath.Join(dir, "logs"), 0o700)
	// 실행 중이면 --replace로도 거부한다.
	for _, replace := range []bool{false, true} {
		if _, err := restore(data, RestoreOptions{DataDir: dir, Keys: keys, Replace: replace}); !errors.Is(err, ErrServerRunning) {
			t.Fatalf("running, replace=%v: %v", replace, err)
		}
	}
	if _, err := restore(data, RestoreOptions{DataDir: dir, Keys: keys, VerifyOnly: true}); err != nil {
		t.Fatalf("verify-only next to a running server: %v", err)
	}
	if err := st.SetSetting(context.Background(), "still", "writable"); err != nil {
		t.Fatalf("the running database was disturbed: %v", err)
	}
	st.Close()
	if _, err := restore(data, RestoreOptions{DataDir: dir, Keys: keys}); !errors.Is(err, ErrExisting) {
		t.Fatalf("existing: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "session.key")); string(b) != "old session" {
		t.Fatal("a refused restore changed files")
	}
	res, err := restore(data, RestoreOptions{DataDir: dir, Keys: keys, Replace: true})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "session.key")); string(b) != "session-key-bytes" {
		t.Errorf("session.key: %s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(res.PreviousDir, "session.key")); string(b) != "old session" {
		t.Errorf("kept session.key: %s", b)
	}
	old, err := store.Open(filepath.Join(res.PreviousDir, "aven.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if v, err := old.GetSetting(context.Background(), "who"); err != nil || v != "previous" {
		t.Errorf("kept database: %q %v", v, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, restoreStagePrefix+"*")); len(left) != 0 {
		t.Errorf("staging left: %v", left)
	}
}

// 깨진 DB를 되살리려고 복원하는 경우가 있으므로 --replace면 진행하고 원본은 남긴다.
func TestRestoreOverDamagedDatabase(t *testing.T) {
	f := newFixture(t)
	f.save(t, nil)
	data := f.archive(t)
	dir := t.TempDir()
	junk := bytes.Repeat([]byte("not a database "), 1000)
	os.WriteFile(filepath.Join(dir, "aven.db"), junk, 0o600)
	warned := ""
	res, err := restore(data, RestoreOptions{DataDir: dir, Keys: Keys{Passphrase: testPass}, Replace: true, Warn: func(s string) { warned = s }})
	if err != nil {
		t.Fatal(err)
	}
	if warned == "" {
		t.Error("no warning that a running server cannot be ruled out")
	}
	if b, _ := os.ReadFile(filepath.Join(res.PreviousDir, "aven.db")); !bytes.Equal(b, junk) {
		t.Error("the damaged database was not kept")
	}
}

func TestDamagedArchiveChangesNothing(t *testing.T) {
	f := newFixture(t)
	f.save(t, nil)
	data := f.archive(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "session.key"), []byte("old"), 0o600)
	for name, bad := range map[string][]byte{
		"truncated": data[:len(data)-100],
		"flipped":   func() []byte { b := slices.Clone(data); b[len(b)/2] ^= 1; return b }(),
	} {
		if _, err := restore(bad, RestoreOptions{DataDir: dir, Keys: Keys{Passphrase: testPass}, Replace: true}); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: %v", name, err)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "session.key" {
		t.Errorf("data directory changed: %v", entries)
	}
}

func TestSwapRollsBack(t *testing.T) {
	dir := t.TempDir()
	stage := filepath.Join(dir, "stage")
	os.Mkdir(stage, 0o700)
	for name, v := range map[string]string{"master.key": "new", "session.key": "new", "aven.db": "new"} {
		os.WriteFile(filepath.Join(stage, name), []byte(v), 0o600)
	}
	os.WriteFile(filepath.Join(dir, "master.key"), []byte("old"), 0o600)
	os.WriteFile(filepath.Join(dir, "aven.db"), []byte("old"), 0o600)
	// 비어 있지 않은 디렉터리 위로는 이름을 바꿀 수 없다: 마지막 단계(aven.db 직전)에서 실패한다.
	os.MkdirAll(filepath.Join(dir, "session.key", "x"), 0o700)
	if _, err := swap(dir, stage, []string{"master.key", "aven.db"}, time.Now()); err == nil {
		t.Fatal("swap succeeded")
	}
	for _, name := range []string{"master.key", "aven.db"} {
		if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != "old" {
			t.Errorf("%s = %q after rollback", name, b)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, previousPrefix+"*")); len(left) != 0 {
		t.Errorf("empty pre-restore directory left: %v", left)
	}
}

func TestFailuresAreRecordedAndReported(t *testing.T) {
	for name, tc := range map[string]struct {
		mut  func(*fixture)
		want string
	}{
		"upload":    {func(f *fixture) { f.mem.putErr = errors.New("AccessDenied") }, "AccessDenied"},
		"corrupted": {func(f *fixture) { f.mem.corrupt = true }, "verify the uploaded backup"},
		"unread":    {func(f *fixture) { f.mem.short = true }, "stopped reading"},
		"destination": {func(f *fixture) {
			f.r.Storage = func(context.Context, string) (Storage, error) { return nil, store.ErrNotFound }
		}, "not found"},
		"other key on disk": {func(f *fixture) {
			p := filepath.Join(f.r.DataDir, "master.key")
			os.Remove(p)
			secret.LoadOrCreate(p)
		}, "not the key this server is running with"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.save(t, nil)
			tc.mut(f)
			b := f.backup(t)
			if b.Status != "failed" || !strings.Contains(b.Error, tc.want) || b.FinishedAt == nil {
				t.Fatalf("run: %+v", b)
			}
			if !slices.Equal(f.events, []string{KindFailed}) {
				t.Errorf("events: %v", f.events)
			}
			audit, _ := f.r.Store.ListAudit(context.Background(), 5)
			if len(audit) != 1 || audit[0].Kind != KindFailed || audit[0].Actor != "system" {
				t.Errorf("audit: %+v", audit)
			}
			if len(f.mem.objects) != 0 {
				t.Error("an incomplete object was left in storage")
			}
			if left, _ := filepath.Glob(filepath.Join(f.r.DataDir, stagePrefix+"*")); len(left) != 0 {
				t.Errorf("staging left: %v", left)
			}
		})
	}
}

func TestMissingFilesAreWarned(t *testing.T) {
	f := newFixture(t)
	f.save(t, nil)
	os.Remove(f.r.EnvFile)
	b := f.backup(t)
	if b.Status != "done" || !strings.Contains(b.Warning, f.r.EnvFile) || slices.Contains(b.Files, "aven.env") {
		t.Fatalf("run: %+v", b)
	}
}

func TestOnlyOneBackupAtATime(t *testing.T) {
	f := newFixture(t)
	f.save(t, nil)
	f.mem.block = make(chan struct{})
	b, err := f.r.Start(context.Background(), "manual")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.Start(context.Background(), "manual"); !errors.Is(err, ErrBusy) {
		t.Errorf("second start: %v", err)
	}
	if err := f.r.Delete(context.Background(), b); !errors.Is(err, ErrRunning) {
		t.Errorf("delete running: %v", err)
	}
	close(f.mem.block)
	f.r.Wait()
}

// 서버가 멈추면 진행 중인 백업도 멈추고, Loop는 결과가 기록된 뒤에 돌아온다.
func TestLoopStopsRunningBackup(t *testing.T) {
	f := newFixture(t)
	f.save(t, nil)
	f.mem.block = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.r.Loop(ctx); close(done) }()
	for {
		f.r.mu.Lock()
		ready := f.r.base != nil
		f.r.mu.Unlock()
		if ready {
			break
		}
		time.Sleep(time.Millisecond)
	}
	b, err := f.r.Start(context.Background(), "manual")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("Loop did not stop")
	}
	b, _ = f.r.Store.GetServerBackup(context.Background(), b.ID)
	if b.Status != "failed" || !strings.Contains(b.Error, "server stopped") {
		t.Fatalf("run: %+v", b)
	}
}

func TestRetention(t *testing.T) {
	f := newFixture(t)
	f.save(t, func(in *Input) { in.Retention = 2 })
	f.mem.objects["aven-server-backups/other-server/x.avenbak"] = []byte("someone else's")
	var ids []string
	for range 4 {
		ids = append(ids, f.backup(t).ID)
		f.now = f.now.Add(time.Hour)
	}
	runs, _ := f.r.Store.ListServerBackups(context.Background())
	if len(runs) != 2 || runs[0].ID != ids[3] || runs[1].ID != ids[2] || len(f.mem.objects) != 3 {
		t.Fatalf("kept %d runs, %d objects", len(runs), len(f.mem.objects))
	}
	// 지우지 못한 백업은 기록에 남겨 다시 시도하고, 새 백업에 경고를 단다. 실패한 백업은 오래된 백업을 밀어내지 않는다.
	f.mem.delErr = errors.New("denied")
	if b := f.backup(t); b.Status != "done" || b.Warning == "" {
		t.Errorf("run: %+v", b)
	}
	f.now = f.now.Add(time.Hour)
	f.mem.putErr = errors.New("down")
	f.backup(t)
	f.mem.delErr = nil
	f.backup(t)
	if runs, _ := f.r.Store.ListServerBackups(context.Background()); len(runs) != 5 {
		t.Errorf("failed runs pruned good backups: %d", len(runs))
	}
}

// 복원한 시험용 서버에서 직접 만든 백업이 기록에 남은 원래 서버의 백업을 지우면 안 된다.
func TestManualBackupAfterRestoreKeepsOriginals(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.save(t, func(in *Input) { in.Retention = 1 })
	first := f.backup(t)
	if err := f.r.Store.SetSetting(ctx, settingRestored, "{}"); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)
	if b := f.backup(t); b.Status != "done" {
		t.Fatalf("backup: %+v", b)
	}
	if _, ok := f.mem.objects[first.ObjectKey]; !ok {
		t.Fatal("a backup on the restored copy deleted the original server's backup")
	}
	// owner가 설정을 다시 저장하면 보관 개수를 지킨다.
	f.save(t, func(in *Input) { in.Retention = 1 })
	f.now = f.now.Add(time.Hour)
	f.backup(t)
	if len(f.mem.objects) != 1 {
		t.Fatalf("objects after saving the settings: %d", len(f.mem.objects))
	}
}

func TestScheduleCatchUpAndStale(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.save(t, nil) // 12:00, 매일 03:00
	tick := func() int {
		f.r.Tick(ctx)
		f.r.Wait()
		runs, err := f.r.Store.ListServerBackups(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(runs)
	}
	if n := tick(); n != 0 {
		t.Fatalf("ran before it was due: %d", n)
	}
	f.now = time.Date(2026, 5, 2, 3, 0, 30, 0, time.UTC)
	if n := tick(); n != 1 {
		t.Fatalf("due: %d", n)
	}
	f.now = f.now.Add(time.Minute)
	if n := tick(); n != 1 {
		t.Fatalf("ran twice: %d", n)
	}
	// 꺼져 있던 동안 놓친 백업은 한 번만 만든다.
	f.now = time.Date(2026, 5, 5, 20, 0, 0, 0, time.UTC)
	if n := tick(); n != 2 {
		t.Fatalf("catch-up: %d", n)
	}
	if slices.Contains(f.events, KindStale) {
		t.Error("reported overdue while the catch-up backup was being made")
	}
	f.events = nil
	// 실패가 이어지면 예정 시각에서 6시간이 지나 한 번 알리고, 성공하면 다시 알릴 수 있다.
	f.mem.putErr = errors.New("down")
	f.now = time.Date(2026, 5, 6, 3, 0, 0, 0, time.UTC)
	tick()
	_, st, _, _ := f.r.Overview(ctx)
	if st.Stale {
		t.Error("stale right after the first failure")
	}
	f.now = time.Date(2026, 5, 6, 9, 1, 0, 0, time.UTC)
	tick()
	tick()
	if _, st, _, _ = f.r.Overview(ctx); !st.Stale || st.StaleReason != "overdue" {
		t.Errorf("status: %+v", st)
	}
	if !slices.Equal(f.events, []string{KindFailed, KindStale}) {
		t.Errorf("events: %v", f.events)
	}
	f.mem.putErr = nil
	f.now = time.Date(2026, 5, 7, 3, 0, 0, 0, time.UTC)
	tick()
	if _, st, _, _ = f.r.Overview(ctx); st.Stale {
		t.Errorf("still stale after a success: %+v", st)
	}
	f.save(t, func(in *Input) { in.Enabled = false })
	f.now = f.now.Add(90 * 24 * time.Hour)
	if n := tick(); n != 4 {
		t.Errorf("disabled schedule ran: %d", n)
	}
	if _, st, _, _ = f.r.Overview(ctx); st.Stale || st.NextRunAt != nil {
		t.Errorf("disabled: %+v", st)
	}
}

func TestSaveConfigValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	local := &store.BackupDestination{Name: "disk", Type: store.DestLocal}
	if err := f.r.Store.CreateBackupDestination(ctx, local); err != nil {
		t.Fatal(err)
	}
	good := Input{Enabled: true, Cron: DefaultCron, Retention: 3, DestinationID: f.dest.ID, KeyMode: ModePassphrase, Passphrase: testPass}
	for name, mut := range map[string]func(*Input){
		"cron":              func(in *Input) { in.Cron = "nope" },
		"impossible cron":   func(in *Input) { in.Cron = "0 0 30 2 *" },
		"too frequent":      func(in *Input) { in.Cron = "*/10 * * * *" },
		"retention":         func(in *Input) { in.Retention = 0 },
		"no destination":    func(in *Input) { in.DestinationID = "" },
		"local destination": func(in *Input) { in.DestinationID = local.ID },
		"no passphrase":     func(in *Input) { in.Passphrase = "" },
		"short passphrase":  func(in *Input) { in.Passphrase = "short" },
		"padded passphrase": func(in *Input) { in.Passphrase = " " + testPass },
		"key mode":          func(in *Input) { in.KeyMode = "plain" },
	} {
		in := good
		mut(&in)
		if _, err := f.r.SaveConfig(ctx, in); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := f.r.Start(ctx, "manual"); !errors.Is(err, ErrConfig) {
		t.Errorf("start without settings: %v", err)
	}
	v, err := f.r.SaveConfig(ctx, good)
	if err != nil || !v.HasPassphrase {
		t.Fatalf("%+v %v", v, err)
	}
	// 암호를 다시 보내지 않으면 유지한다.
	good.Passphrase, good.Retention = "", 5
	if v, err = f.r.SaveConfig(ctx, good); err != nil || !v.HasPassphrase || v.Retention != 5 {
		t.Errorf("%+v %v", v, err)
	}
	if _, err := restore(f.archive(t), RestoreOptions{DataDir: t.TempDir(), Keys: Keys{Passphrase: testPass}, VerifyOnly: true}); err != nil {
		t.Errorf("kept passphrase: %v", err)
	}
}

func TestLatest(t *testing.T) {
	got, err := Latest([]string{"p/a/k1/20260501T030000Z-zz.avenbak", "p/a/k1/20260503T030000Z-aa.avenbak", "p/a/k1/notes.txt"})
	if err != nil || got != "p/a/k1/20260503T030000Z-aa.avenbak" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := Latest([]string{"a/k1/1.avenbak", "a/k2/2.avenbak"}); err == nil {
		t.Error("picked between two servers")
	}
	if _, err := Latest(nil); err == nil {
		t.Error("empty bucket")
	}
}
