package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/node"
)

// sandboxRootfsCommand archives a sandbox's filesystem without the kernel's virtual filesystems.
var sandboxRootfsCommand = []string{"tar", "-C", "/", "-cf", "-", "--exclude=./proc", "--exclude=./sys", "--exclude=./dev", "."}

// kubernetesSandboxCommit snapshots a sandbox on a cluster. Kubernetes cannot commit a container,
// so the controller archives the sandbox's filesystem through exec and has BuildKit build an
// image from the sandbox's image with the archive added on top (ADD keeps owners and modes), then
// push it to the project's build registry.
func (h *Handler) kubernetesSandboxCommit(ctx context.Context, r agentprotocol.SandboxCommitRequest) error {
	if h.Kubernetes == nil || h.KubernetesNamespace == "" {
		return errors.New("Kubernetes workload namespace is not configured")
	}
	if h.BuildKit == nil {
		return errors.New("sandbox snapshots on a cluster need the agent chart's builds.enabled=true")
	}
	if !containerRe.MatchString(r.Name) || !imageRe.MatchString(r.Image) || r.Push == nil {
		return errors.New("invalid sandbox snapshot target")
	}
	base, err := h.Kubernetes.SandboxImage(ctx, h.KubernetesNamespace, r.Name)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(h.WorkDir, "sandbox-commit-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	archive, err := os.Create(filepath.Join(dir, "rootfs.tar"))
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	code, err := h.Kubernetes.ExecWorkloadStream(ctx, h.KubernetesNamespace, r.Name, sandboxRootfsCommand, nil, archive, &stderr)
	if closeErr := archive.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("archive the sandbox filesystem: %w", err)
	}
	// GNU tar exits 1 when files changed while it read them, which a running sandbox can cause.
	if code != 0 && code != 1 {
		return fmt.Errorf("archive the sandbox filesystem: tar exited %d: %s", code, strings.TrimSpace(stderr.String()))
	}
	dockerfile := filepath.Join(dir, "Dockerfile")
	if err := os.WriteFile(dockerfile, []byte("FROM "+base+"\nADD rootfs.tar /\n"), 0o600); err != nil {
		return err
	}
	labels := map[string]string{node.LabelManaged: "true", node.LabelRole: node.RoleSandbox}
	return h.BuildKit.Build(ctx, dir, dockerfile, r.Image, labels, nil, nil, r.Push, func(string) {})
}
