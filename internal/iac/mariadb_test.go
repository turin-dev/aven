package iac

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMariaDBHelper(t *testing.T) {
	src := string(RenderTS(&Definition{Services: []Service{{Name: "mariadb", SourceType: "database", DatabaseKind: "mariadb"}}}))
	if !strings.Contains(src, "import { defineAven, mariadb, project }") || !strings.Contains(src, "= mariadb(\"mariadb\"") || strings.Contains(src, "const mariadb =") {
		t.Fatalf("source:\n%s", src)
	}
	needJS(t)
	cfg := filepath.Join(t.TempDir(), Dir)
	if err := WriteSupportFiles(cfg); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(cfg, "aven.ts")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Load(file, Context{Command: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Services) != 1 || d.Services[0].DatabaseKind != "mariadb" || d.Services[0].SourceType != "database" {
		t.Fatalf("services: %+v", d.Services)
	}
}
