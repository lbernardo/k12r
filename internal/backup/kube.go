package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1 "k8s.io/api/core/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/controller"
	"github.com/lbernardo/k12r/internal/pki"
)

// crdKinds are exported and restored in this order: referenced kinds first.
var crdKinds = []string{"Cluster", "Group", "RolePermission", "User", "AccessRequest"}

func crdGVK(kind string) schema.GroupVersionKind {
	return schema.GroupVersionKind{Group: v1alpha1.GroupVersion.Group, Version: v1alpha1.GroupVersion.Version, Kind: kind}
}

// KubeObjects is the Kubernetes part of an archive: the k12r custom resources
// and the Secrets that hold local credentials, the CA and agent tokens.
type KubeObjects struct {
	// CRDs maps a kind to its objects (spec and status, without server fields).
	CRDs    map[string][]map[string]any `json:"crds"`
	Secrets []map[string]any            `json:"secrets"`
}

func cleanMeta(o *unstructured.Unstructured) {
	for _, f := range []string{"uid", "resourceVersion", "generation", "creationTimestamp", "managedFields",
		"selfLink", "deletionTimestamp", "deletionGracePeriodSeconds", "finalizers"} {
		unstructured.RemoveNestedField(o.Object, "metadata", f)
	}
}

// ExportKube reads the k12r custom resources and Secrets from the API server.
func ExportKube(ctx context.Context, r client.Reader, namespace string) (*KubeObjects, error) {
	out := &KubeObjects{CRDs: map[string][]map[string]any{}}
	var clusters v1alpha1.ClusterList
	for _, kind := range crdKinds {
		l := &unstructured.UnstructuredList{}
		l.SetGroupVersionKind(crdGVK(kind + "List"))
		if err := r.List(ctx, l); err != nil {
			return nil, fmt.Errorf("list %s: %w", kind, err)
		}
		for i := range l.Items {
			o := &l.Items[i]
			cleanMeta(o)
			unstructured.RemoveNestedField(o.Object, "metadata", "ownerReferences")
			o.SetGroupVersionKind(crdGVK(kind))
			out.CRDs[kind] = append(out.CRDs[kind], o.Object)
		}
	}
	if err := r.List(ctx, &clusters); err != nil {
		return nil, fmt.Errorf("list Cluster: %w", err)
	}
	names := map[string]bool{pki.CASecretName: true}
	for i := range clusters.Items {
		names[controller.AgentTokenSecretName(&clusters.Items[i])] = true
	}
	var secrets corev1.SecretList
	if err := r.List(ctx, &secrets, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("list Secrets: %w", err)
	}
	for i := range secrets.Items {
		s := &secrets.Items[i]
		if _, isUser := s.Labels[auth.UserLabel]; !isUser && !names[s.Name] {
			continue
		}
		var owners []map[string]any
		for _, o := range s.OwnerReferences {
			owners = append(owners, map[string]any{"kind": o.Kind, "name": o.Name})
		}
		out.Secrets = append(out.Secrets, map[string]any{
			"name": s.Name, "type": string(s.Type), "labels": s.Labels, "annotations": s.Annotations,
			"data": s.Data, "owners": owners,
		})
	}
	return out, nil
}

// RestoreKube creates or updates the objects of an archive. Secrets that were
// owned by a User are re-attached to the restored User, whose UID is new.
func RestoreKube(ctx context.Context, c client.Client, namespace string, k *KubeObjects) error {
	uids := map[string]types.UID{}
	for _, kind := range crdKinds {
		for _, obj := range k.CRDs[kind] {
			o := &unstructured.Unstructured{Object: obj}
			o.SetGroupVersionKind(crdGVK(kind))
			status, hasStatus, _ := unstructured.NestedMap(o.Object, "status")
			unstructured.RemoveNestedField(o.Object, "status")
			cur := &unstructured.Unstructured{}
			cur.SetGroupVersionKind(crdGVK(kind))
			err := c.Get(ctx, client.ObjectKey{Name: o.GetName(), Namespace: o.GetNamespace()}, cur)
			switch {
			case apierrors.IsNotFound(err):
				err = c.Create(ctx, o)
			case err == nil:
				o.SetResourceVersion(cur.GetResourceVersion())
				err = c.Update(ctx, o)
			}
			if err != nil {
				return fmt.Errorf("restore %s %s: %w", kind, o.GetName(), err)
			}
			if hasStatus {
				o.Object["status"] = status
				if err := c.Status().Update(ctx, o); err != nil && !apierrors.IsNotFound(err) {
					return fmt.Errorf("restore status of %s %s: %w", kind, o.GetName(), err)
				}
			}
			uids[kind+"/"+o.GetName()] = o.GetUID()
		}
	}
	for _, raw := range k.Secrets {
		b, err := json.Marshal(raw)
		if err != nil {
			return err
		}
		var in struct {
			Name        string
			Type        corev1.SecretType
			Labels      map[string]string
			Annotations map[string]string
			Data        map[string][]byte
			Owners      []struct{ Kind, Name string }
		}
		if err := json.Unmarshal(b, &in); err != nil {
			return fmt.Errorf("decode Secret: %w", err)
		}
		var refs []metav1.OwnerReference
		for _, o := range in.Owners {
			if uid, ok := uids[o.Kind+"/"+o.Name]; ok {
				refs = append(refs, metav1.OwnerReference{APIVersion: v1alpha1.GroupVersion.String(), Kind: o.Kind, Name: o.Name, UID: uid})
			}
		}
		s := &corev1.Secret{}
		err = c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: in.Name}, s)
		found := err == nil
		if err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("get Secret %s: %w", in.Name, err)
		}
		s.Name, s.Namespace = in.Name, namespace
		s.Labels, s.Annotations, s.Data, s.OwnerReferences = in.Labels, in.Annotations, in.Data, refs
		if found {
			err = c.Update(ctx, s)
		} else {
			s.Type = in.Type
			err = c.Create(ctx, s)
		}
		if err != nil {
			return fmt.Errorf("restore Secret %s: %w", in.Name, err)
		}
	}
	return nil
}

// KindNames lists the exported kinds, for messages.
func KindNames() []string { return slices.Clone(crdKinds) }
