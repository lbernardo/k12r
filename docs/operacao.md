# Operação

## O que fazer backup

- O banco PostgreSQL (usuários locais, sessões, audit log, credenciais WebAuthn). O PostgreSQL embutido
  (`postgresql.enabled`) não tem backup: use-o só para testes.
- Os Secrets `k12r-ca` (a CA do k12r) e `<cluster>-agent-token`, todos em `k12r-system`. Perder a CA invalida
  todos os certificados emitidos (de usuários, do túnel e do HTTPS) e os agentes deixam de confiar no manager.
- Os recursos `Cluster`, `User`, `Group`, `RolePermission` e `AccessRequest` (CRDs): `kubectl get <recurso>.k12r.io -o yaml`.

## Tempos de vida

- `config.certTtl` (8h): certificado client da CLI.
- `config.sessionTtl` (12h): sessão do navegador.
- `config.auditRetention` (2160h, 90 dias): retenção dos eventos de audit.

## Audit log

Os eventos ficam na tabela `audit_events`. Consulte pelo console (filtros compartilháveis pela URL) ou pela API:
`GET /api/v1/audit?user=&cluster=&type=&status=4xx&since=&limit=&cursor=`. Quem não tem papel de admin/viewer só
vê os próprios eventos.

O status `499` num evento `kube.request` significa que o cliente desistiu antes de o cluster responder (uma aba
fechada no console, Ctrl-C no `kubectl`). Não indica falha do cluster; um `502` sim.

Com `config.auditFailClosed=false` (padrão) o proxy continua atendendo se o audit falhar, e você perde eventos.
Com `true` o proxy responde 503 enquanto o audit não puder gravar: mais seguro, menos disponível.

## Usuários e acessos

- Desabilitar um usuário (`spec.disabled` no `User`, ou pelo console) tem efeito imediato: sessões e
  certificados deixam de ser aceitos.
- As permissões vêm de `RolePermission`, concedidas a grupos por `Group.spec.rolePermissions`.
- Um `RolePermission` com `requestable: true` pode ser pedido por qualquer usuário por até `maxRequestDuration`.
  Aprovam `approvers.users`, membros de `approvers.groups` e admins (ninguém aprova a própria solicitação).
  A aprovação vale na hora e expira sozinha; aprovadores e admins podem revogar antes.
- Admins locais sem TOTP não entram enquanto `config.requireMfaForAdmins` estiver ligado. Um admin reseta o
  TOTP de outro usuário por `DELETE /api/v1/users/<nome>/mfa`.
- O terminal do console (`pods/exec`) exige as verbs `get` e `create` em `pods/exec` no RBAC do usuário: o
  Kubernetes autoriza o WebSocket do exec como `GET`.
- O console nunca mostra Secrets: a resposta é `Forbidden` com a mensagem "the console does not show Secrets;
  use kubectl for them".

## Diagnóstico

- **Cluster em `Pending` ou fora de `Connected`**: veja os logs do agente
  (`kubectl -n k12r-system logs deployment/k12r-agent`) no destino. Causas comuns: `managerAddress` errado ou
  inalcançável, nome do endereço ausente em `tunnelHostnames` (erro de certificado), token ou CA incorretos.
- **Erros de sincronização de RBAC**: aparecem na página do cluster no console e em `kubectl describe cluster.k12r.io <nome>`.
  O agente só cria, altera e remove objetos com a label `k12r.io/managed=true`.
- **`kubectl` 401**: o certificado expirou ou é inválido; rode `k12r login` de novo.
- **`kubectl` 403**: a autenticação funcionou, mas o RBAC no destino não permite a ação (confira
  `k12r:<usuário>` e `k12r:<grupo>`), ou o acesso temporário expirou.
- Logs do manager: `kubectl -n k12r-system logs deployment/k12r`.

## Ainda não suportado

- Réplicas do manager em alta disponibilidade (use `replicaCount: 1`).
- Gravação das sessões de exec.
- Exportação do audit log por webhook.
