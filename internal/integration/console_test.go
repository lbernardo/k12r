package integration

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
)

// TestConsoleKubeAccess reads a cluster the way the web console does: with the
// browser session, through /api/v1/clusters/<cluster>/kube/….
func TestConsoleKubeAccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := startManager(ctx, t)

	sfx := strconv.FormatInt(time.Now().UnixNano()%1_000_000_000, 36)
	cluster, rp, alice := "console-dev-"+sfx, "console-view-"+sfx, "console-alice-"+sfx
	s.startAgent(ctx, t, cluster, restCfg)

	upsert(ctx, t, s.k8s, &v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: rp},
		Spec: v1alpha1.RolePermissionSpec{
			Clusters:   v1alpha1.ClusterSelection{Names: []string{cluster}},
			Namespaces: []string{"default"},
			// Not clusterRoleRef: "view": envtest runs no controller-manager, so
			// the aggregated built-in roles are empty. Secrets are granted on
			// purpose: the console must hide them regardless of RBAC.
			Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods", "secrets"}, Verbs: []string{"get", "list"}}},
		},
	})
	user := &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: alice},
		Spec: v1alpha1.UserSpec{
			Email: alice + "@acme.com", AuthProvider: v1alpha1.AuthProviderLocal,
			RolePermissions: []string{rp},
		},
	}
	upsert(ctx, t, s.k8s, user)
	creds := &auth.Credentials{Client: s.k8s, Namespace: ns}
	if err := creds.SetPassword(ctx, user, "alice password 123"); err != nil {
		t.Fatal(err)
	}

	w := s.web(t)
	w.signIn(alice, "alice password 123")
	base := "/api/v1/clusters/" + cluster + "/kube"

	var pods struct {
		Kind string `json:"kind"`
	}
	waitUntil(t, 90*time.Second, "alice can list pods in default through the console", func() error {
		if st := w.call("GET", base+"/api/v1/namespaces/default/pods", nil, &pods); st != http.StatusOK {
			return fmt.Errorf("status %d", st)
		}
		return nil
	})
	if pods.Kind != "PodList" {
		t.Fatalf("kind = %q", pods.Kind)
	}

	if st := w.call("GET", base+"/api/v1/namespaces/default/secrets", nil, nil); st != http.StatusForbidden {
		t.Fatalf("secrets: %d", st)
	}
	// Her RBAC is limited to default: this 403 comes from the target API server.
	if st := w.call("GET", base+"/api/v1/namespaces/kube-system/pods", nil, nil); st != http.StatusForbidden {
		t.Fatalf("kube-system: %d", st)
	}

	waitUntil(t, 15*time.Second, "console audit events", func() error {
		for _, c := range []string{
			"type = 'kube.request' AND username = $1 AND cluster = $2 AND status_code = 200 AND details->>'via' = 'console'",
			"type = 'kube.request' AND username = $1 AND cluster = $2 AND status_code = 403 AND details->>'reason' = 'secrets_hidden'",
			"type = 'kube.request' AND username = $1 AND cluster = $2 AND namespace = 'kube-system' AND status_code = 403 AND details->>'via' = 'console'",
		} {
			if countAudit(ctx, t, c, alice, cluster) == 0 {
				return fmt.Errorf("no audit event where %s", c)
			}
		}
		return nil
	})
}
