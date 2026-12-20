package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/mesh"
)

// MeshSettingsKey is the key of KubernetesMeshSettings in the cluster's mesh Secret.
const MeshSettingsKey = "settings.json"

// Mesh import ports: the mesh Pods listen on one port in this range per imported service port.
const (
	meshImportPortFirst = 20000
	meshImportPortLast  = 29999
)

// KubernetesMeshSettings is what the controller saves for the cluster's mesh Pods.
type KubernetesMeshSettings struct {
	Config mesh.Config `json:"config"`
	// Ports maps "env/service/port" of each import to the port the mesh Pods listen on for it,
	// which the import's ClusterIP Service forwards to.
	Ports map[string]int `json:"ports"`
}

// MeshImportKey is the key of an imported service port in KubernetesMeshSettings.Ports.
func MeshImportKey(envID, service string, port int) string {
	return fmt.Sprintf("%s/%s/%d", envID, service, port)
}

// kubernetesMeshEnsure saves a mesh configuration for the cluster's mesh Pods. They run the mesh
// gateway: other nodes dial them through the chart's mesh Service, and workloads reach each import
// through a ClusterIP Service in front of the Pods, which the private DNS server resolves the
// import's names to. Only Pods of the import's environment may connect to it.
func (h *Handler) kubernetesMeshEnsure(ctx context.Context, r agentprotocol.MeshEnsureRequest) (agentprotocol.MeshStatus, error) {
	off := mesh.Status{Enabled: false, Peers: []mesh.PeerStatus{}, Reason: "the cluster mesh is disabled"}
	if h.Kubernetes == nil || h.KubernetesNamespace == "" || h.KubernetesRelease == "" || h.KubernetesMeshSecret == "" {
		return off, errors.New("the cluster mesh is disabled (install the agent chart with mesh.enabled=true)")
	}
	current, err := h.Kubernetes.MeshImportPorts(ctx, h.KubernetesNamespace)
	if err != nil {
		return off, err
	}
	ports := assignMeshImportPorts(r.Imports, current)
	body, err := json.Marshal(KubernetesMeshSettings{Config: r, Ports: ports})
	if err != nil {
		return off, err
	}
	if err := h.Kubernetes.SaveDataPlaneSecret(ctx, h.KubernetesNamespace, h.KubernetesMeshSecret, map[string][]byte{MeshSettingsKey: body}); err != nil {
		return off, err
	}
	imports := make([]kubernetes.MeshImport, 0, len(r.Imports))
	for _, im := range r.Imports {
		local := map[int]int{}
		for _, port := range im.Ports {
			local[port] = ports[MeshImportKey(im.EnvID, im.Service, port)]
		}
		imports = append(imports, kubernetes.MeshImport{EnvID: im.EnvID, Service: im.Service, Ports: local,
			Aliases: kubernetes.QualifiedMeshAliases(im.AllAliases(), im.EnvName)})
	}
	selector := map[string]string{"app.kubernetes.io/instance": h.KubernetesRelease, kubernetes.DataPlaneLabel: kubernetes.DataPlaneMesh}
	reconcileErr := h.Kubernetes.ReconcileMeshImports(ctx, h.KubernetesNamespace, selector, imports)
	st := h.kubernetesMeshStatus(ctx, kubernetes.SettingsHash(body))
	if reconcileErr != nil {
		st.Error = strings.TrimSpace(st.Error + " " + reconcileErr.Error())
	}
	return st, nil
}

// assignMeshImportPorts gives every imported service port a mesh Pod port, keeping the port its
// import Service already forwards to.
func assignMeshImportPorts(imports []mesh.Import, current map[string]int) map[string]int {
	out := map[string]int{}
	used := map[int]bool{}
	for _, im := range imports {
		for _, port := range im.Ports {
			key := MeshImportKey(im.EnvID, im.Service, port)
			if local := current[key]; local >= meshImportPortFirst && local <= meshImportPortLast && !used[local] {
				out[key], used[local] = local, true
			}
		}
	}
	next := meshImportPortFirst
	for _, im := range imports {
		for _, port := range im.Ports {
			key := MeshImportKey(im.EnvID, im.Service, port)
			if out[key] != 0 {
				continue
			}
			for used[next] && next < meshImportPortLast {
				next++
			}
			out[key], used[next] = next, true
		}
	}
	return out
}

// kubernetesMeshStatus waits briefly for a mesh Pod to load the settings with hash and returns its
// gateway status, with the error of a Pod that could not apply all of them.
func (h *Handler) kubernetesMeshStatus(ctx context.Context, hash string) mesh.Status {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		pods, _ := h.Kubernetes.DataPlanePods(ctx, h.KubernetesNamespace, h.KubernetesRelease, kubernetes.DataPlaneMesh)
		for _, pod := range pods {
			status, err := kubernetes.FetchDataPlaneStatus(ctx, pod)
			var st mesh.Status
			if err != nil || (status.Applied != hash && status.Rejected != hash) || json.Unmarshal(status.Mesh, &st) != nil {
				continue
			}
			if st.Peers == nil {
				st.Peers = []mesh.PeerStatus{}
			}
			if status.Rejected == hash {
				st.Error = strings.TrimSpace(st.Error + " mesh Pod " + pod.Name + ": " + status.Error)
			}
			return st
		}
		select {
		case <-ctx.Done():
			return mesh.Status{Enabled: true, Peers: []mesh.PeerStatus{}, Error: "no mesh Pod has loaded the settings yet"}
		case <-time.After(500 * time.Millisecond):
		}
	}
}
