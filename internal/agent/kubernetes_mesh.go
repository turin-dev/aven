package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/mesh"
)

// kubernetesMeshEnsure applies a mesh configuration on a cluster controller. The gateway listens
// on the controller Pod's address for each import and accepts connections only from Pods of the
// import's environment. Each import gets a ClusterIP Service in front of those listeners, and the
// private DNS server resolves the import's names to it, in place of Docker's forwarder containers.
func (h *Handler) kubernetesMeshEnsure(ctx context.Context, r agentprotocol.MeshEnsureRequest) (agentprotocol.MeshStatus, error) {
	if h.Kubernetes == nil || h.KubernetesNamespace == "" || !h.KubernetesPodIP.IsValid() || len(h.KubernetesPodSelector) == 0 {
		return h.Mesh.Status(), errors.New("the cluster mesh needs the controller's namespace, Pod address and labels")
	}
	prefixes, err := h.Kubernetes.EnvPodPrefixes(ctx, h.KubernetesNamespace)
	if err != nil {
		return h.Mesh.Status(), err
	}
	nets := map[string]mesh.EnvNet{}
	for _, im := range r.Imports {
		nets[im.EnvID] = mesh.EnvNet{Gateway: h.KubernetesPodIP, Subnets: prefixes[im.EnvID]}
	}
	prefer, err := h.Kubernetes.MeshImportPorts(ctx, h.KubernetesNamespace)
	if err != nil {
		return h.Mesh.Status(), err
	}
	bindings, applyErr := h.Mesh.Apply(r, nets, prefer)
	local := map[string]map[int]int{}
	for _, b := range bindings {
		key := b.EnvID + "/" + b.Service
		if local[key] == nil {
			local[key] = map[int]int{}
		}
		local[key][b.Port] = int(b.Local.Port())
	}
	var imports []kubernetes.MeshImport
	for _, im := range r.Imports {
		ports := local[im.EnvID+"/"+im.Service]
		if len(ports) != len(im.Ports) {
			continue // The environment has no Pods yet; the next sync after a deploy adds it.
		}
		imports = append(imports, kubernetes.MeshImport{EnvID: im.EnvID, Service: im.Service, Ports: ports,
			Aliases: kubernetes.QualifiedMeshAliases(im.AllAliases(), im.EnvName)})
	}
	reconcileErr := h.Kubernetes.ReconcileMeshImports(ctx, h.KubernetesNamespace, h.KubernetesPodSelector, imports)
	st := h.Mesh.Status()
	if err := errors.Join(applyErr, reconcileErr); err != nil {
		st.Error = fmt.Sprintf("%s %s", st.Error, err.Error())
	}
	return st, nil
}
