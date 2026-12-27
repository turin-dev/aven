package kubernetes

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const maxHelmValuesBytes = 3 << 20

var helmReleaseNamePattern = regexp.MustCompile("^[a-z0-9]([-a-z0-9]*[a-z0-9])?$")
var helmOwnerIDPattern = regexp.MustCompile("^[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$")

type HelmUpgradeOptions struct {
	Namespace          string
	OwnerID            string
	Release            string
	Chart              string
	Repository         string
	RepositoryUsername string
	RepositoryPassword string
	Version            string
	Values             []byte
	Timeout            time.Duration
	DryRun             bool
}

type HelmReleaseStatus struct {
	Namespace string
	Release   string
	Status    string
	Revision  int
	DryRun    bool
}

type HelmRevision struct {
	Revision int
	Status   string
}

type helmReleaseSecret struct {
	Labels map[string]string
}

// HelmAvailable reports whether the Helm CLI is bundled with this controller.
func (c *Client) HelmAvailable() bool {
	_, err := exec.LookPath("helm")
	return err == nil
}

// UpgradeHelmRelease installs or upgrades a release only when its Helm storage records carry
// Aven's ownership labels. Helm itself still validates resource ownership before it changes objects.
func (c *Client) UpgradeHelmRelease(ctx context.Context, options HelmUpgradeOptions) (HelmReleaseStatus, error) {
	if err := c.validateHelmOptions(options); err != nil {
		return HelmReleaseStatus{}, err
	}
	if len(options.Values) > maxHelmValuesBytes {
		return HelmReleaseStatus{}, fmt.Errorf("Helm values exceed %d bytes", maxHelmValuesBytes)
	}
	records, err := c.helmReleaseRecords(ctx, options.Namespace, options.Release)
	if err != nil {
		return HelmReleaseStatus{}, err
	}
	if err := verifyHelmOwnership(records, options.OwnerID); err != nil {
		return HelmReleaseStatus{}, err
	}

	tmp, err := os.MkdirTemp("", "aven-helm-")
	if err != nil {
		return HelmReleaseStatus{}, fmt.Errorf("create temporary Helm directory: %w", err)
	}
	defer os.RemoveAll(tmp)
	kubeconfig := filepath.Join(tmp, "kubeconfig")
	if err := c.writeHelmKubeconfig(kubeconfig, options.Namespace); err != nil {
		return HelmReleaseStatus{}, err
	}

	timeout := options.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	chartRef := options.Chart
	var repositoryFlags []string
	ociRegistry, isOCI := helmOCIRegistry(options.Chart)
	if isOCI && options.RepositoryUsername != "" {
		// The login is written to the registry config under HELM_CONFIG_HOME, which lives in the
		// temporary directory removed after this operation.
		loginArgs := []string{"registry", "login", ociRegistry, "--username", options.RepositoryUsername, "--password-stdin"}
		if err := c.runHelmWithStdin(ctx, tmp, kubeconfig, []byte(options.RepositoryPassword+"\n"), loginArgs...); err != nil {
			return HelmReleaseStatus{}, fmt.Errorf("log in to Helm OCI registry %s: %w", ociRegistry, err)
		}
	} else if options.RepositoryUsername != "" {
		configDir := filepath.Join(tmp, "config")
		repositoryConfig := filepath.Join(configDir, "repositories.yaml")
		repositoryCache := filepath.Join(tmp, "cache", "repository")
		if err := os.MkdirAll(configDir, 0o700); err != nil {
			return HelmReleaseStatus{}, fmt.Errorf("create temporary Helm repository config directory: %w", err)
		}
		if err := os.MkdirAll(repositoryCache, 0o700); err != nil {
			return HelmReleaseStatus{}, fmt.Errorf("create temporary Helm repository cache: %w", err)
		}
		repositoryFlags = []string{"--repository-config", repositoryConfig, "--repository-cache", repositoryCache}
		addArgs := append(append([]string(nil), repositoryFlags...), "repo", "add", "aven-private", options.Repository,
			"--force-update", "--username", options.RepositoryUsername, "--password-stdin", "--timeout", timeout.String())
		if err := c.runHelmWithStdin(ctx, tmp, kubeconfig, []byte(options.RepositoryPassword+"\n"), addArgs...); err != nil {
			return HelmReleaseStatus{}, fmt.Errorf("add authenticated Helm chart repository: %w", err)
		}
		updateArgs := append(append([]string(nil), repositoryFlags...), "repo", "update", "aven-private", "--timeout", timeout.String())
		if err := c.runHelm(ctx, tmp, kubeconfig, updateArgs...); err != nil {
			return HelmReleaseStatus{}, fmt.Errorf("update authenticated Helm chart repository: %w", err)
		}
		chartName, err := privateRepositoryChartName(options.Chart)
		if err != nil {
			return HelmReleaseStatus{}, err
		}
		chartRef = "aven-private/" + chartName
	}
	args := []string{}
	args = append(args, repositoryFlags...)
	args = append(args,
		"upgrade", "--install",
		"--namespace", options.Namespace,
		"--reset-values",
		"--labels", ManagedByLabel+"="+managedByAven+","+OwnerIDLabel+"="+options.OwnerID,
		"--wait", "--rollback-on-failure",
		"--history-max", "10",
		"--timeout", timeout.String(),
	)
	if options.DryRun {
		args = append(args, "--dry-run=server", "--hide-secret")
	}
	if options.Version != "" {
		args = append(args, "--version", options.Version)
	}
	if options.Repository != "" && options.RepositoryUsername == "" {
		args = append(args, "--repo", options.Repository)
	}
	if len(options.Values) != 0 {
		valuesPath := filepath.Join(tmp, "values.yaml")
		if err := os.WriteFile(valuesPath, options.Values, 0o600); err != nil {
			return HelmReleaseStatus{}, fmt.Errorf("write temporary Helm values: %w", err)
		}
		args = append(args, "--values", valuesPath)
	}
	args = append(args, "--", options.Release, chartRef)
	if err := c.runHelm(ctx, tmp, kubeconfig, args...); err != nil {
		return HelmReleaseStatus{}, err
	}
	if options.DryRun {
		return HelmReleaseStatus{Namespace: options.Namespace, Release: options.Release, Status: "dry-run-ok", DryRun: true}, nil
	}
	records, err = c.helmReleaseRecords(ctx, options.Namespace, options.Release)
	if err != nil {
		return HelmReleaseStatus{}, err
	}
	if err := verifyHelmOwnership(records, options.OwnerID); err != nil {
		return HelmReleaseStatus{}, err
	}
	status := latestHelmStatus(records)
	if status.Revision == 0 {
		return HelmReleaseStatus{}, errors.New("Helm reported success but did not create release metadata")
	}
	status.Namespace, status.Release = options.Namespace, options.Release
	return status, nil
}

// ListHelmReleases lists Aven-owned releases in one namespace.
func (c *Client) ListHelmReleases(ctx context.Context, namespace string) ([]HelmReleaseStatus, error) {
	if namespace == "" || len(namespace) > 63 || !helmReleaseNamePattern.MatchString(namespace) {
		return nil, errors.New("a valid Kubernetes namespace is required")
	}
	if c.api == nil {
		return nil, errors.New("Kubernetes API client is unavailable")
	}
	gvr := schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
	list, err := c.api.Resource(gvr).Namespace(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "owner=helm," + ManagedByLabel + "=" + managedByAven,
	})
	if err != nil {
		return nil, fmt.Errorf("list Aven Helm releases: %w", err)
	}
	latest := map[string]HelmReleaseStatus{}
	for _, item := range list.Items {
		labels := item.GetLabels()
		name := labels["name"]
		if name == "" || labels[OwnerIDLabel] == "" {
			continue
		}
		revision, _ := strconv.Atoi(labels["version"])
		status := latest[name]
		if revision > status.Revision {
			latest[name] = HelmReleaseStatus{Namespace: namespace, Release: name, Status: labels["status"], Revision: revision}
		}
	}
	out := make([]HelmReleaseStatus, 0, len(latest))
	for _, release := range latest {
		out = append(out, release)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Release < out[j].Release })
	return out, nil
}

// HelmReleaseHistory returns the revisions recorded for one Aven-owned release.
func (c *Client) HelmReleaseHistory(ctx context.Context, namespace, release, ownerID string) ([]HelmRevision, error) {
	if err := validateHelmIdentity(namespace, release, ownerID); err != nil {
		return nil, err
	}
	records, err := c.helmReleaseRecords(ctx, namespace, release)
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, errors.New("Helm release was not found")
	}
	if err := verifyHelmOwnership(records, ownerID); err != nil {
		return nil, err
	}
	byRevision := map[int]string{}
	for _, record := range records {
		revision, err := strconv.Atoi(record.Labels["version"])
		if err != nil || revision < 1 {
			continue
		}
		byRevision[revision] = record.Labels["status"]
	}
	out := make([]HelmRevision, 0, len(byRevision))
	for revision, status := range byRevision {
		out = append(out, HelmRevision{Revision: revision, Status: status})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Revision < out[j].Revision })
	return out, nil
}

// UninstallHelmRelease removes a release only when its Helm storage records carry Aven's ownership labels.
func (c *Client) UninstallHelmRelease(ctx context.Context, namespace, release, ownerID string, timeout time.Duration) (HelmReleaseStatus, error) {
	if err := validateHelmIdentity(namespace, release, ownerID); err != nil {
		return HelmReleaseStatus{}, err
	}
	records, err := c.helmReleaseRecords(ctx, namespace, release)
	if err != nil {
		return HelmReleaseStatus{}, err
	}
	if len(records) == 0 {
		return HelmReleaseStatus{Namespace: namespace, Release: release, Status: "not-found"}, nil
	}
	if err := verifyHelmOwnership(records, ownerID); err != nil {
		return HelmReleaseStatus{}, err
	}
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	tmp, err := os.MkdirTemp("", "aven-helm-")
	if err != nil {
		return HelmReleaseStatus{}, fmt.Errorf("create temporary Helm directory: %w", err)
	}
	defer os.RemoveAll(tmp)
	kubeconfig := filepath.Join(tmp, "config")
	if err := c.writeHelmKubeconfig(kubeconfig, namespace); err != nil {
		return HelmReleaseStatus{}, err
	}
	if err := c.runHelm(ctx, tmp, kubeconfig, "uninstall", "--namespace", namespace, "--wait", "--timeout", timeout.String(), release); err != nil {
		return HelmReleaseStatus{}, err
	}
	return HelmReleaseStatus{Namespace: namespace, Release: release, Status: "uninstalled"}, nil
}

// RollbackHelmRelease rolls an Aven-owned release back to a recorded revision.
func (c *Client) RollbackHelmRelease(ctx context.Context, namespace, release, ownerID string, revision int, timeout time.Duration) (HelmReleaseStatus, error) {
	if err := validateHelmIdentity(namespace, release, ownerID); err != nil {
		return HelmReleaseStatus{}, err
	}
	if revision < 1 {
		return HelmReleaseStatus{}, errors.New("Helm rollback revision must be positive")
	}
	if c.restConfig == nil {
		return HelmReleaseStatus{}, errors.New("Kubernetes REST config is unavailable for Helm")
	}
	if !c.HelmAvailable() {
		return HelmReleaseStatus{}, errors.New("Helm CLI is not installed in this Kubernetes controller")
	}
	records, err := c.helmReleaseRecords(ctx, namespace, release)
	if err != nil {
		return HelmReleaseStatus{}, err
	}
	if len(records) == 0 {
		return HelmReleaseStatus{}, errors.New("Helm release was not found")
	}
	if err := verifyHelmOwnership(records, ownerID); err != nil {
		return HelmReleaseStatus{}, err
	}
	foundRevision := false
	for _, record := range records {
		if record.Labels["version"] == strconv.Itoa(revision) {
			foundRevision = true
			break
		}
	}
	if !foundRevision {
		return HelmReleaseStatus{}, fmt.Errorf("Helm revision %d was not found", revision)
	}
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	tmp, err := os.MkdirTemp("", "aven-helm-")
	if err != nil {
		return HelmReleaseStatus{}, fmt.Errorf("create temporary Helm directory: %w", err)
	}
	defer os.RemoveAll(tmp)
	kubeconfig := filepath.Join(tmp, "config")
	if err := c.writeHelmKubeconfig(kubeconfig, namespace); err != nil {
		return HelmReleaseStatus{}, err
	}
	if err := c.runHelm(ctx, tmp, kubeconfig, "rollback", "--namespace", namespace, "--wait", "--timeout", timeout.String(), "--", release, strconv.Itoa(revision)); err != nil {
		return HelmReleaseStatus{}, err
	}
	records, err = c.helmReleaseRecords(ctx, namespace, release)
	if err != nil {
		return HelmReleaseStatus{}, err
	}
	if err := verifyHelmOwnership(records, ownerID); err != nil {
		return HelmReleaseStatus{}, err
	}
	status := latestHelmStatus(records)
	if status.Revision == 0 {
		return HelmReleaseStatus{}, errors.New("Helm rollback succeeded but did not create release metadata")
	}
	status.Namespace, status.Release = namespace, release
	return status, nil
}

func (c *Client) validateHelmOptions(options HelmUpgradeOptions) error {
	if err := validateHelmIdentity(options.Namespace, options.Release, options.OwnerID); err != nil {
		return err
	}
	if strings.TrimSpace(options.Chart) == "" || len(options.Chart) > 1024 {
		return errors.New("Helm chart reference is required and must be at most 1024 bytes")
	}
	if err := rejectHelmURLCredentials(options.Chart); err != nil {
		return err
	}
	if len(options.Version) > 256 {
		return errors.New("Helm chart version must be at most 256 bytes")
	}
	if len(options.Repository) > 2048 {
		return errors.New("Helm repository URL must be at most 2048 bytes")
	}
	if len(options.RepositoryUsername) > 256 || len(options.RepositoryPassword) > 4096 {
		return errors.New("Helm repository credentials exceed supported length")
	}
	if options.Repository != "" {
		repository, err := url.Parse(options.Repository)
		if err != nil || (repository.Scheme != "https" && repository.Scheme != "http") || repository.Host == "" {
			return errors.New("Helm repository must be an absolute HTTP or HTTPS URL")
		}
		if repository.User != nil {
			return errors.New("credentials in Helm repository URLs are not supported; they would be exposed in the process list")
		}
	}
	if options.RepositoryUsername != "" || options.RepositoryPassword != "" {
		if strings.ContainsAny(options.RepositoryUsername, "\r\n\x00") || strings.ContainsAny(options.RepositoryPassword, "\r\n\x00") {
			return errors.New("Helm repository credentials cannot contain line breaks or NUL")
		}
		if err := validateHelmCredentialTarget(options); err != nil {
			return err
		}
	}
	if c.restConfig == nil {
		return errors.New("Kubernetes REST config is unavailable for Helm")
	}
	if !c.HelmAvailable() {
		return errors.New("Helm CLI is not installed in this Kubernetes controller")
	}
	return nil
}

// validateHelmCredentialTarget checks where repository credentials will be sent. An oci:// chart
// logs in to the registry named in the chart reference. Any other chart needs an HTTPS chart
// repository and a chart name from it.
func validateHelmCredentialTarget(options HelmUpgradeOptions) error {
	if options.RepositoryUsername == "" || options.RepositoryPassword == "" {
		return errors.New("Helm repository username and password are both required for authenticated charts")
	}
	if _, isOCI := helmOCIRegistry(options.Chart); isOCI {
		if options.Repository != "" {
			return errors.New("an oci:// chart names its registry in the chart reference; leave the repository URL empty")
		}
		return nil
	}
	if strings.HasPrefix(strings.TrimSpace(options.Chart), "oci://") {
		return errors.New("the oci:// chart reference has no registry host")
	}
	if options.Repository == "" {
		return errors.New("authenticated Helm charts need a repository URL, or an oci:// chart reference")
	}
	repository, _ := url.Parse(options.Repository)
	if repository.Scheme != "https" {
		return errors.New("authenticated Helm repositories require HTTPS")
	}
	if strings.Contains(options.Chart, "://") {
		return errors.New("authenticated Helm repositories require a chart name from that repository")
	}
	_, err := privateRepositoryChartName(options.Chart)
	return err
}

// helmOCIRegistry returns the registry host, with its port if any, of an oci:// chart reference.
func helmOCIRegistry(chart string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(chart))
	if err != nil || parsed.Scheme != "oci" || parsed.Host == "" {
		return "", false
	}
	return parsed.Host, true
}

func privateRepositoryChartName(chart string) (string, error) {
	chart = strings.TrimSpace(chart)
	if strings.ContainsAny(chart, "\r\n\x00") {
		return "", errors.New("authenticated Helm repository chart name contains invalid characters")
	}
	name := path.Base(strings.TrimRight(chart, "/"))
	if name == "." || name == ".." || name == "/" || name == "" || strings.ContainsAny(name, " \t") {
		return "", errors.New("authenticated Helm repository requires a chart name")
	}
	return name, nil
}

func rejectHelmURLCredentials(reference string) error {
	parsed, err := url.Parse(reference)
	if err != nil {
		return fmt.Errorf("invalid Helm chart reference: %w", err)
	}
	if parsed.User != nil {
		return errors.New("credentials in Helm chart URLs are not supported; they would be exposed in the process list")
	}
	return nil
}

func validateHelmIdentity(namespace, release, ownerID string) error {
	if namespace == "" || len(namespace) > 63 || !helmReleaseNamePattern.MatchString(namespace) {
		return errors.New("a valid Kubernetes namespace is required")
	}
	if release == "" || len(release) > 53 || !helmReleaseNamePattern.MatchString(release) {
		return errors.New("Helm release must be a DNS-compatible name of at most 53 characters")
	}
	if len(ownerID) > 63 || !helmOwnerIDPattern.MatchString(ownerID) {
		return errors.New("Aven owner ID must be a valid Kubernetes label value of at most 63 characters")
	}
	return nil
}

func (c *Client) helmReleaseRecords(ctx context.Context, namespace, release string) ([]helmReleaseSecret, error) {
	if c.api == nil {
		return nil, errors.New("Kubernetes API client is unavailable")
	}
	gvr := schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
	list, err := c.api.Resource(gvr).Namespace(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "owner=helm,name=" + release,
	})
	if err != nil {
		return nil, fmt.Errorf("read Helm release ownership: %w", err)
	}
	out := make([]helmReleaseSecret, 0, len(list.Items))
	for _, item := range list.Items {
		out = append(out, helmReleaseSecret{Labels: item.GetLabels()})
	}
	return out, nil
}

func verifyHelmOwnership(records []helmReleaseSecret, ownerID string) error {
	for _, record := range records {
		if record.Labels[ManagedByLabel] != managedByAven || record.Labels[OwnerIDLabel] != ownerID {
			return fmt.Errorf("%w: Helm release history is not owned by this Aven release", ErrOwnershipConflict)
		}
	}
	return nil
}

func latestHelmStatus(records []helmReleaseSecret) HelmReleaseStatus {
	latest := HelmReleaseStatus{}
	for _, record := range records {
		revision, _ := strconv.Atoi(record.Labels["version"])
		if revision > latest.Revision {
			latest.Revision = revision
			latest.Status = record.Labels["status"]
		}
	}
	return latest
}

func (c *Client) writeHelmKubeconfig(path, namespace string) error {
	if c.restConfig == nil || c.restConfig.Host == "" {
		return errors.New("Kubernetes REST config is unavailable for Helm")
	}
	cluster := map[string]any{"server": c.restConfig.Host}
	caData := c.restConfig.CAData
	if len(caData) == 0 && c.restConfig.CAFile != "" {
		var err error
		caData, err = os.ReadFile(c.restConfig.CAFile)
		if err != nil {
			return fmt.Errorf("read Kubernetes CA for Helm: %w", err)
		}
	}
	if len(caData) != 0 {
		cluster["certificate-authority-data"] = base64.StdEncoding.EncodeToString(caData)
	} else if c.restConfig.TLSClientConfig.Insecure {
		cluster["insecure-skip-tls-verify"] = true
	} else {
		return errors.New("Kubernetes CA data is unavailable for Helm")
	}

	user := map[string]any{}
	if c.restConfig.BearerTokenFile != "" {
		user["tokenFile"] = c.restConfig.BearerTokenFile
	} else if c.restConfig.BearerToken != "" {
		user["token"] = c.restConfig.BearerToken
	} else {
		return errors.New("Kubernetes bearer token is unavailable for Helm")
	}
	config := map[string]any{
		"apiVersion": "v1",
		"kind":       "Config",
		"clusters": []any{map[string]any{
			"name":    "aven",
			"cluster": cluster,
		}},
		"users": []any{map[string]any{
			"name": "aven-agent",
			"user": user,
		}},
		"contexts": []any{map[string]any{
			"name": "aven",
			"context": map[string]any{
				"cluster":   "aven",
				"user":      "aven-agent",
				"namespace": namespace,
			},
		}},
		"current-context": "aven",
	}
	data, err := json.Marshal(config)
	if err != nil {
		return fmt.Errorf("encode Helm kubeconfig: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write temporary Helm kubeconfig: %w", err)
	}
	return nil
}

func (c *Client) runHelm(ctx context.Context, tmp, kubeconfig string, args ...string) error {
	return c.runHelmWithStdin(ctx, tmp, kubeconfig, nil, args...)
}

func (c *Client) runHelmWithStdin(ctx context.Context, tmp, kubeconfig string, stdin []byte, args ...string) error {
	binary, err := exec.LookPath("helm")
	if err != nil {
		return errors.New("Helm CLI is not installed in this Kubernetes controller")
	}
	cmdArgs := append([]string{"--kubeconfig", kubeconfig}, args...)
	cmd := exec.CommandContext(ctx, binary, cmdArgs...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.Env = helmEnvironment(tmp)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Helm operation failed; command output is suppressed to protect chart values")
	}
	return nil
}

func helmEnvironment(tmp string) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + tmp,
		"HELM_DRIVER=secret",
		"HELM_CACHE_HOME=" + filepath.Join(tmp, "cache"),
		"HELM_CONFIG_HOME=" + filepath.Join(tmp, "config"),
		"HELM_DATA_HOME=" + filepath.Join(tmp, "data"),
	}
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if value := os.Getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	return env
}
