package deploy

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/turin-dev/aven/internal/imageupdate"
	"github.com/turin-dev/aven/internal/logbook"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

type imagePusher interface {
	Push(ctx context.Context, image string, auth *node.RegistryAuth, out func(string)) error
}

type imageTagger interface {
	Tag(ctx context.Context, source, target string) error
}

func (m *Manager) isKubernetesNode(ctx context.Context, nodeID string) bool {
	if isLocal(nodeID) || m.Store == nil {
		return false
	}
	n, err := m.Store.GetNode(ctx, nodeID)
	return err == nil && n.Runtime == node.RuntimeKubernetes
}

// hasKubernetesPlacement includes the primary node and every node receiving replicas.
func (m *Manager) hasKubernetesPlacement(ctx context.Context, d *store.Deployment) bool {
	if d == nil {
		return false
	}
	if m.isKubernetesNode(ctx, d.NodeID) {
		return true
	}
	for _, placement := range d.Spec.Placement {
		if placement.Replicas > 0 && m.isKubernetesNode(ctx, placement.NodeID) {
			return true
		}
	}
	return false
}

// buildsOnCluster reports whether a source build for d runs on its Kubernetes cluster with the
// cluster's BuildKit. The cluster must advertise builds, and build_node=local keeps the build on
// the Aven server. Other placement nodes pull the image from the build registry.
func (m *Manager) buildsOnCluster(ctx context.Context, d *store.Deployment) bool {
	if d.Spec.BuildNode == store.BuildNodeLocal || isLocal(d.NodeID) || m.Store == nil {
		return false
	}
	n, err := m.Store.GetNode(ctx, d.NodeID)
	return err == nil && n.Runtime == node.RuntimeKubernetes && node.HasRuntimeCapability(n.RuntimeCapabilities, node.RuntimeCapabilityKubernetesBuilds)
}

// buildPushAuth returns the credentials of the project's build registry, which a cluster
// controller uses to push the image it built.
func (m *Manager) buildPushAuth(ctx context.Context, projectID string) (*node.RegistryAuth, error) {
	registry, err := m.buildRegistry(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return &node.RegistryAuth{Host: registry.Host, Username: registry.Username, Password: registry.Password}, nil
}

func (m *Manager) buildRegistry(ctx context.Context, projectID string) (*store.Registry, error) {
	registries, err := m.Store.GetRegistries(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var selected *store.Registry
	for i := range registries {
		if !registries[i].ForBuild {
			continue
		}
		if selected != nil {
			return nil, errors.New("multiple registries are marked for Aven build images")
		}
		selected = &registries[i]
	}
	if selected == nil {
		return nil, errors.New("select a project registry for Kubernetes build images in Project Settings → Registries")
	}
	return selected, nil
}

func (m *Manager) buildImageReference(ctx context.Context, t *Target, d *store.Deployment) (string, error) {
	if !m.hasKubernetesPlacement(ctx, d) {
		return m.imageRepo(t.Service.ID) + ":" + strings.ReplaceAll(d.ID, "_", "-"), nil
	}
	registry, err := m.buildRegistry(ctx, t.Project.ID)
	if err != nil {
		return "", err
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(registry.Host, "https://"), "http://"), "/"))
	prefix := strings.Trim(registry.BuildRepository, "/")
	if host == "" || prefix == "" {
		return "", errors.New("the selected build registry needs a host and repository prefix")
	}
	slug := strings.ToLower(strings.NewReplacer("_", "-", "/", "-").Replace(t.Project.ID + "-" + t.Service.ID))
	// Append the Aven project/service identifier to the final path segment. This
	// keeps the resulting repository valid on registries such as Docker Hub and GHCR.
	repository := prefix + "-" + slug
	if len(repository) > 255 {
		return "", fmt.Errorf("build image repository is too long: %d characters", len(repository))
	}
	tag := strings.ReplaceAll(d.ID, "_", "-")
	return host + "/" + repository + ":" + tag, nil
}

func (m *Manager) isPublishedBuildImage(ctx context.Context, t *Target, d *store.Deployment, image string) bool {
	registries, err := m.Store.GetRegistries(ctx, t.Project.ID)
	if err != nil {
		return false
	}
	image = strings.ToLower(image)
	slug := strings.ToLower(strings.NewReplacer("_", "-", "/", "-").Replace(t.Project.ID + "-" + t.Service.ID))
	// The tag is the deployment that built the image, which differs from d on a redeploy or rollback.
	if i := strings.LastIndexByte(image, ':'); i > strings.LastIndexByte(image, '/') {
		image = image[:i]
	}
	avenSuffix := "-" + slug
	for _, registry := range registries {
		host := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(registry.Host, "https://"), "http://"), "/"))
		if !strings.HasPrefix(image, host+"/") {
			continue
		}
		repository := strings.TrimPrefix(image, host+"/")
		if strings.HasSuffix(repository, avenSuffix) {
			return true
		}
	}
	return false
}

func (m *Manager) publishBuildImage(ctx context.Context, b *logbook.Book, t *Target, image string) error {
	registry, err := m.buildRegistry(ctx, t.Project.ID)
	if err != nil {
		return err
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(registry.Host, "https://"), "http://"), "/"))
	expectedPrefix := host + "/" + strings.Trim(registry.BuildRepository, "/") + "-"
	if !strings.HasPrefix(strings.ToLower(image), expectedPrefix) {
		return fmt.Errorf("built image %q is outside the configured build repository %q", image, expectedPrefix)
	}
	pusher, ok := m.driverForNode(store.LocalNodeID).(imagePusher)
	if !ok {
		return errors.New("the Aven server Docker driver cannot push build images")
	}
	auth := &node.RegistryAuth{Host: registry.Host, Username: registry.Username, Password: registry.Password}
	b.Printf("빌드 이미지 %s를 레지스트리에 게시합니다", image)
	if err := stage(ctx, m.Timeouts.Build, "publish", func(ctx context.Context) error {
		return pusher.Push(ctx, image, auth, b.Line)
	}); err != nil {
		return fmt.Errorf("publish build image: %w", err)
	}
	return nil
}

func (m *Manager) prepareKubernetesImage(ctx context.Context, b *logbook.Book, t *Target, nodeID, image string) error {
	drv := m.driverForNode(nodeID)
	auth := m.registryAuth(ctx, t.Project.ID, image, b)
	return drv.Pull(ctx, image, auth, func(line string) { b.Line("  [" + nodeID + "] " + line) })
}

// registryExposedPorts reads the EXPOSE ports of an image from its registry. A Kubernetes node
// pulls images itself, so neither it nor the Aven server has the image config locally.
func (m *Manager) registryExposedPorts(ctx context.Context, projectID, image string, b *logbook.Book) []int {
	var creds *imageupdate.Auth
	if a := m.registryAuth(ctx, projectID, image, nil); a != nil {
		creds = &imageupdate.Auth{Username: a.Username, Password: a.Password}
	}
	ports, err := newRegistryClient(creds).ExposedPorts(ctx, image)
	if err != nil {
		b.Printf("WARN: 레지스트리에서 이미지 %s의 EXPOSE 포트를 읽지 못했습니다: %v", image, err)
		return nil
	}
	return ports
}

func (m *Manager) prepareBuiltImage(ctx context.Context, b *logbook.Book, t *Target, image, nodeID string, hasKubernetesPlacement bool) error {
	if hasKubernetesPlacement {
		if err := m.publishBuildImage(ctx, b, t, image); err != nil {
			return err
		}
	}
	if m.isKubernetesNode(ctx, nodeID) {
		return m.prepareKubernetesImage(ctx, b, t, nodeID, image)
	}
	if isLocal(nodeID) {
		return nil
	}
	return m.shipImage(ctx, b, image, nodeID)
}

func (m *Manager) restoreKubernetesBuildImage(ctx context.Context, b *logbook.Book, t *Target, d *store.Deployment) error {
	local := m.driverForNode(store.LocalNodeID)
	if m.isPublishedBuildImage(ctx, t, d, *d.Image) {
		if local.ImageExists(ctx, *d.Image) {
			if reference, err := m.buildImageReference(ctx, t, d); err == nil {
				if reference != *d.Image {
					tagger, ok := local.(imageTagger)
					if !ok {
						return errors.New("the Aven server Docker driver cannot retag source images for Kubernetes")
					}
					if err := tagger.Tag(ctx, *d.Image, reference); err != nil {
						return fmt.Errorf("retag published source image for Kubernetes: %w", err)
					}
					d.Image = &reference
					if err := m.Store.UpdateDeployment(context.WithoutCancel(ctx), d); err != nil {
						return err
					}
				}
				return m.prepareBuiltImage(ctx, b, t, *d.Image, d.NodeID, true)
			}
		}
		return m.prepareKubernetesImage(ctx, b, t, d.NodeID, *d.Image)
	}
	if !local.ImageExists(ctx, *d.Image) {
		return fmt.Errorf("source-built image %s is not available locally or in a configured registry; redeploy the source to build and publish it", *d.Image)
	}
	reference, err := m.buildImageReference(ctx, t, d)
	if err != nil {
		return err
	}
	tagger, ok := local.(imageTagger)
	if !ok {
		return errors.New("the Aven server Docker driver cannot retag source images for Kubernetes")
	}
	if err := tagger.Tag(ctx, *d.Image, reference); err != nil {
		return fmt.Errorf("tag source-built image for Kubernetes: %w", err)
	}
	d.Image = &reference
	if err := m.Store.UpdateDeployment(context.WithoutCancel(ctx), d); err != nil {
		return err
	}
	return m.prepareBuiltImage(ctx, b, t, reference, d.NodeID, true)
}
