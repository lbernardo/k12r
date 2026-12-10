package fleet

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/agent"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/rbac"
)

func newFakeClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).WithStatusSubresource(&v1alpha1.Cluster{}).Build()
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Advance(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }

type recordingApplier struct {
	mu    sync.Mutex
	calls int
	last  agentapi.DesiredState
}

func (a *recordingApplier) Apply(_ context.Context, s agentapi.DesiredState) agentapi.SyncResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	a.last = s
	return agentapi.SyncResult{Applied: s.Len()}
}

func (a *recordingApplier) Calls() int { a.mu.Lock(); defer a.mu.Unlock(); return a.calls }

// fakeSessions serves one fake agent per connected cluster.
type fakeSessions struct {
	mu      sync.Mutex
	clients map[string]*http.Client
	closed  []string
}

func (s *fakeSessions) connect(cluster string, srv *httptest.Server) {
	addr := srv.Listener.Addr().String()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clients[cluster] = &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	}}
}

func (s *fakeSessions) HTTPClient(cluster string) (*http.Client, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.clients[cluster]
	return c, ok
}

func (s *fakeSessions) Close(cluster string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.clients, cluster)
	s.closed = append(s.closed, cluster)
}

func (s *fakeSessions) Clusters() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for c := range s.clients {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

type harness struct {
	fleet    *Fleet
	client   client.Client
	sessions *fakeSessions
	applier  *recordingApplier
	infoFail *atomic.Bool
	clock    *clock
	agent    *httptest.Server
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		client:   newFakeClient(t, &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "dev"}}),
		sessions: &fakeSessions{clients: map[string]*http.Client{}},
		applier:  &recordingApplier{},
		infoFail: &atomic.Bool{},
		clock:    &clock{t: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)},
	}
	h.agent = httptest.NewServer(agent.NewHandler(h.applier, func(context.Context) (agentapi.Info, error) {
		if h.infoFail.Load() {
			return agentapi.Info{}, errors.New("unreachable")
		}
		return agentapi.Info{KubernetesVersion: "v1.36.0", AgentVersion: "test"}, nil
	}))
	t.Cleanup(h.agent.Close)
	h.fleet = New(h.client, h.sessions, Options{Now: h.clock.Now})
	return h
}

func (h *harness) status(t *testing.T) v1alpha1.ClusterStatus {
	t.Helper()
	var c v1alpha1.Cluster
	if err := h.client.Get(context.Background(), types.NamespacedName{Name: "dev"}, &c); err != nil {
		t.Fatal(err)
	}
	return c.Status
}

func desiredObjects() []client.Object {
	return []client.Object{&rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "k12r:dev-edit", Namespace: "team-a", Labels: map[string]string{rbac.ManagedLabel: "true"}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "edit"},
	}}
}

func TestPublishWhileConnectedSyncsAndRecordsStatus(t *testing.T) {
	h := newHarness(t)
	h.sessions.connect("dev", h.agent)

	if err := h.fleet.Publish(context.Background(), "dev", desiredObjects()); err != nil {
		t.Fatal(err)
	}
	if h.applier.Calls() != 1 || h.applier.last.Len() != 1 {
		t.Fatalf("agent received %d calls, last len %d", h.applier.Calls(), h.applier.last.Len())
	}
	st := h.status(t)
	if st.RBACSync.AppliedObjects != 1 || st.RBACSync.Error != "" || st.RBACSync.LastSyncTime == nil {
		t.Fatalf("rbacSync = %+v", st.RBACSync)
	}
}

func TestPublishWhileDisconnectedIsDeliveredOnConnect(t *testing.T) {
	h := newHarness(t)
	if err := h.fleet.Publish(context.Background(), "dev", desiredObjects()); err != nil {
		t.Fatal(err)
	}
	if h.applier.Calls() != 0 {
		t.Fatal("nothing should be sent without a tunnel")
	}

	h.sessions.connect("dev", h.agent)
	h.fleet.OnConnect("dev")

	st := h.status(t)
	if st.Phase != v1alpha1.ClusterPhaseConnected || st.KubernetesVersion != "v1.36.0" || st.AgentVersion != "test" || st.LastHeartbeat == nil {
		t.Fatalf("status after connect = %+v", st)
	}
	if h.applier.Calls() != 1 {
		t.Fatalf("stored state not delivered on connect (calls=%d)", h.applier.Calls())
	}
}

func TestOnDisconnectMarksClusterDisconnected(t *testing.T) {
	h := newHarness(t)
	h.sessions.connect("dev", h.agent)
	h.fleet.OnConnect("dev")
	h.sessions.Close("dev")
	h.fleet.OnDisconnect("dev")
	if st := h.status(t); st.Phase != v1alpha1.ClusterPhaseDisconnected {
		t.Fatalf("phase = %s", st.Phase)
	}
}

func TestOnDisconnectIgnoredWhenAlreadyReconnected(t *testing.T) {
	h := newHarness(t)
	h.sessions.connect("dev", h.agent)
	h.fleet.OnConnect("dev")
	h.fleet.OnDisconnect("dev") // stale event: a session is still registered
	if st := h.status(t); st.Phase != v1alpha1.ClusterPhaseConnected {
		t.Fatalf("phase = %s", st.Phase)
	}
}

func TestTickClosesSessionsWithStaleHeartbeat(t *testing.T) {
	h := newHarness(t)
	h.sessions.connect("dev", h.agent)
	h.fleet.OnConnect("dev")

	h.infoFail.Store(true)
	h.clock.Advance(30 * time.Second)
	h.fleet.tick(context.Background())
	if len(h.sessions.closed) != 0 {
		t.Fatal("closed before the heartbeat timeout")
	}

	h.clock.Advance(20 * time.Second)
	h.fleet.tick(context.Background())
	if !slices.Equal(h.sessions.closed, []string{"dev"}) {
		t.Fatalf("closed = %v", h.sessions.closed)
	}
}

func TestTickResyncsPeriodically(t *testing.T) {
	h := newHarness(t)
	h.sessions.connect("dev", h.agent)
	if err := h.fleet.Publish(context.Background(), "dev", desiredObjects()); err != nil {
		t.Fatal(err)
	}
	h.fleet.OnConnect("dev")
	calls := h.applier.Calls()

	h.clock.Advance(15 * time.Second)
	h.fleet.tick(context.Background())
	if h.applier.Calls() != calls {
		t.Fatal("resynced before ResyncInterval")
	}

	h.clock.Advance(time.Minute)
	h.fleet.tick(context.Background())
	if h.applier.Calls() != calls+1 {
		t.Fatalf("expected a periodic resync (calls %d -> %d)", calls, h.applier.Calls())
	}
	if st := h.status(t); !st.LastHeartbeat.Time.Equal(h.clock.Now()) {
		t.Fatalf("lastHeartbeat = %v, want %v", st.LastHeartbeat, h.clock.Now())
	}
}

func TestTickClosesTunnelOfDeletedCluster(t *testing.T) {
	h := newHarness(t)
	h.sessions.connect("dev", h.agent)
	h.fleet.OnConnect("dev")
	if err := h.client.Delete(context.Background(), &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "dev"}}); err != nil {
		t.Fatal(err)
	}
	h.fleet.tick(context.Background())
	if !slices.Equal(h.sessions.closed, []string{"dev"}) {
		t.Fatalf("closed = %v", h.sessions.closed)
	}
}
