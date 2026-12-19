package node

import "testing"

func TestReadWriteManySupport(t *testing.T) {
	cases := map[string]string{
		"efs.csi.aws.com":                ReadWriteManySupported,
		"rook-ceph.cephfs.csi.ceph.com":  ReadWriteManySupported,
		"ebs.csi.aws.com":                ReadWriteManyUnsupported,
		"rancher.io/local-path":          ReadWriteManyUnsupported,
		"rook-ceph.rbd.csi.ceph.com":     ReadWriteManyUnsupported,
		"example.com/custom-provisioner": ReadWriteManyUnknown,
	}
	for provisioner, want := range cases {
		if got := ReadWriteManySupport(provisioner); got != want {
			t.Errorf("ReadWriteManySupport(%q) = %q, want %q", provisioner, got, want)
		}
	}
}
