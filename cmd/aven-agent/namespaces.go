package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/platform"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// setupProjectNamespaces turns on project namespaces when the chart asks for them
// (AVEN_K8S_PROJECT_NAMESPACES). The controller also gets the quota, default limits, Pod Security
// level and the ClusterRole it binds to itself in each project namespace; data-plane Pods only
// need to know that workloads are spread over namespaces.
func setupProjectNamespaces(kube *kubernetes.Client, release string, controller bool) error {
	kube.SetReleaseNamespace(release)
	enabled, err := strconv.ParseBool(env("K8S_PROJECT_NAMESPACES", "false"))
	if err != nil {
		return fmt.Errorf("AVEN_K8S_PROJECT_NAMESPACES must be true or false: %w", err)
	}
	if !enabled {
		return nil
	}
	config := kubernetes.ProjectNamespaces{Prefix: env("K8S_NAMESPACE_PREFIX", "aven")}
	if controller {
		config.PodSecurity = strings.TrimSpace(platform.Env("K8S_POD_SECURITY"))
		config.WorkloadRole = strings.TrimSpace(platform.Env("K8S_WORKLOAD_ROLE"))
		account := strings.TrimSpace(platform.Env("K8S_SERVICE_ACCOUNT"))
		if config.WorkloadRole == "" || account == "" {
			return fmt.Errorf("project namespaces need AVEN_K8S_WORKLOAD_ROLE and AVEN_K8S_SERVICE_ACCOUNT")
		}
		config.Subjects = []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: account, Namespace: release}}
		for _, setting := range []struct {
			name   string
			target *corev1.ResourceList
		}{
			{"AVEN_K8S_PROJECT_QUOTA", &config.Quota},
			{"AVEN_K8S_PROJECT_DEFAULT_LIMITS", &config.DefaultLimits},
			{"AVEN_K8S_PROJECT_DEFAULT_REQUESTS", &config.DefaultRequests},
		} {
			list, err := parseResourceList(os.Getenv(setting.name))
			if err != nil {
				return fmt.Errorf("%s: %w", setting.name, err)
			}
			*setting.target = list
		}
	}
	return kube.SetProjectNamespaces(release, config)
}

// parseResourceList reads a JSON object of resource names and quantities, for example
// {"requests.cpu":"4","pods":"50"}. Empty input is an empty list.
func parseResourceList(raw string) (corev1.ResourceList, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" || raw == "null" {
		return nil, nil
	}
	var values map[string]string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil, fmt.Errorf("want a JSON object of quantities: %w", err)
	}
	list := corev1.ResourceList{}
	for name, value := range values {
		quantity, err := resource.ParseQuantity(value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		list[corev1.ResourceName(name)] = quantity
	}
	return list, nil
}
