package main

import (
	"strings"
	"testing"
)

func TestFormatDeployHook(t *testing.T) {
	used := "2026-12-25T10:00:00Z"
	for want, v := range map[string]deployHookStatus{
		"off (create one": {},
		"last used never": {Enabled: true, CreatedBy: "Kim", RotatedAt: used},
		"last used 2026":  {Enabled: true, LastUsedAt: &used},
		"curl -fsS -X POST 'https://aven.example.com/api/webhooks/deploy/dh_x'": {Enabled: true, URL: "https://aven.example.com/api/webhooks/deploy/dh_x"},
	} {
		if out := formatDeployHook("web", "production", &v); !strings.Contains(out, want) || !strings.Contains(out, "web (production)") {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
