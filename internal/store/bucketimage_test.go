package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMigrateBucketImage(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &Project{Name: "apps"}
	env, err := st.CreateProject(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name, kind, image, start string) string {
		svc := &Service{ProjectID: p.ID, Name: name, SourceType: "image"}
		if kind != "" {
			svc.SourceType, svc.DatabaseKind = "database", &kind
		}
		if err := st.CreateService(ctx, svc); err != nil {
			t.Fatal(err)
		}
		in := &Instance{ServiceID: svc.ID, EnvironmentID: env.ID}
		in.Image, in.StartCommand, in.HealthcheckPath = &image, &start, "/minio/health/live"
		if err := st.CreateInstance(ctx, in); err != nil {
			t.Fatal(err)
		}
		return in.ID
	}
	def := mk("bucket", "bucket", bucketImageV1, bucketStartV1)
	pinned := mk("pinned", "bucket", "pgsty/minio:RELEASE.2026-06-18T00-00-00Z", bucketStartV1)
	custom := mk("custom", "bucket", bucketImageV1, "minio server /data")
	plain := mk("plain", "", bucketImageV1, bucketStartV1)
	for range 2 { // 두 번 돌아도 같다
		if err := st.Tx(ctx, func(tx *Store) error { return migrateBucketImage(ctx, tx) }); err != nil {
			t.Fatal(err)
		}
	}
	in, _ := st.GetInstance(ctx, def)
	if *in.Image != bucketImageV2 || *in.StartCommand != bucketStartV2 || in.HealthcheckPath != "/minio/health/live" {
		t.Fatalf("default bucket: %s %s", *in.Image, *in.StartCommand)
	}
	for _, id := range []string{pinned, custom, plain} {
		if in, _ := st.GetInstance(ctx, id); *in.Image == bucketImageV2 || *in.StartCommand == bucketStartV2 {
			t.Errorf("%s was changed: %s", id, *in.Image)
		}
	}
}
