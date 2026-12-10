# Segurança

## Modelo de ameaças

O manager é o ponto de confiança: quem o compromete consegue agir como qualquer usuário nos clusters
conectados, porque o k12r encaminha as requisições com *impersonation* (`k12r:<usuário>`, `k12r:<grupo>`) através
do agente. O RBAC continua sendo avaliado pelo apiserver de cada destino. Proteja o manager, o banco, o
namespace `k12r-system` (Secrets `k12r-ca` e tokens) e o acesso de administrador.

## O agente e o RBAC

O agente precisa de `impersonate`, e de `escalate` e `bind` para criar Roles e RoleBindings que concedem as
permissões das `RolePermission`. Ele só cria, altera e remove objetos com a label `k12r.io/managed=true`;
objetos sem a label não são tocados. Impersonation, `escalate` e `bind` são poderosos: o ServiceAccount do agente
equivale a administrador do cluster, e deve ficar num namespace com acesso restrito.

## Túnel reverso

Os alvos discam para o manager (porta 7443), com TLS mútuo e um token por cluster. Nenhuma porta de entrada é
aberta nos destinos. O certificado do túnel é emitido pela CA do k12r.

## Rotas

- `/k8s/` (proxy do `kubectl`) aceita apenas certificado client emitido pelo k12r; sessões de navegador não valem.
- `/api/v1/clusters/<cluster>/kube/...` (console) aceita apenas a sessão do navegador: só leitura (GET), nunca
  Secrets, sem `proxy`, e upgrades WebSocket só para `pods/exec`, com checagem de `Origin`.
- Escritas na API exigem token CSRF (`X-CSRF-Token`) com sessão web; o `Origin` dos WebSockets é validado
  (use `--webauthn-origins` / `config.webauthnOrigins` para origens extras, como um dev server).
- Secrets nunca aparecem no console; use `kubectl`.

## Autenticação

- Admins locais precisam de TOTP (`config.requireMfaForAdmins`); chaves de segurança WebAuthn são suportadas.
  Usuários SSO usam o MFA do IdP.
- Tentativas falhas de login e MFA têm limite por usuário e IP (resposta 429).
- Certificados client têm vida curta (`config.certTtl`); desabilitar um usuário tem efeito imediato.

## Audit

Toda requisição via proxy e toda escrita na API gera um evento (inclusive `details.via = "console"` para o
console). Veja `docs/operacao.md` para retenção e o modo `auditFailClosed`.

## Limites conhecidos

- Sem alta disponibilidade do manager nem gravação de sessões de exec.
- O audit não é exportado nem imutável: quem tem acesso ao banco pode alterá-lo.
- O agente e o manager no mesmo cluster compartilham namespace e o hub vira ponto único de falha.
- A CA do k12r é única; sua perda ou vazamento exige reemissão de tudo.
