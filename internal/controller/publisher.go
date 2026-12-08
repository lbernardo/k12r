package controller

import (
	"context"
	"slices"
	"sync"

	"sigs.k8s.io/controller-runtime/pkg/client"
)

// RBACPublisher delivers the complete desired set of managed RBAC objects for a
// cluster. Publishing an empty set means every managed object must be removed.
type RBACPublisher interface {
	Publish(ctx context.Context, cluster string, objs []client.Object) error
}

// MemoryPublisher keeps the last published state per cluster in memory.
type MemoryPublisher struct {
	mu    sync.RWMutex
	state map[string][]client.Object
}

func NewMemoryPublisher() *MemoryPublisher {
	return &MemoryPublisher{state: map[string][]client.Object{}}
}

func (p *MemoryPublisher) Publish(_ context.Context, cluster string, objs []client.Object) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state[cluster] = slices.Clone(objs)
	return nil
}

// Get returns a copy of the last state published for cluster.
func (p *MemoryPublisher) Get(cluster string) []client.Object {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return slices.Clone(p.state[cluster])
}
