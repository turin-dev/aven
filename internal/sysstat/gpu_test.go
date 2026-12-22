package sysstat

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseNvidiaSMI(t *testing.T) {
	got := ParseNvidiaSMI("NVIDIA GeForce RTX 4090, 24564\nNVIDIA GH200, 480GB, [N/A]\n\n")
	want := []GPU{{Name: "NVIDIA GeForce RTX 4090", MemoryMB: 24564}, {Name: "NVIDIA GH200, 480GB"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if got := ParseNvidiaSMI("No devices were found\n"); len(got) != 0 {
		t.Fatalf("no devices: %+v", got)
	}
}

func TestProcGPUs(t *testing.T) {
	dir := t.TempDir()
	for addr, info := range map[string]string{
		"0000:01:00.0": "Model: \t\t NVIDIA A100-SXM4-40GB\nIRQ:   \t\t 101\n",
		"0000:02:00.0": "IRQ: 102\n",
	} {
		if err := os.MkdirAll(filepath.Join(dir, addr), 0o755); err != nil {
			t.Skip("cannot create PCI-style directory names here:", err)
		}
		if err := os.WriteFile(filepath.Join(dir, addr, "information"), []byte(info), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := []GPU{{Name: "NVIDIA A100-SXM4-40GB"}, {Name: "NVIDIA GPU"}}
	if got := procGPUs(dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if got := procGPUs(filepath.Join(dir, "missing")); len(got) != 0 {
		t.Fatalf("missing dir: %+v", got)
	}
}
