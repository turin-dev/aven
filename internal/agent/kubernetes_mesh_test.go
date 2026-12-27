package agent

import (
	"testing"

	"github.com/turin-dev/aven/internal/mesh"
)

func TestAssignMeshImportPortsKeepsCurrentPorts(t *testing.T) {
	imports := []mesh.Import{{EnvID: "env_a", Service: "db", Ports: []int{5432}}, {EnvID: "env_a", Service: "cache", Ports: []int{6379, 6380}}}
	current := map[string]int{MeshImportKey("env_a", "cache", 6379): 20000, MeshImportKey("env_a", "old", 80): 20001}
	ports := assignMeshImportPorts(imports, current)
	if ports[MeshImportKey("env_a", "cache", 6379)] != 20000 {
		t.Fatalf("existing import port changed: %v", ports)
	}
	seen := map[int]bool{}
	for key, port := range ports {
		if seen[port] || port < meshImportPortFirst || port > meshImportPortLast {
			t.Fatalf("port %d for %s is reused or out of range: %v", port, key, ports)
		}
		seen[port] = true
	}
	if len(ports) != 3 {
		t.Fatalf("ports = %v", ports)
	}
}
