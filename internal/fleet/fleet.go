// Package fleet keeps every connected cluster in sync: it delivers the desired
// RBAC state to agents, tracks heartbeats and reflects both in Cluster status.
package fleet

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/agentapi"
)

const (
	DefaultHeartbeatInterval = 15 * time.Second
	DefaultHeartbeatTimeout  = 45 * time.Second
	DefaultResyncInterval    = time.Minute
	DefaultRequestTimeout    = 10 * time.Second
)

// Sessions is the view of live tunnels the Fleet needs (*tunnel.Registry).
type Sessions interface {
	HTTPClient(cluster string) (*http.Client, bool)
	Close(cluster string)
	Clusters() []string
}

// Options tunes the Fleet; zero values take the defaults.
type Options struct {
	HeartbeatInterval time.Duration
	HeartbeatTimeout  time.Duration
	ResyncInterval    time.Duration
	RequestTimeout    time.Duration
	Now               func() time.Time
	Log               logr.Logger
}

// Fleet implements controller.RBACPublisher on top of agent tunnels.
type Fleet struct {
	client   client.Client
	sessions Sessions
	opts     Options
	locks    sync.Map // cluster -> *sync.Mutex, serializes syncs per cluster

	mu       sync.Mutex
	desired  map[string]agentapi.DesiredState
	lastSeen map[string]time.Time
	lastSync map[string]time.Time
}

func New(c client.Client, s Sessions, o Options) *Fleet {
	if o.HeartbeatInterval <= 0 {
		o.HeartbeatInterval = DefaultHeartbeatInterval
	}
	if o.HeartbeatTimeout <= 0 {
		o.HeartbeatTimeout = DefaultHeartbeatTimeout
	}
	if o.ResyncInterval <= 0 {
		o.ResyncInterval = DefaultResyncInterval
	}
	if o.RequestTimeout <= 0 {
		o.RequestTimeout = DefaultRequestTimeout
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log.GetSink() == nil {
		o.Log = logr.Discard()
	}
	return &Fleet{
		client:   c,
		sessions: s,
		opts:     o,
		desired:  map[string]agentapi.DesiredState{},
		lastSeen: map[string]time.Time{},
		lastSync: map[string]time.Time{},
	}
}

// +kubebuilder:rbac:groups=k12r.io,resources=clusters,verbs=get;list;watch
// +kubebuilder:rbac:groups=k12r.io,resources=clusters/status,verbs=get;update;patch

// Publish records the desired state of a cluster and delivers it if connected.
func (f *Fleet) Publish(ctx context.Context, cluster string, objs []client.Object) error {
	state, err := agentapi.FromObjects(objs)
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.desired[cluster] = state
	f.mu.Unlock()
	return f.sync(ctx, cluster)
}

// OnConnect marks the cluster Connected and delivers its desired state.
func (f *Fleet) OnConnect(cluster string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*f.opts.RequestTimeout)
	defer cancel()
	now := f.opts.Now()
	f.mu.Lock()
	f.lastSeen[cluster] = now
	f.mu.Unlock()

	var info agentapi.Info
	var infoErr error
	if hc, ok := f.sessions.HTTPClient(cluster); ok {
		info, infoErr = agentapi.GetInfo(ctx, hc)
	}
	if infoErr != nil {
		f.opts.Log.Error(infoErr, "read agent info", "cluster", cluster)
	}
	err := f.patchStatus(ctx, cluster, func(st *v1alpha1.ClusterStatus) {
		st.Phase = v1alpha1.ClusterPhaseConnected
		st.LastHeartbeat = metaTime(now)
		if infoErr == nil {
			st.KubernetesVersion, st.AgentVersion = info.KubernetesVersion, info.AgentVersion
		}
	})
	if err != nil {
		f.opts.Log.Error(err, "mark cluster connected", "cluster", cluster)
	}
	if err := f.sync(ctx, cluster); err != nil {
		f.opts.Log.Error(err, "initial rbac sync", "cluster", cluster)
	}
}

// OnDisconnect marks the cluster Disconnected unless it already reconnected.
func (f *Fleet) OnDisconnect(cluster string) {
	if _, ok := f.sessions.HTTPClient(cluster); ok {
		return
	}
	f.mu.Lock()
	delete(f.lastSeen, cluster)
	delete(f.lastSync, cluster)
	f.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), f.opts.RequestTimeout)
	defer cancel()
	err := f.patchStatus(ctx, cluster, func(st *v1alpha1.ClusterStatus) {
		st.Phase = v1alpha1.ClusterPhaseDisconnected
	})
	if err != nil && !apierrors.IsNotFound(err) {
		f.opts.Log.Error(err, "mark cluster disconnected", "cluster", cluster)
	}
}

// NeedLeaderElection is false: heartbeats run where the tunnels live.
func (f *Fleet) NeedLeaderElection() bool { return false }

// Start runs the heartbeat / resync loop.
func (f *Fleet) Start(ctx context.Context) error {
	t := time.NewTicker(f.opts.HeartbeatInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			f.tick(ctx)
		}
	}
}

func (f *Fleet) tick(ctx context.Context) {
	now := f.opts.Now()
	for _, cluster := range f.sessions.Clusters() {
		hc, ok := f.sessions.HTTPClient(cluster)
		if !ok {
			continue
		}
		reqCtx, cancel := context.WithTimeout(ctx, f.opts.RequestTimeout)
		info, err := agentapi.GetInfo(reqCtx, hc)
		cancel()

		f.mu.Lock()
		if err == nil {
			f.lastSeen[cluster] = now
		}
		lastSeen, lastSync := f.lastSeen[cluster], f.lastSync[cluster]
		f.mu.Unlock()

		if err != nil {
			if now.Sub(lastSeen) > f.opts.HeartbeatTimeout {
				f.opts.Log.Info("heartbeat timeout, closing tunnel", "cluster", cluster, "error", err.Error())
				f.sessions.Close(cluster)
			}
			continue
		}
		perr := f.patchStatus(ctx, cluster, func(st *v1alpha1.ClusterStatus) {
			st.Phase = v1alpha1.ClusterPhaseConnected
			st.LastHeartbeat = metaTime(now)
			st.KubernetesVersion, st.AgentVersion = info.KubernetesVersion, info.AgentVersion
		})
		if apierrors.IsNotFound(perr) {
			f.opts.Log.Info("cluster deleted, closing tunnel", "cluster", cluster)
			f.sessions.Close(cluster)
			continue
		}
		if perr != nil {
			f.opts.Log.Error(perr, "record heartbeat", "cluster", cluster)
		}
		if now.Sub(lastSync) >= f.opts.ResyncInterval {
			if err := f.sync(ctx, cluster); err != nil {
				f.opts.Log.Error(err, "periodic rbac resync", "cluster", cluster)
			}
		}
	}
}

// sync delivers the latest desired state; one sync per cluster at a time so a
// stale state can never overwrite a newer one.
func (f *Fleet) sync(ctx context.Context, cluster string) error {
	l, _ := f.locks.LoadOrStore(cluster, &sync.Mutex{})
	lock := l.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	f.mu.Lock()
	state, ok := f.desired[cluster]
	f.mu.Unlock()
	if !ok {
		return nil
	}
	hc, ok := f.sessions.HTTPClient(cluster)
	if !ok {
		return nil // delivered by OnConnect
	}

	reqCtx, cancel := context.WithTimeout(ctx, f.opts.RequestTimeout)
	defer cancel()
	res, err := agentapi.PutRBAC(reqCtx, hc, state)
	now := f.opts.Now()
	f.mu.Lock()
	f.lastSync[cluster] = now
	f.mu.Unlock()

	result := v1alpha1.RBACSyncStatus{LastSyncTime: metaTime(now)}
	if err != nil {
		result.Error = err.Error()
	} else {
		result.AppliedObjects = int32(res.Applied) //nolint:gosec // bounded by the desired state size
		result.Error = strings.Join(res.Errors, "; ")
	}
	if perr := f.patchStatus(ctx, cluster, func(st *v1alpha1.ClusterStatus) { st.RBACSync = result }); perr != nil {
		f.opts.Log.Error(perr, "record rbac sync", "cluster", cluster)
	}
	if err != nil {
		return fmt.Errorf("sync rbac to cluster %s: %w", cluster, err)
	}
	return nil
}

func (f *Fleet) patchStatus(ctx context.Context, cluster string, mutate func(*v1alpha1.ClusterStatus)) error {
	var c v1alpha1.Cluster
	if err := f.client.Get(ctx, types.NamespacedName{Name: cluster}, &c); err != nil {
		return err
	}
	orig := c.DeepCopy()
	mutate(&c.Status)
	if equality.Semantic.DeepEqual(orig.Status, c.Status) {
		return nil
	}
	return f.client.Status().Patch(ctx, &c, client.MergeFrom(orig))
}

func metaTime(t time.Time) *metav1.Time {
	mt := metav1.NewTime(t)
	return &mt
}
