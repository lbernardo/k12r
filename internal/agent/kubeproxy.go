package agent

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"strings"

	"k8s.io/client-go/rest"

	"github.com/k12r/k12r/internal/agentapi"
)

// NewKubeProxy forwards /kube/<path> to the local API server with the agent's
// credentials. Impersonate-* headers set by the manager pass through: the
// agent's ServiceAccount may impersonate users and groups.
func NewKubeProxy(cfg *rest.Config) (http.Handler, error) {
	target, _, err := rest.DefaultServerUrlFor(cfg)
	if err != nil {
		return nil, fmt.Errorf("API server URL: %w", err)
	}
	normal, err := rest.TransportFor(cfg)
	if err != nil {
		return nil, fmt.Errorf("API server transport: %w", err)
	}
	// HTTP/2 cannot carry protocol upgrades: exec, attach and port-forward go
	// through an HTTP/1.1-only transport.
	h1 := rest.CopyConfig(cfg)
	h1.TLSClientConfig.NextProtos = []string{"http/1.1"}
	upgrade, err := rest.TransportFor(h1)
	if err != nil {
		return nil, fmt.Errorf("API server upgrade transport: %w", err)
	}
	base := strings.TrimSuffix(target.Path, "/")
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = target.Scheme
			pr.Out.URL.Host = target.Host
			pr.Out.URL.Path = base + strings.TrimPrefix(pr.In.URL.Path, agentapi.KubePathPrefix)
			pr.Out.URL.RawPath = ""
			pr.Out.Host = target.Host
			pr.Out.Header.Del("Authorization")
		},
		Transport:     upgradeAware{normal: normal, upgrade: upgrade},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, "k12r agent could not reach the API server: "+err.Error(), http.StatusBadGateway)
		},
	}, nil
}

type upgradeAware struct{ normal, upgrade http.RoundTripper }

func (t upgradeAware) RoundTrip(r *http.Request) (*http.Response, error) {
	if agentapi.IsUpgrade(r.Header) {
		return t.upgrade.RoundTrip(r)
	}
	return t.normal.RoundTrip(r)
}
