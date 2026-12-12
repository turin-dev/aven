package proxy

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestProxyLogNeedsMigration(t *testing.T) {
	for _, tt := range []struct {
		name, config, driver string
		want                 bool
	}{
		{"unbounded", `{"Type":"json-file","Config":{}}`, "json-file", true},
		{"explicit unlimited", `{"Type":"json-file","Config":{"max-size":"-1"}}`, "json-file", true},
		{"after replacement", `{"Type":"json-file","Config":{"max-size":"20m","max-file":"3"}}`, "json-file", false},
		{"local default", `{"Type":"local","Config":{}}`, "json-file", false},
		{"local replacement", `{"Type":"local","Config":{"max-size":"20m","max-file":"3"}}`, "local", false},
		{"incompatible daemon", `{"Type":"json-file","Config":{}}`, "journald", false},
		{"unknown daemon", `{"Type":"json-file","Config":{}}`, "", false},
		{"invalid inspect", "invalid", "json-file", false},
		{"compatible changed daemon", `{"Type":"json-file","Config":{}}`, "local", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := proxyLogNeedsMigration([]byte(tt.config), tt.driver); got != tt.want {
				t.Fatalf("migration = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestProxyLogArgs(t *testing.T) {
	for _, driver := range []string{"json-file", "local"} {
		want := []string{"--log-driver", driver, "--log-opt", "max-size=20m", "--log-opt", "max-file=3"}
		if got := proxyLogArgs(driver); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", driver, got, want)
		}
	}
	for _, driver := range []string{"journald", "syslog", "none", ""} {
		if got := proxyLogArgs(driver); len(got) != 0 {
			t.Errorf("%s: unexpected flags %v", driver, got)
		}
	}
}

// fakeProxyDocker writes a Docker CLI stand-in whose aven-proxy has unbounded json-file logs.
// FAKE_RUN_FAIL=1 makes "docker run" fail; FAKE_NO_IMAGE=1 makes the image unavailable.
func fakeProxyDocker(t *testing.T) (docker, calls string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake Docker CLI uses a shell script")
	}
	dir := t.TempDir()
	calls = filepath.Join(dir, "calls")
	t.Setenv("DOCKER_TEST_CALLS", calls)
	docker = filepath.Join(dir, "docker")
	const script = `#!/bin/sh
printf '%s\n' "$*" >> "$DOCKER_TEST_CALLS"
case "$*" in
    "info --format"*) echo json-file ;;
    "inspect --format {{range .Mounts}}"*) echo "aven-proxy-wake " ;;
    "inspect --format {{json .HostConfig.PortBindings}}"*) echo "{}" ;;
    "inspect --format {{json .HostConfig.LogConfig}}"*) echo '{"Type":"json-file","Config":{}}' ;;
    "inspect --format {{.State.Running}}"*) echo true ;;
    "inspect aven-proxy-replaced") exit 1 ;;
    "image inspect"*|"pull"*) [ -z "$FAKE_NO_IMAGE" ] || exit 1 ;;
    "run "*) [ -z "$FAKE_RUN_FAIL" ] || { echo "port is already allocated"; exit 1; } ;;
esac
exit 0
`
	if err := os.WriteFile(docker, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return docker, calls
}

func readCalls(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestProxyLogMigrationKeepsOldProxyUntilReplaced(t *testing.T) {
	docker, calls := fakeProxyDocker(t)
	if err := New(Config{DockerBin: docker, DockerExecAdmin: true}).EnsureRunning(t.Context(), "aven"); err != nil {
		t.Fatal(err)
	}
	log := readCalls(t, calls)
	order := []string{"image inspect caddy:2-alpine", "stop aven-proxy", "rename aven-proxy aven-proxy-replaced",
		"run -d --name aven-proxy", "--log-opt max-size=20m", "exec aven-proxy", "rm -f aven-proxy-replaced\n"}
	pos := 0
	for _, want := range order {
		i := strings.Index(log[pos:], want)
		if i < 0 {
			t.Fatalf("missing %q (in order) in Docker calls:\n%s", want, log)
		}
		pos += i + len(want)
	}
	if strings.Contains(log, "rm -f aven-proxy\n") {
		t.Errorf("the old proxy must not be removed before its replacement answers:\n%s", log)
	}
}

func TestProxyLogMigrationRestoresOldProxyWhenRunFails(t *testing.T) {
	docker, calls := fakeProxyDocker(t)
	t.Setenv("FAKE_RUN_FAIL", "1")
	err := New(Config{DockerBin: docker, DockerExecAdmin: true}).EnsureRunning(t.Context(), "aven")
	if err == nil || !strings.Contains(err.Error(), "previous proxy was restored") {
		t.Fatalf("err = %v, want a restored-proxy error", err)
	}
	log := readCalls(t, calls)
	for _, want := range []string{"rm -f aven-proxy\n", "rename aven-proxy-replaced aven-proxy", "start aven-proxy"} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %q in Docker calls:\n%s", want, log)
		}
	}
	if strings.LastIndex(log, "rm -f aven-proxy-replaced") > strings.Index(log, "run -d") {
		t.Errorf("the old proxy was removed after a failed replacement:\n%s", log)
	}
}

func TestProxyLogMigrationSkippedWithoutImage(t *testing.T) {
	docker, calls := fakeProxyDocker(t)
	t.Setenv("FAKE_NO_IMAGE", "1")
	if err := New(Config{DockerBin: docker, DockerExecAdmin: true}).EnsureRunning(t.Context(), "aven"); err != nil {
		t.Fatal(err)
	}
	log := readCalls(t, calls)
	if strings.Contains(log, "stop aven-proxy") || strings.Contains(log, "run -d") || strings.Contains(log, "rename") {
		t.Errorf("the proxy must stay untouched when the image is unavailable:\n%s", log)
	}
	if !strings.Contains(log, "pull caddy:2-alpine") {
		t.Errorf("missing image pull attempt:\n%s", log)
	}
}
