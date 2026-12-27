package deploy

import (
	"context"
	"errors"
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
