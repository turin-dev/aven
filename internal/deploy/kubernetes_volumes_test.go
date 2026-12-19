package deploy

import (
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

func TestVolumeGrowthBlocked(t *testing.T) {
	classes := []node.StorageClass{
		{Name: "standard", Default: true, AllowVolumeExpansion: false},
		{Name: "fast", AllowVolumeExpansion: true},
	}
	cluster := &store.Node{Name: "k8s", Runtime: node.RuntimeKubernetes, StorageClasses: classes}
	limit := func(mb int) *int { return &mb }
	cases := []struct {
		name    string
		node    *store.Node
		volume  *store.Volume
		limit   *int
		blocked bool
	}{
		{"default class grows past the 1 GiB default", cluster, &store.Volume{}, limit(2048), true},
		{"default class stays within the default", cluster, &store.Volume{}, limit(512), false},
		{"named class grows", cluster, &store.Volume{StorageClass: "standard", SizeLimitMB: limit(2048)}, limit(4096), true},
		{"lowering the limit", cluster, &store.Volume{StorageClass: "standard", SizeLimitMB: limit(4096)}, limit(2048), false},
		{"removing the limit", cluster, &store.Volume{StorageClass: "standard", SizeLimitMB: limit(4096)}, nil, false},
		{"expandable class", cluster, &store.Volume{StorageClass: "fast", SizeLimitMB: limit(2048)}, limit(4096), false},
		{"class not reported", cluster, &store.Volume{StorageClass: "other", SizeLimitMB: limit(2048)}, limit(4096), false},
		{"Docker node", &store.Node{Runtime: node.RuntimeDocker}, &store.Volume{SizeLimitMB: limit(2048)}, limit(4096), false},
	}
	for _, tc := range cases {
		err := volumeGrowthBlocked(tc.node, tc.volume, tc.limit)
		if (err != nil) != tc.blocked {
			t.Errorf("%s: err = %v, want blocked = %v", tc.name, err, tc.blocked)
		}
		if err != nil && !strings.Contains(err.Error(), "does not allow volume expansion") {
			t.Errorf("%s: unexpected message %q", tc.name, err)
		}
	}
}
