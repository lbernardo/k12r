package integration

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlconfig "sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/agent"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/app"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/cli"
	"github.com/lbernardo/k12r/internal/controller"
	"github.com/lbernardo/k12r/internal/tunnel"
)

const ns = "k12r-system"

func waitUntil(t *testing.T, timeout time.Duration, what string, check func() error) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var err error
	for time.Now().Before(deadline) {
		if err = check(); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s: %v", what, err)
}

// upsert creates obj, or replaces the spec of an existing one, so the test can
// run repeatedly (-count=N) against the same API server.
func upsert(ctx context.Context, t *testing.T, c client.Client, obj client.Object) {
	t.Helper()
	err := c.Create(ctx, obj)
	if !apierrors.IsAlreadyExists(err) {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	existing := obj.DeepCopyObject().(client.Object)
	if err := c.Get(ctx, client.ObjectKeyFromObject(obj), existing); err != nil {
		t.Fatal(err)
	}
	obj.SetResourceVersion(existing.GetResourceVersion())
	if err := c.Update(ctx, obj); err != nil {
		t.Fatal(err)
	}
}

type stack struct {
	k8s    client.Client
	url    *url.URL
	caFile string
	tunnel string
	comps  *app.Components
}

// startManager runs the whole manager in-process on random ports.
func startManager(ctx context.Context, t *testing.T, opts ...func(*app.Options)) *stack {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	k8s, err := client.New(restCfg, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	if err := k8s.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil && !apierrors.IsAlreadyExists(err) {
		t.Fatal(err)
	}
	mgr, err := ctrl.NewManager(restCfg, ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
		Cache:                  controller.CacheOptions(ns),
		Controller:             ctrlconfig.Controller{SkipNameValidation: ptr.To(true)},
	})
	if err != nil {
		t.Fatal(err)
	}
	httpLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tunnelLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ext, _ := url.Parse("https://" + httpLis.Addr().String())
	o := app.Options{
		Namespace:       ns,
		TunnelListener:  tunnelLis,
		TunnelHostnames: []string{"127.0.0.1"},
		Listener:        httpLis,
		ExternalURL:     ext,
		ServerHostnames: []string{"127.0.0.1"},
		CertTTL:         time.Hour,
		SessionTTL:      time.Hour,
		AuditRetention:  24 * time.Hour,
		Log:             logr.Discard(),
	}
	for _, f := range opts {
		f(&o)
	}
	comps, err := app.Setup(ctx, mgr, k8s, db, o)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = mgr.Start(ctx) }()

	caFile := filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(caFile, comps.CA.CertPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return &stack{k8s: k8s, url: ext, caFile: caFile, tunnel: tunnelLis.Addr().String(), comps: comps}
}

// startAgent connects an agent for cluster whose kube proxy targets kubeCfg.
func (s *stack) startAgent(ctx context.Context, t *testing.T, cluster string, kubeCfg *rest.Config) {
	t.Helper()
	upsert(ctx, t, s.k8s, &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: cluster}})
	var token corev1.Secret
	waitUntil(t, 15*time.Second, "agent token for "+cluster, func() error {
		c := &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: cluster}}
		return s.k8s.Get(ctx, types.NamespacedName{Namespace: ns, Name: controller.AgentTokenSecretName(c)}, &token)
	})
	kubeProxy, err := agent.NewKubeProxy(kubeCfg)
	if err != nil {
		t.Fatal(err)
	}
	handler := agent.NewHandler(&agent.Applier{Client: target, FieldOwner: "k12r-agent"},
		func(context.Context) (agentapi.Info, error) {
			return agentapi.Info{KubernetesVersion: "v-envtest", AgentVersion: "test"}, nil
		}, agent.WithKubeProxy(kubeProxy))
	go func() {
		_ = tunnel.Serve(ctx, tunnel.ClientConfig{
			Address: s.tunnel, Cluster: cluster, Token: string(token.Data["token"]),
			TLS:        &tls.Config{RootCAs: s.comps.CA.CertPool(), MinVersion: tls.VersionTLS13},
			MinBackoff: 100 * time.Millisecond,
		}, handler, logr.Discard())
	}()
	waitUntil(t, 15*time.Second, cluster+" connected", func() error {
		var c v1alpha1.Cluster
		if err := s.k8s.Get(ctx, types.NamespacedName{Name: cluster}, &c); err != nil {
			return err
		}
		if c.Status.Phase != v1alpha1.ClusterPhaseConnected {
			return fmt.Errorf("phase %q", c.Status.Phase)
		}
		return nil
	})
}

// login signs in like the web console would, and runs the CLI flow.
func (s *stack) login(ctx context.Context, t *testing.T, username, password string) cli.Paths {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{
		Jar:       jar,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: s.comps.CA.CertPool(), MinVersion: tls.VersionTLS12}},
	}
	open := func(loginURL string) error {
		go func() {
			// /cli/login → 303 /login?next=… (no session yet): the console's sign-in page.
			resp, err := browser.Get(loginURL)
			if err != nil {
				t.Errorf("open login page: %v", err)
				return
			}
			resp.Body.Close()
			next, err := url.Parse(resp.Request.URL.Query().Get("next"))
			if err != nil || next.Path != "/cli/login" {
				t.Errorf("login page next = %q", resp.Request.URL.Query().Get("next"))
				return
			}
			// The console signs in with JSON…
			body, _ := json.Marshal(apitypes.LoginRequest{Username: username, Password: password})
			req, _ := http.NewRequest(http.MethodPost, s.url.JoinPath("api/v1/auth/login").String(), bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, err = browser.Do(req)
			if err != nil || resp.StatusCode != http.StatusOK {
				t.Errorf("sign in: %v %v", err, resp)
				return
			}
			resp.Body.Close()
			// …and opens next: /cli/login → 303 http://127.0.0.1:<port>/callback.
			resp, err = browser.Get(s.url.ResolveReference(next).String())
			if err != nil {
				t.Errorf("finish CLI login: %v", err)
				return
			}
			resp.Body.Close()
		}()
		return nil
	}
	paths := cli.Paths{Dir: t.TempDir()}
	if _, err := cli.Login(ctx, cli.LoginOptions{
		Server: s.url.String(), CAFile: s.caFile, Paths: paths, OpenBrowser: open,
		Out: &strings.Builder{}, Timeout: 20 * time.Second,
	}); err != nil {
		t.Fatalf("login as %s: %v", username, err)
	}
	return paths
}

func kubeClient(t *testing.T, kubeconfig string) *kubernetes.Clientset {
	t.Helper()
	cfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// echoUpgrades accepts any upgrade and echoes bytes back, standing in for a
// kubelet exec stream.
func echoUpgrades(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !agentapi.IsUpgrade(r.Header) {
			http.Error(w, "upgrade required", http.StatusUpgradeRequired)
			return
		}
		conn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: k12r-echo\r\n\r\n")
		_ = brw.Flush()
		line, err := brw.ReadString('\n')
		if err == nil {
			_, _ = conn.Write([]byte(line))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func countAudit(ctx context.Context, t *testing.T, where string, args ...any) int {
	t.Helper()
	var n int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE "+where, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestUserAccessThroughProxy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := startManager(ctx, t)
	s.startAgent(ctx, t, "dev", restCfg)
	s.startAgent(ctx, t, "echo", &rest.Config{Host: echoUpgrades(t).URL})
	upsert(ctx, t, s.k8s, &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "prod"}})

	for _, n := range []string{"team-a", "team-b"} {
		if err := target.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: n}}); err != nil && !apierrors.IsAlreadyExists(err) {
			t.Fatal(err)
		}
	}
	upsert(ctx, t, s.k8s, &v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: "pods-read"},
		Spec: v1alpha1.RolePermissionSpec{
			Clusters:   v1alpha1.ClusterSelection{Names: []string{"dev", "echo"}},
			Namespaces: []string{"team-a"},
			Rules:      []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods", "pods/exec"}, Verbs: []string{"get", "list", "watch", "create"}}},
		},
	})
	upsert(ctx, t, s.k8s, &v1alpha1.Group{
		ObjectMeta: metav1.ObjectMeta{Name: "devs"},
		Spec:       v1alpha1.GroupSpec{Members: []string{"alice"}, RolePermissions: []string{"pods-read"}},
	})
	alice := &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: "alice"},
		Spec:       v1alpha1.UserSpec{Email: "alice@example.com", AuthProvider: v1alpha1.AuthProviderLocal},
	}
	upsert(ctx, t, s.k8s, alice)

	// The admin bootstrapped by the manager sets alice's password via the CLI API.
	var initial corev1.Secret
	if err := s.k8s.Get(ctx, types.NamespacedName{Namespace: ns, Name: auth.InitialAdminSecret}, &initial); err != nil {
		t.Fatal(err)
	}
	adminPaths := s.login(ctx, t, string(initial.Data["username"]), string(initial.Data["password"]))
	adminAPI, _, err := cli.NewAPI(adminPaths)
	if err != nil {
		t.Fatal(err)
	}
	if err := adminAPI.SetPassword(ctx, "alice", apitypes.PasswordChange{Password: "alice-passw0rd!"}); err != nil {
		t.Fatal(err)
	}

	alicePaths := s.login(ctx, t, "alice", "alice-passw0rd!")
	aliceAPI, aliceCfg, err := cli.NewAPI(alicePaths)
	if err != nil {
		t.Fatal(err)
	}
	var dev apitypes.Cluster
	waitUntil(t, 15*time.Second, "alice sees dev and echo, not prod", func() error {
		items, err := aliceAPI.Clusters(ctx)
		if err != nil {
			return err
		}
		var names []string
		for _, c := range items {
			names = append(names, c.Name)
			if c.Name == "dev" {
				dev = c
			}
		}
		if strings.Join(names, ",") != "dev,echo" {
			return fmt.Errorf("clusters = %v", names)
		}
		return nil
	})
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	if _, err := cli.UseCluster(kubeconfig, alicePaths, aliceCfg, dev); err != nil {
		t.Fatal(err)
	}
	cs := kubeClient(t, kubeconfig)

	// Allowed: list pods in team-a (after the agent applied the RoleBinding).
	waitUntil(t, 90*time.Second, "alice can list pods in team-a", func() error {
		_, err := cs.CoreV1().Pods("team-a").List(ctx, metav1.ListOptions{})
		return err
	})
	// Denied by the target API server: a namespace without a binding.
	if _, err := cs.CoreV1().Pods("team-b").List(ctx, metav1.ListOptions{}); !apierrors.IsForbidden(err) {
		t.Fatalf("team-b: want Forbidden, got %v", err)
	}

	// Watch streams through the proxy and the tunnel.
	w, err := cs.CoreV1().Pods("team-a").Watch(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	podName := fmt.Sprintf("p-%d", time.Now().UnixNano())
	if err := target.Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: podName, Namespace: "team-a"},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "busybox"}}},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-w.ResultChan():
		if ev.Type != watch.Added {
			t.Fatalf("watch event %v", ev.Type)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no watch event")
	}
	w.Stop()

	// Denied by k12r itself: a cluster alice has no permission on.
	prodCfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	prodCfg.Host = s.url.JoinPath("k8s", "prod").String()
	prod, err := kubernetes.NewForConfig(prodCfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prod.CoreV1().Pods("team-a").List(ctx, metav1.ListOptions{}); !apierrors.IsForbidden(err) {
		t.Fatalf("prod: want Forbidden from k12r, got %v", err)
	}

	// exec-style upgrade through the echo cluster.
	cert, err := tls.LoadX509KeyPair(alicePaths.Cert(), alicePaths.Key())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := tls.Dial("tcp", s.url.Host, &tls.Config{
		RootCAs: s.comps.CA.CertPool(), Certificates: []tls.Certificate{cert},
		NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12,
	})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(conn, "GET /k8s/echo/api/v1/namespaces/team-a/pods/p/exec?container=c&command=sh HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: k12r-echo\r\n\r\n", s.url.Host)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade: %v %v", resp, err)
	}
	fmt.Fprint(conn, "hello\n")
	if line, err := br.ReadString('\n'); err != nil || line != "hello\n" {
		t.Fatalf("echo = %q, %v", line, err)
	}
	conn.Close()

	// Audit trail.
	waitUntil(t, 15*time.Second, "audit events", func() error {
		checks := []struct {
			where string
			args  []any
		}{
			{"type = 'auth.login' AND username = $1", []any{"alice"}},
			{"type = 'auth.certificate_issued' AND username = $1", []any{"alice"}},
			{"type = 'auth.password_changed' AND username = $1", []any{"admin"}},
			{"type = 'kube.request' AND username = $1 AND cluster = 'dev' AND verb = 'list' AND namespace = 'team-a' AND status_code = 200", []any{"alice"}},
			{"type = 'kube.request' AND username = $1 AND cluster = 'dev' AND namespace = 'team-b' AND status_code = 403", []any{"alice"}},
			{"type = 'kube.request' AND username = $1 AND cluster = 'prod' AND status_code = 403", []any{"alice"}},
			{"type = 'kube.watch.close' AND username = $1 AND cluster = 'dev'", []any{"alice"}},
			{"type = 'kube.session.start' AND username = $1 AND cluster = 'echo' AND details->'command' ? 'sh'", []any{"alice"}},
			{"type = 'kube.session.end' AND username = $1 AND cluster = 'echo'", []any{"alice"}},
		}
		for _, c := range checks {
			if countAudit(ctx, t, c.where, c.args...) == 0 {
				return fmt.Errorf("no audit event where %s", c.where)
			}
		}
		return nil
	})

	// Disabling alice cuts her off at k12r, without waiting for RBAC cleanup.
	var current v1alpha1.User
	if err := s.k8s.Get(ctx, types.NamespacedName{Name: "alice"}, &current); err != nil {
		t.Fatal(err)
	}
	current.Spec.Disabled = true
	if err := s.k8s.Update(ctx, &current); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 15*time.Second, "disabled alice is refused", func() error {
		_, err := cs.CoreV1().Pods("team-a").List(ctx, metav1.ListOptions{})
		var status apierrors.APIStatus
		if errors.As(err, &status) && status.Status().Code == http.StatusForbidden && strings.Contains(status.Status().Message, "disabled") {
			return nil
		}
		return fmt.Errorf("got %v", err)
	})
	waitUntil(t, 15*time.Second, "audit of the disabled user's refusal", func() error {
		if countAudit(ctx, t, "type = 'kube.request' AND username = $1 AND status_code = 403 AND details->>'reason' = 'user_disabled'", "alice") == 0 {
			return errors.New("no user_disabled audit event")
		}
		return nil
	})
}
