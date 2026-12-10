# Instalação

## Requisitos

- Um cluster Kubernetes para o manager (o *hub*), com `kubectl` e `helm` (3 ou 4) apontando para ele.
- PostgreSQL: o do próprio chart serve para testes (`postgresql.enabled=true`); em produção use um banco gerenciado.
- Um nome DNS e TLS para o console (`externalUrl`, obrigatoriamente `https`).
- Alcance de rede dos clusters de destino até o túnel do manager (porta 7443 por padrão). Os agentes
  sempre discam para o manager; o manager nunca precisa alcançar os destinos.
- A imagem e os charts estão no Docker Hub: imagem `lbernardo12/k12r` e charts
  `oci://registry-1.docker.io/lbernardo12/k12r-manager` e `.../k12r-agent` (o agente usa a mesma imagem).
  Para usar uma versão construída por você, rode `docker build -t k12r:<tag> .`, use os charts de um checkout
  (`./deploy/helm/k12r-manager` e `./deploy/helm/k12r-agent`) e ajuste `image.repository`, `image.tag` e `image.pullPolicy`.

## Manager

Teste rápido, com o PostgreSQL embutido (instância única, sem replicação nem backup):

```bash
helm upgrade --install k12r oci://registry-1.docker.io/lbernardo12/k12r-manager --version 0.1.0 \
  --namespace k12r-system --create-namespace \
  --set externalUrl=https://k12r.example.com \
  --set postgresql.enabled=true
```

Produção, com um Secret contendo o DSN na chave `url`:

```bash
kubectl -n k12r-system create secret generic k12r-database \
  --from-literal=url='postgres://k12r:senha@db.example.com:5432/k12r?sslmode=require'
helm upgrade --install k12r oci://registry-1.docker.io/lbernardo12/k12r-manager --version 0.1.0 \
  --namespace k12r-system --create-namespace \
  --set externalUrl=https://k12r.example.com \
  --set database.existingSecret=k12r-database
```

### Expondo o manager

O Service expõe o HTTPS (8443) e o túnel dos agentes (7443). O chart não cria Ingress.

- `--set service.type=LoadBalancer`, ou `NodePort` com `service.httpsNodePort` e `service.tunnelNodePort`.
- `externalUrl`: a URL que os usuários abrem. Também é usada nos redirecionamentos de login e SSO.
- `tunnelExternalAddress`: o `host:porta` que os agentes usam (ex.: `k12r.example.com:7443`). Vazio: o host de
  `externalUrl` com a porta do túnel.
- `tunnelHostnames` e `serverHostnames`: nomes DNS/IPs extras nos certificados do túnel e do HTTPS emitidos
  pela CA do k12r. O endereço do túnel precisa estar em `tunnelHostnames`.

Se você usa um Ingress ou proxy TCP na frente, ele precisa repassar o túnel (TLS mútuo) sem terminá-lo.

### Certificado próprio

Para servir o console com um certificado seu, crie um Secret `kubernetes.io/tls` e use
`--set tls.existingSecret=<secret>`. O túnel continua usando certificados da CA do k12r.

## Primeiro acesso

A senha inicial do usuário `admin` fica no Secret `k12r-initial-admin` (chave `password`):

```bash
kubectl -n k12r-system get secret k12r-initial-admin -o jsonpath='{.data.password}' | base64 -d; echo
```

Abra `externalUrl`, entre como `admin` e, como administradores precisam de MFA
(`config.requireMfaForAdmins`, padrão `true`), cadastre o TOTP: o console mostra a chave e o link
`otpauth://` para um app autenticador. Em seguida troque a senha (`k12r passwd` na CLI, ou pelo perfil).

## Registrando um cluster e instalando o agente

`Cluster` é um recurso do escopo de cluster (sem namespace). Crie pelo console ou por `kubectl` no hub:

```bash
kubectl apply -f - <<'EOF'
apiVersion: k12r.io/v1alpha1
kind: Cluster
metadata:
  name: prod-us
spec:
  displayName: Produção US
EOF
```

O controller gera o token do agente no Secret `k12r-system/<cluster>-agent-token` (chave `token`). A CA do k12r
está em `<externalUrl>/ca.crt`. A aba Agent do cluster, no console, mostra o comando já preenchido. No cluster de
destino, com o `kubectl` apontando para ele:

```bash
helm upgrade --install k12r-agent oci://registry-1.docker.io/lbernardo12/k12r-agent --version 0.1.0 \
  --namespace k12r-system --create-namespace \
  --set cluster=prod-us \
  --set managerAddress=<tunnelExternalAddress> \
  --set token=<token> \
  --set-file caCert=k12r-ca.crt
```

Com `--set existingSecret=<secret>` o agente lê um Secret seu (chaves `cluster`, `manager-address`, `token` e
`ca.crt`). `serverName` sobrescreve o nome TLS esperado do manager. Em poucos segundos o `Cluster` passa a
`status.phase=Connected`.

## Manager e agente no mesmo cluster

Para que o próprio hub também seja um destino, instale o agente nele. Este é o fluxo que o teste E2E usa no
cluster hub. Como o agente fala com o manager por dentro do cluster, ele usa o DNS do Service
(`<release>.<namespace>.svc`, aqui `k12r.k12r-system.svc`), que precisa constar de `tunnelHostnames` para que o
certificado do túnel seja válido para esse nome:

```bash
helm upgrade --install k12r oci://registry-1.docker.io/lbernardo12/k12r-manager --version 0.1.0 \
  --namespace k12r-system --create-namespace \
  --set externalUrl=https://k12r.example.com \
  --set postgresql.enabled=true \
  --set-json 'tunnelHostnames=["k12r.example.com","k12r.k12r-system.svc","localhost","127.0.0.1"]'

kubectl apply -f - <<'EOF'
apiVersion: k12r.io/v1alpha1
kind: Cluster
metadata:
  name: hub
spec:
  displayName: hub
EOF

TOKEN=$(kubectl -n k12r-system get secret hub-agent-token -o jsonpath='{.data.token}' | base64 -d)
curl -sk https://k12r.example.com/ca.crt -o k12r-ca.crt   # use --cacert se o certificado for confiável

helm upgrade --install k12r-agent oci://registry-1.docker.io/lbernardo12/k12r-agent --version 0.1.0 \
  --namespace k12r-system \
  --set cluster=hub \
  --set managerAddress=k12r.k12r-system.svc:7443 \
  --set token="$TOKEN" \
  --set-file caCert=k12r-ca.crt
```

Ressalvas:

- Se o manager cair, ninguém alcança esse cluster pelo k12r (o agente também é o caminho). Mantenha um acesso
  administrativo direto (break-glass) ao cluster hub, fora do k12r.
- O ServiceAccount do agente (com `escalate`, `bind` e `impersonate`) e os Secrets do manager (CA, tokens,
  credenciais do banco) ficam no mesmo namespace `k12r-system`. Restrinja o acesso a esse namespace.

## CLI

Ainda não há releases publicados. Instale a partir do código-fonte:

```bash
go install github.com/lbernardo/k12r/cmd/k12r@latest   # ou, num checkout: go build -o k12r ./cmd/k12r
```

Uso:

```bash
k12r init --server https://k12r.example.com --ca-file k12r-ca.crt   # uma vez: salva o servidor e a CA (sem flags, pergunta)
k12r login             # abre o browser; --no-browser só imprime a URL
k12r clusters          # clusters a que você tem acesso
k12r use prod-us       # cria o contexto k12r-prod-us no kubeconfig e troca para ele
kubectl get pods -n team-a
k12r passwd            # troca a sua senha local
k12r admin set-password alice   # admin define a senha de um usuário local (exige login prévio)
k12r logout
```

O estado da CLI (certificado, CA, chave) fica em `~/.k12r`, ou no diretório de `K12R_HOME`. O certificado vale
`config.certTtl` (8h); rode `k12r login` de novo para renová-lo.

## SSO (OIDC)

```bash
kubectl -n k12r-system create secret generic k12r-oidc --from-literal=client-secret=<segredo>
helm upgrade k12r oci://registry-1.docker.io/lbernardo12/k12r-manager --version <versão> --namespace k12r-system --reuse-values \
  --set oidc.issuerUrl=https://idp.example.com \
  --set oidc.clientId=k12r \
  --set oidc.clientSecretExistingSecret=k12r-oidc \
  --set oidc.groupsClaim=groups
```

O redirect URI no IdP é `<externalUrl>/auth/oidc/callback`. Os grupos do IdP, vindos da claim `oidc.groupsClaim`,
são associados a `Group.spec.oidcGroups`; as permissões chegam aos grupos por `Group.spec.rolePermissions`.
`oidc.autoProvision` (padrão `true`) cria o `User` no primeiro login SSO. `oidc.scopes` ajusta os escopos.

## Atualização

O Helm não atualiza o diretório `crds/`. Aplique os CRDs antes de cada atualização do manager:

```bash
helm show crds oci://registry-1.docker.io/lbernardo12/k12r-manager --version <versão> | kubectl apply -f -
helm upgrade k12r oci://registry-1.docker.io/lbernardo12/k12r-manager --version <versão> --namespace k12r-system --reuse-values
```

Atualize os agentes com `helm upgrade k12r-agent oci://registry-1.docker.io/lbernardo12/k12r-agent --version <versão> --namespace k12r-system --reuse-values`.
