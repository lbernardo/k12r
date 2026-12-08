# k12r

Plataforma open source para gerenciar o acesso de usuários a clusters Kubernetes —
uma alternativa ao Teleport focada em Kubernetes. Roda como operator num *cluster manager*
(CRDs `Cluster`, `User`, `Group`, `RolePermission` e `AccessRequest`), com proxy,
agentes com túnel reverso e interface web.

Design: [docs/superpowers/specs/2026-12-08-k12r-design.md](docs/superpowers/specs/2026-12-08-k12r-design.md).

> Estado atual: **Fase 1 — Fundação** (CRDs, cálculo de permissões, controllers e PostgreSQL).
> Agente/túnel, proxy, CLI e web chegam nas próximas fases.

## Desenvolvimento

Requisitos: Go 1.26, Docker, kubectl e um cluster local (kind recomendado).

```bash
kind create cluster --name k12r-dev
make install                         # instala os CRDs no contexto atual
eval "$(./hack/dev-postgres.sh)"     # sobe Postgres e exporta K12R_DATABASE_URL
kubectl create namespace k12r-system
make run                             # roda o manager localmente
```

Em outro terminal:

```bash
kubectl apply -k config/samples
kubectl get clusters.k12r.io,users.k12r.io,rolepermissions.k12r.io,accessrequests.k12r.io
kubectl get users.k12r.io alice -o jsonpath='{.status.effectivePermissions}'
```

Aprovar uma AccessRequest (até a API existir):

```bash
kubectl patch accessrequests.k12r.io alice-prod-view --subresource=status --type=merge \
  -p '{"status":{"state":"Approved","reviewedBy":"bob"}}'
```

### Conectar um cluster de destino (agente)

O manager abre o túnel em `:7443` e cria a CA no Secret `k12r-ca` no primeiro boot.
Para cada `Cluster`, o token do agente fica em `k12r-system/<cluster>-agent-token`.

Rodando o agente localmente contra outro cluster (ex.: um segundo kind):

```bash
kubectl -n k12r-system get secret k12r-ca -o jsonpath='{.data.tls\.crt}' | base64 -d > /tmp/k12r-ca.crt
export K12R_AGENT_TOKEN=$(kubectl -n k12r-system get secret dev-br-agent-token -o jsonpath='{.data.token}' | base64 -d)
KUBECONFIG=/tmp/target.kubeconfig go run ./cmd/k12r agent \
  --manager-address localhost:7443 --cluster dev-br --ca-file /tmp/k12r-ca.crt
```

Dentro do cluster: crie o Secret `k12r-agent` (chaves `cluster`, `manager-address`, `token`, `ca.crt`)
em `k12r-system` e aplique `kubectl apply -k config/agent`. O agente precisa de `escalate`/`bind`
em objetos RBAC, mas só cria, altera ou remove objetos com a label `k12r.io/managed=true`.

Testes: `make test` (envtest + Docker para o Postgres).

## Licença

Apache License 2.0.
