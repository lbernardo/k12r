# k12r

[English](README.md) · **Português (Brasil)**

Plataforma open source para gerenciar o acesso de usuários a clusters Kubernetes —
uma alternativa ao Teleport focada em Kubernetes. Roda como operator num *cluster manager*
(CRDs `Cluster`, `User`, `Group`, `RolePermission` e `AccessRequest`), com proxy,
agentes com túnel reverso e interface web.

Design: [docs/superpowers/specs/2026-12-08-k12r-design.md](docs/superpowers/specs/2026-12-08-k12r-design.md).

> Estado atual: **Fases 1 a 7 completas** (CRDs, controllers, agente/túnel, proxy, CLI, audit, console web,
> charts Helm e teste end-to-end em kind).

Documentação completa (inglês e português, com troca de idioma na página): abra [docs/site/index.html](docs/site/index.html)
no navegador (`?lang=pt-BR` abre em português). Para editar, altere `docs/site/src/*.html` e rode `node docs/site/build.mjs`.

## Arquitetura

O manager roda num cluster (o *hub*) como operator, com PostgreSQL, e serve o console, a API e o proxy do
`kubectl`. Cada cluster de destino roda um agente que abre um túnel reverso até o manager; as requisições dos
usuários chegam ao apiserver de destino por esse túnel, com *impersonation*, e o RBAC é avaliado no destino.

Guias: [instalação](docs/instalacao.md), [operação](docs/operacao.md) e [segurança](docs/seguranca.md).
Charts: [`k12r-manager`](deploy/helm/k12r-manager) e [`k12r-agent`](deploy/helm/k12r-agent).

## Instalação com Helm

Dois charts em `deploy/helm/`: `k12r-manager` (cluster manager) e `k12r-agent` (um por cluster de destino).
Imagem e charts estão no Docker Hub: imagem `lbernardo12/k12r` e charts
`oci://registry-1.docker.io/lbernardo12/k12r-manager` e `.../k12r-agent` (o agente usa a mesma imagem).
Para usar um build seu, troque o chart por `./deploy/helm/k12r-manager` (ou `k12r-agent`) e ajuste
`image.repository` e `image.tag`.

### Manager

Teste rápido, com o PostgreSQL embutido (instância única, sem replicação nem backup):

```bash
helm upgrade --install k12r oci://registry-1.docker.io/lbernardo12/k12r-manager --version 0.5.1 \
  --namespace k12r-system --create-namespace \
  --set externalUrl=https://k12r.example.com \
  --set postgresql.enabled=true
```

Produção: use um banco gerenciado e um Secret existente com o DSN na chave `url`:

```bash
kubectl -n k12r-system create secret generic k12r-database \
  --from-literal=url='postgres://k12r:senha@db.example.com:5432/k12r?sslmode=require'
helm upgrade --install k12r oci://registry-1.docker.io/lbernardo12/k12r-manager --version 0.5.1 \
  --namespace k12r-system --create-namespace \
  --set externalUrl=https://k12r.example.com \
  --set database.existingSecret=k12r-database
```

Senha inicial do usuário `admin`:

```bash
kubectl -n k12r-system get secret k12r-initial-admin -o jsonpath='{.data.password}' | base64 -d; echo
```

O Service expõe o HTTPS (8443) e o túnel dos agentes (7443). Para alcançá-los de fora, use
`--set service.type=LoadBalancer` (ou `NodePort`, com `service.httpsNodePort` e `service.tunnelNodePort`) e
informe o endereço do túnel com `--set tunnelExternalAddress=k12r.example.com:7443`. Para um certificado
próprio use `tls.existingSecret` (Secret `kubernetes.io/tls`). `ingress.enabled=true` cria um Ingress só para o console: a CLI, o `kubectl` e os agentes precisam de um endereço direto (o certificado de cliente não sobrevive à terminação de TLS): o Service nas portas 8443/7443, ou `tcpPassthrough` para servi-los na porta 443 pelo Traefik ou por qualquer controller da Gateway API (veja os docs).

### Agente

Em cada cluster de destino, com o kubectl apontando para ele, salve a CA do k12r como `k12r-ca.crt`
(aba Agent do cluster no console) e rode:

```bash
helm upgrade --install k12r-agent oci://registry-1.docker.io/lbernardo12/k12r-agent --version 0.5.1 \
  --namespace k12r-system --create-namespace \
  --set cluster=<cluster> \
  --set managerAddress=<tunnelAddress> \
  --set token=<token> \
  --set-file caCert=k12r-ca.crt
```

O console mostra este comando já preenchido. Com `existingSecret` o agente lê um Secret seu
(chaves `cluster`, `manager-address`, `token` e `ca.crt`).

### Atualização

O Helm não atualiza o diretório `crds/`. Em cada atualização do manager, aplique os CRDs antes:

```bash
helm show crds oci://registry-1.docker.io/lbernardo12/k12r-manager --version <versão> | kubectl apply -f -
helm upgrade k12r oci://registry-1.docker.io/lbernardo12/k12r-manager --version <versão> --namespace k12r-system --reuse-values
```

## Instalação da CLI

```bash
brew install lbernardo/k12r/k12r
```

Ou baixe o arquivo do seu SO/arquitetura (`darwin`, `linux`, `windows` × `amd64`, `arm64`) na
[última release](https://github.com/lbernardo/k12r/releases/latest) e confira com o `checksums.txt`
(`sha256sum --ignore-missing -c checksums.txt`). Os comandos passo a passo estão no site da documentação.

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
KUBECONFIG=/tmp/target.kubeconfig go run ./cmd/k12r-agent \
  --manager-address localhost:7443 --cluster dev-br --ca-file /tmp/k12r-ca.crt
```

Dentro do cluster: instale o chart do agente (veja "Instalação com Helm"). Apenas no caminho de desenvolvimento, crie o
Secret `k12r-agent` (chaves `cluster`, `manager-address`, `token`, `ca.crt`) em `k12r-system` e aplique
`kubectl apply -k config/agent`. O agente precisa de `escalate`/`bind`
em objetos RBAC, mas só cria, altera ou remove objetos com a label `k12r.io/managed=true`.

### Acesso de usuários (login, kubectl e audit)

No primeiro boot o manager cria o usuário `admin` e guarda a senha em `k12r-system/k12r-initial-admin`:

```bash
kubectl -n k12r-system get secret k12r-initial-admin -o jsonpath='{.data.password}' | base64 -d
```

O manager serve HTTPS em `:8443` (`--listen-address`) com um certificado da CA do k12r para
`--server-hostnames`; em produção use `--tls-cert-file`/`--tls-key-file` e `--external-url`.

```bash
k12r init --server https://localhost:8443 --ca-file /tmp/k12r-ca.crt   # salva o servidor e a CA (sem flags, pergunta)
# com certificado publicamente confiável (Let's Encrypt, cert-manager), sem arquivo de CA: k12r init --server https://k12r.example.com
k12r login                          # abre o browser; --no-browser só imprime a URL
k12r clusters                       # clusters a que você tem acesso
k12r use dev-br                     # cria o contexto k12r-dev-br no kubeconfig e troca para ele
kubectl get pods -n team-a
k12r passwd                         # troca a sua senha local
k12r admin set-password alice       # admin define a senha de outro usuário local
k12r logout
```

O certificado client vale `--cert-ttl` (8h); rode `k12r login` de novo para renová-lo (o
kubeconfig não muda). O k12r encaminha as requisições ao cluster como `k12r:<usuário>` /
`k12r:<grupo>` via impersonation; o RBAC continua sendo avaliado pelo apiserver do cluster de
destino.

SSO: `--oidc-issuer-url`, `--oidc-client-id` e `K12R_OIDC_CLIENT_SECRET`; callback em
`<external-url>/auth/oidc/callback`. Grupos do IdP (claim `--oidc-groups-claim`) entram via
`Group.spec.oidcGroups`.

Audit: tabela `audit_events` no Postgres, retida por `--audit-retention` (90 dias). Por padrão o
proxy continua funcionando se o audit falhar; `--audit-fail-closed` faz ele responder 503.

MFA: admins locais precisam de TOTP (`--require-mfa-for-admins`, padrão ligado). No próximo login
o k12r mostra a chave (e o link `otpauth://`) para cadastrar num app autenticador e pede o código.
Usuários sem papel de admin podem ativar o TOTP pela API (`POST /api/v1/me/mfa`). Um admin
reseta o TOTP de outro usuário com `DELETE /api/v1/users/<nome>/mfa`. Usuários OIDC usam o MFA do IdP.

### Console web

O manager serve o console em `https://<external-url>/`. Pelo console você pode:

- entrar com senha + TOTP ou SSO;
- gerenciar clusters (com o comando de instalação do agente), usuários, grupos e permissões, com preview do RBAC aplicado;
- consultar o audit log com filtros compartilháveis pela URL;
- baixar um kubeconfig (a chave é gerada no navegador e só o CSR vai ao servidor);
- pedir acesso temporário, e aprovar, negar ou revogar pedidos (Access requests).

O console é uma SPA React em `web/` (yarn), embutida no binário pelo pacote Go `web`:

```bash
make web-build build        # gera web/dist e compila o k12r com o console embutido
make web-test               # typecheck + testes unitários (Vitest)
```

Sem `make web-build`, o binário continua funcionando: a API e a CLI respondem, e `/` mostra
uma página pedindo a build do console.

Para desenvolver o console com hot reload contra um manager local:

```bash
make run                    # manager em https://localhost:8443 (--external-url padrão)
make web-dev                # http://localhost:5173
```

O dev server repassa `/api`, `/auth`, `/cli`, `/ca.crt` e `/k8s` ao manager (mude o alvo com
`K12R_API`; o manager precisa rodar com `--external-url` igual a esse alvo). O SSO só funciona
abrindo o manager direto, porque o IdP volta para o `--external-url`.

Chaves de segurança (Touch ID, Windows Hello, chaves USB) como segundo fator exigem que o
`--external-url` seja HTTPS com nome de domínio (ou `localhost`). O navegador assina a origem
real da página, que o proxy não reescreve: com um `--external-url` em `localhost`, o manager já
aceita `http://localhost:5173` e `http://localhost:4173`; para outras origens use
`--webauthn-origins` (env `K12R_WEBAUTHN_ORIGINS`).

### API de gestão

A interface web (Fase 4b) usa a API REST em `/api/v1`, que também serve para automação com o
certificado da CLI (`~/.k12r/`):

| Recurso | Rotas | Quem |
|---|---|---|
| Login | `POST /api/v1/auth/login`, `POST /api/v1/auth/mfa`, `GET /api/v1/auth/providers` | todos |
| Perfil | `GET /api/v1/me`, `/api/v1/me/mfa*`, `/api/v1/me/sessions` | todos (sessão web para MFA) |
| Users, Groups, RolePermissions | `GET/POST /api/v1/<recurso>`, `GET/PUT/DELETE /api/v1/<recurso>/<nome>` | leitura: admin/viewer; escrita: admin |
| Clusters | `GET /api/v1/clusters` (todos), `POST`, `GET/PUT/DELETE /api/v1/clusters/<nome>`, `.../agent` (admin), `.../access` | |
| Prévia de RBAC | `POST /api/v1/rolepermissions/preview` | admin/viewer |
| Audit | `GET /api/v1/audit?user=&cluster=&type=&status=4xx&since=&limit=&cursor=`, `GET /api/v1/audit/<id>` | todos (sem papel: só os próprios eventos) |
| Configurações | `GET /api/v1/settings` | admin |

Atualizações (`PUT`) exigem `metadata.resourceVersion`; um conflito responde `409`. Toda escrita
gera um evento `crd.create`/`crd.update`/`crd.delete` no audit. Instale o agente com o token e a
CA de `GET /api/v1/clusters/<nome>/agent`; o endereço do túnel vem de `--tunnel-external-address`.

```bash
CERT=~/.k12r
curl --cacert $CERT/server-ca.crt --cert $CERT/client.crt --key $CERT/client.key \
  https://localhost:8443/api/v1/audit?type=crd.update
```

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

### Acesso do console aos clusters

O console lê recursos, logs e abre terminais com a sessão do navegador, por
`GET /api/v1/clusters/<cluster>/kube/<caminho da API do Kubernetes>`. É a mesma
personificação, o mesmo RBAC e o mesmo audit do `kubectl` (eventos com
`details.via = "console"`). O que muda: só leitura (GET), nunca Secrets, nada de
`proxy`, e upgrades (WebSocket) só para `pods/exec` e só a partir do próprio
console (checagem de `Origin`). Para usar o dev server (`make web-dev`) como origem,
passe `--webauthn-origins http://localhost:5173` ao manager.

Na página do cluster, a aba "Resources" lista pods, workloads, services e events
(sem Secrets), abre o YAML de cada objeto e, para pods, os logs em streaming e um
terminal (xterm.js). O terminal exige `get` e `create` em `pods/exec` no RBAC do usuário no cluster, e o
dev server precisa de `ws: true` no proxy (já configurado em `web/vite.config.ts`).

Testes: `make test` (envtest + Docker para o Postgres). Teste end-to-end com dois clusters kind e os dois
charts: `make test-e2e` (precisa de docker, kind, helm e kubectl; leva vários minutos; roda no CI em `.github/workflows/e2e.yml`).

## Licença

Apache License 2.0.
