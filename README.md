# k12r

**English** · [Português (Brasil)](README.pt-BR.md)

<p align="center"><img src="docs/site/assets/brand/logo.svg" alt="k12r" width="240"></p>

An open-source platform to manage user access to Kubernetes clusters: a Teleport alternative focused on
Kubernetes. It runs as an operator in a *manager cluster* (CRDs `Cluster`, `User`, `Group`,
`RolePermission` and `AccessRequest`), with a proxy, reverse-tunnel agents and a web console.

Design: [docs/superpowers/specs/2026-12-08-k12r-design.md](docs/superpowers/specs/2026-12-08-k12r-design.md) (Portuguese).

> Current state: **phases 1 to 7 complete** (CRDs, controllers, agent/tunnel, proxy, CLI, audit, web console,
> Helm charts and an end-to-end test on kind).

Full documentation, in English and Portuguese with an in-page language switch: open
[docs/site/index.html](docs/site/index.html) in a browser. To edit it, change `docs/site/src/*.html` and run
`node docs/site/build.mjs`.

## Architecture

The manager runs in one cluster (the *hub*) as an operator, with PostgreSQL, and serves the console, the API and
the `kubectl` proxy. Each target cluster runs an agent that opens a reverse tunnel to the manager; user requests
reach the target API server through that tunnel, with impersonation, and RBAC is evaluated at the target.

Guides (in Portuguese; the documentation site above has them in English): [installation](docs/instalacao.md),
[operations](docs/operacao.md) and [security](docs/seguranca.md).
Charts: [`k12r-manager`](deploy/helm/k12r-manager) and [`k12r-agent`](deploy/helm/k12r-agent).

## Installing with Helm

Two charts live in `deploy/helm/`: `k12r-manager` (the manager cluster) and `k12r-agent` (one per target cluster).
The image and the charts are on Docker Hub: image `lbernardo12/k12r`, charts
`oci://registry-1.docker.io/lbernardo12/k12r-manager` and `.../k12r-agent` (the agent uses the same image).
To run your own build, use `./deploy/helm/k12r-manager` (or `k12r-agent`) instead of the chart reference and
set `image.repository` and `image.tag`.

### Manager

Quick trial, with the bundled PostgreSQL (a single instance, no replication or backups):

```bash
helm upgrade --install k12r oci://registry-1.docker.io/lbernardo12/k12r-manager --version 0.5.1 \
  --namespace k12r-system --create-namespace \
  --set externalUrl=https://k12r.example.com \
  --set postgresql.enabled=true
```

Production: use a managed database and an existing Secret with the DSN under the key `url`:

```bash
kubectl -n k12r-system create secret generic k12r-database \
  --from-literal=url='postgres://k12r:password@db.example.com:5432/k12r?sslmode=require'
helm upgrade --install k12r oci://registry-1.docker.io/lbernardo12/k12r-manager --version 0.5.1 \
  --namespace k12r-system --create-namespace \
  --set externalUrl=https://k12r.example.com \
  --set database.existingSecret=k12r-database
```

Initial password of the `admin` user:

```bash
kubectl -n k12r-system get secret k12r-initial-admin -o jsonpath='{.data.password}' | base64 -d; echo
```

The Service exposes HTTPS (8443) and the agent tunnel (7443). To reach them from outside, use
`--set service.type=LoadBalancer` (or `NodePort`, with `service.httpsNodePort` and `service.tunnelNodePort`) and
set the tunnel address with `--set tunnelExternalAddress=k12r.example.com:7443`. For your own certificate use
`tls.existingSecret` (a `kubernetes.io/tls` Secret). `ingress.enabled=true` adds an Ingress for the console only: the CLI, `kubectl` and agents need a direct address (a client certificate does not survive TLS termination): the Service on 8443/7443, or `tcpPassthrough` to serve them on port 443 through Traefik or any Gateway API controller (see the docs).

### Agent

In each target cluster, with kubectl pointing at it, save the k12r CA as `k12r-ca.crt` (the cluster's Agent tab
in the console) and run:

```bash
helm upgrade --install k12r-agent oci://registry-1.docker.io/lbernardo12/k12r-agent --version 0.5.1 \
  --namespace k12r-system --create-namespace \
  --set cluster=<cluster> \
  --set managerAddress=<tunnelAddress> \
  --set token=<token> \
  --set-file caCert=k12r-ca.crt
```

The console shows this command already filled in. With `existingSecret` the agent reads a Secret of yours
(keys `cluster`, `manager-address`, `token` and `ca.crt`).

### Upgrading

Helm does not upgrade the `crds/` directory. On every manager upgrade, apply the CRDs first:

```bash
helm show crds oci://registry-1.docker.io/lbernardo12/k12r-manager --version <version> | kubectl apply -f -
helm upgrade k12r oci://registry-1.docker.io/lbernardo12/k12r-manager --version <version> --namespace k12r-system --reuse-values
```

## Installing the CLI

```bash
brew install lbernardo/k12r/k12r
```

Or download the archive for your OS/architecture (`darwin`, `linux`, `windows` × `amd64`, `arm64`) from the
[latest release](https://github.com/lbernardo/k12r/releases/latest) and verify it against `checksums.txt`
(`sha256sum --ignore-missing -c checksums.txt`). See the documentation site for step-by-step commands.

## Development

Requirements: Go 1.26, Docker, kubectl and a local cluster (kind recommended).

```bash
kind create cluster --name k12r-dev
make install                         # installs the CRDs in the current context
eval "$(./hack/dev-postgres.sh)"     # starts Postgres and exports K12R_DATABASE_URL
kubectl create namespace k12r-system
make run                             # runs the manager locally
```

In another terminal:

```bash
kubectl apply -k config/samples
kubectl get clusters.k12r.io,users.k12r.io,rolepermissions.k12r.io,accessrequests.k12r.io
kubectl get users.k12r.io alice -o jsonpath='{.status.effectivePermissions}'
```

Approving an AccessRequest without the API:

```bash
kubectl patch accessrequests.k12r.io alice-prod-view --subresource=status --type=merge \
  -p '{"status":{"state":"Approved","reviewedBy":"bob"}}'
```

### Connecting a target cluster (agent)

The manager opens the tunnel on `:7443` and creates the CA in the Secret `k12r-ca` on first boot.
For each `Cluster`, the agent token is in `k12r-system/<cluster>-agent-token`.

Running the agent locally against another cluster (for example a second kind cluster):

```bash
kubectl -n k12r-system get secret k12r-ca -o jsonpath='{.data.tls\.crt}' | base64 -d > /tmp/k12r-ca.crt
export K12R_AGENT_TOKEN=$(kubectl -n k12r-system get secret dev-br-agent-token -o jsonpath='{.data.token}' | base64 -d)
KUBECONFIG=/tmp/target.kubeconfig go run ./cmd/k12r-agent \
  --manager-address localhost:7443 --cluster dev-br --ca-file /tmp/k12r-ca.crt
```

Inside a cluster: install the agent chart (see "Installing with Helm"). Only on the development path, create the
Secret `k12r-agent` (keys `cluster`, `manager-address`, `token`, `ca.crt`) in `k12r-system` and apply
`kubectl apply -k config/agent`. The agent needs `escalate`/`bind` on RBAC objects, but it only creates, changes
or removes objects labelled `k12r.io/managed=true`.

### User access (login, kubectl and audit)

On first boot the manager creates the `admin` user and keeps its password in `k12r-system/k12r-initial-admin`:

```bash
kubectl -n k12r-system get secret k12r-initial-admin -o jsonpath='{.data.password}' | base64 -d
```

The manager serves HTTPS on `:8443` (`--listen-address`) with a certificate from the k12r CA for
`--server-hostnames`; in production use `--tls-cert-file`/`--tls-key-file` and `--external-url`.

```bash
k12r init --server https://localhost:8443 --ca-file /tmp/k12r-ca.crt   # saves the server and the CA (asks when run without flags)
# with a publicly trusted certificate (Let's Encrypt, cert-manager), no CA file: k12r init --server https://k12r.example.com
k12r login                          # opens the browser; --no-browser only prints the URL
k12r clusters                       # clusters you can access
k12r use dev-br                     # creates the k12r-dev-br kubeconfig context and switches to it
kubectl get pods -n team-a
k12r passwd                         # changes your local password
k12r admin set-password alice       # an admin sets another local user's password
k12r logout
```

The client certificate is valid for `--cert-ttl` (8h); run `k12r login` again to renew it (the kubeconfig does
not change). k12r forwards requests to the cluster as `k12r:<user>` / `k12r:<group>` through impersonation; RBAC
is still evaluated by the target cluster's API server.

SSO: `--oidc-issuer-url`, `--oidc-client-id` and `K12R_OIDC_CLIENT_SECRET`; callback at
`<external-url>/auth/oidc/callback`. IdP groups (claim `--oidc-groups-claim`) come in through
`Group.spec.oidcGroups`.

Audit: the `audit_events` table in Postgres, kept for `--audit-retention` (90 days). By default the proxy keeps
working if the audit fails; `--audit-fail-closed` makes it answer 503.

MFA: local admins need TOTP (`--require-mfa-for-admins`, on by default). On the next sign-in k12r shows the key
(and the `otpauth://` link) to add to an authenticator app and asks for the code. Users without the admin role
can turn TOTP on through the API (`POST /api/v1/me/mfa`). An admin resets another user's TOTP with
`DELETE /api/v1/users/<name>/mfa`. OIDC users rely on the IdP's MFA.

### Web console

The manager serves the console at `https://<external-url>/`. In the console you can:

- sign in with a password plus TOTP, or with SSO;
- manage clusters (with the agent install command), users, groups and permissions, with a preview of the RBAC that will be applied;
- query the audit log with filters you can share through the URL;
- download a kubeconfig (the key is generated in the browser and only the CSR goes to the server);
- request temporary access, and approve, deny or revoke requests (Access requests).

The console is a React SPA in `web/` (yarn), embedded in the binary by the Go package `web`:

```bash
make web-build build        # builds web/dist and compiles k12r with the console embedded
make web-test               # typecheck + unit tests (Vitest)
```

Without `make web-build` the binary still works: the API and the CLI answer, and `/` shows a page asking for
the console build.

To develop the console with hot reload against a local manager:

```bash
make run                    # manager at https://localhost:8443 (the default --external-url)
make web-dev                # http://localhost:5173
```

The dev server forwards `/api`, `/auth`, `/cli`, `/ca.crt` and `/k8s` to the manager (change the target with
`K12R_API`; the manager must run with an `--external-url` equal to that target). SSO only works when you open the
manager directly, because the IdP redirects back to `--external-url`.

Security keys (Touch ID, Windows Hello, USB keys) as a second factor need `--external-url` to be HTTPS with a
domain name (or `localhost`). The browser signs the page's real origin, which the proxy does not rewrite: with
an `--external-url` on `localhost` the manager already accepts `http://localhost:5173` and
`http://localhost:4173`; for other origins use `--webauthn-origins` (env `K12R_WEBAUTHN_ORIGINS`).

### Management API

The web UI uses the REST API at `/api/v1`, which also serves automation with the CLI's certificate (`~/.k12r/`):

| Resource | Routes | Who |
|---|---|---|
| Sign-in | `POST /api/v1/auth/login`, `POST /api/v1/auth/mfa`, `GET /api/v1/auth/providers` | everyone |
| Profile | `GET /api/v1/me`, `/api/v1/me/mfa*`, `/api/v1/me/sessions` | everyone (web session for MFA) |
| Users, Groups, RolePermissions | `GET/POST /api/v1/<resource>`, `GET/PUT/DELETE /api/v1/<resource>/<name>` | read: admin/viewer; write: admin |
| Clusters | `GET /api/v1/clusters` (everyone), `POST`, `GET/PUT/DELETE /api/v1/clusters/<name>`, `.../agent` (admin), `.../access` | |
| RBAC preview | `POST /api/v1/rolepermissions/preview` | admin/viewer |
| Audit | `GET /api/v1/audit?user=&cluster=&type=&status=4xx&since=&limit=&cursor=`, `GET /api/v1/audit/<id>` | everyone (without a role: only your own events) |
| Settings | `GET /api/v1/settings` | admin |

Updates (`PUT`) need `metadata.resourceVersion`; a conflict answers `409`. Every write produces a
`crd.create`/`crd.update`/`crd.delete` audit event. Install the agent with the token and the CA from
`GET /api/v1/clusters/<name>/agent`; the tunnel address comes from `--tunnel-external-address`.

```bash
CERT=~/.k12r
curl --cacert $CERT/server-ca.crt --cert $CERT/client.crt --key $CERT/client.key \
  https://localhost:8443/api/v1/audit?type=crd.update
```

### Access requests (JIT)

RolePermissions with `requestable: true` can be requested by any user, for up to `maxRequestDuration`.
Approvers are the users in `approvers.users`, the members of `approvers.groups` and admins (nobody approves their
own request). An approval grants access at once and it expires on its own; approvers and admins can revoke it
earlier, and the requester can cancel while it is `Pending`.

```bash
curl -sk -b cookies https://localhost:8443/api/v1/requestable-permissions
curl -sk -b cookies -X POST https://localhost:8443/api/v1/accessrequests -H 'X-CSRF-Token: …' \
  -d '{"rolePermission":"prod-view","duration":"2h","reason":"INC-1234"}'
curl -sk -b cookies 'https://localhost:8443/api/v1/accessrequests?scope=review&state=Pending'
curl -sk -b cookies -X POST https://localhost:8443/api/v1/accessrequests/<name>/approve -H 'X-CSRF-Token: …' -d '{"comment":"ok"}'
```

Audit events: `accessrequest.create`, `.approve`, `.deny` and `.revoke`. Automatic expiry shows in the request's
`state`, not in the audit log.

### Console access to clusters

The console reads resources, logs and opens terminals with the browser session, through
`GET /api/v1/clusters/<cluster>/kube/<Kubernetes API path>`. It is the same impersonation, the same RBAC and the
same audit as `kubectl` (events with `details.via = "console"`). What changes: read-only (GET), never Secrets, no
`proxy`, and upgrades (WebSocket) only for `pods/exec` and only from the console itself (an `Origin` check). To use
the dev server (`make web-dev`) as the origin, pass `--webauthn-origins http://localhost:5173` to the manager.

On a cluster's page, the "Resources" tab lists pods, workloads, services and events (no Secrets), opens each
object's YAML and, for pods, streams the logs and opens a terminal (xterm.js). The terminal needs `get` and
`create` on `pods/exec` in the user's RBAC in the cluster, and the dev server needs `ws: true` in its proxy
(already set in `web/vite.config.ts`).

Tests: `make test` (envtest + Docker for Postgres). End-to-end test with two kind clusters and both charts:
`make test-e2e` (needs docker, kind, helm and kubectl; takes several minutes; runs in CI in
`.github/workflows/e2e.yml`).

## License

Apache License 2.0.
