package store

import (
	"encoding/json"
	"testing"
)

func TestMigrateGPUs(t *testing.T) {
	for raw, want := range map[string]int{`{"gpus":2}`: 2, `{"gpus":2,"gpu_count":1}`: 1, `{"gpu_count":-1}`: -1, `{}`: 0} {
		var sp Spec
		if err := json.Unmarshal([]byte(raw), &sp); err != nil {
			t.Fatal(err)
		}
		sp.migrateGPUs()
		got := 0
		if sp.GPUCount != nil {
			got = *sp.GPUCount
		}
		if got != want || sp.LegacyGPUs != 0 {
			t.Errorf("%s: gpu_count %d, gpus %d", raw, got, sp.LegacyGPUs)
		}
	}
}
