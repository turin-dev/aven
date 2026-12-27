package deploy

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/store"
)

func TestCheckImageUpdatePolicyForDatabases(t *testing.T) {
	db := func(kind string) *store.Service { return &store.Service{SourceType: "database", DatabaseKind: &kind} }
	for _, tc := range []struct {
		svc           *store.Service
		image, policy string
		ok            bool
	}{
		{db("postgres"), "postgres:17-alpine", "patch", true},
		{db("postgres"), "postgres:17.2", "patch", true},
		{db("postgres"), "postgres:17-alpine", "minor", false},
		{db("postgres"), "postgres:latest", "patch", false},
		{db("postgres"), "postgres", "patch", false},
		{db("postgres"), "postgres:alpine", "patch", false},
		{db("mysql"), "mysql:8.4", "patch", true},
		{db("mysql"), "mysql:8", "patch", false},
		{db("redis"), "redis:7.4-alpine", "patch", true},
		{db("mongo"), "mongo:8.0", "patch", true},
		{db("bucket"), "pgsty/minio:RELEASE.2026-08-04T00-00-00Z", "patch", false},
		{db("mysql"), "mysql:latest", "disabled", true},
		{&store.Service{SourceType: "image"}, "acme/app:latest", "minor", true},
		{&store.Service{SourceType: "repo"}, "", "patch", false},
	} {
		if err := CheckImageUpdatePolicy(tc.svc, tc.image, tc.policy); (err == nil) != tc.ok {
			t.Errorf("%s %s %s: %v", tc.svc.SourceType, tc.image, tc.policy, err)
		}
	}
}

// 기본 DB 이미지는 같은 태그로 다시 빌드된다: digest가 바뀌면 배포하고, HA 구성원은 건드리지 않는다.
func TestDatabaseImageUpdate(t *testing.T) {
	ctx := context.Background()
	tags := map[string]string{"17-alpine": "sha256:one"}
	f := newImageUpdateFixture(t, "postgres:17-alpine", tags)
	src := f.instance(t)
	kind := "postgres"
	svc := &store.Service{ProjectID: f.project(t), Name: "db", SourceType: "database", DatabaseKind: &kind}
	if err := f.st.CreateService(ctx, svc); err != nil {
		t.Fatal(err)
	}
	in := &store.Instance{ServiceID: svc.ID, EnvironmentID: src.EnvironmentID}
	in.Image, in.ImageUpdatePolicy, in.ImageUpdateWindow = src.Image, "patch", "anytime"
	if err := f.st.CreateInstance(ctx, in); err != nil {
		t.Fatal(err)
	}
	d := &store.Deployment{ServiceID: svc.ID, EnvironmentID: in.EnvironmentID, InstanceID: in.ID, Trigger: "manual",
		Spec: in.Spec, ReqSpec: in.Spec, NodeID: store.LocalNodeID, Status: store.DepLive}
	if err := f.st.CreateDeployment(ctx, d); err != nil {
		t.Fatal(err)
	}
	f.st.SetInstanceStatus(ctx, in.ID, store.InstOnline, &d.ID)
	src.ImageUpdatePolicy = "disabled"
	f.st.UpdateInstanceConfig(ctx, src)
	f.id = in.ID

	now := time.Now().UTC()
	f.m.imageUpdateTick(ctx, now)
	if f.count() != 0 {
		t.Fatal("deployed without a new digest")
	}
	c := &store.HACluster{ProjectID: svc.ProjectID, EnvironmentID: in.EnvironmentID, RootServiceID: svc.ID, Kind: kind, PrimaryServiceID: svc.ID, Status: store.HAActive}
	if err := f.st.CreateHACluster(ctx, c, []store.HAMember{{ServiceID: svc.ID, Role: "root"}}); err != nil {
		t.Fatal(err)
	}
	tags["17-alpine"] = "sha256:two"
	if _, err := f.m.CheckImageUpdate(ctx, f.instance(t), now); !errors.Is(err, ErrImageUpdateHA) {
		t.Fatalf("HA member: %v", err)
	}
	f.st.DeleteHACluster(ctx, c.ID)
	f.m.imageUpdateTick(ctx, now.Add(time.Hour))
	dep, err := f.st.GetDeployment(ctx, f.waitDispatch(t))
	if err != nil || dep.Trigger != "image_update" || *dep.Image != "docker.io/library/postgres@sha256:two" {
		t.Fatalf("deployment: %+v %v", dep, err)
	}
	if got := *f.instance(t).Image; got != "postgres:17-alpine" {
		t.Fatalf("configured tag changed: %s", got)
	}
}

func (f *imageUpdateFixture) project(t *testing.T) string {
	t.Helper()
	env, err := f.st.GetEnvironment(context.Background(), f.in.EnvironmentID)
	if err != nil {
		t.Fatal(err)
	}
	return env.ProjectID
}

// dbDriver는 볼륨을 내보낼 때 컨테이너가 멈춰 있는지 기록한다.
type dbDriver struct {
	*localFake
	exportErr error
	onExport  func()
}

func (d *dbDriver) Start(_ context.Context, name string) error {
	d.n.log.add("local:start:" + name)
	return nil
}
func (d *dbDriver) EnsureVolume(context.Context, string, map[string]string) error { return nil }
func (d *dbDriver) ExportVolume(_ context.Context, _, _ string, w io.Writer) error {
	d.n.log.add("local:export")
	if d.onExport != nil {
		d.onExport()
	}
	if d.exportErr != nil {
		return d.exportErr
	}
	_, err := w.Write([]byte("data"))
	return err
}

func TestDatabaseUpdateStopsBeforeBackup(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name      string
		exportErr error
		during    func(f *imageUpdateFixture)
		ops       string
		status    string
		deployed  bool
		protected bool
	}{
		{name: "waits for approval", ops: "stop export start", status: "deploying", protected: true},
		{name: "applied", ops: "stop export", status: "deploying", deployed: true},
		{name: "backup fails", exportErr: errors.New("disk full"), ops: "stop export start", status: "failed"},
		{name: "policy turned off during the backup", ops: "stop export start", status: "available", during: func(f *imageUpdateFixture) {
			in, _ := f.st.GetInstance(ctx, f.id)
			in.ImageUpdatePolicy = "disabled"
			f.st.UpdateInstanceConfig(ctx, in)
		}},
		{name: "service stopped during the backup", ops: "stop export", status: "available", during: func(f *imageUpdateFixture) {
			f.st.SetInstanceStatus(ctx, f.id, store.InstOffline, nil)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newImageUpdateFixture(t, "postgres:17-alpine", map[string]string{"17-alpine": "sha256:two"})
			kind := "postgres"
			svc := &store.Service{ProjectID: f.project(t), Name: "db", SourceType: "database", DatabaseKind: &kind}
			if err := f.st.CreateService(ctx, svc); err != nil {
				t.Fatal(err)
			}
			in := &store.Instance{ServiceID: svc.ID, EnvironmentID: f.in.EnvironmentID}
			in.Image, in.ImageUpdatePolicy, in.ImageUpdateWindow = f.in.Image, "patch", "anytime"
			if err := f.st.CreateInstance(ctx, in); err != nil {
				t.Fatal(err)
			}
			d := &store.Deployment{ServiceID: svc.ID, EnvironmentID: in.EnvironmentID, InstanceID: in.ID, Trigger: "manual",
				Spec: in.Spec, ReqSpec: in.Spec, NodeID: store.LocalNodeID, Status: store.DepLive, Containers: []string{"db-1"}}
			if err := f.st.CreateDeployment(ctx, d); err != nil {
				t.Fatal(err)
			}
			f.st.UpdateDeployment(ctx, d)
			f.st.SetInstanceStatus(ctx, in.ID, store.InstOnline, &d.ID)
			if err := f.st.CreateVolume(ctx, &store.Volume{ProjectID: svc.ProjectID, EnvironmentID: in.EnvironmentID, InstanceID: &in.ID, Name: "db-data", MountPath: "/data"}); err != nil {
				t.Fatal(err)
			}
			f.id = in.ID
			f.in = f.instance(t)
			log := &opLog{}
			drv := &dbDriver{localFake: &localFake{n: newFakeNode("local", log)}, exportErr: tc.exportErr}
			if tc.protected {
				p := &store.EnvironmentProtection{EnvironmentID: in.EnvironmentID, RequireApproval: true, Timezone: "UTC"}
				if err := f.st.SetEnvironmentProtection(ctx, p); err != nil {
					t.Fatal(err)
				}
			}
			if tc.during != nil {
				drv.onExport = func() { tc.during(f) }
			}
			f.m.localDrv = drv
			f.st.SetImageUpdateState(ctx, &store.ImageUpdateState{InstanceID: in.ID, LastDigest: "sha256:one"})
			u, err := f.m.CheckImageUpdate(ctx, f.in, time.Now())
			if err != nil || u == nil {
				t.Fatalf("check: %+v %v", u, err)
			}
			if _, err := f.m.ApplyImageUpdate(ctx, f.in, u, true); err != nil {
				t.Fatal(err)
			}
			if running, _ := f.st.ImageUpdateRunning(ctx, in.ID); !running && tc.deployed {
				t.Error("the update must count as running")
			}
			if tc.deployed {
				f.waitDispatch(t)
			}
			if tc.protected {
				for i := 0; i < 300; i++ {
					if ws, _ := f.st.ListWaitingByEnv(ctx, in.EnvironmentID); len(ws) == 1 {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			held := func() bool { f.m.mu.Lock(); defer f.m.mu.Unlock(); return f.m.paused[in.ID] || len(f.m.drain) > 0 }
			for i := 0; i < 300 && (held() || f.history(t)[0].Status != tc.status); i++ {
				time.Sleep(10 * time.Millisecond)
			}
			var ops []string
			for _, op := range log.list() {
				ops = append(ops, strings.Split(op, ":")[1])
			}
			if got := strings.Join(ops, " "); got != tc.ops {
				t.Errorf("order: %s, want %s", got, tc.ops)
			}
			if h := f.history(t); h[0].Status != tc.status || held() || (f.count() > 0) != tc.deployed {
				t.Errorf("status %s held %v deployed %d", h[0].Status, held(), f.count())
			}
		})
	}
}

// 백업 중에 서버가 멈춘 업데이트는 다시 적용할 수 있어야 한다.
func TestReleaseInterruptedImageUpdates(t *testing.T) {
	ctx := context.Background()
	f := newImageUpdateFixture(t, "acme/app:latest", nil)
	u, err := f.st.SaveAvailableImageUpdate(ctx, &store.ImageUpdate{InstanceID: f.id, CurrentImage: "acme/app:latest", TargetImage: "acme/app:latest", Digest: "sha256:x", DigestImage: "acme/app@sha256:x"})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := f.st.ClaimImageUpdate(ctx, u.ID, true); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := f.st.ReleaseImageUpdates(ctx); err != nil {
		t.Fatal(err)
	}
	if h := f.history(t); h[0].Status != "available" {
		t.Fatalf("status %s", h[0].Status)
	}
}
