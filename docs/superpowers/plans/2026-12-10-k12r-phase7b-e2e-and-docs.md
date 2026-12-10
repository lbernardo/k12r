# k12r Phase 7b — End-to-End Test in kind, CI and Documentation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Prove the whole product works in real clusters: install both Helm charts in two kind clusters and walk the spec's scenario (users and permissions → `k12r login` → `kubectl` allowed and denied → just-in-time access approved and expiring → audit checked → console terminal), run it in CI, and document installation and operation.

**Architecture:** A Go test package `test/e2e` behind the build tag `e2e`. It shells out to `docker`, `kind`, `helm` and `kubectl`, installs the charts from Phase 7a, and drives k12r through its own HTTP API and the in-process `internal/cli` login (its `OpenBrowser` hook performs the web half of the login with an HTTP client). Two kind clusters: **hub** (manager, PostgreSQL, and also a target) and **edge** (a target that dials the hub's tunnel across the docker network).

**Tech Stack:** Go 1.26 (`testing`, `os/exec`, `net/http`, `golang.org/x/net/websocket` already an indirect dependency), kind v0.33, Helm 4, kubectl, GitHub Actions on `ubuntu-latest`.

**Spec:** `docs/superpowers/specs/2026-12-08-k12r-design.md` (section 7 "E2E": kind with manager + 2 clusters; create User/Group/RolePermission → `k12r login` → `kubectl get pods` allowed, `kubectl delete` denied → access request approved and expiring → audit checked). Charts: `docs/superpowers/plans/2026-12-10-k12r-phase7a-helm-charts.md` (merged first).

## Global Constraints

- Go 1.26. Commits in English ending with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`. Do not push.
- The e2e test is `//go:build e2e` and is **never** part of `make test` or `go test ./...`. It needs Docker, kind, helm and kubectl; it fails fast with a clear message if one is missing.
- **Never touch the user's own clusters, contexts or containers.** The test creates only clusters named `k12r-e2e-hub` and `k12r-e2e-edge`, uses its own kubeconfig files in `t.TempDir()` (`kind export kubeconfig --kubeconfig <file>`; never read or write `~/.kube/config`; set `KUBECONFIG` explicitly on every subprocess), deletes those two clusters at the end (and before starting, if a previous run left them), and does not stop or reuse anything else. `K12R_E2E_KEEP=1` skips the final deletion for debugging.
- k12r's own kubeconfig and certificate are written by `k12r login`/`k12r use` into a temp `HOME`/XDG dir (see `internal/cli/paths.go` for what it honors), never the real one.
- Credentials in this test are generated or fixed test values for these throwaway clusters. Do not print the initial admin password or tokens to the test log.
- Waiting uses polling helpers with timeouts, never fixed sleeps, except the expiry wait which polls until denial or a 4-minute deadline.
- Documentation is in Portuguese (like the README), commits and code identifiers in English.
- Out of scope: Playwright, load tests, upgrade tests, publishing images or charts, Windows/macOS runners.

## File Structure

| Path | Responsibility |
|---|---|
| `test/e2e/env_test.go` | tools check, kind clusters, image build/load, chart installs, kubeconfigs |
| `test/e2e/k12r_test.go` | HTTP client for the API (session, CSRF), in-process login, `kubectl` helper |
| `test/e2e/scenario_test.go` | the scenario, `TestEndToEnd` |
| `test/e2e/testdata/kind-hub.yaml` | kind config with the hub's port mappings |
| `test/e2e/testdata/workloads.yaml` | namespace `apps`, a `sleep` pod |
| `Makefile` | `test-e2e` |
| `.github/workflows/e2e.yml` | runs it in CI |
| `internal/proxy/proxy.go` | only if the exec handshake needs the Origin fix (Task 2) |
| `docs/instalacao.md`, `docs/operacao.md`, `docs/seguranca.md`, `README.md` | documentation |

---

### Task 1: Environment — two kind clusters with both charts installed

**Files:**
- Create: `test/e2e/env_test.go`, `test/e2e/testdata/kind-hub.yaml`, `test/e2e/testdata/workloads.yaml`
- Modify: `Makefile`

**Interfaces:**
- Consumes: the charts (`deploy/helm/k12r-manager`, `deploy/helm/k12r-agent`), `Dockerfile`, `internal/auth.InitialAdminSecret` (`k12r-initial-admin`) is **not** used by the scenario (see Task 2: a fixed test admin password is set with `k12r admin set-password`; read `cmd/k12r/cli.go` for how it takes the password, it reads one line from stdin when not a terminal).
- Produces, used by Task 2:

```go
type cluster struct {
	name       string // kind cluster name
	kubeconfig string // file in a temp dir
}

type env struct {
	t       *testing.T
	hub     cluster
	edge    cluster
	baseURL string // https://localhost:30443, how the host reaches the manager
	caFile  string // the k12r CA PEM
	home    string // temp HOME for k12r/kubectl state
}

func setup(t *testing.T) *env             // does everything below, registers cleanup
func (e *env) kubectl(c cluster, args ...string) (string, error) // runs kubectl --kubeconfig, returns combined output
func (e *env) mustKubectl(c cluster, args ...string) string
func waitFor(t *testing.T, what string, timeout time.Duration, f func() (bool, string)) // polls every 2s, fails with the last message
```

`testdata/kind-hub.yaml`: a single control-plane node with `extraPortMappings` for `containerPort: 30443` → `hostPort: 30443` and `containerPort: 30743` → `hostPort: 30743` (both TCP, `listenAddress: 127.0.0.1`). The edge cluster uses the default config.

`testdata/workloads.yaml`: Namespace `apps`; Pod `sleeper` with `image: busybox:1.37`, `command: [sleep, "3600"]`, `imagePullPolicy: IfNotPresent`, `securityContext.runAsNonRoot: true`, `runAsUser: 1000`; the same pod name must work on both clusters.

- [ ] **Step 1: Write the setup test** `TestMain`-free: add `TestSetupOnly` in `env_test.go` (tagged `e2e`) that calls `setup(t)` and asserts: both clusters answer `kubectl get nodes`, the manager Deployment is `Available` on the hub, `curl`-like GET `https://localhost:30443/healthz`... use the manager's real health path: the console answers `GET /api/v1/...`; a safe check is `GET /ca.crt` returning a PEM (200) over TLS with `InsecureSkipVerify` for that first fetch only, after which `caFile` is saved and later requests verify against it. Skip nothing silently: if a tool is missing, `t.Fatalf("e2e needs %s on the PATH", tool)`.
- [ ] **Step 2: Run it to see it fail:** `go test -tags e2e ./test/e2e -run TestSetupOnly -count=1 -timeout 15m` → compile error (no `setup`).
- [ ] **Step 3: Implement `setup`** in this order, each step with a clear `t.Fatalf` message that includes the command output:
  1. Check `docker`, `kind`, `helm`, `kubectl` with `exec.LookPath`.
  2. Delete leftover `k12r-e2e-hub`/`k12r-e2e-edge` (`kind delete cluster --name …`, ignoring "not found"). Register `t.Cleanup` that deletes them unless `K12R_E2E_KEEP=1`.
  3. `docker build -t k12r:e2e .` from the repo root (find the root by walking up to `go.mod`), then `docker pull busybox:1.37` on the host (so kind needs no registry access).
  4. `kind create cluster --name k12r-e2e-hub --config testdata/kind-hub.yaml --kubeconfig <hub kubeconfig>`; `kind create cluster --name k12r-e2e-edge --kubeconfig <edge kubeconfig>`. Run both **concurrently** with `errgroup`-style goroutines (`sync.WaitGroup` plus error channel).
  5. `kind load docker-image k12r:e2e busybox:1.37 --name <each>`.
  6. Find the hub node's IP on the docker network: `docker inspect k12r-e2e-hub-control-plane --format '{{(index .NetworkSettings.Networks "kind").IPAddress}}'`; the edge agent will dial `<hubIP>:30743`.
  7. `helm upgrade --install k12r ./deploy/helm/k12r-manager -n k12r-system --create-namespace --kubeconfig <hub> --wait --timeout 5m` with `--set image.repository=k12r,image.tag=e2e,image.pullPolicy=Never,postgresql.enabled=true,externalUrl=https://localhost:30443,service.type=NodePort,service.httpsNodePort=30443,service.tunnelNodePort=30743,tunnelExternalAddress=<hubIP>:30743,config.requireMfaForAdmins=false` and `serverHostnames={localhost,127.0.0.1}`, `tunnelHostnames={<hubIP>,localhost,127.0.0.1}` (Helm needs `\,` escapes inside `--set` lists: pass them with `--set-json` instead, for example `--set-json 'tunnelHostnames=["<hubIP>","localhost","127.0.0.1"]'`). CRDs are installed by Helm from `crds/` on first install.
  8. Fetch the CA: `GET https://localhost:30443/ca.crt` with verification disabled for this one request; write it to `<tmp>/k12r-ca.crt`; from then on verify with it.
  9. `kubectl apply -f testdata/workloads.yaml` on both clusters, wait for pod `sleeper` Ready (`kubectl wait --for=condition=Ready pod/sleeper -n apps --timeout=3m`).
  10. Create the two `Cluster` objects on the hub (`k12r.io/v1alpha1`, kind `Cluster`, namespace `k12r-system`, names `hub` and `edge`; check `api/v1alpha1/cluster_types.go` for the required spec fields) and read each agent token from Secret `<cluster>-agent-token` key `token` (`kubectl get secret -o jsonpath` then base64-decode in Go).
  11. `helm upgrade --install k12r-agent ./deploy/helm/k12r-agent -n k12r-system --create-namespace --kubeconfig <cluster>` on **hub** (`managerAddress=k12r-k12r-manager.k12r-system.svc:7443` using the in-cluster Service DNS name, or whatever name the manager chart renders; add that name to `tunnelHostnames` in step 7) and on **edge** (`managerAddress=<hubIP>:30743`), with `--set-file caCert=<k12r-ca.crt>`, `--set-json`/`--set` for `cluster` and `token`, the same image values, `--wait`.
  12. `waitFor` both Cluster objects to report `status.phase == Connected` (read the exact phase name from `api/v1alpha1/cluster_types.go`).
- [ ] **Step 4: Run:** `go test -tags e2e ./test/e2e -run TestSetupOnly -count=1 -timeout 20m -v` → PASS. Also run `go vet -tags e2e ./test/e2e` and make sure `go test ./...` (without the tag) still builds and does not compile this package.
- [ ] **Step 5: Makefile target:**

```make
##@ End-to-end

.PHONY: test-e2e
test-e2e: ## Run the end-to-end test in kind (needs docker, kind, helm and kubectl; takes several minutes).
	go test -tags e2e ./test/e2e -count=1 -timeout 30m -v
```

- [ ] **Step 6: Commit** `test(e2e): install both charts in two kind clusters`.

---

### Task 2: The scenario, including the console terminal

**Files:**
- Create: `test/e2e/k12r_test.go`, `test/e2e/scenario_test.go`
- Modify (only if needed, see step 7): `internal/proxy/proxy.go`, `internal/proxy/proxy_test.go`

**Interfaces:**
- Consumes: Task 1 `env`, `setup`, `waitFor`, `kubectl`; `internal/cli` (`cli.Login(ctx, cli.LoginOptions{Server, CAFile, Paths, OpenBrowser, Out})`, `cli.Paths`; read `internal/cli/login.go`, `paths.go` and `cli_test.go` for how tests build `Paths`), `internal/apitypes` (`LoginRequest`, `LoginResponse`, the access request DTOs), `internal/integration/management_test.go` for the session and CSRF pattern (`web.signIn`, `web.call`; copy the idea, not the file).
- Produces: `TestEndToEnd`.

`k12r_test.go` contains a small API client (`apiClient`) with a cookie jar and the CA from `env`, `signIn(user, pass)` (handles the CSRF token the way `web.call` does), `call(method, path, in, out) int`, and `login(user, pass) (kubeconfig string)` which runs `cli.Login` in-process with `OpenBrowser` set to a function that GETs the login URL, signs in through the JSON login endpoint (`POST /api/v1/auth/login`, then follows the `next`/redirect the way the login page does: read `internal/api/login.go` to see how an authorize request is completed after sign-in) and ends by requesting the `localhost` callback URL, then `cli.UseCluster`-equivalent: shell out is not available for the CLI inside the test, so call the `k12r use <cluster> --kubeconfig <file>` cobra command through the built binary: build it once with `go build -o <tmp>/k12r ./cmd/k12r` and run it as a subprocess with `HOME` and the cli state dir pointing into the temp dir (check `paths.go` for the env var it honors). `k12r login` itself may also be run as a subprocess with `--no-browser`: pick whichever is simpler once you have read `login.go`, but the certificate must come from the real login flow.

Scenario (`TestEndToEnd`, with `t.Run` steps that stop the test on first failure):

1. **Platform objects.** Using the admin session (`admin` with a fixed test password set by running `k12r admin set-password admin` as a subprocess against the hub kubeconfig, feeding the password on stdin), create through the API: User `alice` (password set the same way), User `bob`, Group `devs` with member `alice`, RolePermission `devs-view` (`clusters` by name `hub` and `edge`, group `devs`, rules `get,list` on `pods` in namespace `apps`), RolePermission `pod-delete` (`requestable: true`, `maxRequestDuration: 5m`, rules `delete` on `pods` in `apps`, approvers users `[bob]`). Wait until `alice`'s `effectivePermissions` lists `devs-view` for both clusters.
2. **Allowed and denied through the proxy.** `login("alice")` and `use hub` → `kubectl get pods -n apps` succeeds and prints `sleeper`; `kubectl delete pod sleeper -n apps` fails with `forbidden` (assert the substring) and the pod still exists on the hub (check with the admin kubeconfig). Repeat the get and the denied delete on `edge` through `use edge`.
3. **Just-in-time access.** As alice (session), `POST /api/v1/accessrequests` for `pod-delete` with duration `1m` and a reason; as bob, `POST …/approve`; wait until `kubectl delete pod sleeper -n apps --context hub` (retry until the RBAC sync lands) **succeeds**; wait until the request becomes `Expired` (poll `GET /api/v1/accessrequests/<name>` as alice, deadline 4 minutes); then recreate the pod on the hub (admin kubeconfig, `workloads.yaml`) and assert that a second delete is **denied** again. (If the first delete leaves the pod terminating, the busybox `sleep` ignores SIGTERM for 30s: use `--wait=false` and a `--grace-period=0 --force` free approach: the assertion is only that the API call is authorized, so also accept the pod disappearing or `deletionTimestamp` being set.)
4. **Audit.** As admin, `GET /api/v1/audit?username=alice&limit=200` and assert events exist for: a `kube.request` with verb `list` and status 200 on cluster `hub`; a `kube.request` with verb `delete`, status 403; `accessrequest.create` by alice and `accessrequest.approve` by bob. (Read `internal/api/audit.go` for the exact query parameters and response shape; audit writes are asynchronous, so poll up to 20s.)
5. **Console route and terminal.** Sign in as alice in the API client (session cookie). `GET /api/v1/clusters/hub/kube/api/v1/namespaces/apps/pods` → 200 listing `sleeper`; `GET …/namespaces/apps/secrets` → 403 with reason `secrets_hidden` in the body. Then the WebSocket: temporarily give alice exec through a new RolePermission `pod-exec` (`create` on `pods/exec`, `get` on `pods`, cluster `hub`, group `devs`), wait for the sync, and open `wss://localhost:30443/api/v1/clusters/hub/kube/api/v1/namespaces/apps/pods/sleeper/exec?command=echo&command=k12r-e2e&stdout=true&tty=true` with `golang.org/x/net/websocket`: `websocket.Config{Location, Origin: https://localhost:30443, Protocol: []string{"v4.channel.k8s.io"}, TlsConfig: <CA pool>, Header: Cookie from the jar}`; read frames until one on channel 1 contains `k12r-e2e` (deadline 30s); assert a channel 3 `Success` status follows. A second dial with `Origin: https://evil.example.com` must be refused with 403 `bad_origin`. Add the audit assertion that a `kube.session.start` with `details.via == "console"` exists for alice.
6. **Cleanup of data** is not needed: the clusters are deleted by `setup`'s cleanup.
7. **If step 5's handshake fails because the API server rejects the browser `Origin`** (symptom: 403 from the cluster side, not `bad_origin`), fix it in `internal/proxy/proxy.go` `rewrite`: when `agentapi.IsUpgrade(pr.In.Header)`, `pr.Out.Header.Del("Origin")`; add a unit test in `proxy_test.go` asserting the upstream saw no `Origin` header for an upgrade request and still saw it for nothing else (kubectl sends none), run `go test ./internal/proxy/... -count=1`, and commit that fix separately as `fix(proxy): drop the browser Origin on upgrades to the API server`.

- [ ] **Step 1: Write the client and the scenario** (all steps above), compile with `go vet -tags e2e ./test/e2e`.
- [ ] **Step 2: Run:** `go test -tags e2e ./test/e2e -run TestEndToEnd -count=1 -timeout 30m -v`. Expected: PASS. Fix the real causes of failures (timing: use `waitFor`; do not add blind sleeps and do not weaken an assertion to pass). Report every product bug you found, even if fixed.
- [ ] **Step 3: Commit** `test(e2e): walk the full access scenario in kind` (plus the separate fix commit from step 7 if it was needed).

---

### Task 3: CI workflow and documentation

**Files:**
- Create: `.github/workflows/e2e.yml`, `docs/instalacao.md`, `docs/operacao.md`, `docs/seguranca.md`
- Modify: `README.md`

**Interfaces:**
- Consumes: chart values from Phase 7a (`deploy/helm/*/values.yaml`), flags from `cmd/k12r/manager.go`, the behaviours verified in Tasks 1–2.
- Produces: nothing for later tasks.

- [ ] **Step 1: Workflow** `e2e.yml`, same conventions as `test.yml` (`permissions: {}`, job permissions `contents: read`, the same pinned `actions/checkout` and `actions/setup-go` SHAs copied from `test.yml`). Trigger on `pull_request` and on `push` to `main` (not on every branch push: it takes minutes), plus `workflow_dispatch`. Steps: checkout, setup-go, `go install sigs.k8s.io/kind@v0.33.0` (no third-party action), `make test-e2e`; `ubuntu-latest` already has docker, kubectl and helm. `timeout-minutes: 40`. On failure upload nothing (no artifact action pinned yet): print `kubectl get pods -A` and manager logs from the hub with `if: failure()` shell steps instead. Validate the YAML with `python3 -c "import yaml,sys; yaml.safe_load(open('.github/workflows/e2e.yml'))"` (or `go run` an equivalent); do not push.
- [ ] **Step 2: `docs/instalacao.md`** (Portuguese): requirements (a hub cluster, PostgreSQL, a DNS name and TLS for the console, tunnel reachability from targets); install the manager with Helm (trial with `postgresql.enabled`, production with `database.existingSecret`), exposing with LoadBalancer/NodePort/ingress, `externalUrl` and `tunnelExternalAddress`, using your own certificate (`tls.existingSecret`); first login with the initial admin (`k12r-initial-admin` Secret) and enrolling TOTP; registering a cluster and installing the agent chart; installing the CLI (`go install` / build from source: the repo has no releases yet) and `k12r login`, `k12r clusters`, `k12r use`; enabling SSO (`oidc.*` values) with the `groups` claim mapping; upgrading (apply `crds/` first). Every command in the document must be one that Task 1 or 2 actually ran or a documented `helm`/`kubectl` call; no invented flags: check each against `--help` or the charts.
- [ ] **Step 3: `docs/operacao.md`**: what to back up (the PostgreSQL database and the Secrets `k12r-ca` and the agent tokens; losing the CA invalidates every issued certificate), the audit log (retention, `auditFailClosed` trade-off), session and certificate lifetimes, disabling a user (immediate effect), access requests and their expiry, troubleshooting (cluster stuck `Pending`/not `Connected`, RBAC sync errors shown on the cluster page, agent logs, `kubectl` 403 versus 401), and what is not supported yet (HA manager replicas, exec session recording, webhook export of the audit log).
- [ ] **Step 4: `docs/seguranca.md`**: threat model in one page: what the manager can do (impersonate through the agent), the agent's RBAC (`escalate`, `bind`, `impersonate`: why and what limits it, objects labeled `k12r.io/managed=true`), the reverse tunnel direction (targets dial out), certificate-only `/k8s/` versus session-only console route, CSRF and `Origin` rules for WebSockets, Secrets hidden from the console, MFA for admins, rate limits, the audit trail, and known limits.
- [ ] **Step 5: README:** replace the "Estado atual" line (Phases 1–7 complete), add a short architecture paragraph, link the three docs and the two charts, mention `make test-e2e`. Keep existing sections that are still true; remove instructions made obsolete by the charts (the manual `Secret` + `kubectl apply -k config/agent` path stays only as the development path, labeled so).
- [ ] **Step 6: Check:** every file path and flag named in the docs exists (`grep` each flag against `cmd/k12r/*.go`, each value against the `values.yaml` files); `go build ./... && go vet -tags e2e ./test/e2e`; `cd web && yarn typecheck && yarn test` (unchanged but must stay green).
- [ ] **Step 7: Commit** `docs: add installation, operation and security guides and the e2e workflow`.
