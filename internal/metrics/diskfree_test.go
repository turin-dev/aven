package metrics

import (
	"context"
	"database/sql"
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
		c.checkDiskFree(ctx, store.LocalNodeID, uint64(step.freeGB*1e9), true)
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

func diskFixture(t *testing.T) (*Collector, func() string, *sql.DB) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "disk.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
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
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	return &Collector{Store: st, Events: &events.Bus{Store: st}}, func() string {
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
		return strings.Join(got, " ")
	}, raw
}

// 처음 본 값이 0이어도 잰 값이면 가득 찬 것이고, 재지 못한 0은 모르는 것이다.
func TestDiskFreeZero(t *testing.T) {
	ctx := context.Background()
	c, kinds, _ := diskFixture(t)
	c.checkDiskFree(ctx, store.LocalNodeID, 0, false)
	if k := kinds(); k != "" {
		t.Fatalf("unknown reading: %s", k)
	}
	c.checkDiskFree(ctx, store.LocalNodeID, 0, true)
	c.checkDiskFree(ctx, store.LocalNodeID, 0, false)
	if k := kinds(); k != "critical" {
		t.Fatalf("full disk: %q", k)
	}
	old, oldKinds, _ := diskFixture(t) // ok를 모르는 옛 agent의 0이 아닌 값
	old.checkDiskFree(ctx, store.LocalNodeID, 5e9, false)
	if k := oldKinds(); k != "low" {
		t.Fatalf("old agent: %q", k)
	}
}

// 프로젝트 조회나 이벤트 저장이 실패하면 다음 표본에서 다시 알린다.
func TestDiskAlertRetries(t *testing.T) {
	ctx := context.Background()
	for _, table := range []string{"instances", "events"} {
		c, kinds, raw := diskFixture(t)
		if _, err := raw.Exec("ALTER TABLE " + table + " RENAME TO gone"); err != nil {
			t.Fatal(err)
		}
		c.checkDiskFree(ctx, store.LocalNodeID, 1e9, true)
		if _, err := raw.Exec("ALTER TABLE gone RENAME TO " + table); err != nil {
			t.Fatal(err)
		}
		if k := kinds(); k != "" {
			t.Fatalf("%s: %q before the retry", table, k)
		}
		c.checkDiskFree(ctx, store.LocalNodeID, 1e9, true)
		c.checkDiskFree(ctx, store.LocalNodeID, 1e9, true)
		if k := kinds(); k != "critical" {
			t.Fatalf("%s: %q after the retry", table, k)
		}
	}
}
