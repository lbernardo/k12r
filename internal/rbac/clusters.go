package rbac

import (
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/sets"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

// MatchClusters returns the sorted names of existing clusters selected by the
// RolePermission: the union of spec.clusters.names and spec.clusters.selector.
func MatchClusters(rp *v1alpha1.RolePermission, clusters []v1alpha1.Cluster) ([]string, error) {
	wanted := sets.New(rp.Spec.Clusters.Names...)
	var sel labels.Selector
	if rp.Spec.Clusters.Selector != nil {
		s, err := metav1.LabelSelectorAsSelector(rp.Spec.Clusters.Selector)
		if err != nil {
			return nil, fmt.Errorf("invalid cluster selector: %w", err)
		}
		sel = s
	}
	out := sets.New[string]()
	for i := range clusters {
		c := &clusters[i]
		if wanted.Has(c.Name) || (sel != nil && sel.Matches(labels.Set(c.Labels))) {
			out.Insert(c.Name)
		}
	}
	return sets.List(out), nil
}
