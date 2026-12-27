package compose

import (
	"context"
	"slices"
	"testing"

	"github.com/turin-dev/aven/internal/store"
)

func TestGPURequests(t *testing.T) {
	const reserve = "    deploy:\n      resources:\n        reservations:\n          devices:\n"
	for name, c := range map[string]struct {
		yaml       string
		want       int // 0이면 gpu_count 없음
		err, warns []string
	}{
		"gpus all":          {yaml: "    gpus: all\n", want: store.GPUAll},
		"gpus count":        {yaml: "    gpus:\n      - driver: nvidia\n        count: 2\n", want: 2},
		"runtime":           {yaml: "    runtime: nvidia\n", want: store.GPUAll},
		"other runtime":     {yaml: "    runtime: runsc\n", err: []string{"host_features"}},
		"reservation":       {yaml: reserve + "            - {driver: nvidia, count: 1, capabilities: [gpu]}\n", want: 1},
		"reservation all":   {yaml: reserve + "            - {capabilities: [gpu]}\n", want: store.GPUAll},
		"device ids":        {yaml: reserve + "            - {driver: nvidia, device_ids: ['0', '3'], capabilities: [gpu]}\n", want: 2, warns: []string{"gpu_device_ids"}},
		"with cpu":          {yaml: "    deploy:\n      resources:\n        reservations:\n          cpus: '1'\n          devices: [{count: 1, capabilities: [gpu]}]\n", want: 1, warns: []string{"ignored_deploy"}},
		"not a gpu":         {yaml: reserve + "            - {driver: tpu, count: 1, capabilities: [tpu]}\n", warns: []string{"ignored_deploy"}},
		"amd":               {yaml: "    gpus:\n      - driver: amd\n        count: 1\n", err: []string{"gpus"}},
		"too many":          {yaml: "    gpus:\n      - count: 64\n", err: []string{"gpus"}},
		"no gpu in compose": {yaml: ""},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := Parse(context.Background(), Input{Stack: "t", YAML: "services:\n  llm:\n    image: ollama/ollama:latest\n" + c.yaml})
			if err != nil {
				t.Fatal(err)
			}
			var errs, warns []string
			for _, e := range p.Errors {
				errs = append(errs, e.Code)
			}
			for _, w := range p.Warnings {
				if w.Code == "ignored_deploy" || w.Code == "gpu_device_ids" {
					warns = append(warns, w.Code)
				}
			}
			if !slices.Equal(errs, c.err) || !slices.Equal(warns, c.warns) {
				t.Fatalf("errors %v warnings %v", p.Errors, p.Warnings)
			}
			if len(c.err) > 0 {
				return
			}
			got := 0
			if n := p.Services[0].Spec.GPUCount; n != nil {
				got = *n
			}
			if got != c.want {
				t.Fatalf("gpu_count %d, want %d", got, c.want)
			}
			// compose에 GPU가 없으면 다시 가져와도 대시보드에서 정한 값이 남는다.
			set, mem := 3, 8192
			in := &store.Instance{Spec: store.Spec{GPUCount: &set, GPUMemoryMB: &mem}}
			p.Services[0].ApplyTo(in)
			want := c.want
			if want == 0 {
				want = set
			}
			if *in.GPUCount != want {
				t.Fatalf("applied gpu_count %d, want %d", *in.GPUCount, want)
			}
			if err := store.CheckGPULimits(in.GPUCount, in.GPUMemoryMB, in.GPUPercent); err != nil {
				t.Fatalf("applied limits: %v", err)
			}
		})
	}
}
