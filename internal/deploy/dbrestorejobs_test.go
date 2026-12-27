package deploy

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/store"
)

// 복원의 결과는 메모리가 비어도(서버 재시작) 기록에서 읽을 수 있다.
func TestRestoreDBBackupIsRecorded(t *testing.T) {
	ctx := context.Background()
	f := newVerifyFixture(t, "postgres", "postgres:17-alpine")
	b := f.backup("postgres", []byte("dump"), time.Now())
	for _, c := range []struct{ code, err, status string }{{"0", "", "done"}, {"1", "pg_restore: error", "failed"}} {
		f.set("code", c.code)
		f.set("err", c.err)
		if err := f.m.RestoreDBBackup(ctx, b, f.db); err != nil {
			t.Fatal(err)
		}
		for i := 0; restoreRunning(b.ID) || !lockInstance(f.db.ID); i++ {
			if i > 200 {
				t.Fatal("restore did not finish")
			}
			time.Sleep(20 * time.Millisecond)
		}
		unlockInstance(f.db.ID)
		dbJobs.Lock()
		delete(dbJobs.restores, b.ID)
		dbJobs.Unlock()
		r, err := f.m.LastRestoreOf(ctx, b.ID)
		if err != nil || r == nil || r.Status != c.status || r.Interrupted || r.FinishedAt == nil || !strings.Contains(r.Error, c.err) {
			t.Errorf("%s: %+v %v", c.status, r, err)
		}
	}
	jobs, err := f.st.ListDBRestoreJobs(ctx, f.db.ID)
	if err != nil || len(jobs) != 2 || jobs[0].Status != "failed" || jobs[0].Type != store.RestoreJobBackup || !jobs[0].InPlace {
		t.Errorf("history: %+v %v", jobs, err)
	}
}
