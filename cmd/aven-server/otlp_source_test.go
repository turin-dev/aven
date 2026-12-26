package main

import "testing"

func TestOTLPPrivateSource(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:5000":        true,
		"172.17.0.5:41000":      true, // Docker bridge
		"10.77.0.22:1":          true,
		"100.80.1.3:1":          true, // Tailscale (CGNAT)
		"[fd00::5]:1":           true,
		"[::ffff:172.18.0.2]:1": true,
		"203.0.113.10:1":        false,
		"[2001:db8::2]:1":       false,
		"garbage":               false,
	} {
		if got := privateSource(addr); got != want {
			t.Errorf("privateSource(%q) = %v, want %v", addr, got, want)
		}
	}
}
