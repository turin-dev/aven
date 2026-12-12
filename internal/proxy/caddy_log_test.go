package proxy

import (
	"reflect"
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
