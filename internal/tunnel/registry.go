package tunnel

import (
	"context"
	"net"
	"net/http"
	"slices"
	"sync"

	"github.com/hashicorp/yamux"
)

// Registry tracks the live tunnel session of each cluster.
type Registry struct {
	mu           sync.RWMutex
	sessions     map[string]*yamux.Session
	onConnect    func(cluster string)
	onDisconnect func(cluster string)
}

func NewRegistry() *Registry {
	return &Registry{sessions: map[string]*yamux.Session{}}
}

// SetHooks registers callbacks fired (in their own goroutine) when a cluster's
// tunnel comes up or goes down.
func (r *Registry) SetHooks(onConnect, onDisconnect func(cluster string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onConnect, r.onDisconnect = onConnect, onDisconnect
}

func (r *Registry) add(cluster string, s *yamux.Session) {
	r.mu.Lock()
	old := r.sessions[cluster]
	r.sessions[cluster] = s
	hook := r.onConnect
	r.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	if hook != nil {
		go hook(cluster)
	}
}

func (r *Registry) remove(cluster string, s *yamux.Session) {
	r.mu.Lock()
	current := r.sessions[cluster] == s
	if current {
		delete(r.sessions, cluster)
	}
	hook := r.onDisconnect
	r.mu.Unlock()
	if current && hook != nil {
		go hook(cluster)
	}
}

// Clusters returns the sorted names of connected clusters.
func (r *Registry) Clusters() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.sessions))
	for c := range r.sessions {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

// Close terminates a cluster's tunnel; the agent will reconnect.
func (r *Registry) Close(cluster string) {
	r.mu.RLock()
	s := r.sessions[cluster]
	r.mu.RUnlock()
	if s != nil {
		_ = s.Close()
	}
}

// Transport returns a RoundTripper whose connections are streams on the
// cluster's tunnel. The request host is ignored.
func (r *Registry) Transport(cluster string) (http.RoundTripper, bool) {
	r.mu.RLock()
	s, ok := r.sessions[cluster]
	r.mu.RUnlock()
	if !ok || s.IsClosed() {
		return nil, false
	}
	return &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return s.Open()
		},
		DisableKeepAlives: true,
	}, true
}

// HTTPClient returns a client that talks to the cluster's agent.
func (r *Registry) HTTPClient(cluster string) (*http.Client, bool) {
	rt, ok := r.Transport(cluster)
	if !ok {
		return nil, false
	}
	return &http.Client{Transport: rt}, true
}
