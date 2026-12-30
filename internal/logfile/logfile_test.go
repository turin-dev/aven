package logfile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRotationKeepsNewestFiles(t *testing.T) {
	p := filepath.Join(t.TempDir(), "logs", "server.log")
	l, err := Open(p, 10, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"aaaaaaaa\n", "bbbbbbbb\n", "cccccccc\n", "dddddddd\n"} {
		if n, err := l.Write([]byte(s)); err != nil || n != len(s) {
			t.Fatalf("write: %d %v", n, err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{p: "dddddddd\n", p + ".1": "cccccccc\n", p + ".2": "bbbbbbbb\n"} {
		if got := read(t, name); got != want {
			t.Errorf("%s = %q, want %q", filepath.Base(name), got, want)
		}
	}
	files, err := os.ReadDir(filepath.Dir(p))
	if err != nil || len(files) != 3 {
		t.Fatalf("files: %v %v", files, err)
	}
	if _, err := l.Write([]byte("x")); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("write after close: %v", err)
	}
}

func TestOpenAppendsAndCountsExistingSize(t *testing.T) {
	p := filepath.Join(t.TempDir(), "server.log")
	if err := os.WriteFile(p, []byte("12345678"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Open(p, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, s := range []string{"9", "next"} {
		if _, err := l.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if read(t, p+".1") != "123456789" || read(t, p) != "next" {
		t.Fatalf("got %q and %q", read(t, p+".1"), read(t, p))
	}
}

func TestLoggingContinuesWhenRotationFails(t *testing.T) {
	p := filepath.Join(t.TempDir(), "server.log")
	// A non-empty directory at the rename target makes the rotation fail on every platform.
	if err := os.MkdirAll(filepath.Join(p+".rotating", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := Open(p, 4, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for range 5 {
		if _, err := l.Write([]byte("line\n")); err != nil {
			t.Fatal(err)
		}
	}
	if got := read(t, p); got != strings.Repeat("line\n", 5) {
		t.Fatalf("got %q", got)
	}
}
