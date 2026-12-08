// Package proxy implements the kube proxy: /k8s/<cluster>/... requests are
// authenticated, checked against the user's effective permissions, audited and
// forwarded through the cluster's tunnel with impersonation headers.
package proxy

import (
	"net/http"
	"net/url"
	"strings"
)

// RequestInfo describes a Kubernetes API request for auditing.
type RequestInfo struct {
	IsResourceRequest bool
	Verb              string
	APIGroup          string
	APIVersion        string
	Namespace         string
	Resource          string
	Subresource       string
	Name              string
}

// ParseRequestInfo extracts the Kubernetes verb and target from a path relative
// to the API server root, such as /api/v1/namespaces/a/pods/b/log.
func ParseRequestInfo(method, path string, query url.Values) RequestInfo {
	info := RequestInfo{Verb: strings.ToLower(method)}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	var rest []string
	switch {
	case len(parts) >= 3 && parts[0] == "api":
		info.APIVersion = parts[1]
		rest = parts[2:]
	case len(parts) >= 4 && parts[0] == "apis":
		info.APIGroup, info.APIVersion = parts[1], parts[2]
		rest = parts[3:]
	default:
		return info // discovery, /version, /healthz, ...
	}
	info.IsResourceRequest = true

	if rest[0] == "namespaces" && len(rest) > 1 {
		info.Namespace = rest[1]
		if len(rest) > 2 {
			rest = rest[2:]
		} else {
			rest = []string{"namespaces", rest[1]} // the Namespace object itself
		}
	}
	info.Resource = rest[0]
	if len(rest) > 1 {
		info.Name = rest[1]
	}
	if len(rest) > 2 {
		info.Subresource = strings.Join(rest[2:], "/")
	}

	switch method {
	case http.MethodGet, http.MethodHead:
		switch {
		case query.Get("watch") == "true" || query.Get("watch") == "1":
			info.Verb = "watch"
		case info.Name == "":
			info.Verb = "list"
		default:
			info.Verb = "get"
		}
	case http.MethodPost:
		info.Verb = "create"
	case http.MethodPut:
		info.Verb = "update"
	case http.MethodPatch:
		info.Verb = "patch"
	case http.MethodDelete:
		if info.Name == "" {
			info.Verb = "deletecollection"
		} else {
			info.Verb = "delete"
		}
	}
	return info
}
