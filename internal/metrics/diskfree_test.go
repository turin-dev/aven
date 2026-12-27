package metrics

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/store"
)

func TestDiskFreeAlerts(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "disk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &store.Project{Name: "apps"}
	env, err := st.CreateProject(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	svc := &store.Service{ProjectID: p.ID, Name: "web", SourceType: "image"}
	if err := st.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateInstance(ctx, &store.Instance{ServiceID: svc.ID, EnvironmentID: env.ID}); err != nil {
		t.Fatal(err)
	}
	c := &Collector{Store: st, Events: &events.Bus{Store: st}}
	for _, step := range []struct {
		freeGB float64
		want   string // 지금까지 나온 이벤트
	}{
		{0, ""}, // 아직 값을 보고한 적이 없다
		{50, ""},
		{9.9, "low"},
		{9, "low"},
		{10.5, "low"}, // 기준을 조금 넘은 것은 회복이 아니다
		{9.9, "low"},
		{1.5, "low critical"},
		{0, "low critical"},
		{1.4, "low critical"},
		{2.2, "low critical"},
		{1.9, "low critical"},
		{5, "low critical"},          // critical에서 low로 나아졌다
		{1, "low critical critical"}, // 다시 나빠졌다
		{50, "low critical critical"},
		{8, "low critical critical low"},
		{50, "low critical critical low"},
		{0, "low critical critical low critical"}, // 한 번에 가득 찼다
	} {
		c.checkDiskFree(ctx, store.LocalNodeID, uint64(step.freeGB*1e9))
		evs, err := st.ListEvents(ctx, p.ID, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for i := len(evs) - 1; i >= 0; i-- {
			if k, ok := strings.CutPrefix(evs[i].Kind, "node.disk_"); ok {
				got = append(got, k)
			}
		}
		if strings.Join(got, " ") != step.want {
			t.Fatalf("after %.1fGB: %v, want %q", step.freeGB, got, step.want)
		}
	}
}
