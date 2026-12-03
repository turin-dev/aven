package node

import "slices"

// RuntimeKind identifies the workload runtime a remote Aven node provides.
type RuntimeKind string

const (
	RuntimeDocker     RuntimeKind = "docker"
	RuntimeKubernetes RuntimeKind = "kubernetes"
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
)

func HasRuntimeCapability(capabilities []string, capability string) bool {
	return slices.Contains(capabilities, capability)
}
