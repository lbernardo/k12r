# k12r Phase 5a — Access Requests API Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let any user request temporary (JIT) access to a requestable RolePermission, let approvers and admins approve, deny or revoke it, and audit every step, all through the JSON API under `/api/v1`.

**Architecture:** The `AccessRequest` CRD, its validation controller (`""` → `Pending`, `Approved` → `Expired`) and the grant computation (`rbac.RequestActive`) already exist. This plan adds the HTTP surface: a dedicated handler file `internal/api/accessrequests.go` (not the generic CRUD, because the caller's identity and the RolePermission's approvers decide what is allowed). Decisions are status patches with an optimistic lock; the controllers pick the change up and recompute RBAC.

**Tech Stack:** Go 1.26, controller-runtime fake client for unit tests, envtest + Postgres testcontainers for the integration test.

**Spec:** `docs/superpowers/specs/2026-12-08-k12r-design.md` (sections "AccessRequest", "Papéis da plataforma", "Audit log", "Interface web"). Web UI is plan 5b.

## Global Constraints

- Go 1.26 (`go.mod` says `go 1.26.0`). Commit messages in English, ending with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`.
- Rules from the spec: only RolePermissions with `requestable: true`; `duration <= maxRequestDuration`; the requester can never approve or deny their own request; the approver must be in `approvers` (decision of this phase: **admins can also approve and deny**, except their own requests).
- Decisions of this phase: revoking an approved request is allowed to approvers and admins; the requester may cancel their own **Pending** request (it ends as `Revoked` with message `cancelled by requester`; no new CRD state).
- Error format is always `{ "code", "message", "details" }` via `writeError`. Mutations from browser sessions need the CSRF header; `authenticated` already enforces it.
- Never edit generated files by hand: `config/rbac/role.yaml` comes from `make manifests`.
- Do **not** run `make lint-fix` (it rewrites unrelated files). `make lint` already fails on `main`; only make sure you add no new findings in files you touch (`golangci-lint run ./internal/api/...` and compare with the file list you changed).
- `go test ./internal/api/...` works without extra setup (fake client). The integration test needs Docker and `KUBEBUILDER_ASSETS=$(pwd)/bin/k8s/1.36.2-darwin-arm64` (or use `make test`).
- Logging style: capital first letter, no trailing period, past tense (`log.Error(err, "Failed to create AccessRequest", ...)`).
- Out of scope: notifications, an audit event when the controller expires a request (the controller has no audit sink; expiry is visible in the request's `state`), deleting old requests, CLI commands.

## API summary (what this plan builds)

| Method and path | Who | Result |
|---|---|---|
| `GET /api/v1/requestable-permissions` | any signed-in user | requestable RolePermissions with clusters, limit and approvers |
| `POST /api/v1/accessrequests` | any signed-in user | creates a request for the caller (201) |
| `GET /api/v1/accessrequests?scope=mine\|review\|all&state=` | `mine`/`review`: anyone; `all`: admin/viewer | list, newest first |
| `GET /api/v1/accessrequests/{name}` | requester, reviewers, admin/viewer; others get 404 | one request |
| `POST /api/v1/accessrequests/{name}/approve` | reviewer who is not the requester | `Pending` → `Approved`, `expiresAt = now + duration` |
| `POST /api/v1/accessrequests/{name}/deny` | same; `comment` required | `Pending` → `Denied` |
| `POST /api/v1/accessrequests/{name}/revoke` | reviewer, or the requester while `Pending` | `Pending`/active `Approved` → `Revoked` |

A reviewer of a request is an admin, a user listed in `approvers.users` of its RolePermission, or a member of one of `approvers.groups` (the user's `status.groups`).

Audit event types: `accessrequest.create`, `accessrequest.approve`, `accessrequest.deny`, `accessrequest.revoke` (cancel is a revoke with `details.cancelled = true`), all with `resource = accessrequests` and `name = <request name>`.

## File Structure

| File | Responsibility |
|---|---|
| `internal/audit/event.go` | new event type constants |
| `internal/apitypes/types.go` | `AccessRequest`, `AccessRequestList`, `AccessRequestCreate`, `AccessRequestDecision`, `RequestablePermission`(+List) |
| `internal/api/accessrequests.go` | reviewer rules, view/DTO mapping, list/get/create/requestable and decision handlers |
| `internal/api/accessrequests_internal_test.go` | pure helpers (`isReviewer`, `requestPrefix`) |
| `internal/api/accessrequests_test.go` | handler tests (fake client) |
| `internal/api/helpers_test.go` | register the AccessRequest status subresource in the fake client |
| `internal/api/server.go` | routes |
| `config/rbac/role.yaml` | regenerated (accessrequests gain `create`) |
| `internal/integration/accessrequests_test.go` | end to end with the real controllers |
| `README.md` | "Solicitações de acesso" section |

---

### Task 1: Foundations — audit types, API types, reviewer rule

**Files:**
- Modify: `internal/audit/event.go`
- Modify: `internal/apitypes/types.go` (append)
- Create: `internal/api/accessrequests.go` (only `isReviewer`, `requestPrefix`, `maxCommentLen` for now)
- Test: `internal/api/accessrequests_internal_test.go`

**Interfaces:**
- Consumes: `auth.HasRole(u *v1alpha1.User, r v1alpha1.PlatformRole) bool`, `v1alpha1.Approvers{Users, Groups []string}`.
- Produces (later tasks rely on these exact names):
  - `audit.TypeAccessRequestCreate|Approve|Deny|Revoke`
  - `apitypes.AccessRequest`, `AccessRequestList`, `AccessRequestCreate`, `AccessRequestDecision`, `RequestablePermission`, `RequestablePermissionList`
  - `func isReviewer(u *v1alpha1.User, rp *v1alpha1.RolePermission) bool`
  - `func requestPrefix(user, rp string) string`
  - `const maxCommentLen = 500`

- [ ] **Step 1: Write the failing test** — create `internal/api/accessrequests_internal_test.go`:

```go
package api

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func TestIsReviewer(t *testing.T) {
	rp := &v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: "prod-view"},
		Spec: v1alpha1.RolePermissionSpec{
			Approvers: v1alpha1.Approvers{Users: []string{"bob"}, Groups: []string{"leads"}},
		},
	}
	person := func(name string, roles []v1alpha1.PlatformRole, groups ...string) *v1alpha1.User {
		u := &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: name}}
		u.Spec.Roles = roles
		u.Status.Groups = groups
		return u
	}
	admin := []v1alpha1.PlatformRole{v1alpha1.RoleAdmin}
	viewer := []v1alpha1.PlatformRole{v1alpha1.RoleViewer}

	cases := []struct {
		name string
		user *v1alpha1.User
		rp   *v1alpha1.RolePermission
		want bool
	}{
		{"listed user", person("bob", nil), rp, true},
		{"member of an approver group", person("erin", nil, "devs", "leads"), rp, true},
		{"admin", person("root", admin), rp, true},
		{"admin when the permission was deleted", person("root", admin), nil, true},
		{"viewer is not a reviewer", person("vera", viewer), rp, false},
		{"stranger", person("alice", nil, "devs"), rp, false},
		{"approver of a deleted permission", person("bob", nil), nil, false},
	}
	for _, c := range cases {
		if got := isReviewer(c.user, c.rp); got != c.want {
			t.Errorf("%s: isReviewer = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRequestPrefix(t *testing.T) {
	cases := map[string]string{
		requestPrefix("alice", "prod-view"): "alice-prod-view-",
		requestPrefix("alice", "x"):         "alice-x-",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("requestPrefix = %q, want %q", got, want)
		}
	}
	long := requestPrefix("a-very-long-user-name-from-the-idp", "a-very-long-permission-name")
	if len(long) > 41 || long[len(long)-1] != '-' || long[len(long)-2] == '-' {
		t.Errorf("long prefix = %q (len %d)", long, len(long))
	}
}
```

- [ ] **Step 2: Run it to see it fail**

Run: `go test ./internal/api -run 'TestIsReviewer|TestRequestPrefix' -count=1`
Expected: FAIL to compile (`undefined: isReviewer`).

- [ ] **Step 3: Implement.** In `internal/audit/event.go` add to the const block:

```go
	TypeAccessRequestCreate  = "accessrequest.create"
	TypeAccessRequestApprove = "accessrequest.approve"
	TypeAccessRequestDeny    = "accessrequest.deny"
	TypeAccessRequestRevoke  = "accessrequest.revoke"
```

Append to `internal/apitypes/types.go`:

```go
// AccessRequest is an AccessRequest as the console and CLI show it. State is
// "Pending" until the controller validates it, and "Expired" as soon as an
// approved request runs out, even before the controller records that.
// CanReview tells whether the caller may approve or deny it now; CanRevoke
// whether the caller may revoke it (or cancel it, when it is their own).
type AccessRequest struct {
	Name           string     `json:"name"`
	User           string     `json:"user"`
	RolePermission string     `json:"rolePermission"`
	Clusters       []string   `json:"clusters"`
	Duration       string     `json:"duration"`
	Reason         string     `json:"reason"`
	State          string     `json:"state"`
	Message        string     `json:"message,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	ReviewedBy     string     `json:"reviewedBy,omitempty"`
	ReviewComment  string     `json:"reviewComment,omitempty"`
	ReviewedAt     *time.Time `json:"reviewedAt,omitempty"`
	ExpiresAt      *time.Time `json:"expiresAt,omitempty"`
	CanReview      bool       `json:"canReview"`
	CanRevoke      bool       `json:"canRevoke"`
}

type AccessRequestList struct {
	Items []AccessRequest `json:"items"`
}

// AccessRequestCreate asks for access to a RolePermission. Duration is a Go
// duration such as "30m" or "2h".
type AccessRequestCreate struct {
	RolePermission string `json:"rolePermission"`
	Duration       string `json:"duration"`
	Reason         string `json:"reason"`
}

// AccessRequestDecision carries the reviewer's comment (required to deny).
type AccessRequestDecision struct {
	Comment string `json:"comment,omitempty"`
}

// RequestablePermission is a RolePermission anyone may ask for. Approvers
// lists users by name and groups as "group:<name>".
type RequestablePermission struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Clusters    []string `json:"clusters"`
	Namespaces  []string `json:"namespaces"`
	MaxDuration string   `json:"maxDuration"`
	Approvers   []string `json:"approvers"`
}

type RequestablePermissionList struct {
	Items []RequestablePermission `json:"items"`
}
```

Create `internal/api/accessrequests.go`:

```go
package api

import (
	"slices"
	"strings"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
)

// maxCommentLen bounds reasons and review comments.
const maxCommentLen = 500

// isReviewer reports whether u may approve, deny or revoke requests for rp:
// admins, users listed in rp.spec.approvers.users and members of its
// approvers.groups. A nil rp (the permission was deleted) leaves only admins.
func isReviewer(u *v1alpha1.User, rp *v1alpha1.RolePermission) bool {
	if auth.HasRole(u, v1alpha1.RoleAdmin) {
		return true
	}
	if rp == nil {
		return false
	}
	a := rp.Spec.Approvers
	if slices.Contains(a.Users, u.Name) {
		return true
	}
	return slices.ContainsFunc(u.Status.Groups, func(g string) bool { return slices.Contains(a.Groups, g) })
}

// requestPrefix is the metadata.generateName of a request: "<user>-<permission>-",
// cut so the generated name stays short.
func requestPrefix(user, rp string) string {
	base := user + "-" + rp
	if len(base) > 40 {
		base = base[:40]
	}
	return strings.TrimRight(base, "-.") + "-"
}
```

- [ ] **Step 4: Run it to see it pass**

Run: `go test ./internal/api -run 'TestIsReviewer|TestRequestPrefix' -count=1 && go build ./...`
Expected: PASS and a clean build (the unused `maxCommentLen` constant is fine: Go allows unused constants).

- [ ] **Step 5: Commit**

```bash
git add internal/audit/event.go internal/apitypes/types.go internal/api/accessrequests.go internal/api/accessrequests_internal_test.go
git commit -m "feat(api): add access request types, audit events and the reviewer rule"
```

---

### Task 2: Create, list, get and requestable permissions

**Files:**
- Modify: `internal/api/accessrequests.go`
- Modify: `internal/api/server.go` (routes)
- Modify: `internal/api/helpers_test.go:122` (status subresource)
- Modify (generated): `config/rbac/role.yaml`
- Test: `internal/api/accessrequests_test.go`

**Interfaces:**
- Consumes: Task 1 names; `s.authenticated(identityHandler)`, `readJSON`, `writeJSON`, `writeError`, `s.kubeError(w, err, resource, name)`, `canRead(u)`, `rbac.MatchClusters(rp, []v1alpha1.Cluster) ([]string, error)`, `rbac.RequestActive(ar, now)`, `s.cfg.Client`, `s.cfg.Now`, `s.cfg.Audit.Record`, `audit.SourceIP(r)`.
- Produces for Task 3: `type requestView`, `func (s *Server) newRequestView(ctx, me) (*requestView, error)`, methods `mine(ar)`, `reviewer(ar)`, `visible(ar)`, `dto(ar) apitypes.AccessRequest`, and `func (s *Server) recordRequest(r *http.Request, id *auth.Identity, typ string, status int, ar *v1alpha1.AccessRequest, details map[string]any)`.

- [ ] **Step 1: Register the status subresource in the fake client.** In `internal/api/helpers_test.go` change line 122 to:

```go
		WithStatusSubresource(&v1alpha1.User{}, &v1alpha1.Cluster{}, &v1alpha1.AccessRequest{}).Build()
```

- [ ] **Step 2: Write the failing tests.** Create `internal/api/accessrequests_test.go`:

```go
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

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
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
	// A "user" in the body is ignored: the request is always the caller's.
	raw := map[string]string{"rolePermission": "prod-view", "duration": "1h", "reason": "x", "user": "root"}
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
		{"carol", 401, false, false},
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
```

- [ ] **Step 3: Run them to see them fail**

Run: `go test ./internal/api -run 'AccessRequest|RequestablePermissions' -count=1`
Expected: FAIL (404 on every route; `no such API endpoint`).

- [ ] **Step 4: Implement.** Replace the import block of `internal/api/accessrequests.go` and append the code below the existing helpers. Keep `isReviewer`, `requestPrefix` and `maxCommentLen` as they are.

```go
package api

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/rbac"
)

// +kubebuilder:rbac:groups=k12r.io,resources=accessrequests,verbs=get;list;watch;create
```

```go
// requestView answers the questions every access request handler asks about
// the caller. It loads the RolePermissions and Clusters once per HTTP request.
type requestView struct {
	me       *v1alpha1.User
	now      time.Time
	rps      map[string]*v1alpha1.RolePermission
	clusters []v1alpha1.Cluster
}

func (s *Server) newRequestView(ctx context.Context, me *v1alpha1.User) (*requestView, error) {
	var rps v1alpha1.RolePermissionList
	if err := s.cfg.Client.List(ctx, &rps); err != nil {
		return nil, err
	}
	var clusters v1alpha1.ClusterList
	if err := s.cfg.Client.List(ctx, &clusters); err != nil {
		return nil, err
	}
	v := &requestView{me: me, now: s.cfg.Now(), rps: make(map[string]*v1alpha1.RolePermission, len(rps.Items)), clusters: clusters.Items}
	for i := range rps.Items {
		v.rps[rps.Items[i].Name] = &rps.Items[i]
	}
	return v, nil
}

func (v *requestView) mine(ar *v1alpha1.AccessRequest) bool { return ar.Spec.User == v.me.Name }

func (v *requestView) reviewer(ar *v1alpha1.AccessRequest) bool {
	return isReviewer(v.me, v.rps[ar.Spec.RolePermission])
}

// visible: requesters, reviewers and platform readers see a request; for
// everyone else it does not exist.
func (v *requestView) visible(ar *v1alpha1.AccessRequest) bool {
	return v.mine(ar) || v.reviewer(ar) || canRead(v.me)
}

func (v *requestView) active(ar *v1alpha1.AccessRequest) bool { return rbac.RequestActive(ar, v.now) }

func (v *requestView) state(ar *v1alpha1.AccessRequest) string {
	switch {
	case ar.Status.State == "":
		return string(v1alpha1.AccessRequestPending)
	case ar.Status.State == v1alpha1.AccessRequestApproved && !v.active(ar):
		return string(v1alpha1.AccessRequestExpired)
	default:
		return string(ar.Status.State)
	}
}

func timePtr(t *metav1.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := t.Time
	return &v
}

func (v *requestView) dto(ar *v1alpha1.AccessRequest) apitypes.AccessRequest {
	clusters := []string{}
	if rp := v.rps[ar.Spec.RolePermission]; rp != nil {
		if matched, err := rbac.MatchClusters(rp, v.clusters); err == nil && matched != nil {
			clusters = matched
		}
	}
	pending := ar.Status.State == v1alpha1.AccessRequestPending
	reviewer, mine := v.reviewer(ar), v.mine(ar)
	return apitypes.AccessRequest{
		Name: ar.Name, User: ar.Spec.User, RolePermission: ar.Spec.RolePermission, Clusters: clusters,
		Duration: ar.Spec.Duration.Duration.String(), Reason: ar.Spec.Reason,
		State: v.state(ar), Message: ar.Status.Message, CreatedAt: ar.CreationTimestamp.Time,
		ReviewedBy: ar.Status.ReviewedBy, ReviewComment: ar.Status.ReviewComment,
		ReviewedAt: timePtr(ar.Status.ReviewedAt), ExpiresAt: timePtr(ar.Status.ExpiresAt),
		CanReview: pending && reviewer && !mine,
		CanRevoke: (pending && (reviewer || mine)) || (v.active(ar) && reviewer),
	}
}

// recordRequest audits an access request event. details may be nil.
func (s *Server) recordRequest(r *http.Request, id *auth.Identity, typ string, status int, ar *v1alpha1.AccessRequest, details map[string]any) {
	d := map[string]any{"method": string(id.Method), "user": ar.Spec.User, "rolePermission": ar.Spec.RolePermission}
	for k, v := range details {
		d[k] = v
	}
	s.cfg.Audit.Record(audit.Event{
		Time: s.cfg.Now(), Type: typ, Username: id.User.Name, Resource: "accessrequests", Name: ar.Name,
		StatusCode: status, SourceIP: audit.SourceIP(r), UserAgent: r.UserAgent(), Details: d,
	})
}

func (s *Server) handleListAccessRequests(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	scope := cmp.Or(r.URL.Query().Get("scope"), "mine")
	switch scope {
	case "mine", "review":
	case "all":
		if !canRead(id.User) {
			writeError(w, http.StatusForbidden, "forbidden", "this requires the admin or viewer role")
			return
		}
	default:
		writeError(w, http.StatusUnprocessableEntity, "invalid", "scope must be mine, review or all")
		return
	}
	var list v1alpha1.AccessRequestList
	if err := s.cfg.Client.List(r.Context(), &list); err != nil {
		s.kubeError(w, err, "accessrequests", "")
		return
	}
	v, err := s.newRequestView(r.Context(), id.User)
	if err != nil {
		s.kubeError(w, err, "rolepermissions", "")
		return
	}
	state := r.URL.Query().Get("state")
	out := apitypes.AccessRequestList{Items: []apitypes.AccessRequest{}}
	for i := range list.Items {
		ar := &list.Items[i]
		switch scope {
		case "mine":
			if !v.mine(ar) {
				continue
			}
		case "review":
			if v.mine(ar) || !v.reviewer(ar) {
				continue
			}
		}
		if dto := v.dto(ar); state == "" || dto.State == state {
			out.Items = append(out.Items, dto)
		}
	}
	slices.SortFunc(out.Items, func(a, b apitypes.AccessRequest) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(a.Name, b.Name))
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetAccessRequest(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	name := r.PathValue("name")
	var ar v1alpha1.AccessRequest
	if err := s.cfg.Client.Get(r.Context(), client.ObjectKey{Name: name}, &ar); err != nil {
		s.kubeError(w, err, "accessrequests", name)
		return
	}
	v, err := s.newRequestView(r.Context(), id.User)
	if err != nil {
		s.kubeError(w, err, "rolepermissions", "")
		return
	}
	if !v.visible(&ar) {
		writeError(w, http.StatusNotFound, "not_found", "accessrequests "+name+" not found")
		return
	}
	writeJSON(w, http.StatusOK, v.dto(&ar))
}

func (s *Server) handleRequestablePermissions(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	v, err := s.newRequestView(r.Context(), id.User)
	if err != nil {
		s.kubeError(w, err, "rolepermissions", "")
		return
	}
	out := apitypes.RequestablePermissionList{Items: []apitypes.RequestablePermission{}}
	for _, rp := range v.rps {
		if !rp.Spec.Requestable {
			continue
		}
		clusters, err := rbac.MatchClusters(rp, v.clusters)
		if err != nil || clusters == nil {
			clusters = []string{}
		}
		approvers := slices.Clone(rp.Spec.Approvers.Users)
		for _, g := range rp.Spec.Approvers.Groups {
			approvers = append(approvers, "group:"+g)
		}
		maxDuration := ""
		if rp.Spec.MaxRequestDuration != nil {
			maxDuration = rp.Spec.MaxRequestDuration.Duration.String()
		}
		out.Items = append(out.Items, apitypes.RequestablePermission{
			Name: rp.Name, Description: rp.Spec.Description, Clusters: clusters,
			Namespaces: rp.Spec.Namespaces, MaxDuration: maxDuration, Approvers: approvers,
		})
	}
	slices.SortFunc(out.Items, func(a, b apitypes.RequestablePermission) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateAccessRequest(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	var in apitypes.AccessRequestCreate
	if !readJSON(w, r, &in) {
		return
	}
	reason := strings.TrimSpace(in.Reason)
	d, err := time.ParseDuration(in.Duration)
	switch {
	case in.RolePermission == "":
		writeError(w, http.StatusUnprocessableEntity, "invalid", "rolePermission is required")
		return
	case reason == "":
		writeError(w, http.StatusUnprocessableEntity, "invalid", "reason is required so approvers know why access is needed")
		return
	case len(reason) > maxCommentLen:
		writeError(w, http.StatusUnprocessableEntity, "invalid", "reason must have at most 500 characters")
		return
	case err != nil || d <= 0:
		writeError(w, http.StatusUnprocessableEntity, "invalid", "duration must be a positive duration such as 30m or 2h")
		return
	}
	var rp v1alpha1.RolePermission
	if err := s.cfg.Client.Get(r.Context(), client.ObjectKey{Name: in.RolePermission}, &rp); err != nil {
		s.kubeError(w, err, "rolepermissions", in.RolePermission)
		return
	}
	if !rp.Spec.Requestable {
		writeError(w, http.StatusUnprocessableEntity, "not_requestable", rp.Name+" cannot be requested")
		return
	}
	if limit := rp.Spec.MaxRequestDuration; limit != nil && d > limit.Duration {
		writeError(w, http.StatusUnprocessableEntity, "duration_too_long", "the longest request for "+rp.Name+" is "+limit.Duration.String())
		return
	}
	var existing v1alpha1.AccessRequestList
	if err := s.cfg.Client.List(r.Context(), &existing); err != nil {
		s.kubeError(w, err, "accessrequests", "")
		return
	}
	for i := range existing.Items {
		e := &existing.Items[i]
		open := e.Status.State == "" || e.Status.State == v1alpha1.AccessRequestPending
		if open && e.Spec.User == id.User.Name && e.Spec.RolePermission == rp.Name {
			writeError(w, http.StatusConflict, "duplicate_request", "you already have a pending request for "+rp.Name)
			return
		}
	}
	ar := &v1alpha1.AccessRequest{
		ObjectMeta: metav1.ObjectMeta{GenerateName: requestPrefix(id.User.Name, rp.Name)},
		Spec: v1alpha1.AccessRequestSpec{
			User: id.User.Name, RolePermission: rp.Name, Duration: metav1.Duration{Duration: d}, Reason: reason,
		},
	}
	if err := s.cfg.Client.Create(r.Context(), ar); err != nil {
		s.kubeError(w, err, "accessrequests", "")
		return
	}
	s.recordRequest(r, id, audit.TypeAccessRequestCreate, http.StatusCreated, ar,
		map[string]any{"duration": d.String(), "reason": reason})
	v, err := s.newRequestView(r.Context(), id.User)
	if err != nil {
		s.kubeError(w, err, "rolepermissions", "")
		return
	}
	writeJSON(w, http.StatusCreated, v.dto(ar))
}
```

Add the routes in `internal/api/server.go`, after the `/api/v1/audit` lines (around line 139):

```go
	s.mux.HandleFunc("GET /api/v1/requestable-permissions", s.authenticated(s.handleRequestablePermissions))
	s.mux.HandleFunc("GET /api/v1/accessrequests", s.authenticated(s.handleListAccessRequests))
	s.mux.HandleFunc("POST /api/v1/accessrequests", s.authenticated(s.handleCreateAccessRequest))
	s.mux.HandleFunc("GET /api/v1/accessrequests/{name}", s.authenticated(s.handleGetAccessRequest))
```

Regenerate the RBAC and check the diff:

```bash
make manifests
git diff config/rbac/role.yaml
```

Expected in the diff: the `accessrequests` rule gains the `create` verb. No other file under `config/` changes; if `make manifests` rewrites unrelated files, revert those with `git checkout -- <file>`.

- [ ] **Step 5: Run the tests**

Run: `go test ./internal/api/... -count=1 && go build ./...`
Expected: PASS. If `TestAccessRequestFlags` reports `carol` as something other than 401, check how a disabled user is rejected in `internal/api/middleware.go` and adjust the expectation to that status (do not change the middleware).

- [ ] **Step 6: Commit**

```bash
git add internal/api config/rbac/role.yaml
git commit -m "feat(api): create, list and read access requests"
```

---

### Task 3: Approve, deny and revoke

**Files:**
- Modify: `internal/api/accessrequests.go` (append)
- Modify: `internal/api/server.go` (routes)
- Test: `internal/api/accessrequests_test.go` (append)

**Interfaces:**
- Consumes: everything from Tasks 1–2, `rbac.RequestActive` (through `v.active`).
- Produces: routes `POST /api/v1/accessrequests/{name}/approve|deny|revoke`; handler factory `func (s *Server) decide(verb string) identityHandler`.

Rules (checked in this order):
1. Request unknown → 404; not visible to the caller → 404.
2. `approve` and `deny`: requester is the caller → 403 `self_review`; caller is not a reviewer → 403 `forbidden`; state is not `Pending` → 409 `not_pending`.
3. `revoke`: state is neither `Pending` nor active `Approved` → 409 `not_revocable`; then allowed for a reviewer, or for the requester while `Pending`; otherwise 403 `forbidden`.
4. `deny` needs a non-empty comment (422 `invalid`); comments are at most 500 characters.
5. The status is written with an optimistic-lock merge patch; a concurrent change answers 409 `conflict`.

- [ ] **Step 1: Write the failing tests.** Append to `internal/api/accessrequests_test.go`:

```go
func decide(t *testing.T, e *env, verb, name, user, comment string) *httptest.ResponseRecorder {
	t.Helper()
	body := apitypes.AccessRequestDecision{Comment: comment}
	return e.do(asCert(jsonReq(t, "POST", "/api/v1/accessrequests/"+name+"/"+verb, body), user))
}

func errCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	return decode[apitypes.Error](t, rec).Code
}

func TestApproveAccessRequest(t *testing.T) {
	e := newRequestEnv(t)
	e.seedRequest("r1", "alice", "prod-view", v1alpha1.AccessRequestPending)
	e.seedRequest("r2", "alice", "prod-view", v1alpha1.AccessRequestPending)

	rec := decide(t, e, "approve", "r1", "bob", "go ahead")
	if rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body)
	}
	got := decode[apitypes.AccessRequest](t, rec)
	if got.State != "Approved" || got.ReviewedBy != "bob" || got.ReviewComment != "go ahead" || got.ExpiresAt == nil ||
		!got.ExpiresAt.Equal(now.Add(2*time.Hour)) || got.CanReview || !got.CanRevoke {
		t.Fatalf("approved = %+v", got)
	}
	stored := e.request("r1")
	if stored.Status.State != v1alpha1.AccessRequestApproved || stored.Status.ReviewedAt == nil || !stored.Status.ReviewedAt.Time.Equal(now) ||
		stored.Status.ExpiresAt == nil || !stored.Status.ExpiresAt.Time.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("stored status = %+v", stored.Status)
	}
	ev, ok := e.audit.last(audit.TypeAccessRequestApprove)
	if !ok || ev.Username != "bob" || ev.Name != "r1" || ev.Resource != "accessrequests" || ev.Details["comment"] != "go ahead" || ev.Details["user"] != "alice" {
		t.Fatalf("event = %+v", ev)
	}

	// Group approvers and admins can approve as well; the comment is optional.
	if rec := decide(t, e, "approve", "r2", "erin", ""); rec.Code != http.StatusOK {
		t.Fatalf("erin: %d %s", rec.Code, rec.Body)
	}
	e.seedRequest("r3", "alice", "locked", v1alpha1.AccessRequestPending)
	if rec := decide(t, e, "approve", "r3", "root", ""); rec.Code != http.StatusOK {
		t.Fatalf("root: %d %s", rec.Code, rec.Body)
	}
}

func TestApproveRefusals(t *testing.T) {
	e := newRequestEnv(t)
	e.seedRequest("mine", "alice", "prod-view", v1alpha1.AccessRequestPending)
	e.seedRequest("admins", "root", "prod-view", v1alpha1.AccessRequestPending)
	e.seedRequest("done", "alice", "prod-view", v1alpha1.AccessRequestDenied)
	e.seedRequest("fresh", "alice", "prod-view", "")
	e.seedRequest("theirs", "bob", "locked", v1alpha1.AccessRequestPending)

	cases := []struct {
		name, user, request string
		status              int
		code                string
	}{
		{"requester cannot approve", "alice", "mine", 403, "self_review"},
		{"admin cannot approve their own", "root", "admins", 403, "self_review"},
		{"viewer is not an approver", "vera", "mine", 403, "forbidden"},
		{"already decided", "bob", "done", 409, "not_pending"},
		{"not validated yet", "bob", "fresh", 409, "not_pending"},
		{"unknown request", "bob", "nope", 404, "not_found"},
		{"invisible request", "alice", "theirs", 404, "not_found"},
	}
	for _, c := range cases {
		rec := decide(t, e, "approve", c.request, c.user, "")
		if rec.Code != c.status || errCode(t, rec) != c.code {
			t.Errorf("%s: %d %s", c.name, rec.Code, rec.Body)
		}
	}
	if got := e.request("mine").Status.State; got != v1alpha1.AccessRequestPending {
		t.Fatalf("refused approvals changed the request to %q", got)
	}
}

func TestDenyAccessRequest(t *testing.T) {
	e := newRequestEnv(t)
	e.seedRequest("r1", "alice", "prod-view", v1alpha1.AccessRequestPending)

	if rec := decide(t, e, "deny", "r1", "bob", "  "); rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "invalid" {
		t.Fatalf("deny without a comment: %d %s", rec.Code, rec.Body)
	}
	if rec := decide(t, e, "deny", "r1", "bob", strings.Repeat("x", 501)); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("deny with a long comment: %d", rec.Code)
	}
	rec := decide(t, e, "deny", "r1", "bob", "use the staging cluster instead")
	if rec.Code != http.StatusOK {
		t.Fatalf("deny: %d %s", rec.Code, rec.Body)
	}
	got := decode[apitypes.AccessRequest](t, rec)
	if got.State != "Denied" || got.ReviewedBy != "bob" || got.ReviewComment != "use the staging cluster instead" || got.ExpiresAt != nil {
		t.Fatalf("denied = %+v", got)
	}
	if ev, ok := e.audit.last(audit.TypeAccessRequestDeny); !ok || ev.Username != "bob" || ev.Name != "r1" {
		t.Fatalf("event = %+v", ev)
	}
	if rec := decide(t, e, "deny", "r1", "bob", "again"); rec.Code != http.StatusConflict {
		t.Fatalf("second deny: %d", rec.Code)
	}
}

func TestRevokeAccessRequest(t *testing.T) {
	e := newRequestEnv(t)
	future := metav1.NewTime(now.Add(time.Hour))
	approved := func(ar *v1alpha1.AccessRequest) {
		ar.Status.ExpiresAt = &future
		ar.Status.ReviewedBy = "bob"
	}
	e.seedRequest("live", "alice", "prod-view", v1alpha1.AccessRequestApproved, approved)

	// The requester can cancel a pending request, but not revoke an approved one.
	if rec := decide(t, e, "revoke", "live", "alice", ""); rec.Code != http.StatusForbidden || errCode(t, rec) != "forbidden" {
		t.Fatalf("requester revoking an approved request: %d %s", rec.Code, rec.Body)
	}
	rec := decide(t, e, "revoke", "live", "root", "incident over")
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body)
	}
	got := decode[apitypes.AccessRequest](t, rec)
	if got.State != "Revoked" || got.Message != "revoked by root" || got.ReviewComment != "incident over" || got.CanRevoke {
		t.Fatalf("revoked = %+v", got)
	}
	if ev, ok := e.audit.last(audit.TypeAccessRequestRevoke); !ok || ev.Username != "root" || ev.Name != "live" || ev.Details["cancelled"] != nil {
		t.Fatalf("event = %+v", ev)
	}
	if rec := decide(t, e, "revoke", "live", "root", ""); rec.Code != http.StatusConflict || errCode(t, rec) != "not_revocable" {
		t.Fatalf("second revoke: %d %s", rec.Code, rec.Body)
	}
}

func TestCancelPendingAccessRequest(t *testing.T) {
	e := newRequestEnv(t)
	e.seedRequest("mine", "alice", "prod-view", v1alpha1.AccessRequestPending)
	e.seedRequest("theirs", "bob", "locked", v1alpha1.AccessRequestPending)
	e.seedRequest("seen", "alice", "prod-view", v1alpha1.AccessRequestPending)

	rec := decide(t, e, "revoke", "mine", "alice", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body)
	}
	got := decode[apitypes.AccessRequest](t, rec)
	if got.State != "Revoked" || got.Message != "cancelled by requester" {
		t.Fatalf("cancelled = %+v", got)
	}
	if ev, ok := e.audit.last(audit.TypeAccessRequestRevoke); !ok || ev.Username != "alice" || ev.Details["cancelled"] != true {
		t.Fatalf("event = %+v", ev)
	}
	// Nobody cancels someone else's request unless they review it.
	if rec := decide(t, e, "revoke", "theirs", "alice", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("alice on bob's request: %d", rec.Code)
	}
	if rec := decide(t, e, "revoke", "seen", "bob", "not needed"); rec.Code != http.StatusOK {
		t.Fatalf("reviewer revoking a pending request: %d %s", rec.Code, rec.Body)
	}
}

func TestRevokeRefusesWhatIsNotActive(t *testing.T) {
	e := newRequestEnv(t)
	past := metav1.NewTime(now.Add(-time.Minute))
	e.seedRequest("lapsed", "alice", "prod-view", v1alpha1.AccessRequestApproved, func(ar *v1alpha1.AccessRequest) { ar.Status.ExpiresAt = &past })
	e.seedRequest("denied", "alice", "prod-view", v1alpha1.AccessRequestDenied)
	e.seedRequest("fresh", "alice", "prod-view", "")
	for _, name := range []string{"lapsed", "denied", "fresh"} {
		if rec := decide(t, e, "revoke", name, "root", ""); rec.Code != http.StatusConflict || errCode(t, rec) != "not_revocable" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/api -run 'Approve|Deny|Revoke|Cancel' -count=1`
Expected: FAIL (404 `no such API endpoint`).

- [ ] **Step 3: Implement.** Append to `internal/api/accessrequests.go`:

```go
const (
	verbApprove = "approve"
	verbDeny    = "deny"
	verbRevoke  = "revoke"
)

// decide builds the handler of approve, deny or revoke.
func (s *Server) decide(verb string) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
		name := r.PathValue("name")
		var in apitypes.AccessRequestDecision
		if !readJSON(w, r, &in) {
			return
		}
		comment := strings.TrimSpace(in.Comment)
		switch {
		case len(comment) > maxCommentLen:
			writeError(w, http.StatusUnprocessableEntity, "invalid", "comment must have at most 500 characters")
			return
		case verb == verbDeny && comment == "":
			writeError(w, http.StatusUnprocessableEntity, "invalid", "a comment is required to deny a request")
			return
		}
		var ar v1alpha1.AccessRequest
		if err := s.cfg.Client.Get(r.Context(), client.ObjectKey{Name: name}, &ar); err != nil {
			s.kubeError(w, err, "accessrequests", name)
			return
		}
		v, err := s.newRequestView(r.Context(), id.User)
		if err != nil {
			s.kubeError(w, err, "rolepermissions", "")
			return
		}
		if !v.visible(&ar) {
			writeError(w, http.StatusNotFound, "not_found", "accessrequests "+name+" not found")
			return
		}
		mine, reviewer := v.mine(&ar), v.reviewer(&ar)
		pending := ar.Status.State == v1alpha1.AccessRequestPending
		cancelled := false

		if verb == verbRevoke {
			if !pending && !v.active(&ar) {
				writeError(w, http.StatusConflict, "not_revocable", "only pending or active requests can be revoked; this one is "+strings.ToLower(v.state(&ar)))
				return
			}
			if !reviewer && !(mine && pending) {
				writeError(w, http.StatusForbidden, "forbidden", "only approvers and admins can revoke an approved request")
				return
			}
			cancelled = mine && pending
		} else {
			switch {
			case mine:
				writeError(w, http.StatusForbidden, "self_review", "you cannot approve or deny your own request")
				return
			case !reviewer:
				writeError(w, http.StatusForbidden, "forbidden", "only approvers of "+ar.Spec.RolePermission+" and admins can decide this request")
				return
			case !pending:
				writeError(w, http.StatusConflict, "not_pending", "this request is not waiting for a decision; it may still be validating, so try again in a moment")
				return
			}
		}

		orig := ar.DeepCopy()
		now := metav1.NewTime(s.cfg.Now())
		ar.Status.ReviewedBy = id.User.Name
		ar.Status.ReviewComment = comment
		ar.Status.ReviewedAt = &now
		ar.Status.Message = ""
		typ := audit.TypeAccessRequestRevoke
		details := map[string]any{}
		if comment != "" {
			details["comment"] = comment
		}
		switch verb {
		case verbApprove:
			exp := metav1.NewTime(now.Add(ar.Spec.Duration.Duration))
			ar.Status.State = v1alpha1.AccessRequestApproved
			ar.Status.ExpiresAt = &exp
			typ = audit.TypeAccessRequestApprove
		case verbDeny:
			ar.Status.State = v1alpha1.AccessRequestDenied
			typ = audit.TypeAccessRequestDeny
		case verbRevoke:
			ar.Status.State = v1alpha1.AccessRequestRevoked
			ar.Status.Message = "revoked by " + id.User.Name
			if cancelled {
				ar.Status.Message = "cancelled by requester"
				details["cancelled"] = true
			}
		}
		patch := client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{})
		if err := s.cfg.Client.Status().Patch(r.Context(), &ar, patch); err != nil {
			s.kubeError(w, err, "accessrequests", name)
			return
		}
		s.recordRequest(r, id, typ, http.StatusOK, &ar, details)
		writeJSON(w, http.StatusOK, v.dto(&ar))
	}
}
```

Add the routes next to the others in `internal/api/server.go`:

```go
	s.mux.HandleFunc("POST /api/v1/accessrequests/{name}/approve", s.authenticated(s.decide(verbApprove)))
	s.mux.HandleFunc("POST /api/v1/accessrequests/{name}/deny", s.authenticated(s.decide(verbDeny)))
	s.mux.HandleFunc("POST /api/v1/accessrequests/{name}/revoke", s.authenticated(s.decide(verbRevoke)))
```

The `rbac` `+kubebuilder:rbac` markers need `accessrequests/status` update/patch; the controller marker in `internal/controller/accessrequest_controller.go` already grants it. Run `make manifests` and confirm `git diff --stat config/` shows nothing new.

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/api/... -count=1 -race && go build ./...`
Expected: PASS. If the fake client rejects the optimistic-lock status patch, keep the lock and instead set `ar.ResourceVersion` from the `Get` (it is already there); the lock is what turns a concurrent change into 409 on a real apiserver.

- [ ] **Step 5: Commit**

```bash
git add internal/api
git commit -m "feat(api): approve, deny and revoke access requests"
```

---

### Task 4: End-to-end test with the real controllers, and docs

**Files:**
- Create: `internal/integration/accessrequests_test.go`
- Modify: `README.md`

**Interfaces:**
- Consumes: helpers of the `integration` package seen in `management_test.go`: `startManager(ctx, t, func(*app.Options)) *stack` (fields `k8s client.Client`, `web(t) *web`), `upsert(ctx, t, c, obj)`, `waitUntil(t, timeout, what, func() error)`, `ns`, and `(*web).signIn/call`; `rbac.SourceRequestPrefix`.
- Produces: nothing for later tasks.

- [ ] **Step 1: Write the test.** Create `internal/integration/accessrequests_test.go`:

```go
package integration

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/rbac"
)

func TestAccessRequestLifecycle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := startManager(ctx, t, nil)

	sfx := strconv.FormatInt(time.Now().UnixNano()%1_000_000_000, 36)
	cluster, rp := "ar-dev-"+sfx, "ar-view-"+sfx
	requester, approver := "ar-alice-"+sfx, "ar-bob-"+sfx

	upsert(ctx, t, s.k8s, &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: cluster}})
	upsert(ctx, t, s.k8s, &v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: rp},
		Spec: v1alpha1.RolePermissionSpec{
			Clusters:           v1alpha1.ClusterSelection{Names: []string{cluster}},
			Namespaces:         []string{"default"},
			Rules:              []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list"}}},
			Requestable:        true,
			MaxRequestDuration: &metav1.Duration{Duration: time.Hour},
			Approvers:          v1alpha1.Approvers{Users: []string{approver}},
		},
	})
	creds := &auth.Credentials{Client: s.k8s, Namespace: ns}
	for _, name := range []string{requester, approver} {
		u := &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: v1alpha1.UserSpec{Email: name + "@acme.com"}}
		upsert(ctx, t, s.k8s, u)
		if err := creds.SetPassword(ctx, u, name+" password 123"); err != nil {
			t.Fatal(err)
		}
	}

	granted := func() error {
		var u v1alpha1.User
		if err := s.k8s.Get(ctx, client.ObjectKey{Name: requester}, &u); err != nil {
			return err
		}
		for _, p := range u.Status.EffectivePermissions {
			if p.Cluster == cluster && p.RolePermission == rp && strings.HasPrefix(p.Source, rbac.SourceRequestPrefix) {
				return nil
			}
		}
		return fmt.Errorf("effectivePermissions = %+v", u.Status.EffectivePermissions)
	}

	rw, aw := s.web(t), s.web(t)
	rw.signIn(requester, requester+" password 123")
	aw.signIn(approver, approver+" password 123")

	// The requester sees the permission and asks for it; the controller validates it.
	var offers apitypes.RequestablePermissionList
	if st := rw.call("GET", "/api/v1/requestable-permissions", nil, &offers); st != http.StatusOK {
		t.Fatalf("requestable: %d", st)
	}
	found := false
	for _, o := range offers.Items {
		found = found || (o.Name == rp && len(o.Clusters) == 1 && o.Clusters[0] == cluster)
	}
	if !found {
		t.Fatalf("requestable = %+v", offers.Items)
	}
	var created apitypes.AccessRequest
	if st := rw.call("POST", "/api/v1/accessrequests", apitypes.AccessRequestCreate{RolePermission: rp, Duration: "30m", Reason: "INC-1"}, &created); st != http.StatusCreated {
		t.Fatalf("create: %d", st)
	}
	path := "/api/v1/accessrequests/" + created.Name
	waitUntil(t, 15*time.Second, "the request to be validated", func() error {
		var ar apitypes.AccessRequest
		if st := aw.call("GET", path, nil, &ar); st != http.StatusOK || !ar.CanReview {
			return fmt.Errorf("status %d, request %+v", st, ar)
		}
		return nil
	})
	if err := granted(); err == nil {
		t.Fatal("access was granted before the approval")
	}

	// The approver lists it, the requester cannot approve it, the approver can.
	var review apitypes.AccessRequestList
	if st := aw.call("GET", "/api/v1/accessrequests?scope=review&state=Pending", nil, &review); st != http.StatusOK || len(matching(review.Items, created.Name)) != 1 {
		t.Fatalf("review list: %d %+v", st, review.Items)
	}
	if st := rw.call("POST", path+"/approve", apitypes.AccessRequestDecision{}, nil); st != http.StatusForbidden {
		t.Fatalf("self approval: %d", st)
	}
	var approved apitypes.AccessRequest
	if st := aw.call("POST", path+"/approve", apitypes.AccessRequestDecision{Comment: "ok"}, &approved); st != http.StatusOK || approved.State != "Approved" {
		t.Fatalf("approve: %d %+v", st, approved)
	}

	// The controllers grant the permission, then it goes away on revoke.
	waitUntil(t, 20*time.Second, "the grant of "+requester, granted)
	if st := aw.call("POST", path+"/revoke", apitypes.AccessRequestDecision{Comment: "done"}, nil); st != http.StatusOK {
		t.Fatalf("revoke: %d", st)
	}
	waitUntil(t, 20*time.Second, "the grant to be removed", func() error {
		if granted() == nil {
			return fmt.Errorf("still granted")
		}
		return nil
	})
	var final apitypes.AccessRequest
	if st := rw.call("GET", path, nil, &final); st != http.StatusOK || final.State != "Revoked" || final.ReviewedBy != approver {
		t.Fatalf("final: %d %+v", st, final)
	}
}

func matching(items []apitypes.AccessRequest, want string) []string {
	var out []string
	for _, i := range items {
		if i.Name == want {
			out = append(out, i.Name)
		}
	}
	return out
}
```

If `startManager` does not accept a nil option function, pass `func(*app.Options) {}` and add the `app` import. If a helper above has a different signature in this repo, adapt the call and keep the assertions.

- [ ] **Step 2: Run it**

Run: `KUBEBUILDER_ASSETS=$(pwd)/bin/k8s/1.36.2-darwin-arm64 go test ./internal/integration -run TestAccessRequestLifecycle -count=1 -v`
Expected: PASS in under a minute (it needs Docker for Postgres). If the controllers need more than 20 s on a slow machine, raise the `waitUntil` timeouts, nothing else.

- [ ] **Step 3: Document it.** In `README.md`, after the "API de gestão" section, add (Portuguese, matching the file):

````markdown
### Solicitações de acesso (JIT)

RolePermissions com `requestable: true` podem ser pedidas por qualquer usuário, por até `maxRequestDuration`.
Quem aprova: usuários em `approvers.users`, membros de `approvers.groups` e admins (ninguém aprova a
própria solicitação). A aprovação libera o acesso na hora e ele expira sozinho; aprovadores e admins
podem revogar antes, e o solicitante pode cancelar enquanto estiver `Pending`.

```bash
curl -sk -b cookies https://localhost:8443/api/v1/requestable-permissions
curl -sk -b cookies -X POST https://localhost:8443/api/v1/accessrequests -H 'X-CSRF-Token: …' \
  -d '{"rolePermission":"prod-view","duration":"2h","reason":"INC-1234"}'
curl -sk -b cookies 'https://localhost:8443/api/v1/accessrequests?scope=review&state=Pending'
curl -sk -b cookies -X POST https://localhost:8443/api/v1/accessrequests/<nome>/approve -H 'X-CSRF-Token: …' -d '{"comment":"ok"}'
```

Eventos de audit: `accessrequest.create`, `.approve`, `.deny` e `.revoke`. A expiração automática aparece
no `state` da solicitação, não no audit.
````

- [ ] **Step 4: Full check**

Run: `go build ./... && go vet ./internal/api/... ./internal/integration/... && go test ./internal/api/... ./internal/rbac/... ./internal/audit/... -count=1`
Expected: all PASS. Then `make test` once (envtest + Docker) to be sure nothing else regressed.

- [ ] **Step 5: Commit**

```bash
git add internal/integration/accessrequests_test.go README.md
git commit -m "test(integration): cover the access request lifecycle and document it"
```
