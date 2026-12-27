package api

import (
	"testing"

	"github.com/turin-dev/aven/internal/store"
)

func TestLivenessCheckSetting(t *testing.T) {
	s := &Server{}
	svc := &store.Service{SourceType: "image"}
	for in, want := range map[string]string{"": "", "notify": "", "off": "off", "restart": "restart"} {
		sp := &store.Spec{LivenessCheck: in}
		if err := s.validateSpec(svc, sp); err != nil || sp.LivenessCheck != want {
			t.Errorf("%q: got %q, %v", in, sp.LivenessCheck, err)
		}
	}
	if err := s.validateSpec(svc, &store.Spec{LivenessCheck: "always"}); err == nil {
		t.Error("unknown mode accepted")
	}
	var in store.Instance
	in.Defaults()
	d := &store.Deployment{ReqSpec: in.Spec}
	in.LivenessCheck = store.LivenessRestart
	if p := PendingChanges(&in, d); len(p) != 0 {
		t.Errorf("liveness_check must apply immediately, pending: %v", p)
	}
}
