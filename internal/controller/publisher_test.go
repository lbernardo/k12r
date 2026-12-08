package controller

import (
	"context"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestMemoryPublisher(t *testing.T) {
	p := NewMemoryPublisher()
	if got := p.Get("dev"); len(got) != 0 {
		t.Fatalf("expected empty state, got %d objects", len(got))
	}
	objs := []client.Object{&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "k12r:x"}}}
	if err := p.Publish(context.Background(), "dev", objs); err != nil {
		t.Fatal(err)
	}
	objs[0] = nil // caller mutations must not leak into stored state
	got := p.Get("dev")
	if len(got) != 1 || got[0].GetName() != "k12r:x" {
		t.Fatalf("unexpected state: %+v", got)
	}
	if err := p.Publish(context.Background(), "dev", nil); err != nil {
		t.Fatal(err)
	}
	if got := p.Get("dev"); len(got) != 0 {
		t.Fatalf("expected state cleared, got %d", len(got))
	}
}
