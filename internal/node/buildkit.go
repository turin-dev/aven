package node

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// BuildKit builds images on a remote buildkitd with buildctl and pushes them straight to a
// registry. Kubernetes controllers use it, since a cluster has no Docker engine to build with.
type BuildKit struct {
	Addr   string // buildkitd address, for example tcp://aven-buildkit:1234
	TLSDir string // ca.crt, tls.crt and tls.key for mutual TLS with buildkitd
}

// Build builds a Dockerfile. Build arguments are passed as frontend options, so their values are
// visible in the controller's process list. Secrets are passed through the environment only.
func (b *BuildKit) Build(ctx context.Context, contextDir, dockerfile, image string, labels, buildArgs, secrets map[string]string, push *RegistryAuth, out func(string)) error {
	opts := []string{"--opt", "filename=" + filepath.Base(dockerfile)}
	for _, k := range sortedKeys(labels) {
		opts = append(opts, "--opt", "label:"+k+"="+labels[k])
	}
	for _, k := range sortedKeys(buildArgs) {
		if _, isSecret := secrets[k]; isSecret {
			continue
		}
		opts = append(opts, "--opt", "build-arg:"+k+"="+buildArgs[k])
	}
	opts, env := withBuildSecrets(opts, secrets)
	return b.build(ctx, contextDir, filepath.Dir(dockerfile), image, opts, env, push, out)
}

// RailpackBuild prepares a railpack plan and builds it with the railpack frontend, like
// Docker.RailpackBuild. Every variable reaches the build as a BuildKit secret.
func (b *BuildKit) RailpackBuild(ctx context.Context, railpack, frontend, srcDir, workDir, image string, vars map[string]string, push *RegistryAuth, out func(string)) (*RailpackInfo, error) {
	plan, info, err := railpackPrepare(ctx, railpack, srcDir, workDir, vars, out)
	if err != nil {
		return nil, err
	}
	opts := []string{
		"--opt", "filename=" + filepath.Base(plan),
		"--opt", "build-arg:BUILDKIT_SYNTAX=" + frontend,
		"--opt", "build-arg:secrets-hash=" + fnv(vars),
	}
	opts, env := withBuildSecrets(opts, vars)
	return info, b.build(ctx, srcDir, filepath.Dir(plan), image, opts, env, push, out)
}

func withBuildSecrets(opts []string, secrets map[string]string) ([]string, []string) {
	var env []string
	for _, k := range sortedKeys(secrets) {
		opts = append(opts, "--secret", "id="+k+",env=AVEN_SECRET_"+k)
		env = append(env, "AVEN_SECRET_"+k+"="+secrets[k])
	}
	return opts, env
}

// build runs the Dockerfile frontend, which also forwards to the frontend named by the
// BUILDKIT_SYNTAX build argument. Layers stay in buildkitd's cache for later builds.
func (b *BuildKit) build(ctx context.Context, contextDir, dockerfileDir, image string, opts, env []string, push *RegistryAuth, out func(string)) error {
	if push == nil || MatchAuth(image, []RegistryAuth{*push}) == nil {
		return errors.New("matching registry credentials are required to push the build image")
	}
	configDir, err := registryConfigDir(image, push)
	if err != nil {
		return err
	}
	defer os.RemoveAll(configDir)
	output := "type=image,name=" + image + ",push=true"
	if strings.HasPrefix(push.Host, "http://") {
		output += ",registry.insecure=true"
	}
	args := []string{
		"--addr", b.Addr,
		"--tlscacert", filepath.Join(b.TLSDir, "ca.crt"),
		"--tlscert", filepath.Join(b.TLSDir, "tls.crt"),
		"--tlskey", filepath.Join(b.TLSDir, "tls.key"),
		"build", "--progress=plain", "--frontend", "dockerfile.v0",
		"--local", "context=" + contextDir, "--local", "dockerfile=" + dockerfileDir,
	}
	args = append(args, opts...)
	args = append(args, "--output", output)
	env = append(append(os.Environ(), env...), "DOCKER_CONFIG="+configDir)
	_, err = run(ctx, env, out, "buildctl", args...)
	return err
}
