package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/agent"
	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/mesh"
)

// Keys of the mesh identity Secret, which holds the cluster node's certificate for the mesh Pods.
const (
	meshIdentityNodeID = "node_id"
	meshIdentityCert   = "tls.crt"
	meshIdentityKey    = "tls.key"
	meshIdentityCA     = "ca.crt"
)

// runMeshDataPlane runs the cluster's mesh gateway with the node identity and settings the
// controller saved. Other nodes reach it through the chart's mesh Service, and workloads reach the
// imported services through the import Services, which forward to this Pod.
func runMeshDataPlane(ctx context.Context, kube *kubernetes.Client, namespace string, state *dataPlaneState, log *slog.Logger) error {
	settingsSecret := strings.TrimSpace(os.Getenv("AVEN_K8S_MESH_SECRET"))
	identitySecret := strings.TrimSpace(os.Getenv("AVEN_K8S_MESH_IDENTITY_SECRET"))
	podIP, err := netip.ParseAddr(strings.TrimSpace(os.Getenv("AVEN_AGENT_POD_IP")))
	if settingsSecret == "" || identitySecret == "" || err != nil {
		return errors.New("a mesh Pod needs AVEN_K8S_MESH_SECRET, AVEN_K8S_MESH_IDENTITY_SECRET and AVEN_AGENT_POD_IP")
	}
	identity, err := waitMeshIdentity(ctx, kube, namespace, identitySecret, log)
	if err != nil {
		return err
	}
	nodeID, ca := string(identity[meshIdentityNodeID]), identity[meshIdentityCA]
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return errors.New("the mesh identity has no valid CA certificate")
	}
	setMeshIdentity(credentials{NodeID: nodeID, Key: string(identity[meshIdentityKey]), Certificate: string(identity[meshIdentityCert]), CA: string(ca)})
	gateway := &mesh.Gateway{NodeID: nodeID, Listen: kubernetesMeshListen, Roots: roots, Cert: currentMeshCert,
		Resolve: &kubernetes.MeshResolver{Client: kube, Namespace: namespace}, Log: log}
	go gateway.Run(ctx)

	var body []byte
	var settings agent.KubernetesMeshSettings
	var nets map[string]mesh.EnvNet
	failed := false
	var readErr, podsErr, applyWarn warnOnce
	for ctx.Err() == nil {
		next, err := kube.DataPlaneSecret(ctx, namespace, identitySecret)
		if err == nil && next != nil {
			if string(next[meshIdentityNodeID]) != nodeID || !bytes.Equal(next[meshIdentityCA], ca) {
				return errors.New("the cluster's node identity changed; restarting to load it")
			}
			setMeshIdentity(credentials{NodeID: nodeID, Key: string(next[meshIdentityKey]), Certificate: string(next[meshIdentityCert]), CA: string(ca)})
		}
		data, err := kube.DataPlaneSecret(ctx, namespace, settingsSecret)
		readErr.warn(log, "read the saved mesh settings", err)
		changed := false
		if err == nil && data == nil && body == nil {
			state.setReady()
		}
		if err == nil && data != nil && !bytes.Equal(data[agent.MeshSettingsKey], body) {
			var decoded agent.KubernetesMeshSettings
			decodeErr := json.Unmarshal(data[agent.MeshSettingsKey], &decoded)
			if decodeErr == nil {
				decodeErr = mesh.Validate(decoded.Config, nodeID)
			}
			if decodeErr != nil {
				state.applied(kubernetes.SettingsHash(data[agent.MeshSettingsKey]), fmt.Errorf("invalid mesh settings: %w", decodeErr))
			} else {
				settings, changed = decoded, true
			}
			body = data[agent.MeshSettingsKey]
		}
		// Workload Pods come and go, so the addresses allowed to use each import are read every time.
		prefixes, err := kube.EnvPodPrefixes(ctx, namespace)
		podsErr.warn(log, "list the workload Pods", err)
		if err == nil {
			wanted := map[string]mesh.EnvNet{}
			for _, im := range settings.Config.Imports {
				wanted[im.EnvID] = mesh.EnvNet{Gateway: podIP, Subnets: prefixes[im.EnvID]}
			}
			if !reflect.DeepEqual(wanted, nets) {
				nets, changed = wanted, true
			}
		}
		if changed || failed {
			// Apply keeps the imports it could bind. The settings count as applied only when all
			// listeners are in place; until then they are applied again on every poll.
			_, applyErr := gateway.Apply(settings.Config, nets, settings.Ports)
			applyWarn.warn(log, "mesh gateway", applyErr)
			state.applied(kubernetes.SettingsHash(body), applyErr)
			failed = applyErr != nil
		}
		if status, err := json.Marshal(gateway.Status()); err == nil {
			state.update(func(s *kubernetes.DataPlaneStatus) { s.Mesh = status })
		}
		select {
		case <-ctx.Done():
		case <-time.After(kubernetes.DataPlanePollInterval):
		}
	}
	return nil
}

// waitMeshIdentity waits until the controller has saved the cluster node's mesh identity.
func waitMeshIdentity(ctx context.Context, kube *kubernetes.Client, namespace, name string, log *slog.Logger) (map[string][]byte, error) {
	var readErr warnOnce
	for {
		data, err := kube.DataPlaneSecret(ctx, namespace, name)
		readErr.warn(log, "read the mesh identity", err)
		if err == nil && len(data[meshIdentityKey]) > 0 && len(data[meshIdentityCert]) > 0 {
			return data, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(kubernetes.DataPlanePollInterval):
		}
	}
}

// publishKubernetesMeshIdentity saves the node's certificate for the cluster's mesh Pods when the
// controller starts and each time the certificate changes.
func publishKubernetesMeshIdentity(ctx context.Context, kube *kubernetes.Client, namespace, name string, log *slog.Logger) {
	var saveErr warnOnce
	for ctx.Err() == nil {
		retry := time.Duration(0)
		if c := meshCredentials.Load(); c != nil && c.Key != "" && c.Certificate != "" {
			err := kube.SaveDataPlaneSecret(ctx, namespace, name, map[string][]byte{
				meshIdentityNodeID: []byte(c.NodeID), meshIdentityCert: []byte(c.Certificate),
				meshIdentityKey: []byte(c.Key), meshIdentityCA: []byte(c.CA),
			})
			saveErr.warn(log, "save the mesh identity for the mesh Pods", err)
			if err != nil {
				retry = 30 * time.Second
			}
		}
		if retry > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(retry):
			}
			continue
		}
		select {
		case <-ctx.Done():
		case <-meshIdentityChanged:
		}
	}
}
