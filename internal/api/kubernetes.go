package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
	"k8s.io/apimachinery/pkg/util/validation"
)

const maxKubernetesManifestBytes = 3 << 20

func (s *Server) kubernetesNode(w http.ResponseWriter, r *http.Request) (*store.Node, bool) {
	nodeID := r.PathValue("nid")
	n, err := s.Store.GetNode(r.Context(), nodeID)
	if err != nil {
		s.storeErr(w, err)
		return nil, false
	}
	if n.Runtime != node.RuntimeKubernetes || !node.HasRuntimeCapability(n.RuntimeCapabilities, node.RuntimeCapabilityKubernetesObjects) {
		writeErr(w, http.StatusConflict, "node does not provide Kubernetes resource management")
		return nil, false
	}
	if s.Agents == nil || !s.Agents.Online(nodeID) {
		writeErr(w, http.StatusServiceUnavailable, "Kubernetes controller is offline")
		return nil, false
	}
	return n, true
}

func (s *Server) kubernetesApply(w http.ResponseWriter, r *http.Request) {
	n, ok := s.kubernetesNode(w, r)
	if !ok {
		return
	}
	var body struct {
		Namespace          string `json:"namespace"`
		Manifest           string `json:"manifest"`
		DryRun             bool   `json:"dry_run"`
		AllowClusterScoped bool   `json:"allow_cluster_scoped"`
	}
	if !decode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Manifest) == "" || len(body.Manifest) > maxKubernetesManifestBytes {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("manifest must be between 1 byte and %d bytes", maxKubernetesManifestBytes))
		return
	}
	var result agentprotocol.KubernetesApplyResponse
	err := s.Agents.Call(r.Context(), n.ID, agentprotocol.OpKubernetesApply, agentprotocol.KubernetesApplyRequest{
		Namespace: body.Namespace, OwnerID: n.ID, Manifest: body.Manifest, DryRun: body.DryRun,
		AllowClusterScoped: body.AllowClusterScoped,
	}, &result)
	if err != nil {
		if strings.Contains(err.Error(), "ownership conflict") || strings.Contains(err.Error(), "namespace") || strings.Contains(err.Error(), "cluster-scoped") {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, agentprotocol.ErrOffline) {
			writeErr(w, http.StatusServiceUnavailable, "Kubernetes controller is offline")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if result.Error != "" {
		status := http.StatusBadRequest
		if strings.Contains(result.Error, "ownership conflict") || strings.Contains(result.Error, "namespace") || strings.Contains(result.Error, "cluster-scoped") {
			status = http.StatusConflict
		}
		if !body.DryRun && len(result.Objects) > 0 {
			status = http.StatusMultiStatus
			s.audit(r, "kubernetes.resources_apply_partial", n.ID, fmt.Sprintf("Kubernetes 리소스 %d개 적용 후 오류", len(result.Objects)))
		} else {
			s.audit(r, "kubernetes.resources_apply_failed", n.ID, "Kubernetes 리소스 적용 실패")
		}
		result.Error = strings.TrimSpace(result.Error)
		writeJSON(w, status, result)
		return
	}
	s.audit(r, "kubernetes.resources_applied", n.ID, fmt.Sprintf("Kubernetes 리소스 %d개 적용 (dry-run=%t)", len(result.Objects), body.DryRun))
	writeJSON(w, http.StatusOK, result)
}

type kubernetesPreviewResponse struct {
	Objects []agentprotocol.KubernetesApplyResult `json:"objects"`
	Pruned  []agentprotocol.KubernetesObjectRef   `json:"pruned,omitempty"`
	DryRun  bool                                  `json:"dry_run"`
}

func (s *Server) kubernetesPreview(w http.ResponseWriter, r *http.Request) {
	n, ok := s.kubernetesNode(w, r)
	if !ok {
		return
	}
	var body struct {
		StackID            string `json:"stack_id"`
		Namespace          string `json:"namespace"`
		Manifest           string `json:"manifest"`
		AllowClusterScoped bool   `json:"allow_cluster_scoped"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := validateKubernetesManifestInput(body.Namespace, body.Manifest); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ownerID := n.ID
	var stack *store.KubernetesStack
	var err error
	if body.StackID != "" {
		stack, err = s.Store.GetKubernetesStack(r.Context(), n.ID, body.StackID)
		if err != nil {
			s.storeErr(w, err)
			return
		}
		if stack.Status == "deleting" {
			writeErr(w, http.StatusConflict, "Kubernetes stack is being deleted")
			return
		}
		ownerID = stack.ID
	}
	var result agentprotocol.KubernetesApplyResponse
	err = s.Agents.Call(r.Context(), n.ID, agentprotocol.OpKubernetesApply, agentprotocol.KubernetesApplyRequest{
		Namespace: body.Namespace, OwnerID: ownerID, Manifest: body.Manifest, DryRun: true,
		AllowClusterScoped: body.AllowClusterScoped,
	}, &result)
	if err != nil {
		if strings.Contains(err.Error(), "ownership conflict") || strings.Contains(err.Error(), "namespace") || strings.Contains(err.Error(), "cluster-scoped") {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, agentprotocol.ErrOffline) {
			writeErr(w, http.StatusServiceUnavailable, "Kubernetes controller is offline")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if result.Error != "" {
		status := http.StatusBadRequest
		if strings.Contains(result.Error, "ownership conflict") || strings.Contains(result.Error, "namespace") || strings.Contains(result.Error, "cluster-scoped") {
			status = http.StatusConflict
		}
		writeJSON(w, status, result)
		return
	}
	response := kubernetesPreviewResponse{Objects: result.Objects, DryRun: true}
	if stack != nil {
		response.Pruned = kubernetesStackPreviewPruned(stack, result.Objects)
	}
	kind := "kubernetes.manifest_previewed"
	message := fmt.Sprintf("Kubernetes manifest preview: %d objects", len(result.Objects))
	if stack != nil {
		kind = "kubernetes.stack_previewed"
		message = fmt.Sprintf("Kubernetes stack %s preview: %d objects, %d pruned", stack.Name, len(result.Objects), len(response.Pruned))
	}
	s.audit(r, kind, n.ID, message)
	writeJSON(w, http.StatusOK, response)
}

func kubernetesStackPreviewPruned(stack *store.KubernetesStack, desired []agentprotocol.KubernetesApplyResult) []agentprotocol.KubernetesObjectRef {
	desiredSet := make(map[string]bool, len(desired))
	desiredNamespaced := make(map[string]bool, len(desired))
	for _, object := range desired {
		ref := object.Ref
		desiredSet[kubernetesStackRefKey(ref.APIVersion, ref.Kind, ref.Namespace, ref.Name)] = true
		if ref.Namespace != "" {
			desiredNamespaced[kubernetesStackIdentityKey(ref.APIVersion, ref.Kind, ref.Name)] = true
		}
	}
	var pruned []agentprotocol.KubernetesObjectRef
	seen := make(map[string]bool, len(stack.ManagedRefs))
	for _, ref := range stack.ManagedRefs {
		key := kubernetesStackRefKey(ref.APIVersion, ref.Kind, ref.Namespace, ref.Name)
		if desiredSet[key] || (ref.Namespace == "" && desiredNamespaced[kubernetesStackIdentityKey(ref.APIVersion, ref.Kind, ref.Name)]) || seen[key] {
			continue
		}
		seen[key] = true
		pruned = append(pruned, agentprotocol.KubernetesObjectRef{APIVersion: ref.APIVersion, Kind: ref.Kind, Namespace: ref.Namespace, Name: ref.Name})
	}
	sort.Slice(pruned, func(i, j int) bool {
		if pruned[i].Namespace != pruned[j].Namespace {
			return pruned[i].Namespace < pruned[j].Namespace
		}
		if pruned[i].Kind != pruned[j].Kind {
			return pruned[i].Kind < pruned[j].Kind
		}
		return pruned[i].Name < pruned[j].Name
	})
	return pruned
}

func kubernetesStackRefKey(apiVersion, kind, namespace, name string) string {
	return apiVersion + "\x00" + kind + "\x00" + namespace + "\x00" + name
}

func kubernetesStackIdentityKey(apiVersion, kind, name string) string {
	return apiVersion + "\x00" + kind + "\x00" + name
}

func (s *Server) kubernetesDelete(w http.ResponseWriter, r *http.Request) {
	n, ok := s.kubernetesNode(w, r)
	if !ok {
		return
	}
	var body struct {
		Namespace          string `json:"namespace"`
		APIVersion         string `json:"api_version"`
		Kind               string `json:"kind"`
		Name               string `json:"name"`
		AllowClusterScoped bool   `json:"allow_cluster_scoped"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.APIVersion == "" || body.Kind == "" || body.Name == "" {
		writeErr(w, http.StatusBadRequest, "api_version, kind, and name are required")
		return
	}
	err := s.Agents.Call(r.Context(), n.ID, agentprotocol.OpKubernetesDelete, agentprotocol.KubernetesDeleteRequest{
		Namespace: body.Namespace, OwnerID: n.ID,
		Ref:                agentprotocol.KubernetesObjectRef{APIVersion: body.APIVersion, Kind: body.Kind, Namespace: body.Namespace, Name: body.Name},
		AllowClusterScoped: body.AllowClusterScoped,
	}, nil)
	if err != nil {
		if strings.Contains(err.Error(), "ownership conflict") || strings.Contains(err.Error(), "namespace") || strings.Contains(err.Error(), "cluster-scoped") {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, agentprotocol.ErrOffline) {
			writeErr(w, http.StatusServiceUnavailable, "Kubernetes controller is offline")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "kubernetes.resource_deleted", n.ID, fmt.Sprintf("Kubernetes 리소스 삭제: %s %s/%s", body.APIVersion, body.Namespace, body.Name))
	w.WriteHeader(http.StatusNoContent)
}

type kubernetesStackView struct {
	ID                 string                           `json:"id"`
	NodeID             string                           `json:"node_id"`
	Name               string                           `json:"name"`
	Namespace          string                           `json:"namespace,omitempty"`
	Manifest           string                           `json:"manifest,omitempty"`
	AllowClusterScoped bool                             `json:"allow_cluster_scoped"`
	ManagedRefs        []store.KubernetesStackObjectRef `json:"managed_refs"`
	Status             string                           `json:"status"`
	LastError          string                           `json:"last_error,omitempty"`
	CreatedAt          time.Time                        `json:"created_at"`
	UpdatedAt          time.Time                        `json:"updated_at"`
	LastAppliedAt      *time.Time                       `json:"last_applied_at,omitempty"`
}

func (s *Server) kubernetesStackNode(w http.ResponseWriter, r *http.Request) (*store.Node, bool) {
	n, err := s.Store.GetNode(r.Context(), r.PathValue("nid"))
	if err != nil {
		s.storeErr(w, err)
		return nil, false
	}
	if n.Runtime != node.RuntimeKubernetes || !node.HasRuntimeCapability(n.RuntimeCapabilities, node.RuntimeCapabilityKubernetesObjects) {
		writeErr(w, http.StatusConflict, "node does not provide Kubernetes resource management")
		return nil, false
	}
	return n, true
}

func viewKubernetesStack(stack *store.KubernetesStack) kubernetesStackView {
	view := kubernetesStackView{
		ID: stack.ID, NodeID: stack.NodeID, Name: stack.Name, Namespace: stack.Namespace,
		AllowClusterScoped: stack.AllowClusterScoped, ManagedRefs: stack.ManagedRefs,
		Status: stack.Status, LastError: stack.LastError, CreatedAt: stack.CreatedAt, UpdatedAt: stack.UpdatedAt,
	}
	if !stack.LastAppliedAt.IsZero() {
		applied := stack.LastAppliedAt
		view.LastAppliedAt = &applied
	}
	return view
}

func (s *Server) listKubernetesStacks(w http.ResponseWriter, r *http.Request) {
	n, ok := s.kubernetesStackNode(w, r)
	if !ok {
		return
	}
	stacks, err := s.Store.ListKubernetesStacks(r.Context(), n.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	views := make([]kubernetesStackView, 0, len(stacks))
	for _, stack := range stacks {
		views = append(views, viewKubernetesStack(stack))
	}
	writeJSON(w, http.StatusOK, views)
}

func (s *Server) getKubernetesStack(w http.ResponseWriter, r *http.Request) {
	n, ok := s.kubernetesStackNode(w, r)
	if !ok {
		return
	}
	stack, err := s.Store.GetKubernetesStack(r.Context(), n.ID, r.PathValue("sid"))
	if err != nil {
		s.storeErr(w, err)
		return
	}
	view := viewKubernetesStack(stack)
	view.Manifest = stack.Manifest
	writeJSON(w, http.StatusOK, view)
}

func validateKubernetesStackInput(name, namespace, manifest string) error {
	if len(name) > 63 || len(validation.IsDNS1123Subdomain(name)) != 0 {
		return fmt.Errorf("name must be a DNS subdomain of at most 63 characters")
	}
	return validateKubernetesManifestInput(namespace, manifest)
}

func validateKubernetesManifestInput(namespace, manifest string) error {
	if namespace != "" && len(validation.IsDNS1123Label(namespace)) != 0 {
		return fmt.Errorf("namespace must be a DNS label")
	}
	if strings.TrimSpace(manifest) == "" || len(manifest) > maxKubernetesManifestBytes {
		return fmt.Errorf("manifest must be between 1 byte and %d bytes", maxKubernetesManifestBytes)
	}
	if _, err := kubernetes.DecodeManifest([]byte(manifest)); err != nil {
		return err
	}
	return nil
}

func mergeKubernetesStackRefs(existing []store.KubernetesStackObjectRef, additional []kubernetes.ObjectRef) []store.KubernetesStackObjectRef {
	seen := make(map[string]bool, len(existing)+len(additional))
	represented := make(map[string]bool, len(existing))
	out := make([]store.KubernetesStackObjectRef, 0, len(existing)+len(additional))
	appendRef := func(ref store.KubernetesStackObjectRef) {
		key := ref.APIVersion + "\x00" + ref.Kind + "\x00" + ref.Namespace + "\x00" + ref.Name
		if ref.APIVersion == "" || ref.Kind == "" || ref.Name == "" || seen[key] {
			return
		}
		seen[key] = true
		represented[kubernetesStackIdentityKey(ref.APIVersion, ref.Kind, ref.Name)] = true
		out = append(out, ref)
	}
	for _, ref := range existing {
		appendRef(ref)
	}
	for _, ref := range additional {
		if ref.Namespace == "" && represented[kubernetesStackIdentityKey(ref.APIVersion, ref.Kind, ref.Name)] {
			continue
		}
		appendRef(store.KubernetesStackObjectRef{APIVersion: ref.APIVersion, Kind: ref.Kind, Namespace: ref.Namespace, Name: ref.Name})
	}
	return out
}

func (s *Server) reconcileKubernetesStackNow(ctx context.Context, nodeID string) {
	if s.Deploy == nil || s.Agents == nil || !s.Agents.Online(nodeID) {
		return
	}
	if err := s.Deploy.ReconcileKubernetesStacks(ctx, nodeID); err != nil && s.Log != nil {
		s.Log.Warn("synchronize Kubernetes stacks", "node", nodeID, "err", err)
	}
}

func (s *Server) createKubernetesStack(w http.ResponseWriter, r *http.Request) {
	n, ok := s.kubernetesStackNode(w, r)
	if !ok {
		return
	}
	var body struct {
		Name               string `json:"name"`
		Namespace          string `json:"namespace"`
		Manifest           string `json:"manifest"`
		AllowClusterScoped bool   `json:"allow_cluster_scoped"`
	}
	if !decode(w, r, &body) {
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if err := validateKubernetesStackInput(body.Name, body.Namespace, body.Manifest); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	stack := &store.KubernetesStack{NodeID: n.ID, Name: body.Name, Namespace: body.Namespace, Manifest: body.Manifest, AllowClusterScoped: body.AllowClusterScoped}
	if err := s.Store.CreateKubernetesStack(r.Context(), stack); err != nil {
		s.storeErr(w, err)
		return
	}
	s.reconcileKubernetesStackNow(r.Context(), n.ID)
	current, err := s.Store.GetKubernetesStack(r.Context(), n.ID, stack.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	status := http.StatusCreated
	if current.Status != "ready" {
		status = http.StatusAccepted
	}
	s.audit(r, "kubernetes.stack_created", n.ID, "Kubernetes stack created: "+stack.Name)
	view := viewKubernetesStack(current)
	view.Manifest = current.Manifest
	writeJSON(w, status, view)
}

func (s *Server) updateKubernetesStack(w http.ResponseWriter, r *http.Request) {
	n, ok := s.kubernetesStackNode(w, r)
	if !ok {
		return
	}
	stack, err := s.Store.GetKubernetesStack(r.Context(), n.ID, r.PathValue("sid"))
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if stack.Status == "deleting" {
		writeErr(w, http.StatusConflict, "Kubernetes stack is being deleted")
		return
	}
	var body struct {
		Namespace          string `json:"namespace"`
		Manifest           string `json:"manifest"`
		AllowClusterScoped bool   `json:"allow_cluster_scoped"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := validateKubernetesStackInput(stack.Name, body.Namespace, body.Manifest); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// Pruning is scoped to the stack namespace, so moving a stack would strand the objects it
	// already created in the old namespace.
	if body.Namespace != stack.Namespace {
		writeErr(w, http.StatusConflict, "a stack's namespace cannot change; delete the stack and create it in the new namespace")
		return
	}
	previous, err := kubernetes.ObjectRefsFromManifest([]byte(stack.Manifest))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not read the stack's previous manifest")
		return
	}
	stack.ManagedRefs = mergeKubernetesStackRefs(stack.ManagedRefs, previous)
	stack.Namespace, stack.Manifest, stack.AllowClusterScoped = body.Namespace, body.Manifest, body.AllowClusterScoped
	if err := s.Store.UpdateKubernetesStack(r.Context(), stack); err != nil {
		s.storeErr(w, err)
		return
	}
	s.reconcileKubernetesStackNow(r.Context(), n.ID)
	current, err := s.Store.GetKubernetesStack(r.Context(), n.ID, stack.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	status := http.StatusOK
	if current.Status != "ready" {
		status = http.StatusAccepted
	}
	s.audit(r, "kubernetes.stack_updated", n.ID, "Kubernetes stack updated: "+stack.Name)
	view := viewKubernetesStack(current)
	view.Manifest = current.Manifest
	writeJSON(w, status, view)
}

func (s *Server) deleteKubernetesStack(w http.ResponseWriter, r *http.Request) {
	n, ok := s.kubernetesStackNode(w, r)
	if !ok {
		return
	}
	stack, err := s.Store.GetKubernetesStack(r.Context(), n.ID, r.PathValue("sid"))
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if stack.Status != "deleting" {
		if err := s.Store.MarkKubernetesStackDeleting(r.Context(), n.ID, stack.ID); err != nil {
			s.storeErr(w, err)
			return
		}
	}
	s.reconcileKubernetesStackNow(r.Context(), n.ID)
	if _, err := s.Store.GetKubernetesStack(r.Context(), n.ID, stack.ID); errors.Is(err, store.ErrNotFound) {
		s.audit(r, "kubernetes.stack_deleted", n.ID, "Kubernetes stack deleted: "+stack.Name)
		w.WriteHeader(http.StatusNoContent)
		return
	} else if err != nil {
		s.storeErr(w, err)
		return
	}
	current, err := s.Store.GetKubernetesStack(r.Context(), n.ID, stack.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, viewKubernetesStack(current))
}

func (s *Server) kubernetesHelmNode(w http.ResponseWriter, r *http.Request) (*store.Node, bool) {
	n, ok := s.kubernetesNode(w, r)
	if !ok {
		return nil, false
	}
	if !node.HasRuntimeCapability(n.RuntimeCapabilities, node.RuntimeCapabilityHelmReleases) {
		writeErr(w, http.StatusConflict, "node does not provide Helm release management")
		return nil, false
	}
	return n, true
}

func (s *Server) kubernetesHelmUpgrade(w http.ResponseWriter, r *http.Request) {
	n, ok := s.kubernetesHelmNode(w, r)
	if !ok {
		return
	}
	var body struct {
		Namespace          string `json:"namespace"`
		Chart              string `json:"chart"`
		Repository         string `json:"repository,omitempty"`
		RepositoryUsername string `json:"repository_username,omitempty"`
		RepositoryPassword string `json:"repository_password,omitempty"`
		Version            string `json:"version"`
		Values             string `json:"values"`
		TimeoutS           int    `json:"timeout_s"`
		DryRun             bool   `json:"dry_run"`
	}
	if !decode(w, r, &body) {
		return
	}
	if len(body.Values) > maxKubernetesManifestBytes {
		writeErr(w, http.StatusBadRequest, "Helm values exceed 3 MiB")
		return
	}
	if len(body.RepositoryUsername) > 256 || len(body.RepositoryPassword) > 4096 {
		writeErr(w, http.StatusBadRequest, "Helm repository credentials exceed supported length")
		return
	}
	timeout := body.TimeoutS
	if timeout == 0 {
		timeout = 300
	}
	if timeout < 1 || timeout > 1800 {
		writeErr(w, http.StatusBadRequest, "timeout_s must be between 1 and 1800")
		return
	}
	ownerID := kubernetesHelmOwnerID(n.ID, body.Namespace, r.PathValue("release"))
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(timeout+60)*time.Second)
	defer cancel()
	var result agentprotocol.KubernetesHelmReleaseResult
	err := s.Agents.Call(ctx, n.ID, agentprotocol.OpKubernetesHelmUpgrade, agentprotocol.KubernetesHelmUpgradeRequest{
		Namespace: body.Namespace, OwnerID: ownerID, Release: r.PathValue("release"), Chart: body.Chart,
		Repository: body.Repository, RepositoryUsername: body.RepositoryUsername, RepositoryPassword: body.RepositoryPassword,
		Version: body.Version, Values: body.Values, TimeoutS: timeout, DryRun: body.DryRun,
	}, &result)
	if err != nil {
		if errors.Is(err, agentprotocol.ErrOffline) {
			writeErr(w, http.StatusServiceUnavailable, "Kubernetes controller is offline")
			return
		}
		if strings.Contains(err.Error(), "ownership conflict") {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "kubernetes.helm_upgraded", n.ID, fmt.Sprintf("Kubernetes Helm release %s/%s upgrade (dry-run=%t)", result.Namespace, result.Release, body.DryRun))
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) kubernetesHelmUninstall(w http.ResponseWriter, r *http.Request) {
	n, ok := s.kubernetesHelmNode(w, r)
	if !ok {
		return
	}
	var body struct {
		Namespace string `json:"namespace"`
		TimeoutS  int    `json:"timeout_s"`
	}
	if r.ContentLength != 0 && !decode(w, r, &body) {
		return
	}
	timeout := body.TimeoutS
	if timeout == 0 {
		timeout = 120
	}
	if timeout < 1 || timeout > 1800 {
		writeErr(w, http.StatusBadRequest, "timeout_s must be between 1 and 1800")
		return
	}
	release := r.PathValue("release")
	ownerID := kubernetesHelmOwnerID(n.ID, body.Namespace, release)
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(timeout+60)*time.Second)
	defer cancel()
	var result agentprotocol.KubernetesHelmReleaseResult
	err := s.Agents.Call(ctx, n.ID, agentprotocol.OpKubernetesHelmUninstall, agentprotocol.KubernetesHelmUninstallRequest{
		Namespace: body.Namespace, OwnerID: ownerID, Release: release, TimeoutS: timeout,
	}, &result)
	if err != nil {
		if errors.Is(err, agentprotocol.ErrOffline) {
			writeErr(w, http.StatusServiceUnavailable, "Kubernetes controller is offline")
			return
		}
		if strings.Contains(err.Error(), "ownership conflict") {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "kubernetes.helm_uninstalled", n.ID, fmt.Sprintf("Kubernetes Helm release %s/%s removed", result.Namespace, result.Release))
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) kubernetesHelmList(w http.ResponseWriter, r *http.Request) {
	n, ok := s.kubernetesHelmNode(w, r)
	if !ok {
		return
	}
	namespace := strings.TrimSpace(r.URL.Query().Get("namespace"))
	if namespace == "" {
		writeErr(w, http.StatusBadRequest, "namespace is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var result []agentprotocol.KubernetesHelmReleaseResult
	if err := s.Agents.Call(ctx, n.ID, agentprotocol.OpKubernetesHelmList, agentprotocol.KubernetesHelmListRequest{Namespace: namespace}, &result); err != nil {
		if errors.Is(err, agentprotocol.ErrOffline) {
			writeErr(w, http.StatusServiceUnavailable, "Kubernetes controller is offline")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) kubernetesHelmHistory(w http.ResponseWriter, r *http.Request) {
	n, ok := s.kubernetesHelmNode(w, r)
	if !ok {
		return
	}
	namespace := strings.TrimSpace(r.URL.Query().Get("namespace"))
	if namespace == "" {
		writeErr(w, http.StatusBadRequest, "namespace is required")
		return
	}
	release := r.PathValue("release")
	ownerID := kubernetesHelmOwnerID(n.ID, namespace, release)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var result []agentprotocol.KubernetesHelmRevisionResult
	err := s.Agents.Call(ctx, n.ID, agentprotocol.OpKubernetesHelmHistory, agentprotocol.KubernetesHelmHistoryRequest{
		Namespace: namespace, Release: release, OwnerID: ownerID,
	}, &result)
	if err != nil {
		if errors.Is(err, agentprotocol.ErrOffline) {
			writeErr(w, http.StatusServiceUnavailable, "Kubernetes controller is offline")
			return
		}
		if strings.Contains(err.Error(), "ownership conflict") {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		if strings.Contains(err.Error(), "was not found") {
			writeErr(w, http.StatusNotFound, "Helm release not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) kubernetesHelmRollback(w http.ResponseWriter, r *http.Request) {
	n, ok := s.kubernetesHelmNode(w, r)
	if !ok {
		return
	}
	var body struct {
		Namespace string `json:"namespace"`
		Revision  int    `json:"revision"`
		TimeoutS  int    `json:"timeout_s"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Revision < 1 {
		writeErr(w, http.StatusBadRequest, "revision must be positive")
		return
	}
	timeout := body.TimeoutS
	if timeout == 0 {
		timeout = 300
	}
	if timeout < 1 || timeout > 1800 {
		writeErr(w, http.StatusBadRequest, "timeout_s must be between 1 and 1800")
		return
	}
	release := r.PathValue("release")
	ownerID := kubernetesHelmOwnerID(n.ID, body.Namespace, release)
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(timeout+60)*time.Second)
	defer cancel()
	var result agentprotocol.KubernetesHelmReleaseResult
	err := s.Agents.Call(ctx, n.ID, agentprotocol.OpKubernetesHelmRollback, agentprotocol.KubernetesHelmRollbackRequest{
		Namespace: body.Namespace, OwnerID: ownerID, Release: release, Revision: body.Revision, TimeoutS: timeout,
	}, &result)
	if err != nil {
		if errors.Is(err, agentprotocol.ErrOffline) {
			writeErr(w, http.StatusServiceUnavailable, "Kubernetes controller is offline")
			return
		}
		if strings.Contains(err.Error(), "ownership conflict") {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		if strings.Contains(err.Error(), "was not found") {
			writeErr(w, http.StatusNotFound, "Helm release or revision not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "kubernetes.helm_rolled_back", n.ID, fmt.Sprintf("Kubernetes Helm release %s/%s rolled back to revision %d", result.Namespace, result.Release, body.Revision))
	writeJSON(w, http.StatusOK, result)
}

func kubernetesHelmOwnerID(nodeID, namespace, release string) string {
	sum := sha256.Sum256([]byte(nodeID + "\x00" + namespace + "\x00" + release))
	return "helm-" + hex.EncodeToString(sum[:16])
}
