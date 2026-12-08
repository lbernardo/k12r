package agentapi

import (
	"net/http"
	"strings"
)

// KubePathPrefix is where the agent exposes its local API server over the tunnel.
const KubePathPrefix = "/kube"

// IsUpgrade reports whether a request asks for a protocol upgrade (exec,
// attach, port-forward over WebSocket or SPDY).
func IsUpgrade(h http.Header) bool {
	if h.Get("Upgrade") == "" {
		return false
	}
	for _, v := range h.Values("Connection") {
		for token := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return false
}
