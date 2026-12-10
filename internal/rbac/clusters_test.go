package rbac

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func TestMatchClusters(t *testing.T) {
	clusters := []v1alpha1.Cluster{
		cluster("dev-br", map[string]string{"env": "dev"}),
		cluster("dev-us", map[string]string{"env": "dev"}),
		cluster("prod-us", map[string]string{"env": "prod"}),
	}
	cases := []struct {
		name string
		sel  v1alpha1.ClusterSelection
		want []string
	}{
		{"by names, unknown names ignored", names("prod-us", "ghost"), []string{"prod-us"}},
		{"by selector", labelSel(map[string]string{"env": "dev"}), []string{"dev-br", "dev-us"}},
		{"union of names and selector", v1alpha1.ClusterSelection{Names: []string{"prod-us"}, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "dev"}}}, []string{"dev-br", "dev-us", "prod-us"}},
		{"empty selector matches all", v1alpha1.ClusterSelection{Selector: &metav1.LabelSelector{}}, []string{"dev-br", "dev-us", "prod-us"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rp := rolePerm("rp", tc.sel, "*")
			got, err := MatchClusters(&rp, clusters)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("MatchClusters mismatch (-want +got):\n%s", diff)
			}
		})
	}

	t.Run("invalid selector returns error", func(t *testing.T) {
		rp := rolePerm("rp", v1alpha1.ClusterSelection{Selector: &metav1.LabelSelector{
			MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "env", Operator: "Bogus"}},
		}}, "*")
		if _, err := MatchClusters(&rp, clusters); err == nil {
			t.Fatal("expected error for invalid selector")
		}
	})
}
