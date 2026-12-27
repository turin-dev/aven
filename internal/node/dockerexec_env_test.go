package node

import (
	"slices"
	"testing"
)

func TestExecEnvLocale(t *testing.T) {
	if got := execEnv([]string{"PATH=/bin", "NODE_VERSION=22"}); !slices.Contains(got, "LANG=C.UTF-8") {
		t.Fatalf("no image locale: got %v, want LANG=C.UTF-8", got)
	}
	if got := execEnv([]string{"LANG=ko_KR.UTF-8"}); slices.ContainsFunc(got, func(s string) bool { return s == "LANG=C.UTF-8" }) {
		t.Fatalf("image locale must win: got %v", got)
	}
	if got := execEnv(nil); got[0] != "TERM=xterm-256color" {
		t.Fatalf("TERM missing: %v", got)
	}
}
