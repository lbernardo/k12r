// Package agent implements the k12r agent that runs inside target clusters.
package agent

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/lbernardo/k12r/internal/agentapi"
)

const maxBodyBytes = 16 << 20

// RBACApplier applies a desired RBAC state to the local cluster.
type RBACApplier interface {
	Apply(ctx context.Context, state agentapi.DesiredState) agentapi.SyncResult
}

// InfoFunc reports the agent and cluster versions.
type InfoFunc func(ctx context.Context) (agentapi.Info, error)

// HandlerOption extends the agent's HTTP API.
type HandlerOption func(mux *http.ServeMux)

// WithKubeProxy serves the local API server under agentapi.KubePathPrefix.
func WithKubeProxy(h http.Handler) HandlerOption {
	return func(mux *http.ServeMux) { mux.Handle(agentapi.KubePathPrefix+"/", h) }
}

// NewHandler returns the HTTP API the manager calls over the tunnel.
func NewHandler(applier RBACApplier, info InfoFunc, opts ...HandlerOption) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+agentapi.InfoPath, func(w http.ResponseWriter, r *http.Request) {
		i, err := info(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, i)
	})
	mux.HandleFunc("PUT "+agentapi.RBACPath, func(w http.ResponseWriter, r *http.Request) {
		var state agentapi.DesiredState
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&state); err != nil {
			http.Error(w, "invalid desired state: "+err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, applier.Apply(r.Context(), state))
	})
	for _, opt := range opts {
		opt(mux)
	}
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
