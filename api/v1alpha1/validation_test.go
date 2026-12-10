package v1alpha1_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

var k8sClient client.Client

func TestMain(m *testing.M) {
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := env.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, "start envtest:", err)
		os.Exit(1)
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		fmt.Fprintln(os.Stderr, "add scheme:", err)
		os.Exit(1)
	}
	k8sClient, err = client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		fmt.Fprintln(os.Stderr, "create client:", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = env.Stop()
	os.Exit(code)
}

func expectCreate(t *testing.T, obj client.Object, wantErr string) {
	t.Helper()
	err := k8sClient.Create(context.Background(), obj)
	if wantErr == "" {
		if err != nil {
			t.Fatalf("expected success, got %v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("expected error containing %q, got %v", wantErr, err)
	}
}

func TestRolePermissionValidation(t *testing.T) {
	podRule := []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}}}
	byName := v1alpha1.ClusterSelection{Names: []string{"dev"}}
	cases := []struct {
		name    string
		spec    v1alpha1.RolePermissionSpec
		wantErr string
	}{
		{"clusterRoleRef only", v1alpha1.RolePermissionSpec{Clusters: byName, Namespaces: []string{"*"}, ClusterRoleRef: "view"}, ""},
		{"rules only", v1alpha1.RolePermissionSpec{Clusters: byName, Namespaces: []string{"a"}, Rules: podRule}, ""},
		{"both", v1alpha1.RolePermissionSpec{Clusters: byName, Namespaces: []string{"a"}, ClusterRoleRef: "view", Rules: podRule}, "exactly one of clusterRoleRef or rules"},
		{"neither", v1alpha1.RolePermissionSpec{Clusters: byName, Namespaces: []string{"a"}}, "exactly one of clusterRoleRef or rules"},
		{"no namespaces", v1alpha1.RolePermissionSpec{Clusters: byName, ClusterRoleRef: "view"}, "namespaces"},
		{"no cluster selection", v1alpha1.RolePermissionSpec{Namespaces: []string{"a"}, ClusterRoleRef: "view"}, "clusters must set names or selector"},
		{"requestable without max", v1alpha1.RolePermissionSpec{Clusters: byName, Namespaces: []string{"a"}, ClusterRoleRef: "view", Requestable: true}, "maxRequestDuration is required"},
		{"requestable with max", v1alpha1.RolePermissionSpec{Clusters: byName, Namespaces: []string{"a"}, ClusterRoleRef: "view", Requestable: true, MaxRequestDuration: &metav1.Duration{Duration: time.Hour}}, ""},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rp := &v1alpha1.RolePermission{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("rp-%d", i)}, Spec: tc.spec}
			expectCreate(t, rp, tc.wantErr)
		})
	}
}

func TestUserValidation(t *testing.T) {
	expectCreate(t, &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "u-ok"}, Spec: v1alpha1.UserSpec{Email: "a@b.c", Roles: []v1alpha1.PlatformRole{v1alpha1.RoleAdmin}}}, "")
	expectCreate(t, &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "u-bad-role"}, Spec: v1alpha1.UserSpec{Email: "a@b.c", Roles: []v1alpha1.PlatformRole{"root"}}}, "Unsupported value")
	expectCreate(t, &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "u-bad-provider"}, Spec: v1alpha1.UserSpec{Email: "a@b.c", AuthProvider: "ldap"}}, "Unsupported value")
	expectCreate(t, &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "u-no-email"}}, "email")
}

func TestAccessRequestSpecIsImmutable(t *testing.T) {
	ctx := context.Background()
	ar := &v1alpha1.AccessRequest{
		ObjectMeta: metav1.ObjectMeta{Name: "ar-immutable"},
		Spec:       v1alpha1.AccessRequestSpec{User: "alice", RolePermission: "prod-view", Duration: metav1.Duration{Duration: time.Hour}, Reason: "INC-1"},
	}
	expectCreate(t, ar, "")
	ar.Spec.Reason = "changed"
	err := k8sClient.Update(ctx, ar)
	if err == nil || !strings.Contains(err.Error(), "spec is immutable") {
		t.Fatalf("expected immutability error, got %v", err)
	}
}
