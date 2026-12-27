package node

import (
	"slices"
	"strings"
)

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
	// RuntimeCapabilityKubernetesDNSLogs means the cluster records workload DNS queries that go
	// through Aven's private DNS for network logs.
	RuntimeCapabilityKubernetesDNSLogs = "kubernetes.dns-logs"
	// RuntimeCapabilityKubernetesFlowLogs means the cluster's flow DaemonSet records workload connections.
	RuntimeCapabilityKubernetesFlowLogs = "kubernetes.flow-logs"
	// RuntimeCapabilityKubernetesDomainIPv6 means the cluster serves per-domain IPv6 addresses from
	// a node IPv6 pool through one LoadBalancer Service per address.
	RuntimeCapabilityKubernetesDomainIPv6 = "kubernetes.domain-ipv6"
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
	// ReadWriteMany is ReadWriteManySupported, ReadWriteManyUnsupported or ReadWriteManyUnknown.
	ReadWriteMany string `json:"read_write_many"`
}

const (
	ReadWriteManySupported   = "supported"
	ReadWriteManyUnsupported = "unsupported"
	ReadWriteManyUnknown     = "unknown"
)

// Kubernetes has no API that reports the access modes a provisioner supports, so ReadWriteMany
// support comes from the documented behavior of common provisioners.
var (
	readWriteManyProvisioners = []string{
		"nfs.csi.k8s.io", "smb.csi.k8s.io", "efs.csi.aws.com", "file.csi.azure.com", "kubernetes.io/azure-file",
		"filestore.csi.storage.gke.io", "cephfs.csi.ceph.com", "driver.longhorn.io", "juicefs.csi.juicefs.com",
		"csi.cloudscale.ch-nfs", "nfs.csi.netapp.com", "openebs.io/nfsrwx",
	}
	singleNodeProvisioners = []string{
		"ebs.csi.aws.com", "kubernetes.io/aws-ebs", "pd.csi.storage.gke.io", "kubernetes.io/gce-pd",
		"disk.csi.azure.com", "kubernetes.io/azure-disk", "rancher.io/local-path", "kubernetes.io/no-provisioner",
		"dobs.csi.digitalocean.com", "csi.hetzner.cloud", "cinder.csi.openstack.org", "linodebs.csi.linode.com",
		"block.csi.vultr.com", "openebs.io/local", "local.csi.openebs.io", "topolvm.io",
	}
)

// ReadWriteManySupport tells whether a provisioner is known to provision ReadWriteMany volumes.
// Provisioners named like *.cephfs.csi.ceph.com (Rook) count as CephFS.
func ReadWriteManySupport(provisioner string) string {
	switch {
	case slices.Contains(readWriteManyProvisioners, provisioner), strings.HasSuffix(provisioner, ".cephfs.csi.ceph.com"):
		return ReadWriteManySupported
	case slices.Contains(singleNodeProvisioners, provisioner), strings.HasSuffix(provisioner, ".rbd.csi.ceph.com"), provisioner == "rbd.csi.ceph.com":
		return ReadWriteManyUnsupported
	}
	return ReadWriteManyUnknown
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
