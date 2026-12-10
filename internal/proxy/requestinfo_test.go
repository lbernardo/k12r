package proxy_test

import (
	"net/url"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/lbernardo/k12r/internal/proxy"
)

func TestParseRequestInfo(t *testing.T) {
	type ri = proxy.RequestInfo
	tests := []struct {
		method, path, query string
		want                ri
	}{
		{"GET", "/api/v1/namespaces/team-a/pods", "", ri{IsResourceRequest: true, Verb: "list", APIVersion: "v1", Namespace: "team-a", Resource: "pods"}},
		{"GET", "/api/v1/namespaces/team-a/pods", "watch=true", ri{IsResourceRequest: true, Verb: "watch", APIVersion: "v1", Namespace: "team-a", Resource: "pods"}},
		{"GET", "/api/v1/namespaces/team-a/pods/web-0", "", ri{IsResourceRequest: true, Verb: "get", APIVersion: "v1", Namespace: "team-a", Resource: "pods", Name: "web-0"}},
		{"GET", "/api/v1/namespaces/team-a/pods/web-0/log", "follow=true", ri{IsResourceRequest: true, Verb: "get", APIVersion: "v1", Namespace: "team-a", Resource: "pods", Name: "web-0", Subresource: "log"}},
		{"POST", "/api/v1/namespaces/team-a/pods/web-0/exec", "command=sh", ri{IsResourceRequest: true, Verb: "create", APIVersion: "v1", Namespace: "team-a", Resource: "pods", Name: "web-0", Subresource: "exec"}},
		{"GET", "/apis/apps/v1/namespaces/team-a/deployments", "", ri{IsResourceRequest: true, Verb: "list", APIGroup: "apps", APIVersion: "v1", Namespace: "team-a", Resource: "deployments"}},
		{"DELETE", "/apis/apps/v1/namespaces/team-a/deployments", "", ri{IsResourceRequest: true, Verb: "deletecollection", APIGroup: "apps", APIVersion: "v1", Namespace: "team-a", Resource: "deployments"}},
		{"DELETE", "/apis/apps/v1/namespaces/team-a/deployments/web", "", ri{IsResourceRequest: true, Verb: "delete", APIGroup: "apps", APIVersion: "v1", Namespace: "team-a", Resource: "deployments", Name: "web"}},
		{"PATCH", "/apis/apps/v1/namespaces/team-a/deployments/web/scale", "", ri{IsResourceRequest: true, Verb: "patch", APIGroup: "apps", APIVersion: "v1", Namespace: "team-a", Resource: "deployments", Name: "web", Subresource: "scale"}},
		{"GET", "/api/v1/namespaces", "", ri{IsResourceRequest: true, Verb: "list", APIVersion: "v1", Resource: "namespaces"}},
		{"GET", "/api/v1/namespaces/team-a", "", ri{IsResourceRequest: true, Verb: "get", APIVersion: "v1", Namespace: "team-a", Resource: "namespaces", Name: "team-a"}},
		{"PUT", "/api/v1/nodes/n1", "", ri{IsResourceRequest: true, Verb: "update", APIVersion: "v1", Resource: "nodes", Name: "n1"}},
		{"POST", "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", "", ri{IsResourceRequest: true, Verb: "create", APIGroup: "authorization.k8s.io", APIVersion: "v1", Resource: "selfsubjectaccessreviews"}},
		{"GET", "/version", "", ri{Verb: "get"}},
		{"GET", "/apis", "", ri{Verb: "get"}},
		{"GET", "/api/v1", "", ri{Verb: "get"}},
		{"GET", "/apis/apps/v1", "", ri{Verb: "get"}},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path+"?"+tt.query, func(t *testing.T) {
			q, err := url.ParseQuery(tt.query)
			if err != nil {
				t.Fatal(err)
			}
			got := proxy.ParseRequestInfo(tt.method, tt.path, q)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Fatalf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
