package proxy

import "strings"

// consoleMessages is what the browser is told for each refusal reason.
var consoleMessages = map[string]string{
	"secrets_hidden": "the console does not show Secrets; use kubectl for them",
	"proxy_denied":   "the console does not open proxy connections to pods, services or nodes",
	"upgrade_denied": "the console only opens terminals (pods/exec)",
	"path_denied":    "the console only reads the Kubernetes API (/api, /apis, /version)",
}

// consoleRefusal applies the console policy to a request and returns the
// reason it is refused, or "" when it may go through. The cluster's RBAC still
// decides what the user may do; this only narrows what a browser may ask for.
func consoleRefusal(info RequestInfo, upgrade bool, rest string) string {
	// The legacy form /api/v1/watch/namespaces/a/secrets is still served by
	// kube-apiserver, and ParseRequestInfo reads "watch" as the resource.
	if info.IsResourceRequest && info.Resource == "watch" {
		info = ParseRequestInfo("GET", stripWatchSegment(rest), nil)
	}
	switch {
	case info.IsResourceRequest && info.Resource == "secrets":
		return "secrets_hidden"
	case info.IsResourceRequest && (info.Subresource == "proxy" || strings.HasPrefix(info.Subresource, "proxy/")):
		return "proxy_denied"
	case upgrade && !(info.IsResourceRequest && info.Resource == "pods" && info.Subresource == "exec"):
		return "upgrade_denied"
	case !info.IsResourceRequest && !isDiscoveryPath(rest):
		return "path_denied"
	}
	return ""
}

// stripWatchSegment removes the "watch" segment that follows the version of a
// legacy watch path: /api/v1/watch/... or /apis/<group>/<version>/watch/...
func stripWatchSegment(rest string) string {
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	i := 2
	if len(parts) > 0 && parts[0] == "apis" {
		i = 3
	}
	if len(parts) > i && parts[i] == "watch" {
		parts = append(parts[:i:i], parts[i+1:]...)
	}
	return "/" + strings.Join(parts, "/")
}

// isDiscoveryPath: the API groups, versions and /version the console reads.
func isDiscoveryPath(rest string) bool {
	p := strings.TrimSuffix(rest, "/")
	return p == "/version" || p == "/api" || p == "/apis" || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/apis/")
}
