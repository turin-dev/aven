package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/secret"
	"github.com/turin-dev/aven/internal/serverbackup"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
)

// fakeOffsite는 메모리에 있는 S3 대역이다.
type fakeOffsite struct {
	mu      sync.Mutex
	objects map[string][]byte
	fail    error
}

func (f *fakeOffsite) Put(_ context.Context, key string, r io.Reader) (int64, error) {
	b, err := io.ReadAll(r)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return 0, f.fail
	}
	f.objects[key] = b
	return int64(len(b)), err
}

func (f *fakeOffsite) Get(_ context.Context, key string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b, ok := f.objects[key]; ok {
		return io.NopCloser(bytes.NewReader(b)), nil
	}
	return nil, errors.New("NoSuchKey")
}

func (f *fakeOffsite) Delete(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	delete(f.objects, key)
	return nil
}

type serverBackupsBody struct {
	Config serverbackup.ConfigView `json:"config"`
	Status serverbackup.Status     `json:"status"`
	Runs   []serverBackupView      `json:"runs"`
}

// serverBackupFixture는 authServer와 달리 GitHub 대역 서버를 띄우지 않는다(소켓이 필요 없다).
func serverBackupFixture(t *testing.T) (*ghFixture, http.Handler) {
	t.Helper()
	st, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	dir := t.TempDir()
	f := &ghFixture{t: t, ctx: context.Background(), st: st}
	f.srv = &Server{Store: st, Deploy: &deploy.Manager{Store: st, Cfg: deploy.Config{DataDir: dir, SelfEnvFile: filepath.Join(dir, "none.env")}},
		Events: &events.Bus{Store: st}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		AdminPassword: "password123", APIToken: "legacy-token", SessionKey: []byte("0123456789abcdef0123456789abcdef")}
	return f, f.srv.Handler()
}

func TestServerBackupsAPI(t *testing.T) {
	f, h := serverBackupFixture(t)
	dir := f.srv.dataDir()
	box, err := secret.LoadOrCreate(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	f.st.SetSecretBox(box)
	mem := &fakeOffsite{objects: map[string][]byte{}}
	f.srv.serverBackupRunner().Storage = func(context.Context, string) (serverbackup.Storage, error) { return mem, nil }

	_, ownerC := freshAccount(t, f, "boss@example.com", store.RoleOwner)
	_, adminC := freshAccount(t, f, "operator@example.com", store.RoleAdmin)
	tok := decodeBody[map[string]any](t, req(h, "POST", "/api/tokens", `{"name":"ops","scope":"instance","role":"admin"}`, ownerC))
	d := &store.BackupDestination{Name: "offsite", Type: store.DestS3, Endpoint: "https://s3.example.com", Bucket: "b", Prefix: "team/", AccessKey: "AK", SecretKey: "sk"}
	if err := f.st.CreateBackupDestination(f.ctx, d); err != nil {
		t.Fatal(err)
	}
	const base = "/api/owner/server-backups"
	pass := "correct horse battery"
	cfg := fmt.Sprintf(`{"enabled":true,"cron":"0 3 * * *","retention":7,"destination_id":%q,"key_mode":"passphrase","passphrase":%q}`, d.ID, pass)

	// 서버 owner의 세션만 쓸 수 있다: 서버 관리자와 owner의 API 토큰은 안 된다.
	for _, rt := range [][3]string{{"GET", base, ""}, {"PUT", base + "/config", cfg}, {"POST", base, ""}, {"GET", base + "/x/download", ""}, {"DELETE", base + "/x", ""}} {
		if w := req(h, rt[0], rt[1], rt[2], adminC); w.Code != 403 {
			t.Errorf("admin %s %s: %d", rt[0], rt[1], w.Code)
		}
		if w := req(h, rt[0], rt[1], rt[2], withBearer(tok["token"].(string))); w.Code != 403 {
			t.Errorf("owner token %s %s: %d", rt[0], rt[1], w.Code)
		}
		if w := req(h, rt[0], rt[1], rt[2], nil); w.Code != 401 {
			t.Errorf("anonymous %s %s: %d", rt[0], rt[1], w.Code)
		}
	}
	if v, err := f.st.GetSetting(f.ctx, "serverbackup.config"); err == nil {
		t.Fatalf("a refused request saved settings: %s", v)
	}

	if w := req(h, "POST", base, "", ownerC); w.Code != 400 {
		t.Errorf("start without settings: %d %s", w.Code, w.Body)
	}
	if w := req(h, "PUT", base+"/config", strings.Replace(cfg, pass, "short", 1), ownerC); w.Code != 400 {
		t.Errorf("short passphrase: %d", w.Code)
	}
	w := req(h, "PUT", base+"/config", cfg, ownerC)
	if w.Code != 200 || strings.Contains(w.Body.String(), pass) || strings.Contains(w.Body.String(), "sealed") {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	w = req(h, "POST", base, "", ownerC)
	if w.Code != 202 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	f.srv.serverBackupRunner().Wait()
	got := decodeBody[serverBackupsBody](t, req(h, "GET", base, "", ownerC))
	if len(got.Runs) != 1 || got.Runs[0].Status != "done" || !strings.HasPrefix(got.Runs[0].Object, "team/aven-server-backups/") ||
		got.Status.LastSuccessAt == nil || got.Status.NextRunAt == nil || got.Status.Stale || !got.Config.HasPassphrase {
		t.Fatalf("overview: %+v", got)
	}
	id := got.Runs[0].ID
	dl := req(h, "GET", base+"/"+id+"/download", "", ownerC)
	if dl.Code != 200 || !strings.Contains(dl.Header().Get("Content-Disposition"), ".avenbak") {
		t.Fatalf("download: %d %v", dl.Code, dl.Header())
	}
	if _, err := serverbackup.Restore(f.ctx, bytes.NewReader(dl.Body.Bytes()),
		serverbackup.RestoreOptions{DataDir: t.TempDir(), Keys: serverbackup.Keys{Passphrase: pass}, VerifyOnly: true}); err != nil {
		t.Errorf("downloaded backup: %v", err)
	}

	// 서버 백업이 있는 저장소는 지울 수 없고, 저장소가 거부하면 기록도 남는다.
	if w := req(h, "DELETE", "/api/backup-destinations/"+d.ID, "", adminC); w.Code != 409 {
		t.Errorf("delete destination in use: %d", w.Code)
	}
	mem.fail = errors.New("denied")
	if w := req(h, "DELETE", base+"/"+id, "", ownerC); w.Code != 502 {
		t.Errorf("delete with failing storage: %d", w.Code)
	}
	if w := req(h, "POST", base, "", ownerC); w.Code != 202 {
		t.Fatalf("start: %d", w.Code)
	}
	f.srv.serverBackupRunner().Wait()
	got = decodeBody[serverBackupsBody](t, req(h, "GET", base, "", ownerC))
	if len(got.Runs) != 2 || got.Runs[0].Status != "failed" || got.Runs[0].Error == "" {
		t.Fatalf("failed run: %+v", got.Runs)
	}
	if w := req(h, "GET", base+"/"+got.Runs[0].ID+"/download", "", ownerC); w.Code != 409 {
		t.Errorf("download failed run: %d", w.Code)
	}
	mem.fail = nil
	if w := req(h, "DELETE", base+"/"+id, "", ownerC); w.Code != 204 || len(mem.objects) != 0 {
		t.Errorf("delete: %d, %d objects", w.Code, len(mem.objects))
	}
	if w := req(h, "DELETE", "/api/backup-destinations/"+d.ID, "", adminC); w.Code != 409 {
		t.Errorf("delete destination used by the schedule: %d", w.Code)
	}
	if w := req(h, "PUT", base+"/config", strings.Replace(cfg, `"enabled":true`, `"enabled":false`, 1), ownerC); w.Code != 200 {
		t.Fatalf("disable: %d", w.Code)
	}
	if w := req(h, "DELETE", "/api/backup-destinations/"+d.ID, "", adminC); w.Code != 204 {
		t.Errorf("delete unused destination: %d %s", w.Code, w.Body)
	}

	audit, err := f.st.ListAudit(f.ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, a := range audit {
		kinds[a.Kind]++
		if strings.Contains(a.Message, pass) {
			t.Errorf("the passphrase is in the audit log: %s", a.Message)
		}
	}
	for kind, n := range map[string]int{"owner.server_backup_config": 2, "owner.server_backup_started": 2, "owner.server_backup_downloaded": 1,
		"owner.server_backup_deleted": 1, "serverbackup.failed": 1} {
		if kinds[kind] != n {
			t.Errorf("audit %s: %d, want %d", kind, kinds[kind], n)
		}
	}
}

func TestServerBackupStorageMustBeOffHost(t *testing.T) {
	f, _ := serverBackupFixture(t)
	d := &store.BackupDestination{Name: "disk", Type: store.DestLocal}
	if err := f.st.CreateBackupDestination(f.ctx, d); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.serverBackupStorage(f.ctx, d.ID); err == nil {
		t.Error("a local destination was accepted")
	}
	if _, err := f.srv.serverBackupStorage(f.ctx, "bkd_none"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing destination: %v", err)
	}
	if entries, _ := os.ReadDir(f.srv.Deploy.Cfg.DataDir); len(entries) != 0 {
		t.Errorf("files written: %v", entries)
	}
}
