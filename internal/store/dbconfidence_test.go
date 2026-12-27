package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
)

func TestDBJobHistoryIsBoundedAndPruned(t *testing.T) {
	ctx := context.Background()
	st, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	pending := &store.DBVerification{InstanceID: "ins_gone", Kind: "postgres", Trigger: "manual", Status: store.VerifyFailed, CleanupPending: true}
	if err := st.CreateDBVerification(ctx, pending); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 55; i++ {
		if err := st.CreateDBVerification(ctx, &store.DBVerification{InstanceID: "ins_gone", Kind: "postgres", Trigger: "manual", Status: store.VerifyPassed}); err != nil {
			t.Fatal(err)
		}
		if err := st.CreateDBRestoreJob(ctx, &store.DBRestoreJob{Type: store.RestoreJobBackup, SourceInstanceID: "ins_gone", TargetInstanceID: "ins_gone", Status: "done", StartedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	// 정리가 남은 기록은 보관 개수를 넘어도 지우지 않는다: 지우면 임시 볼륨의 이름을 잃는다.
	if vs, _ := st.ListDBVerifications(ctx, "ins_gone"); len(vs) != 51 || vs[50].ID != pending.ID {
		t.Errorf("verifications kept: %d", len(vs))
	}
	if js, _ := st.ListDBRestoreJobs(ctx, "ins_gone"); len(js) != 50 {
		t.Errorf("restore jobs kept: %d", len(js))
	}
	if err := st.PruneDBJobHistory(ctx); err != nil {
		t.Fatal(err)
	}
	if vs, _ := st.ListDBVerifications(ctx, "ins_gone"); len(vs) != 1 || vs[0].ID != pending.ID {
		t.Errorf("after prune: %d", len(vs))
	}
	if js, _ := st.ListDBRestoreJobs(ctx, "ins_gone"); len(js) != 0 {
		t.Errorf("restore jobs after prune: %d", len(js))
	}
}
