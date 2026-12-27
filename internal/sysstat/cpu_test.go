package sysstat

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func fakeCPU(t *testing.T, root string, n int, pkg, siblings string) {
	t.Helper()
	dir := filepath.Join(root, fmt.Sprintf("cpu%d", n), "topology")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]string{"physical_package_id": pkg, "thread_siblings_list": siblings} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReadCPUSocketsDual(t *testing.T) {
	root := t.TempDir()
	// 소켓 2개 × 6코어 × 2스레드: 0-5,12-17 / 6-11,18-23
	for n := 0; n < 24; n++ {
		fakeCPU(t, root, n, fmt.Sprint(n%12/6), fmt.Sprintf("%d,%d", n%12, n%12+12))
	}
	os.MkdirAll(filepath.Join(root, "cpu24"), 0o755) // 오프라인
	os.MkdirAll(filepath.Join(root, "cpufreq"), 0o755)
	got := readCPUSockets(root)
	want := []CPUSocket{{0, "0-5,12-17", 6, 12}, {1, "6-11,18-23", 6, 12}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if set, err := cpuSetForSocket(got, 1); err != nil || set != "6-11,18-23" {
		t.Errorf("socket 1: %q, %v", set, err)
	}
	if _, err := cpuSetForSocket(got, 2); err == nil {
		t.Error("missing socket accepted")
	}
}

func TestReadCPUSocketsUnknown(t *testing.T) {
	if got := readCPUSockets(t.TempDir()); got != nil {
		t.Errorf("empty sysfs: %+v", got)
	}
	root := t.TempDir()
	fakeCPU(t, root, 0, "-1", "0")
	if got := readCPUSockets(root); got != nil {
		t.Errorf("package -1: %+v", got)
	}
	if _, err := cpuSetForSocket(nil, 0); err == nil {
		t.Error("unknown topology accepted")
	}
}

func TestNormalizeCPUList(t *testing.T) {
	sockets := []CPUSocket{{ID: 0, CPUs: "0-3"}, {ID: 1, CPUs: "4-7"}}
	for in, want := range map[string]string{"": "", " 3, 0-1,1 ": "0-1,3", "2-5": "2-5"} {
		if got, err := NormalizeCPUList(in, sockets); err != nil || got != want {
			t.Errorf("%q: %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"8", "3-1", "a", "1,,2", "-1", "0-99999999999", "0;rm"} {
		if got, err := NormalizeCPUList(bad, sockets); err == nil {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
}
