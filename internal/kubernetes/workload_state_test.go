package kubernetes

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func podWithStatus(status map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{"status": status}}
}

func TestWorkloadStatePendingPodIsStarting(t *testing.T) {
	st := workloadState("aven-web-1", podWithStatus(map[string]any{
		"phase": "Pending",
		"containerStatuses": []any{map[string]any{"restartCount": int64(0),
			"state": map[string]any{"waiting": map[string]any{"reason": "ContainerCreating"}}}},
	}))
	if st.Status != "starting" || st.Running || !st.Pending() || st.Reason != "" {
		t.Fatalf("pending pod: %+v", st)
	}
}

func TestWorkloadStateImagePullFailureIsFatal(t *testing.T) {
	st := workloadState("aven-web-1", podWithStatus(map[string]any{
		"phase": "Pending",
		"containerStatuses": []any{map[string]any{"restartCount": int64(0),
			"state": map[string]any{"waiting": map[string]any{"reason": "ImagePullBackOff", "message": "Back-off pulling image \"nope\""}}}},
	}))
	if st.Status != "dead" || st.Pending() || st.Reason != `ImagePullBackOff: Back-off pulling image "nope"` {
		t.Fatalf("image pull failure: %+v", st)
	}
}

func TestWorkloadStateCrashLoopIsRestarting(t *testing.T) {
	st := workloadState("aven-web-1", podWithStatus(map[string]any{
		"phase": "Running",
		"containerStatuses": []any{map[string]any{"restartCount": int64(2),
			"state": map[string]any{"waiting": map[string]any{"reason": "CrashLoopBackOff"}}}},
	}))
	if st.Status != "restarting" || !st.Pending() || st.RestartCount != 2 {
		t.Fatalf("crash loop: %+v", st)
	}
}

func TestOwnerWithoutPodStatus(t *testing.T) {
	dep := func(replicas int64) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"replicas": replicas}}}
	}
	if got := ownerWithoutPodStatus("deployments", dep(1)); got != "starting" {
		t.Fatalf("deployment waiting for its pod: %s", got)
	}
	if got := ownerWithoutPodStatus("deployments", dep(0)); got != "created" {
		t.Fatalf("stopped deployment: %s", got)
	}
	job := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"succeeded": int64(1)}}}
	if got := ownerWithoutPodStatus("jobs", job); got != "exited" {
		t.Fatalf("finished job: %s", got)
	}
}

func TestAppContainerStarted(t *testing.T) {
	pod := func(state map[string]any) *unstructured.Unstructured {
		return podWithStatus(map[string]any{"containerStatuses": []any{map[string]any{"name": "app", "state": state}}})
	}
	if appContainerStarted(pod(map[string]any{"waiting": map[string]any{"reason": "ContainerCreating"}})) {
		t.Fatal("creating container must not be treated as started")
	}
	if !appContainerStarted(pod(map[string]any{"running": map[string]any{}})) || !appContainerStarted(pod(map[string]any{"terminated": map[string]any{"exitCode": int64(0)}})) {
		t.Fatal("running or terminated container should be started")
	}
}
