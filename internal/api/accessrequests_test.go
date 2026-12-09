package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/k12r/k12r/api/v1alpha1"
	"github.com/k12r/k12r/internal/apitypes"
	"github.com/k12r/k12r/internal/audit"
)

// newRequestEnv adds what access requests need to the default objects:
// prod-view (requestable, max 4h, approved by bob and the group "leads"),
// locked (not requestable, nobody but admins reviews) and erin, a member of leads.
func newRequestEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	ctx := context.Background()
	create := func(o client.Object) {
		t.Helper()
		if err := e.client.Create(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	base := v1alpha1.RolePermissionSpec{
		Clusters: v1alpha1.ClusterSelection{Names: []string{"dev"}}, Namespaces: []string{"default"}, ClusterRoleRef: "view",
	}
	pv := base
	pv.Description = "Read-only access"
	pv.Requestable = true
	pv.MaxRequestDuration = &metav1.Duration{Duration: 4 * time.Hour}
	pv.Approvers = v1alpha1.Approvers{Users: []string{"bob"}, Groups: []string{"leads"}}
	create(&v1alpha1.RolePermission{ObjectMeta: metav1.ObjectMeta{Name: "prod-view"}, Spec: pv})
	create(&v1alpha1.RolePermission{ObjectMeta: metav1.ObjectMeta{Name: "locked"}, Spec: base})
	erin := user("erin")
	create(erin)
	erin.Status.Groups = []string{"leads"}
	if err := e.client.Status().Update(ctx, erin); err != nil {
		t.Fatal(err)
	}
	return e
}

// seedRequest stores a request in the given state; mutate adjusts it before
// the status is written.
func (e *env) seedRequest(name, user, rp string, state v1alpha1.AccessRequestState, mutate ...func(*v1alpha1.AccessRequest)) {
	e.t.Helper()
	ctx := context.Background()
	ar := &v1alpha1.AccessRequest{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: v1alpha1.AccessRequestSpec{
			User: user, RolePermission: rp, Duration: metav1.Duration{Duration: 2 * time.Hour}, Reason: "INC-1",
		},
	}
	if err := e.client.Create(ctx, ar); err != nil {
		e.t.Fatal(err)
	}
	ar.Status.State = state
	for _, m := range mutate {
		m(ar)
	}
	if err := e.client.Status().Update(ctx, ar); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) request(name string) v1alpha1.AccessRequest {
	e.t.Helper()
	var ar v1alpha1.AccessRequest
	if err := e.client.Get(context.Background(), types.NamespacedName{Name: name}, &ar); err != nil {
		e.t.Fatal(err)
	}
	return ar
}

func requestNames(items []apitypes.AccessRequest) []string {
	out := []string{}
	for _, i := range items {
		out = append(out, i.Name)
	}
	return out
}

func TestCreateAccessRequest(t *testing.T) {
	e := newRequestEnv(t)
	body := apitypes.AccessRequestCreate{RolePermission: "prod-view", Duration: "2h", Reason: "  INC-1234 investigation "}
	rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/accessrequests", body), "alice"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	got := decode[apitypes.AccessRequest](t, rec)
	if !strings.HasPrefix(got.Name, "alice-prod-view-") || got.User != "alice" || got.Duration != "2h0m0s" ||
		got.Reason != "INC-1234 investigation" || got.State != "Pending" || !slices.Equal(got.Clusters, []string{"dev"}) {
		t.Fatalf("created = %+v", got)
	}
	if got.CanReview || got.CanRevoke {
		t.Fatalf("a request the controller has not validated yet cannot be decided: %+v", got)
	}
	if stored := e.request(got.Name); stored.Spec.User != "alice" || stored.Spec.Duration.Duration != 2*time.Hour {
		t.Fatalf("stored spec = %+v", stored.Spec)
	}
	ev, ok := e.audit.last(audit.TypeAccessRequestCreate)
	if !ok || ev.Username != "alice" || ev.Resource != "accessrequests" || ev.Name != got.Name || ev.StatusCode != http.StatusCreated ||
		ev.Details["rolePermission"] != "prod-view" || ev.Details["duration"] != "2h0m0s" {
		t.Fatalf("event = %+v", ev)
	}
}

func TestCreateAccessRequestIsForTheCaller(t *testing.T) {
	e := newRequestEnv(t)
	// readJSON rejects unknown fields, so a "user" in the body cannot name
	// someone else: the request is refused, and without it the caller's own is
	// always for the caller.
	raw := map[string]string{"rolePermission": "prod-view", "duration": "1h", "reason": "x", "user": "root"}
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/accessrequests", raw), "alice")); rec.Code != http.StatusBadRequest {
		t.Fatalf("with user: %d %s", rec.Code, rec.Body)
	}
	delete(raw, "user")
	rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/accessrequests", raw), "alice"))
	if rec.Code != http.StatusCreated || decode[apitypes.AccessRequest](t, rec).User != "alice" {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
}

func TestCreateAccessRequestValidation(t *testing.T) {
	e := newRequestEnv(t)
	cases := []struct {
		name   string
		body   apitypes.AccessRequestCreate
		status int
		code   string
	}{
		{"no permission", apitypes.AccessRequestCreate{Duration: "1h", Reason: "x"}, 422, "invalid"},
		{"no reason", apitypes.AccessRequestCreate{RolePermission: "prod-view", Duration: "1h", Reason: "  "}, 422, "invalid"},
		{"reason too long", apitypes.AccessRequestCreate{RolePermission: "prod-view", Duration: "1h", Reason: strings.Repeat("x", 501)}, 422, "invalid"},
		{"bad duration", apitypes.AccessRequestCreate{RolePermission: "prod-view", Duration: "soon", Reason: "x"}, 422, "invalid"},
		{"negative duration", apitypes.AccessRequestCreate{RolePermission: "prod-view", Duration: "-1h", Reason: "x"}, 422, "invalid"},
		{"unknown permission", apitypes.AccessRequestCreate{RolePermission: "nope", Duration: "1h", Reason: "x"}, 404, "not_found"},
		{"not requestable", apitypes.AccessRequestCreate{RolePermission: "locked", Duration: "1h", Reason: "x"}, 422, "not_requestable"},
		{"over the maximum", apitypes.AccessRequestCreate{RolePermission: "prod-view", Duration: "5h", Reason: "x"}, 422, "duration_too_long"},
	}
	for _, c := range cases {
		rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/accessrequests", c.body), "alice"))
		if rec.Code != c.status || decode[apitypes.Error](t, rec).Code != c.code {
			t.Errorf("%s: %d %s", c.name, rec.Code, rec.Body)
		}
	}
}

func TestCreateAccessRequestRejectsDuplicates(t *testing.T) {
	e := newRequestEnv(t)
	body := apitypes.AccessRequestCreate{RolePermission: "prod-view", Duration: "1h", Reason: "x"}
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/accessrequests", body), "alice")); rec.Code != http.StatusCreated {
		t.Fatalf("first: %d %s", rec.Code, rec.Body)
	}
	rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/accessrequests", body), "alice"))
	if rec.Code != http.StatusConflict || decode[apitypes.Error](t, rec).Code != "duplicate_request" {
		t.Fatalf("second: %d %s", rec.Code, rec.Body)
	}
	// Someone else may ask for the same permission, and alice may ask again
	// once the first one was decided.
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/accessrequests", body), "bob")); rec.Code != http.StatusCreated {
		t.Fatalf("bob: %d %s", rec.Code, rec.Body)
	}
}

func TestAccessRequestScopes(t *testing.T) {
	e := newRequestEnv(t)
	e.seedRequest("r-alice", "alice", "prod-view", v1alpha1.AccessRequestPending)
	e.seedRequest("r-old", "alice", "prod-view", v1alpha1.AccessRequestDenied)
	e.seedRequest("r-bob", "bob", "locked", v1alpha1.AccessRequestPending)

	list := func(user, query string) (int, []string) {
		rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/accessrequests"+query, nil), user))
		if rec.Code != http.StatusOK {
			return rec.Code, nil
		}
		return rec.Code, requestNames(decode[apitypes.AccessRequestList](t, rec).Items)
	}
	cases := []struct {
		user, query string
		status      int
		want        []string
	}{
		{"alice", "", 200, []string{"r-alice", "r-old"}},
		{"alice", "?scope=mine&state=Denied", 200, []string{"r-old"}},
		{"alice", "?scope=review", 200, []string{}},
		{"bob", "?scope=review", 200, []string{"r-alice", "r-old"}},
		{"erin", "?scope=review&state=Pending", 200, []string{"r-alice"}},
		{"root", "?scope=review", 200, []string{"r-alice", "r-bob", "r-old"}},
		{"alice", "?scope=all", 403, nil},
		{"bob", "?scope=all", 403, nil},
		{"vera", "?scope=all", 200, []string{"r-alice", "r-bob", "r-old"}},
		{"alice", "?scope=everything", 422, nil},
	}
	for _, c := range cases {
		status, got := list(c.user, c.query)
		if status != c.status || (c.want != nil && !slices.Equal(got, c.want)) {
			t.Errorf("%s %q: %d %v, want %d %v", c.user, c.query, status, got, c.status, c.want)
		}
	}
}

func TestAccessRequestFlags(t *testing.T) {
	e := newRequestEnv(t)
	e.seedRequest("r-alice", "alice", "prod-view", v1alpha1.AccessRequestPending)
	get := func(user, name string) (int, apitypes.AccessRequest) {
		rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/accessrequests/"+name, nil), user))
		if rec.Code != http.StatusOK {
			return rec.Code, apitypes.AccessRequest{}
		}
		return rec.Code, decode[apitypes.AccessRequest](t, rec)
	}
	cases := []struct {
		user                 string
		status               int
		canReview, canRevoke bool
	}{
		{"alice", 200, false, true}, // the requester can cancel but not decide
		{"bob", 200, true, true},
		{"root", 200, true, true},
		{"vera", 200, false, false}, // a viewer reads only
		{"carol", 403, false, false},
	}
	for _, c := range cases {
		status, got := get(c.user, "r-alice")
		if status != c.status || got.CanReview != c.canReview || got.CanRevoke != c.canRevoke {
			t.Errorf("%s: %d %+v", c.user, status, got)
		}
	}
	// Strangers cannot even tell it exists.
	e.seedRequest("r-bob", "bob", "locked", v1alpha1.AccessRequestPending)
	for _, user := range []string{"alice", "erin"} {
		if status, _ := get(user, "r-bob"); status != http.StatusNotFound {
			t.Errorf("%s reading r-bob: %d", user, status)
		}
	}
	if status, _ := get("root", "nope"); status != http.StatusNotFound {
		t.Errorf("unknown: %d", status)
	}
}

func TestApprovedRequestPastItsEndShowsAsExpired(t *testing.T) {
	e := newRequestEnv(t)
	past := metav1.NewTime(now.Add(-time.Minute))
	e.seedRequest("r-old", "alice", "prod-view", v1alpha1.AccessRequestApproved, func(ar *v1alpha1.AccessRequest) { ar.Status.ExpiresAt = &past })
	rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/accessrequests/r-old", nil), "alice"))
	got := decode[apitypes.AccessRequest](t, rec)
	if got.State != "Expired" || got.CanRevoke {
		t.Fatalf("got = %+v", got)
	}
}

func TestRequestablePermissions(t *testing.T) {
	e := newRequestEnv(t)
	rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/requestable-permissions", nil), "alice"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	items := decode[apitypes.RequestablePermissionList](t, rec).Items
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	p := items[0]
	if p.Name != "prod-view" || p.Description != "Read-only access" || p.MaxDuration != "4h0m0s" ||
		!slices.Equal(p.Clusters, []string{"dev"}) || !slices.Equal(p.Namespaces, []string{"default"}) ||
		!slices.Equal(p.Approvers, []string{"bob", "group:leads"}) {
		t.Fatalf("permission = %+v", p)
	}
}
