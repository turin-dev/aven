package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/turin-dev/aven/internal/node"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	k8swatch "k8s.io/apimachinery/pkg/watch"
)

type workloadPodSnapshot struct {
	name         string
	labels       map[string]string
	phase        string
	restartCount int64
	exit         string
}

// FollowWorkloadEvents reports Aven workload container restarts and failed Pods
// using the same die event consumed by the Docker runtime path.
func (c *Client) FollowWorkloadEvents(ctx context.Context, namespace string, out func(node.ContainerEvent)) error {
	if len(validation.IsDNS1123Label(namespace)) != 0 || out == nil {
		return errors.New("invalid Kubernetes workload event request")
	}
	resource := c.api.Resource(schema.GroupVersionResource{Version: "v1", Resource: "pods"}).Namespace(c.listScope(namespace))
	selector := workloadLabel // label existence selector: only Pods created by the Aven workload driver
	list, err := resource.List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return fmt.Errorf("list Kubernetes workload Pods for events: %w", err)
	}
	snapshots := make(map[string]workloadPodSnapshot, len(list.Items))
	for i := range list.Items {
		pod := &list.Items[i]
		snapshot, ok, err := c.workloadPodSnapshot(ctx, pod.GetNamespace(), pod)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		snapshots[podEventKey(pod)] = snapshot
		if snapshot.phase == "Failed" {
			out(snapshot.event())
		}
	}

	watcher, err := resource.Watch(ctx, metav1.ListOptions{LabelSelector: selector, ResourceVersion: list.GetResourceVersion()})
	if err != nil {
		return fmt.Errorf("watch Kubernetes workload Pods: %w", err)
	}
	defer watcher.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event, ok := <-watcher.ResultChan():
			if !ok {
				return errors.New("Kubernetes workload Pod watch ended")
			}
			if event.Type == k8swatch.Error {
				if err := apierrors.FromObject(event.Object); err != nil {
					return fmt.Errorf("Kubernetes workload Pod watch: %w", err)
				}
				return errors.New("Kubernetes workload Pod watch returned an error")
			}
			pod, ok := event.Object.(*unstructured.Unstructured)
			if !ok {
				continue
			}
			if event.Type == k8swatch.Deleted {
				delete(snapshots, podEventKey(pod))
				continue
			}
			key := podEventKey(pod)
			snapshot, managed, err := c.workloadPodSnapshot(ctx, pod.GetNamespace(), pod)
			if err != nil {
				return err
			}
			if !managed {
				delete(snapshots, key)
				continue
			}
			previous, existed := snapshots[key]
			if (existed && snapshot.restartCount > previous.restartCount) ||
				(snapshot.phase == "Failed" && (!existed || previous.phase != "Failed")) {
				out(snapshot.event())
			}
			snapshots[key] = snapshot
		}
	}
}

func (c *Client) workloadPodSnapshot(ctx context.Context, namespace string, pod *unstructured.Unstructured) (workloadPodSnapshot, bool, error) {
	name := pod.GetAnnotations()[workloadNameAnnotation]
	labels := avenLabels(pod.GetLabels())
	if name == "" || !workloadNameRe.MatchString(name) || labels[node.LabelRole] != node.RoleApp {
		return workloadPodSnapshot{}, false, nil
	}
	if !c.ownedWorkloadPod(ctx, namespace, name, pod) {
		return workloadPodSnapshot{}, false, nil
	}
	snapshot := workloadPodSnapshot{name: name, labels: labels}
	snapshot.phase, _, _ = unstructured.NestedString(pod.Object, "status", "phase")
	statuses, found, err := unstructured.NestedSlice(pod.Object, "status", "containerStatuses")
	if err != nil {
		return workloadPodSnapshot{}, false, fmt.Errorf("read Kubernetes Pod container status: %w", err)
	}
	if found {
		for _, raw := range statuses {
			status, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			if count, ok := status["restartCount"].(int64); ok && count > snapshot.restartCount {
				snapshot.restartCount = count
			}
			for _, statePath := range [][]string{{"lastState", "terminated"}, {"state", "terminated"}} {
				terminated, ok, _ := unstructured.NestedMap(status, statePath...)
				if !ok {
					continue
				}
				if code, ok := terminated["exitCode"].(int64); ok {
					snapshot.exit = strconv.FormatInt(code, 10)
					break
				}
			}
			if snapshot.exit != "" {
				break
			}
		}
	}
	return snapshot, true, nil
}

func (s workloadPodSnapshot) event() node.ContainerEvent {
	return node.ContainerEvent{Action: "die", Name: s.name, Labels: s.labels, Exit: s.exit}
}

func podEventKey(pod *unstructured.Unstructured) string {
	if pod.GetUID() != "" {
		return string(pod.GetUID())
	}
	return pod.GetNamespace() + "/" + pod.GetName()
}
