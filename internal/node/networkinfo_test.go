package node

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestParseNetworkInfo(t *testing.T) {
	out := `{"Name":"aven-env_x","Labels":{"aven.managed":"true"},"IPAM":{"Config":[{"Subnet":"fd00:1::/64","Gateway":"fd00:1::1"},{"Subnet":"172.18.0.0/16","Gateway":"172.18.0.1"}]}}`
	n, err := ParseNetworkInfo([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if len(n.Subnets) != 2 || n.Gateways[0].String() != "172.18.0.1" || n.Gateways[1].String() != "fd00:1::1" {
		t.Fatalf("%+v", n)
	}
	if _, err := ParseNetworkInfo([]byte(strings.ReplaceAll(out, LabelManaged, "keel.managed"))); err == nil {
		t.Fatal("network owned only by the old label was accepted")
	}
	if _, err := ParseNetworkInfo([]byte(`{"Labels":{},"IPAM":{"Config":[{"Subnet":"10.0.0.0/24","Gateway":"10.0.0.1"}]}}`)); err == nil {
		t.Fatal("unmanaged network accepted")
	}
	if _, err := ParseNetworkInfo([]byte(`{"Labels":{"aven.managed":"true"},"IPAM":{"Config":[]}}`)); err == nil {
		t.Fatal("network without gateway accepted")
	}
}

func TestContainerIPUsesExactNetwork(t *testing.T) {
	st := &ContainerState{IPs: map[string][]string{"keel-env_x": {"10.1.0.1"}}}
	if ips := st.IP("aven-env_x"); len(ips) != 0 {
		t.Fatalf("returned IPs from another network: %v", ips)
	}
	st.IPs["aven-env_x"] = []string{"fd00::1", "10.2.0.1"}
	if ips := st.IP("aven-env_x"); !slices.Equal(ips, st.IPs["aven-env_x"]) {
		t.Fatalf("canonical network IPs: %v", ips)
	}
}

func TestManagedDockerResourceDiscovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	d := &Docker{Bin: filepath.Join(t.TempDir(), "docker")}
	err := os.WriteFile(d.Bin, []byte(`#!/bin/sh
case "$1 $2" in
  "network ls")
    [ "$4" = label=aven.managed=true ] || exit 1
    echo aven-env_x ;;
  "ps -a")
    [ "$4" = label=aven.managed=true ] || exit 1
    printf 'aven-web\taven.managed=true,aven.role=app,keel.service=old\n' ;;
  "system df")
    echo '[{"Name":"aven-vol-a","Size":"3B","Labels":"aven.managed=true,aven.volume=a"},{"Name":"keel-vol-b","Size":"4B","Labels":"keel.managed=true"},{"Name":"other","Size":"5B","Labels":"example.aven.managed=true"}]' ;;
  *) exit 1 ;;
esac
`), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if networks, err := d.ManagedNetworks(ctx); err != nil || !slices.Equal(networks, []string{"aven-env_x"}) {
		t.Fatalf("managed networks: %v, %v", networks, err)
	}
	managed, err := d.ListManaged(ctx)
	labels := managed["aven-web"]
	if err != nil || len(managed) != 1 || len(labels) != 2 || labels[LabelManaged] != "true" || labels[LabelRole] != RoleApp {
		t.Fatalf("managed containers: %v, %v", managed, err)
	}
	if sizes, err := d.VolumeSizes(ctx); err != nil || len(sizes) != 1 || sizes["aven-vol-a"] != 3 {
		t.Fatalf("managed volume sizes: %v, %v", sizes, err)
	}
}
