package serverbackup

import (
	"os"
	"path/filepath"
	"testing"
)

// 에이전트 CA의 키와 인증서 중 하나만 읽을 수 있으면 복원할 수 없는 백업이다. 실패로 남기고 이전 백업은 그대로 둔다.
func TestBackupFailsWithHalfAgentCA(t *testing.T) {
	for _, missing := range []string{fileAgentKey, fileAgentCert} {
		f := newFixture(t)
		f.save(t, func(in *Input) { in.Retention = 1 })
		good := f.backup(t)
		if good.Status != "done" {
			t.Fatalf("first backup: %+v", good)
		}
		if err := os.Remove(filepath.Join(f.r.DataDir, missing)); err != nil {
			t.Fatal(err)
		}
		if b := f.backup(t); b.Status != "failed" || b.Error == "" {
			t.Errorf("without %s: %+v", missing, b)
		}
		if len(f.mem.objects) != 1 || f.mem.objects[good.ObjectKey] == nil {
			t.Errorf("without %s: %d objects, the good backup must remain", missing, len(f.mem.objects))
		}
	}
}
