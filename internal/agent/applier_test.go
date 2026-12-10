package agent_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"k8s.io/client-go/rest"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/lbernardo/k12r/internal/agent"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/rbac"
)

var (
	target    client.Client
	targetCfg *rest.Config
)

func TestMain(m *testing.M) {
	env := &envtest.Environment{}
	cfg, err := env.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, "start envtest:", err)
		os.Exit(1)
	}
	targetCfg = cfg
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	target, err = client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		fmt.Fprintln(os.Stderr, "create client:", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = env.Stop()
	os.Exit(code)
}

var managed = map[string]string{rbac.ManagedLabel: "true", rbac.RolePermissionLabel: "rp"}

func managedRole(name string) rbacv1.ClusterRole {
	return rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: managed},
		Rules:      []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}}},
	}
}

func managedBinding(name, ns string) rbacv1.RoleBinding {
	return rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: managed},
		Subjects:   []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "k12r:alice"}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "edit"},
	}
}

func exists(t *testing.T, obj client.Object, ns, name string) bool {
	t.Helper()
	err := target.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: name}, obj)
	if apierrors.IsNotFound(err) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return true
}

func TestApplierAppliesAndPrunes(t *testing.T) {
	ctx := context.Background()
	if err := target.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "team-a"}}); err != nil {
		t.Fatal(err)
	}
	unmanaged := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "keep-me"}}
	if err := target.Create(ctx, unmanaged); err != nil {
		t.Fatal(err)
	}
	a := &agent.Applier{Client: target, FieldOwner: "k12r-agent"}

	first := agentapi.DesiredState{
		ClusterRoles: []rbacv1.ClusterRole{managedRole("k12r:reader")},
		RoleBindings: []rbacv1.RoleBinding{managedBinding("k12r:dev-edit", "team-a")},
	}
	res := a.Apply(ctx, first)
	if res.Applied != 2 || res.Deleted != 0 || len(res.Errors) != 0 {
		t.Fatalf("first apply: %+v", res)
	}
	var rb rbacv1.RoleBinding
	if !exists(t, &rb, "team-a", "k12r:dev-edit") || rb.Subjects[0].Name != "k12r:alice" {
		t.Fatalf("role binding not applied: %+v", rb)
	}

	second := agentapi.DesiredState{ClusterRoles: []rbacv1.ClusterRole{managedRole("k12r:reader")}}
	res = a.Apply(ctx, second)
	if res.Applied != 1 || res.Deleted != 1 || len(res.Errors) != 0 {
		t.Fatalf("second apply: %+v", res)
	}
	if exists(t, &rbacv1.RoleBinding{}, "team-a", "k12r:dev-edit") {
		t.Fatal("stale managed role binding was not pruned")
	}
	if !exists(t, &rbacv1.ClusterRole{}, "", "keep-me") {
		t.Fatal("unmanaged cluster role must never be deleted")
	}

	res = a.Apply(ctx, agentapi.DesiredState{})
	if res.Deleted != 1 || exists(t, &rbacv1.ClusterRole{}, "", "k12r:reader") {
		t.Fatalf("empty state must prune everything managed: %+v", res)
	}
}

func TestApplierReportsPerObjectErrors(t *testing.T) {
	ctx := context.Background()
	a := &agent.Applier{Client: target, FieldOwner: "k12r-agent"}
	unlabeled := managedRole("k12r:unlabeled")
	unlabeled.Labels = nil

	res := a.Apply(ctx, agentapi.DesiredState{
		ClusterRoles: []rbacv1.ClusterRole{unlabeled, managedRole("k12r:ok")},
		RoleBindings: []rbacv1.RoleBinding{managedBinding("k12r:x", "does-not-exist")},
	})
	if res.Applied != 1 || len(res.Errors) != 2 {
		t.Fatalf("unexpected result: %+v", res)
	}
	joined := strings.Join(res.Errors, "\n")
	if !strings.Contains(joined, "missing k12r.io/managed") || !strings.Contains(joined, "does-not-exist") {
		t.Fatalf("errors = %s", joined)
	}
	if exists(t, &rbacv1.ClusterRole{}, "", "k12r:unlabeled") {
		t.Fatal("unlabeled object must not be created")
	}
	_ = a.Apply(ctx, agentapi.DesiredState{}) // cleanup
}
