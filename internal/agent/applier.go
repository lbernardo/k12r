package agent

import (
	"context"
	"fmt"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/rbac"
)

// Applier makes the cluster's managed RBAC objects match a DesiredState.
type Applier struct {
	Client     client.Client
	FieldOwner string
}

func objectKey(kind, namespace, name string) string {
	return kind + "/" + namespace + "/" + name
}

// Apply server-side-applies every desired object and deletes managed objects
// that are no longer desired. Objects without the managed label are refused.
func (a *Applier) Apply(ctx context.Context, state agentapi.DesiredState) agentapi.SyncResult {
	var res agentapi.SyncResult
	desired := map[string]bool{}
	for _, obj := range state.Objects() {
		key := objectKey(obj.GetObjectKind().GroupVersionKind().Kind, obj.GetNamespace(), obj.GetName())
		if obj.GetLabels()[rbac.ManagedLabel] != "true" {
			res.Errors = append(res.Errors, fmt.Sprintf("refusing %s: missing %s label", key, rbac.ManagedLabel))
			continue
		}
		desired[key] = true
		if err := a.apply(ctx, obj); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("apply %s: %v", key, err))
			continue
		}
		res.Applied++
	}
	a.prune(ctx, desired, &res)
	return res
}

func (a *Applier) apply(ctx context.Context, obj client.Object) error {
	raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		return fmt.Errorf("convert: %w", err)
	}
	u := &unstructured.Unstructured{Object: raw}
	unstructured.RemoveNestedField(u.Object, "metadata", "creationTimestamp")
	return a.Client.Apply(ctx, client.ApplyConfigurationFromUnstructured(u),
		client.FieldOwner(a.FieldOwner), client.ForceOwnership)
}

func (a *Applier) prune(ctx context.Context, desired map[string]bool, res *agentapi.SyncResult) {
	managed := client.MatchingLabels{rbac.ManagedLabel: "true"}
	var stale []client.Object

	var crs rbacv1.ClusterRoleList
	if err := a.Client.List(ctx, &crs, managed); err != nil {
		res.Errors = append(res.Errors, "list clusterroles: "+err.Error())
	} else {
		for i := range crs.Items {
			if !desired[objectKey("ClusterRole", "", crs.Items[i].Name)] {
				stale = append(stale, &crs.Items[i])
			}
		}
	}

	var crbs rbacv1.ClusterRoleBindingList
	if err := a.Client.List(ctx, &crbs, managed); err != nil {
		res.Errors = append(res.Errors, "list clusterrolebindings: "+err.Error())
	} else {
		for i := range crbs.Items {
			if !desired[objectKey("ClusterRoleBinding", "", crbs.Items[i].Name)] {
				stale = append(stale, &crbs.Items[i])
			}
		}
	}

	var rbs rbacv1.RoleBindingList
	if err := a.Client.List(ctx, &rbs, managed); err != nil {
		res.Errors = append(res.Errors, "list rolebindings: "+err.Error())
	} else {
		for i := range rbs.Items {
			if !desired[objectKey("RoleBinding", rbs.Items[i].Namespace, rbs.Items[i].Name)] {
				stale = append(stale, &rbs.Items[i])
			}
		}
	}

	for _, obj := range stale {
		if err := a.Client.Delete(ctx, obj); client.IgnoreNotFound(err) != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("delete %s/%s: %v", obj.GetNamespace(), obj.GetName(), err))
			continue
		}
		res.Deleted++
	}
}
