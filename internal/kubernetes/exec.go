package kubernetes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/node"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/validation"
	kubescheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
	utilsexec "k8s.io/utils/exec"
)

// ExecWorkload opens a TTY in the app container of an Aven-owned workload Pod.
func (c *Client) ExecWorkload(ctx context.Context, namespace, name string, command []string, cols, rows int) (node.ExecSession, error) {
	namespace = c.WorkloadNamespace(ctx, namespace, name)
	if err := validateExecTarget(namespace, name, command); err != nil {
		return nil, err
	}
	pod, err := c.runningWorkloadPod(ctx, namespace, name)
	if err != nil {
		return nil, err
	}
	executor, err := c.workloadExecutor(namespace, pod, command, true, true, true, true)
	if err != nil {
		return nil, err
	}
	cols, rows = node.ClampTermSize(cols, rows)
	execCtx, cancel := context.WithCancel(ctx)
	session := newKubernetesExecSession(execCtx, cancel, executor, cols, rows)
	return session, nil
}

// ExecWorkloadRun runs one non-interactive command in an Aven-owned workload Pod.
func (c *Client) ExecWorkloadRun(ctx context.Context, namespace, name string, request node.ExecRunRequest) (*node.ExecOutput, error) {
	namespace = c.WorkloadNamespace(ctx, namespace, name)
	if err := validateExecTarget(namespace, name, request.Cmd); err != nil {
		return nil, err
	}
	if err := node.ValidateExecEnv(request.Env); err != nil {
		return nil, err
	}
	if len(request.Stdin) > node.MaxExecRunStdin {
		return nil, errors.New("exec stdin is too large")
	}
	pod, err := c.runningWorkloadPod(ctx, namespace, name)
	if err != nil {
		return nil, err
	}
	command := request.Cmd
	if len(request.Env) > 0 {
		// Pod exec has no environment override field. Pass validated KEY=VALUE arguments
		// through the image's env utility without interpolating them into shell text.
		command = append(append([]string{"env"}, request.Env...), request.Cmd...)
	}
	options, err := c.workloadExecutor(namespace, pod, command, len(request.Stdin) > 0, true, true, false)
	if err != nil {
		return nil, err
	}
	stdout := &execOutputBuffer{limit: node.ClampExecOutput(request.MaxOutput)}
	stderr := &execOutputBuffer{limit: node.MaxExecRunStderr}
	var stdin io.Reader
	if len(request.Stdin) > 0 {
		stdin = bytes.NewReader(request.Stdin)
	}
	err = options.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout, Stderr: stderr, Tty: false})
	code := 0
	if err != nil {
		var exitErr utilsexec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitStatus()
			err = nil
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("Kubernetes exec timed out or was canceled: %w", ctx.Err())
		}
		return nil, fmt.Errorf("Kubernetes exec failed: %w", err)
	}
	return &node.ExecOutput{
		Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), ExitCode: code,
		Truncated: stdout.Truncated() || stderr.Truncated(),
	}, nil
}

// ExecWorkloadStream runs one command with raw streams inside an Aven-owned Pod.
func (c *Client) ExecWorkloadStream(ctx context.Context, namespace, name string, command []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	namespace = c.WorkloadNamespace(ctx, namespace, name)
	if err := validateExecTarget(namespace, name, command); err != nil {
		return -1, err
	}
	pod, err := c.runningWorkloadPod(ctx, namespace, name)
	if err != nil {
		return -1, err
	}
	executor, err := c.workloadExecutor(namespace, pod, command, stdin != nil, true, true, false)
	if err != nil {
		return -1, err
	}
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout, Stderr: stderr, Tty: false})
	if err == nil {
		return 0, nil
	}
	var exitErr utilsexec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitStatus(), nil
	}
	if ctx.Err() != nil {
		return -1, fmt.Errorf("Kubernetes exec timed out or was canceled: %w", ctx.Err())
	}
	return -1, fmt.Errorf("Kubernetes exec failed: %w", err)
}

// RunWorkloadStream runs a fixed command in an ephemeral Aven Job and streams
// its binary stdin/stdout directly through the Kubernetes exec API.
func (c *Client) RunWorkloadStream(ctx context.Context, namespace string, spec node.RunSpec, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	ownerID := WorkloadOwnerID(spec.Name)
	if err := validateWorkload(namespace, ownerID, spec); err != nil {
		return -1, err
	}
	namespace, placeErr := c.placeWorkload(ctx, namespace, spec)
	if placeErr != nil {
		return -1, placeErr
	}
	if spec.Entrypoint == nil || len(spec.Cmd) == 0 {
		return -1, errors.New("Kubernetes streamed Job requires an explicit command")
	}
	if spec.Restart != "" && spec.Restart != "no" {
		return -1, errors.New("Kubernetes streamed Job must use restart policy no")
	}
	if spec.ActiveDeadlineSeconds <= 0 {
		spec.ActiveDeadlineSeconds = 6 * 60 * 60
	}
	if spec.NodeName == "" {
		nodeName, err := c.volumePlacementNode(ctx, namespace, spec.Mounts)
		if err != nil {
			return -1, err
		}
		spec.NodeName = nodeName
	}

	command := append([]string{*spec.Entrypoint}, spec.Cmd...)
	keepAlive := spec
	shell := "/bin/sh"
	keepAlive.Entrypoint = &shell
	keepAlive.Cmd = []string{"-c", "sleep 21600"}
	keepAlive.Restart = "no"
	if err := c.ApplyWorkload(ctx, namespace, ownerID, keepAlive); err != nil {
		return -1, fmt.Errorf("create Kubernetes streamed Job: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_ = c.DeleteWorkload(cleanupCtx, namespace, ownerID, spec.Name)
	}()

	if _, err := c.waitRunningWorkloadPod(ctx, namespace, spec.Name); err != nil {
		return -1, err
	}
	return c.ExecWorkloadStream(ctx, namespace, spec.Name, command, stdin, stdout, stderr)
}

func (c *Client) waitRunningWorkloadPod(ctx context.Context, namespace, name string) (string, error) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		pods, err := c.workloadPods(ctx, namespace, name)
		if err != nil {
			return "", err
		}
		for _, pod := range pods {
			phase, _, _ := unstructured.NestedString(pod.Object, "status", "phase")
			if phase == string(corev1.PodFailed) {
				return "", fmt.Errorf("Kubernetes streamed Job Pod %q failed before command start: %s", pod.GetName(), streamedPodFailureDetail(pod))
			}
			statuses, found, _ := unstructured.NestedSlice(pod.Object, "status", "containerStatuses")
			if !found {
				continue
			}
			for _, raw := range statuses {
				status, ok := raw.(map[string]interface{})
				if !ok || status["name"] != "app" {
					continue
				}
				if phase == string(corev1.PodRunning) {
					if _, running, _ := unstructured.NestedMap(status, "state", "running"); running {
						return pod.GetName(), nil
					}
				}
				if waiting, waitingOK, _ := unstructured.NestedMap(status, "state", "waiting"); waitingOK {
					reason, _, _ := unstructured.NestedString(waiting, "reason")
					message, _, _ := unstructured.NestedString(waiting, "message")
					if reason == "ImagePullBackOff" || reason == "ErrImagePull" || reason == "CreateContainerConfigError" {
						return "", fmt.Errorf("Kubernetes streamed Job Pod cannot start (%s): %s", reason, message)
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("waiting for Kubernetes streamed Job Pod: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func streamedPodFailureDetail(pod *unstructured.Unstructured) string {
	statuses, found, _ := unstructured.NestedSlice(pod.Object, "status", "containerStatuses")
	if found {
		for _, raw := range statuses {
			status, ok := raw.(map[string]interface{})
			if !ok || status["name"] != "app" {
				continue
			}
			if terminated, ok, _ := unstructured.NestedMap(status, "state", "terminated"); ok {
				reason, _, _ := unstructured.NestedString(terminated, "reason")
				message, _, _ := unstructured.NestedString(terminated, "message")
				return strings.TrimSpace(reason + " " + message)
			}
		}
	}
	return "Pod entered Failed phase"
}

func (c *Client) volumePlacementNode(ctx context.Context, namespace string, mounts []node.Mount) (string, error) {
	if len(mounts) == 0 {
		return "", nil
	}
	wanted := make(map[string]bool, len(mounts))
	writableOncePod := make(map[string]bool, len(mounts))
	readOnlyMany := make(map[string]bool, len(mounts))
	requiresNodePin := make(map[string]bool, len(mounts))
	for _, mount := range mounts {
		pvc, err := c.ownedVolume(ctx, namespace, mount.Volume)
		if err != nil {
			return "", err
		}
		wanted[mount.Volume] = true
		requiresNodePin[mount.Volume] = true
		accessModes, _, _ := unstructured.NestedStringSlice(pvc.Object, "spec", "accessModes")
		for _, mode := range accessModes {
			if mode == string(corev1.ReadWriteMany) || mode == string(corev1.ReadOnlyMany) {
				requiresNodePin[mount.Volume] = false
			}
			if mode == string(corev1.ReadWriteOncePod) {
				writableOncePod[mount.Volume] = true
			}
			if mode == string(corev1.ReadOnlyMany) {
				readOnlyMany[mount.Volume] = true
			}
		}
		if readOnlyMany[mount.Volume] && !mount.ReadOnly {
			return "", fmt.Errorf("PVC %q uses ReadOnlyMany and must be mounted read-only", mount.Volume)
		}
	}
	pods, err := c.core.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", fmt.Errorf("find Pods using streamed Job PVCs: %w", err)
	}
	nodeName := ""
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed || pod.Spec.NodeName == "" {
			continue
		}
		usesVolume := ""
		for _, volume := range pod.Spec.Volumes {
			if volume.PersistentVolumeClaim != nil && wanted[volume.PersistentVolumeClaim.ClaimName] {
				usesVolume = volume.PersistentVolumeClaim.ClaimName
				break
			}
		}
		if usesVolume == "" {
			continue
		}
		if writableOncePod[usesVolume] {
			return "", fmt.Errorf("PVC %q uses ReadWriteOncePod and cannot be mounted by a helper while its workload Pod is active", usesVolume)
		}
		if !requiresNodePin[usesVolume] {
			continue
		}
		if nodeName != "" && nodeName != pod.Spec.NodeName {
			return "", errors.New("PVCs for streamed Job are mounted by active Pods on multiple nodes")
		}
		nodeName = pod.Spec.NodeName
	}
	return nodeName, nil
}

func validateExecTarget(namespace, name string, command []string) error {
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return fmt.Errorf("invalid workload namespace %q: %s", namespace, strings.Join(errs, ", "))
	}
	if !workloadNameRe.MatchString(name) {
		return fmt.Errorf("invalid Kubernetes workload name %q", name)
	}
	if len(command) == 0 || len(command) > 64 {
		return errors.New("exec command must have 1..64 arguments")
	}
	total := 0
	for _, arg := range command {
		if strings.ContainsRune(arg, 0) {
			return errors.New("exec command is not allowed")
		}
		total += len(arg)
	}
	if total > 8192 {
		return errors.New("exec command is too long")
	}
	return nil
}

func (c *Client) runningWorkloadPod(ctx context.Context, namespace, name string) (string, error) {
	pods, err := c.workloadPods(ctx, namespace, name)
	if err != nil {
		return "", err
	}
	for _, pod := range pods {
		phase, _, _ := unstructured.NestedString(pod.Object, "status", "phase")
		if phase != string(corev1.PodRunning) {
			continue
		}
		deleting, _, _ := unstructured.NestedString(pod.Object, "metadata", "deletionTimestamp")
		if deleting != "" {
			continue
		}
		statuses, found, _ := unstructured.NestedSlice(pod.Object, "status", "containerStatuses")
		if !found {
			continue
		}
		for _, raw := range statuses {
			status, ok := raw.(map[string]interface{})
			if !ok || status["name"] != "app" {
				continue
			}
			if _, running, _ := unstructured.NestedMap(status, "state", "running"); running {
				podName, _, _ := unstructured.NestedString(pod.Object, "metadata", "name")
				if podName != "" {
					return podName, nil
				}
			}
		}
	}
	return "", fmt.Errorf("Kubernetes workload %q has no running app Pod", name)
}

func (c *Client) workloadExecutor(namespace, pod string, command []string, stdin, stdout, stderr, tty bool) (remotecommand.Executor, error) {
	options := &corev1.PodExecOptions{
		Container: "app", Command: command, Stdin: stdin, Stdout: stdout, Stderr: stderr, TTY: tty,
	}
	request := c.core.CoreV1().RESTClient().Post().Namespace(namespace).Resource("pods").Name(pod).SubResource("exec").VersionedParams(options, kubescheme.ParameterCodec)
	ws, err := remotecommand.NewWebSocketExecutorForProtocols(c.restConfig, "POST", request.URL().String(), "v5.channel.k8s.io")
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes exec websocket: %w", err)
	}
	spdy, err := remotecommand.NewSPDYExecutor(c.restConfig, "POST", request.URL())
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes exec stream: %w", err)
	}
	executor, err := remotecommand.NewFallbackExecutor(ws, spdy, httpstream.IsUpgradeFailure)
	if err != nil {
		return nil, err
	}
	return executor, nil
}

type execOutputBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *execOutputBuffer) Write(p []byte) (int, error) {
	room := b.limit - b.buf.Len()
	if room > 0 {
		keep := min(room, len(p))
		_, _ = b.buf.Write(p[:keep])
		if keep < len(p) {
			b.truncated = true
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return len(p), nil
}

func (b *execOutputBuffer) Bytes() []byte   { return append([]byte(nil), b.buf.Bytes()...) }
func (b *execOutputBuffer) Truncated() bool { return b.truncated }

type execTerminalQueue struct {
	sizes chan remotecommand.TerminalSize
	done  <-chan struct{}
}

func (q *execTerminalQueue) Next() *remotecommand.TerminalSize {
	select {
	case <-q.done:
		return nil
	case size := <-q.sizes:
		return &size
	}
}

func (q *execTerminalQueue) send(cols, rows int) {
	size := remotecommand.TerminalSize{Width: uint16(cols), Height: uint16(rows)}
	select {
	case <-q.done:
		return
	default:
	}
	select {
	case q.sizes <- size:
	default:
		select {
		case <-q.sizes:
		default:
		}
		select {
		case q.sizes <- size:
		case <-q.done:
		}
	}
}

type kubernetesExecSession struct {
	cancel   context.CancelFunc
	stdinW   *io.PipeWriter
	stdoutR  *io.PipeReader
	terminal *execTerminalQueue
	done     chan struct{}
	close    sync.Once
	mu       sync.RWMutex
	code     int
	err      error
}

func newKubernetesExecSession(ctx context.Context, cancel context.CancelFunc, executor remotecommand.Executor, cols, rows int) *kubernetesExecSession {
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	s := &kubernetesExecSession{cancel: cancel, stdinW: stdinW, stdoutR: stdoutR, done: make(chan struct{}), code: -1}
	s.terminal = &execTerminalQueue{sizes: make(chan remotecommand.TerminalSize, 1), done: s.done}
	s.terminal.send(cols, rows)
	go func() {
		streamErr := executor.StreamWithContext(ctx, remotecommand.StreamOptions{
			Stdin: stdinR, Stdout: stdoutW, Stderr: stdoutW, Tty: true, TerminalSizeQueue: s.terminal,
		})
		code := 0
		if streamErr != nil {
			var exitErr utilsexec.ExitError
			if errors.As(streamErr, &exitErr) {
				code = exitErr.ExitStatus()
				streamErr = nil
			} else {
				code = -1
			}
		}
		s.mu.Lock()
		s.code, s.err = code, streamErr
		s.mu.Unlock()
		_ = stdinR.Close()
		_ = stdoutW.CloseWithError(streamErr)
		close(s.done)
	}()
	return s
}

func (s *kubernetesExecSession) Read(p []byte) (int, error)  { return s.stdoutR.Read(p) }
func (s *kubernetesExecSession) Write(p []byte) (int, error) { return s.stdinW.Write(p) }

func (s *kubernetesExecSession) Resize(ctx context.Context, cols, rows int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cols, rows = node.ClampTermSize(cols, rows)
	select {
	case <-s.done:
		return errors.New("Kubernetes exec session has ended")
	default:
		s.terminal.send(cols, rows)
		return nil
	}
}

func (s *kubernetesExecSession) Close() error {
	s.close.Do(func() {
		_ = s.stdinW.Close()
		s.cancel()
	})
	return nil
}

func (s *kubernetesExecSession) Wait(ctx context.Context) (int, error) {
	select {
	case <-s.done:
		s.mu.RLock()
		defer s.mu.RUnlock()
		return s.code, s.err
	case <-ctx.Done():
		return -1, ctx.Err()
	}
}

var _ node.ExecSession = (*kubernetesExecSession)(nil)
