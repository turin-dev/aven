package node

import "slices"

// RuntimeKind identifies the workload runtime a remote Aven node provides.
type RuntimeKind string

const (
	RuntimeDocker     RuntimeKind = "docker"
	RuntimeKubernetes RuntimeKind = "kubernetes"
	// RuntimeNone is the local node of an Aven server without a container runtime
	// (AVEN_LOCAL_RUNTIME=none). It cannot run workloads.
	RuntimeNone RuntimeKind = "none"
)

const (
	RuntimeCapabilityAvenWorkloads        = "aven.workloads"
	RuntimeCapabilityKubernetesObjects    = "kubernetes.resources"
	RuntimeCapabilityHelmReleases         = "kubernetes.helm"
	RuntimeCapabilityKubernetesIngress    = "kubernetes.ingress"
	RuntimeCapabilityKubernetesPrivateDNS = "kubernetes.private-dns"
	RuntimeCapabilityKubernetesEgress     = "kubernetes.network-policy-egress"
	RuntimeCapabilityKubernetesTCPProxy   = "kubernetes.tcp-proxy"
	RuntimeCapabilityKubernetesDBTools    = "kubernetes.database-tools"
	// RuntimeCapabilityKubernetesBuilds means the cluster builds source images with its own
	// BuildKit and pushes them to the project's build registry.
	RuntimeCapabilityKubernetesBuilds = "kubernetes.builds"
)

func HasRuntimeCapability(capabilities []string, capability string) bool {
	return slices.Contains(capabilities, capability)
}

// StorageClass is what a Kubernetes cluster reports about one StorageClass, so Aven can tell
// whether PVCs created from it can grow and whether the cluster can snapshot them.
type StorageClass struct {
	Name                 string `json:"name"`
	Provisioner          string `json:"provisioner"`
	Default              bool   `json:"default,omitempty"`
	AllowVolumeExpansion bool   `json:"allow_volume_expansion"`
	// Snapshots is true when a VolumeSnapshotClass exists for the class's provisioner.
	Snapshots bool `json:"snapshots"`
}

// FindStorageClass returns the named class, or the cluster default class when name is empty.
func FindStorageClass(classes []StorageClass, name string) (StorageClass, bool) {
	for _, class := range classes {
		if class.Name == name || (name == "" && class.Default) {
			return class, true
		}
	}
	return StorageClass{}, false
}
