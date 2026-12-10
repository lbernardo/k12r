# k12r Phase 7a — Helm Charts Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Install k12r with Helm: a `k12r-manager` chart for the hub cluster and a `k12r-agent` chart for every target cluster, replacing the kustomize snippets and the hand-typed `kubectl` commands.

**Architecture:** Two charts under `deploy/helm/`. The manager chart renders the CRDs (`crds/`, copied from `config/crd/bases` by a make target and checked for drift), RBAC, ServiceAccount, Deployment, Services, a database Secret and an optional single-instance PostgreSQL. The agent chart renders the agent's Secret, RBAC and Deployment. Rendering is tested by a Go test that runs `helm template` and parses the YAML, so the tests need no cluster.

**Tech Stack:** Helm 4 (`helm` is on the PATH here), Go 1.26 test using `sigs.k8s.io/yaml` and `k8s.io/api` types (already in `go.mod`), Make, GitHub Actions.

**Spec:** `docs/superpowers/specs/2026-12-08-k12r-design.md` (section 6 layout: `deploy/helm/` with `k12r-manager` and `k12r-agent`; section 3 "Configuração vem de ConfigMap + Secret do Helm"). The end-to-end test that installs these charts in kind is plan 7b.

## Global Constraints

- Go 1.26. Commits in English ending with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`. Do not push.
- Decisions already made with the user: PostgreSQL is **optional and bundled** (`postgresql.enabled`, single replica, no HA or backup, documented as such); production is expected to use `database.existingSecret`. No release or publishing in this phase. No Ingress template: the manager serves HTTPS itself and the tunnel is gRPC over TLS, so both are exposed as Services (`ClusterIP`, `NodePort` or `LoadBalancer`) and the user brings their own ingress if they want one.
- Do not edit generated files (`config/crd/bases/*`, `config/rbac/role.yaml`). The chart's CRDs and ClusterRole are **copies** produced by `make helm-sync` from them, never hand-edited.
- Images: the default `image.repository` is `k12r` and `image.tag` defaults to the chart `appVersion`. The agent and manager use the **same image** (`/k12r manager|agent`).
- Pod security: both Deployments run non-root with `readOnlyRootFilesystem`, `allowPrivilegeEscalation: false`, dropped capabilities and `RuntimeDefault` seccomp (like `config/manager/manager.yaml` and `config/agent/deployment.yaml` today). The manager gets an `emptyDir` at `/tmp`.
- The manager's flags and env are the ones in `cmd/k12r/manager.go` (`--external-url`, `--tunnel-external-address`, `--tunnel-hostnames`, `--server-hostnames`, `--tls-cert-file`, `--tls-key-file`, `--cert-ttl`, `--session-ttl`, `--audit-retention`, `--audit-fail-closed`, `--require-mfa-for-admins`, `--leader-elect`, `--metrics-bind-address`, `--metrics-secure`, `--health-probe-bind-address`, `--oidc-*`, env `K12R_DATABASE_URL`, `POD_NAMESPACE`, `K12R_OIDC_CLIENT_SECRET`). Read the file before writing templates and use the exact flag names.
- The agent's flags and env are in `cmd/k12r/agent.go` (`K12R_CLUSTER`, `K12R_MANAGER_ADDRESS`, `K12R_AGENT_TOKEN`, `--ca-file` default `/etc/k12r/ca.crt`, `--server-name`).
- Out of scope: Helm chart publishing, a `values.schema.json`, NetworkPolicies, PodDisruptionBudgets, multiple manager replicas (leader election stays available but replicas default to 1).

## File Structure

| Path | Responsibility |
|---|---|
| `deploy/helm/k12r-manager/Chart.yaml`, `values.yaml` | chart metadata and defaults |
| `deploy/helm/k12r-manager/crds/*.yaml` | copies of `config/crd/bases` (`make helm-sync`) |
| `deploy/helm/k12r-manager/templates/*` | helpers, ServiceAccount, RBAC, Deployment, Services, database Secret, PostgreSQL |
| `deploy/helm/k12r-agent/Chart.yaml`, `values.yaml`, `templates/*` | agent chart |
| `deploy/helm/helm_test.go` | `helm template` tests for both charts |
| `Makefile` | `helm-sync`, `helm-lint`, `helm-test` |
| `.github/workflows/helm.yml` | lint, render tests and drift check |
| `web/src/features/clusters/agent.ts` (+ test) | install command uses the agent chart |
| `README.md` | install section |

---

### Task 1: The `k12r-manager` chart

**Files:**
- Create: `deploy/helm/k12r-manager/Chart.yaml`, `values.yaml`, `.helmignore`, `templates/_helpers.tpl`, `templates/serviceaccount.yaml`, `templates/rbac.yaml`, `templates/deployment.yaml`, `templates/service.yaml`, `templates/database-secret.yaml`, `templates/postgresql.yaml`, `templates/NOTES.txt`, `crds/*.yaml`
- Create: `deploy/helm/helm_test.go` (manager cases here; Task 2 adds agent cases)
- Modify: `Makefile`

**Interfaces:**
- Consumes: `config/crd/bases/*.yaml`, `config/rbac/{role,leader_election_role,metrics_auth_role}.yaml` as the source of truth for rules.
- Produces:
  - Release-scoped names: `{{ include "k12r-manager.fullname" . }}` = release name when it contains `k12r`, else `<release>-k12r`.
  - Services `<fullname>` (port `https` 8443, port `tunnel` 7443) with `service.type`, `service.httpsNodePort`, `service.tunnelNodePort`.
  - Database Secret `<fullname>-database` (key `url`) unless `database.existingSecret` is set.
  - `make helm-sync` copies the CRDs.
  - A Go helper `render(t, chart string, sets ...string) []map[string]any` in `helm_test.go` that runs `helm template rel ./<chart> -n k12r-system --set …` and returns the parsed documents, skipping the test when `helm` is not on the PATH.

`values.yaml` (write exactly these keys; later tasks and docs rely on them):

```yaml
image:
  repository: k12r
  tag: ""            # defaults to the chart appVersion
  pullPolicy: IfNotPresent
imagePullSecrets: []

# Where users reach k12r. Required: it must be an https URL.
externalUrl: https://k12r.example.com

# host:port agents use to reach the tunnel. Empty: the host of externalUrl with the tunnel port.
tunnelExternalAddress: ""
# Extra DNS names or IPs in the tunnel and HTTPS certificates issued by the k12r CA.
tunnelHostnames: [localhost, 127.0.0.1]
serverHostnames: [localhost, 127.0.0.1]

# Serve HTTPS with your own certificate (a kubernetes.io/tls Secret) instead of one issued by the k12r CA.
tls:
  existingSecret: ""

database:
  url: ""            # postgres://user:pass@host:5432/db?sslmode=require (stored in a Secret)
  existingSecret: "" # a Secret with the DSN in key `url`; wins over database.url

# A single PostgreSQL instance for trials: no replication, no backups.
postgresql:
  enabled: false
  image: postgres:17-alpine
  storage: 5Gi
  storageClassName: ""
  auth:
    username: k12r
    password: ""     # generated when empty and kept across upgrades
    database: k12r

config:
  certTtl: 8h
  sessionTtl: 12h
  auditRetention: 2160h
  auditFailClosed: false
  requireMfaForAdmins: true
  leaderElect: false
  webauthnOrigins: []

oidc:
  issuerUrl: ""
  clientId: ""
  clientSecretExistingSecret: ""  # Secret with the client secret in key `client-secret`
  groupsClaim: groups
  autoProvision: true
  scopes: [openid, email, profile]

service:
  type: ClusterIP
  httpsNodePort: null
  tunnelNodePort: null
  annotations: {}

replicaCount: 1
resources:
  requests: {cpu: 50m, memory: 96Mi}
  limits: {memory: 256Mi}
nodeSelector: {}
tolerations: []
affinity: {}
podAnnotations: {}
extraArgs: []
```

- [ ] **Step 1: Write the failing tests** in `deploy/helm/helm_test.go` (package `helm_test`). The helper:

```go
package helm_test

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func render(t *testing.T, chart string, sets ...string) []map[string]any {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	args := []string{"template", "rel", "./" + chart, "-n", "k12r-system"}
	for _, s := range sets {
		args = append(args, "--set", s)
	}
	cmd := exec.Command("helm", args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm %v: %v\n%s", args, err, errb.String())
	}
	var docs []map[string]any
	for _, part := range strings.Split(out.String(), "\n---") {
		var m map[string]any
		if err := yaml.Unmarshal([]byte(part), &m); err != nil || len(m) == 0 {
			continue
		}
		docs = append(docs, m)
	}
	return docs
}

func find(docs []map[string]any, kind, name string) map[string]any {
	for _, d := range docs {
		meta, _ := d["metadata"].(map[string]any)
		if d["kind"] == kind && (name == "" || meta["name"] == name) {
			return d
		}
	}
	return nil
}

// get walks a path of map keys and slice indexes such as "spec.template.spec.containers.0.args".
func get(t *testing.T, doc map[string]any, path string) any {
	t.Helper()
	var cur any = doc
	for _, p := range strings.Split(path, ".") {
		switch v := cur.(type) {
		case map[string]any:
			cur = v[p]
		case []any:
			i := 0
			for _, c := range p {
				i = i*10 + int(c-'0')
			}
			if i >= len(v) {
				return nil
			}
			cur = v[i]
		default:
			return nil
		}
	}
	return cur
}
```

Manager test cases (each as its own `Test…`):
1. `TestManagerDefaults`: with `--set database.url=postgres://u:p@db/k12r` there is a Deployment `rel-k12r-manager`… use `find(docs, "Deployment", "")`; its container args contain `--external-url=https://k12r.example.com`, `--health-probe-bind-address=:8081`, `--namespace` is NOT passed (env `POD_NAMESPACE` comes from the downward API); env `K12R_DATABASE_URL` is a `secretKeyRef` to a Secret that exists in the output with key `url`; the pod has `runAsNonRoot: true` and the container `readOnlyRootFilesystem: true`; a Service with ports named `https` (8443) and `tunnel` (7443); the five CRDs are **not** in the output (Helm installs `crds/` separately, `helm template` omits them unless `--include-crds`), so a separate test below checks the files.
2. `TestManagerRequiresADatabase`: with no database value, `helm template` fails with a message containing `database.url`, `database.existingSecret` or `postgresql.enabled` (use `required`/`fail` in the helper template). Write this test with `exec.Command` directly (the `render` helper fails the test on error).
3. `TestManagerExistingSecretWins`: `database.existingSecret=my-db` and `database.url=x` renders no `<fullname>-database` Secret and the env references `my-db`.
4. `TestManagerPostgresql`: `postgresql.enabled=true` renders a StatefulSet with `postgres:17-alpine`, a Service, a Secret with the password (non-empty, generated with `randAlphaNum 24` and preserved with `lookup` on upgrade), and the manager's DSN secret `url` equals `postgres://k12r:<password>@<fullname>-postgresql:5432/k12r?sslmode=disable` (assert prefix and suffix, not the password).
5. `TestManagerConfigFlows`: `--set externalUrl=https://k.example.com,tunnelExternalAddress=k.example.com:30743,config.auditFailClosed=true,config.leaderElect=true,config.requireMfaForAdmins=false,tunnelHostnames={a.example.com,10.0.0.1}` yields args `--external-url=https://k.example.com`, `--tunnel-external-address=k.example.com:30743`, `--audit-fail-closed=true`, `--leader-elect=true`, `--require-mfa-for-admins=false`, and one `--tunnel-hostnames=a.example.com,10.0.0.1`.
6. `TestManagerTLSSecret`: `tls.existingSecret=my-tls` mounts it read-only at `/etc/k12r/tls` and adds `--tls-cert-file=/etc/k12r/tls/tls.crt` and `--tls-key-file=/etc/k12r/tls/tls.key`.
7. `TestManagerOIDC`: with `oidc.issuerUrl=https://idp.example.com,oidc.clientId=k12r,oidc.clientSecretExistingSecret=idp` the args contain `--oidc-issuer-url=…` and `--oidc-client-id=k12r`, and env `K12R_OIDC_CLIENT_SECRET` references Secret `idp` key `client-secret`; without `issuerUrl` none of those appear.
8. `TestManagerRBAC`: the ClusterRole rules equal those of `config/rbac/role.yaml` (parse both with `sigs.k8s.io/yaml` into `[]rbacv1.PolicyRule` and `reflect.DeepEqual` after sorting is **not** needed: `make helm-sync` copies the rules in the same order); a namespaced Role grants leader election (`config/rbac/leader_election_role.yaml`) only when `config.leaderElect=true`; the metrics-auth ClusterRole is rendered only when `config.metricsSecure=true` is set together with `metrics.address` (add values `metrics.address: "0"` and `metrics.secure: true`, and pass `--metrics-bind-address` / `--metrics-secure` accordingly; default `0` disables metrics).
9. `TestManagerCRDsMatchTheGeneratedOnes`: every `config/crd/bases/*.yaml` has an identical file in `deploy/helm/k12r-manager/crds/` (read both, compare bytes). This is the drift check and does not need helm.

- [ ] **Step 2: Run to see failure:** `go test ./deploy/helm/... -count=1` → FAIL (no chart).

- [ ] **Step 3: Implement.**
  - `Chart.yaml`: `apiVersion: v2`, `name: k12r-manager`, `type: application`, `version: 0.1.0`, `appVersion: "0.1.0"`, description "k12r manager: API, web console, kube proxy and tunnel".
  - `Makefile`: add

```make
##@ Helm

HELM ?= helm
HELM_CRDS = deploy/helm/k12r-manager/crds

.PHONY: helm-sync
helm-sync: manifests ## Copy the generated CRDs into the manager chart.
	mkdir -p $(HELM_CRDS)
	cp config/crd/bases/*.yaml $(HELM_CRDS)/

.PHONY: helm-lint
helm-lint: ## Lint both charts.
	$(HELM) lint deploy/helm/k12r-manager --set database.url=postgres://u:p@db/k12r
	$(HELM) lint deploy/helm/k12r-agent --set cluster=dev,managerAddress=k12r.example.com:7443,token=t,caCert=ca

.PHONY: helm-test
helm-test: ## Render the charts and check the result.
	go test ./deploy/helm/... -count=1
```

  Run `make helm-sync` to create `crds/`.
  - `rbac.yaml`: ClusterRole `<fullname>` with the rules copied from `config/rbac/role.yaml` (copy the YAML text; the drift is guarded by test 8), ClusterRoleBinding to the ServiceAccount in `{{ .Release.Namespace }}`; leader-election Role/RoleBinding gated on `config.leaderElect`; metrics-auth ClusterRole/Binding (rules from `config/rbac/metrics_auth_role.yaml`) gated on `metrics.secure`.
  - `deployment.yaml`: one container `manager`, `command` omitted (the image entrypoint is `/k12r manager`), args built from values (omit empty ones; booleans always passed explicitly so defaults can change), probes on `/healthz` and `/readyz` at port 8081, ports `health` 8081, `https` 8443, `tunnel` 7443, `volumeMounts` for `/tmp` and, when `tls.existingSecret` is set, `/etc/k12r/tls`; `strategy: Recreate` when `leaderElect` is false (a second pod would fight over the CA bootstrap), else `RollingUpdate`.
  - `_helpers.tpl`: `k12r-manager.fullname`, `k12r-manager.labels`, `k12r-manager.selectorLabels`, `k12r-manager.databaseSecretName` (existingSecret, else `<fullname>-database`), `k12r-manager.image`. The database check lives in the Secret template: `{{- if and (not .Values.database.existingSecret) (not .Values.postgresql.enabled) }}{{ required "set database.url, database.existingSecret or postgresql.enabled" .Values.database.url }}{{ end }}`.
  - `postgresql.yaml` (all gated on `postgresql.enabled`): Secret `<fullname>-postgresql` with `password` (from `lookup` of the existing Secret, else `randAlphaNum 24`, or `postgresql.auth.password` when set), headless-less ClusterIP Service on 5432, StatefulSet with `volumeClaimTemplates` of `postgresql.storage`, `PGDATA=/var/lib/postgresql/data/pgdata`, `readinessProbe` `pg_isready`, non-root (`runAsUser: 70` for the alpine image, `fsGroup: 70`); the DSN Secret (`<fullname>-database`) is then rendered with the generated password.
  - `NOTES.txt`: how to read the initial admin password (`kubectl -n {{ .Release.Namespace }} get secret <name> …`; the Secret name is `auth.InitialAdminSecret`, check `internal/auth` for the exact name and key) and the URL.

- [ ] **Step 4: Run to see them pass:** `go test ./deploy/helm/... -count=1 && make helm-lint` (the agent half of `helm-lint` is added in Task 2; for now run only the manager lint line).
- [ ] **Step 5: Commit** `feat(helm): add the k12r-manager chart`.

---

### Task 2: The `k12r-agent` chart

**Files:**
- Create: `deploy/helm/k12r-agent/Chart.yaml`, `values.yaml`, `.helmignore`, `templates/_helpers.tpl`, `templates/serviceaccount.yaml`, `templates/rbac.yaml`, `templates/secret.yaml`, `templates/deployment.yaml`, `templates/NOTES.txt`
- Modify: `deploy/helm/helm_test.go`

**Interfaces:**
- Consumes: `render`, `find`, `get` from Task 1; `config/agent/rbac.yaml` rules.
- Produces: `values.yaml` keys `cluster`, `managerAddress`, `token`, `caCert`, `existingSecret`, `image.*`, `serverName`.

`values.yaml`:

```yaml
image:
  repository: k12r
  tag: ""
  pullPolicy: IfNotPresent
imagePullSecrets: []

cluster: ""            # the k12r Cluster name this agent serves
managerAddress: ""     # host:port of the tunnel, as shown on the cluster's Agent tab
token: ""              # agent token (stored in a Secret)
caCert: ""             # PEM of the k12r CA (`/ca.crt` of the manager, or the cluster's Agent tab)
existingSecret: ""     # a Secret with keys cluster, manager-address, token and ca.crt; wins over the four above
serverName: ""         # override the manager's TLS server name

resources:
  requests: {cpu: 10m, memory: 32Mi}
  limits: {memory: 128Mi}
nodeSelector: {}
tolerations: []
affinity: {}
```

- [ ] **Step 1: Failing tests** in `helm_test.go`:
  1. `TestAgentDefaults`: with `cluster=dev,managerAddress=k12r.example.com:7443,token=tkn,caCert=PEM` there is a Secret `rel-k12r-agent` (check the exact name from the helper) with `stringData` keys `cluster`, `manager-address`, `token`, `ca.crt`; a Deployment whose env reads those keys through `secretKeyRef` (`K12R_CLUSTER`, `K12R_MANAGER_ADDRESS`, `K12R_AGENT_TOKEN`), mounts `ca.crt` at `/etc/k12r/ca.crt`, runs `args: [agent]` with `command: [/k12r]`, non-root, read-only root filesystem; a ServiceAccount; a ClusterRole whose rules equal those in `config/agent/rbac.yaml` (including `escalate`, `bind` and `impersonate`) and a binding to the ServiceAccount in the release namespace.
  2. `TestAgentExistingSecret`: with `existingSecret=mine` no Secret is rendered and the Deployment references `mine`.
  3. `TestAgentRequiresItsSettings`: no values → failure naming `cluster`; `cluster` set but no `managerAddress` → failure naming `managerAddress`; no `token` and no `existingSecret` → failure naming `token`; no `caCert` → failure naming `caCert`.
  4. `TestAgentServerName`: `serverName=k12r.internal` adds `--server-name=k12r.internal`.
- [ ] **Step 2: Run to see failure.**
- [ ] **Step 3: Implement.** Copy the Deployment spec from `config/agent/deployment.yaml` into the template with values; the ClusterRole text from `config/agent/rbac.yaml`; `required` calls in `secret.yaml` (skipped when `existingSecret` is set). Add the agent line to `helm-lint` in the Makefile (already shown in Task 1).
- [ ] **Step 4: Run:** `go test ./deploy/helm/... -count=1 && make helm-lint`.
- [ ] **Step 5: Commit** `feat(helm): add the k12r-agent chart`.

---

### Task 3: Use the charts everywhere users install k12r

**Files:**
- Create: `.github/workflows/helm.yml`
- Modify: `web/src/features/clusters/agent.ts`, `web/src/features/clusters/AgentInstall.tsx` (only if the text mentions `config/agent`), their tests, `README.md`, `config/agent/` (keep: still used for dev; add a one-line comment pointing to the chart)

**Interfaces:**
- Consumes: the charts' value names from Tasks 1–2.
- Produces: `agentCommands(a: AgentInstall): string` returning the Helm command below; unchanged signature.

New `agentCommands` output (write the test first, in the existing `agent.test.ts` or the AgentInstall test, whichever asserts the old text; update its expectation):

```
helm upgrade --install k12r-agent ./deploy/helm/k12r-agent \
  --namespace k12r-system --create-namespace \
  --set cluster=<cluster> \
  --set managerAddress=<tunnelAddress> \
  --set token=<token> \
  --set-file caCert=k12r-ca.crt
```

with `shellQuote` still applied to values. If the page tells the user to save the CA as `k12r-ca.crt`, keep that text; mention the chart path is relative to a checkout of the repository until charts are published.

- [ ] **Step 1: Failing test** for `agentCommands` (new expectation above); run `cd web && yarn test src/features/clusters` and see it fail.
- [ ] **Step 2: Implement** the new output; `yarn typecheck && yarn test`.
- [ ] **Step 3: Workflow** `.github/workflows/helm.yml`, same style as `test.yml` (pinned `actions/checkout` and `actions/setup-go` SHAs copied from it, `permissions: {}`, job permissions `contents: read`): steps checkout, setup-go, `make helm-sync` followed by `git diff --exit-code deploy/helm` (drift check), `make helm-lint`, `make helm-test`. `helm` is preinstalled on `ubuntu-latest`. No third-party actions.
- [ ] **Step 4: README** (Portuguese): a section "Instalação com Helm" with: namespace creation implied by `--create-namespace`; manager install with `--set externalUrl=… --set postgresql.enabled=true` (trial) and with `--set database.existingSecret=…` (production); reading the initial admin password; exposing with `service.type=LoadBalancer|NodePort` and `tunnelExternalAddress`; installing the agent with the command above; upgrade note that Helm does not upgrade `crds/`, so run `kubectl apply -f deploy/helm/k12r-manager/crds` first on upgrades. Update the "Estado atual" line.
- [ ] **Step 5: Verify:** `make helm-sync && git status --short deploy` shows no diff; `make helm-lint && make helm-test`; `cd web && yarn typecheck && yarn test`; `go build ./...`.
- [ ] **Step 6: Commit** `feat(helm): install agents and docs with the charts`.
