package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/platform"
)

// credentialSecret keeps the node credentials in a Kubernetes Secret instead of a file when the
// chart sets AVEN_AGENT_CREDENTIALS_SECRET, so whichever controller replica leads uses the same
// node identity.
var credentialSecret struct {
	kube      *kubernetes.Client
	namespace string
	name      string
}

const credentialsKey = "credentials.json"

// leaseReleased closes when the leading controller has given up its Lease after a shutdown signal.
var leaseReleased <-chan struct{}

// waitLeaseRelease gives the Lease release a few seconds before the process exits, so a standby
// replica takes over at once.
func waitLeaseRelease() {
	if leaseReleased == nil {
		return
	}
	select {
	case <-leaseReleased:
	case <-time.After(5 * time.Second):
	}
}

// startKubernetesController prepares a cluster controller before it enrolls: it creates the
// Kubernetes client, moves the credentials to a Secret when configured and, with leader election
// on, waits until this replica leads and labels its Pod as the leader.
func startKubernetesController(ctx context.Context, log *slog.Logger) (*kubernetes.Client, error) {
	kube, err := kubernetes.NewInCluster()
	if err != nil {
		return nil, err
	}
	namespace := strings.TrimSpace(os.Getenv("AVEN_AGENT_NAMESPACE"))
	if name := strings.TrimSpace(platform.Env("AGENT_CREDENTIALS_SECRET")); name != "" {
		if namespace == "" {
			return nil, errors.New("AVEN_AGENT_CREDENTIALS_SECRET needs AVEN_AGENT_NAMESPACE")
		}
		credentialSecret.kube, credentialSecret.namespace, credentialSecret.name = kube, namespace, name
	}
	lease := strings.TrimSpace(platform.Env("K8S_LEASE_NAME"))
	if lease == "" {
		return kube, nil
	}
	identity := strings.TrimSpace(os.Getenv("AVEN_AGENT_POD_NAME"))
	if namespace == "" || identity == "" {
		return nil, errors.New("leader election needs AVEN_AGENT_NAMESPACE and AVEN_AGENT_POD_NAME")
	}
	// A container restarted in a Pod that led before is a standby until it leads again.
	if err := kube.MarkLeader(ctx, namespace, identity, false); err != nil {
		return nil, fmt.Errorf("clear the leader label: %w", err)
	}
	log.Info("waiting to lead the cluster controller", "lease", lease, "replica", identity)
	leaseReleased, err = kube.WaitForLeadership(ctx, namespace, lease, identity, func() {
		// Another replica may lead now; stop at once so two replicas never act together.
		log.Error("lost the cluster controller lease; exiting")
		os.Exit(1)
	})
	if err != nil {
		return nil, err
	}
	// The controller's Service sends the ingress Pods' wake requests to the labeled leader.
	if err := kube.MarkLeader(ctx, namespace, identity, true); err != nil {
		return nil, fmt.Errorf("label the leading Pod: %w", err)
	}
	log.Info("leading the cluster controller", "replica", identity)
	return kube, nil
}

func readCredentialSecret() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	data, err := credentialSecret.kube.OwnedSecret(ctx, credentialSecret.namespace, credentialSecret.name)
	if err != nil {
		return nil, err
	}
	if data[credentialsKey] == nil {
		return nil, errors.New("no saved credentials")
	}
	return data[credentialsKey], nil
}

func writeCredentialSecret(b []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return credentialSecret.kube.SaveOwnedSecret(ctx, credentialSecret.namespace, credentialSecret.name, map[string][]byte{credentialsKey: b})
}
