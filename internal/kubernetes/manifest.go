package kubernetes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

const (
	maxManifestBytes   = 10 << 20
	maxManifestObjects = 500
)

type ReconcileResult struct {
	ManagedRefs []ObjectRef
	Error       string
}

// DecodeManifest reads YAML or JSON documents, expanding Kubernetes List objects.
func DecodeManifest(data []byte) ([]*unstructured.Unstructured, error) {
	if len(data) == 0 {
		return nil, errors.New("manifest is empty")
	}
	if len(data) > maxManifestBytes {
		return nil, fmt.Errorf("manifest exceeds %d bytes", maxManifestBytes)
	}
	decoder := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
	objects := make([]*unstructured.Unstructured, 0)
	for document := 1; ; document++ {
		var raw json.RawMessage
		err := decoder.Decode(&raw)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode manifest document %d: %w", document, err)
		}
		if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			continue
		}
		var object map[string]interface{}
		if err := json.Unmarshal(raw, &object); err != nil {
			return nil, fmt.Errorf("decode manifest document %d: %w", document, err)
		}
		if object == nil {
			continue
		}
		u := &unstructured.Unstructured{Object: object}
		if u.GetKind() == "List" {
			items, found, err := unstructured.NestedSlice(object, "items")
			if err != nil || !found {
				return nil, fmt.Errorf("manifest document %d: List.items must be an array", document)
			}
			for _, item := range items {
				itemObject, ok := item.(map[string]interface{})
				if !ok {
					return nil, fmt.Errorf("manifest document %d: List.items contains a non-object", document)
				}
				objects = append(objects, &unstructured.Unstructured{Object: itemObject})
			}
		} else {
			objects = append(objects, u)
		}
		if len(objects) > maxManifestObjects {
			return nil, fmt.Errorf("manifest exceeds %d Kubernetes objects", maxManifestObjects)
		}
	}
	if len(objects) == 0 {
		return nil, errors.New("manifest contains no Kubernetes objects")
	}
	return objects, nil
}

// ObjectRefsFromManifest returns the explicit references in a manifest without contacting a cluster.
func ObjectRefsFromManifest(data []byte) ([]ObjectRef, error) {
	objects, err := DecodeManifest(data)
	if err != nil {
		return nil, err
	}
	refs := make([]ObjectRef, 0, len(objects))
	for _, object := range objects {
		refs = append(refs, ObjectRef{APIVersion: object.GetAPIVersion(), Kind: object.GetKind(), Namespace: object.GetNamespace(), Name: object.GetName()})
	}
	return uniqueRefs(refs), nil
}

// ApplyManifest applies a manifest in dependency order: namespaces, CRDs, then other resources.
// Results returned with an error describe any earlier documents already applied.
func (c *Client) ApplyManifest(ctx context.Context, data []byte, options ApplyOptions) ([]ApplyResult, error) {
	objects, err := DecodeManifest(data)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(objects, func(i, j int) bool {
		return manifestOrder(objects[i]) < manifestOrder(objects[j])
	})
	results := make([]ApplyResult, 0, len(objects))
	for i, object := range objects {
		result, err := c.Apply(ctx, object, options)
		if err != nil {
			return results, fmt.Errorf("manifest object %d (%s %s): %w", i+1, object.GetKind(), object.GetName(), err)
		}
		results = append(results, result)
		if object.GetKind() == "CustomResourceDefinition" && !options.DryRun {
			group, _, _ := unstructured.NestedString(object.Object, "spec", "group")
			kind, _, _ := unstructured.NestedString(object.Object, "spec", "names", "kind")
			version, _, _ := firstServedVersion(object)
			if group != "" && kind != "" && version != "" {
				if err := c.WaitForCustomResource(ctx, group+"/"+version, kind); err != nil {
					return results, fmt.Errorf("wait for custom resource %s %s: %w", group, kind, err)
				}
			}
		}
	}
	return results, nil
}

func manifestOrder(object *unstructured.Unstructured) int {
	switch object.GetKind() {
	case "Namespace":
		return 0
	case "CustomResourceDefinition":
		return 1
	default:
		return 2
	}
}

// ReconcileManifest applies desired objects and removes objects from the previous inventory that are no longer desired.
// On partial apply or delete failures, ManagedRefs retains every object that may still be owned by this stack.
func (c *Client) ReconcileManifest(ctx context.Context, manifest string, previous []ObjectRef, options ApplyOptions) ReconcileResult {
	previous = uniqueRefs(previous)
	var applied []ApplyResult
	if strings.TrimSpace(manifest) != "" {
		results, err := c.ApplyManifest(ctx, []byte(manifest), options)
		applied = results
		if err != nil {
			managed := append(append([]ObjectRef(nil), previous...), applyRefs(results)...)
			return ReconcileResult{ManagedRefs: uniqueRefs(managed), Error: err.Error()}
		}
	}

	desired := uniqueRefs(applyRefs(applied))
	desiredSet := make(map[string]bool, len(desired))
	for _, ref := range desired {
		desiredSet[refKey(ref)] = true
	}
	stale := make([]ObjectRef, 0, len(previous))
	for _, ref := range previous {
		if !desiredSet[refKey(ref)] {
			stale = append(stale, ref)
		}
	}
	sort.SliceStable(stale, func(i, j int) bool {
		return deleteManifestOrder(stale[i].Kind) > deleteManifestOrder(stale[j].Kind)
	})

	remaining := make([]ObjectRef, 0)
	var failures []string
	for _, ref := range stale {
		err := c.Delete(ctx, ref, options.OwnerID, options.Namespace, options.AllowClusterScoped)
		if err != nil {
			if errors.Is(err, ErrOwnershipConflict) {
				continue
			}
			remaining = append(remaining, ref)
			failures = append(failures, fmt.Sprintf("delete %s %s/%s: %v", ref.Kind, ref.Namespace, ref.Name, err))
		}
	}
	managed := uniqueRefs(append(desired, remaining...))
	return ReconcileResult{ManagedRefs: managed, Error: strings.Join(failures, "; ")}
}

func applyRefs(results []ApplyResult) []ObjectRef {
	refs := make([]ObjectRef, 0, len(results))
	for _, result := range results {
		refs = append(refs, result.Ref)
	}
	return refs
}

func refKey(ref ObjectRef) string {
	return ref.APIVersion + "\x00" + ref.Kind + "\x00" + ref.Namespace + "\x00" + ref.Name
}

func uniqueRefs(refs []ObjectRef) []ObjectRef {
	out := make([]ObjectRef, 0, len(refs))
	seen := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if ref.APIVersion == "" || ref.Kind == "" || ref.Name == "" {
			continue
		}
		key := refKey(ref)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, ref)
	}
	return out
}

func deleteManifestOrder(kind string) int {
	switch kind {
	case "Namespace":
		return 0
	case "CustomResourceDefinition":
		return 1
	default:
		return 2
	}
}

func firstServedVersion(object *unstructured.Unstructured) (string, bool, error) {
	versions, found, err := unstructured.NestedSlice(object.Object, "spec", "versions")
	if err != nil || !found {
		return "", false, err
	}
	for _, raw := range versions {
		version, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		name, _, _ := unstructured.NestedString(version, "name")
		served, servedFound, _ := unstructured.NestedBool(version, "served")
		if name != "" && (!servedFound || served) {
			return name, true, nil
		}
	}
	return "", false, nil
}
