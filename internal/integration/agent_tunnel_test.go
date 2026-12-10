// Package integration exercises the manager, tunnel and agent together.
package integration

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/agent"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/fleet"
	"github.com/lbernardo/k12r/internal/pki"
	"github.com/lbernardo/k12r/internal/rbac"
	"github.com/lbernardo/k12r/internal/store"
	"github.com/lbernardo/k12r/internal/store/storetest"
	"github.com/lbernardo/k12r/internal/tunnel"
)

var (
	target  client.Client
	restCfg *rest.Config
	db      *store.Store
)

func TestMain(m *testing.M) {
	ctx := context.Background()
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := env.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, "start envtest:", err)
		os.Exit(1)
	}
	restCfg = cfg
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	target, err = client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		fmt.Fprintln(os.Stderr, "create client:", err)
		os.Exit(1)
	}
	var stopDB func()
	db, stopDB, err = storetest.Start(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "start postgres:", err)
		_ = env.Stop()
		os.Exit(1)
	}
	code := m.Run()
	stopDB()
	_ = env.Stop()
	os.Exit(code)
}

func eventually(t *testing.T, what string, check func() error) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	var err error
	for time.Now().Before(deadline) {
		if err = check(); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s: %v", what, err)
}

func TestAgentSyncsRBACThroughTunnel(t *testing.T) {
	ctx := t.Context()

	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	mgrClient := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(
			&v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "dev"}},
			&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "dev-agent-token", Namespace: "k12r-system"}, Data: map[string][]byte{"token": []byte("s3cret")}},
		).
		WithStatusSubresource(&v1alpha1.Cluster{}).
		Build()

	// Manager side.
	ca, err := pki.NewCA(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cert, err := ca.IssueServerCert([]string{"127.0.0.1"}, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	registry := tunnel.NewRegistry()
	fl := fleet.New(mgrClient, registry, fleet.Options{HeartbeatInterval: 200 * time.Millisecond, HeartbeatTimeout: 2 * time.Second})
	registry.SetHooks(fl.OnConnect, fl.OnDisconnect)
	go func() { _ = fl.Start(ctx) }()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &tunnel.Server{
		Listener: lis,
		TLS:      &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13},
		Auth:     fleet.SecretAuthenticator{Reader: mgrClient, Namespace: "k12r-system"},
		Registry: registry,
		Log:      logr.Discard(),
	}
	go func() { _ = srv.Start(ctx) }()

	// Agent side, against a real API server.
	err = target.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "team-a"}})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		t.Fatal(err)
	}
	handler := agent.NewHandler(&agent.Applier{Client: target, FieldOwner: "k12r-agent"}, func(context.Context) (agentapi.Info, error) {
		return agentapi.Info{KubernetesVersion: "v-envtest", AgentVersion: "test"}, nil
	})
	agentCtx, stopAgent := context.WithCancel(ctx)
	go func() {
		_ = tunnel.Serve(agentCtx, tunnel.ClientConfig{
			Address:    lis.Addr().String(),
			Cluster:    "dev",
			Token:      "s3cret",
			TLS:        &tls.Config{RootCAs: ca.CertPool(), MinVersion: tls.VersionTLS13},
			MinBackoff: 100 * time.Millisecond,
		}, handler, logr.Discard())
	}()

	clusterStatus := func() (v1alpha1.ClusterStatus, error) {
		var c v1alpha1.Cluster
		err := mgrClient.Get(ctx, types.NamespacedName{Name: "dev"}, &c)
		return c.Status, err
	}

	eventually(t, "cluster connected", func() error {
		st, err := clusterStatus()
		if err != nil {
			return err
		}
		if st.Phase != v1alpha1.ClusterPhaseConnected || st.AgentVersion != "test" {
			return fmt.Errorf("status %+v", st)
		}
		return nil
	})

	rb := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "k12r:dev-edit", Namespace: "team-a", Labels: map[string]string{rbac.ManagedLabel: "true"}},
		Subjects:   []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "k12r:alice"}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "edit"},
	}
	if err := fl.Publish(ctx, "dev", []client.Object{rb}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "role binding in target cluster", func() error {
		var got rbacv1.RoleBinding
		if err := target.Get(ctx, types.NamespacedName{Namespace: "team-a", Name: "k12r:dev-edit"}, &got); err != nil {
			return err
		}
		if len(got.Subjects) != 1 || got.Subjects[0].Name != "k12r:alice" {
			return fmt.Errorf("subjects %+v", got.Subjects)
		}
		return nil
	})
	eventually(t, "rbacSync status", func() error {
		st, err := clusterStatus()
		if err != nil {
			return err
		}
		if st.RBACSync.AppliedObjects != 1 || st.RBACSync.Error != "" {
			return fmt.Errorf("rbacSync %+v", st.RBACSync)
		}
		return nil
	})

	if err := fl.Publish(ctx, "dev", nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "role binding pruned", func() error {
		err := target.Get(ctx, types.NamespacedName{Namespace: "team-a", Name: "k12r:dev-edit"}, &rbacv1.RoleBinding{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("still present (err=%v)", err)
	})

	stopAgent()
	eventually(t, "cluster disconnected", func() error {
		st, err := clusterStatus()
		if err != nil {
			return err
		}
		if st.Phase != v1alpha1.ClusterPhaseDisconnected {
			return fmt.Errorf("phase %s", st.Phase)
		}
		return nil
	})
}
