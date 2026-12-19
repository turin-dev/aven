package kubernetes

import (
	"reflect"
	"testing"
)

func TestQualifiedMeshAliases(t *testing.T) {
	got := QualifiedMeshAliases([]string{"db", "db.production.aven.internal", "Primary"}, "production")
	want := []string{"db.production.aven.internal", "primary.production.aven.internal"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("QualifiedMeshAliases = %v, want %v", got, want)
	}
}
