# k12r Fase 4a — API de gestão e MFA (TOTP): Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** O manager passa a oferecer toda a API REST que a interface web (Fase 4b) consome: login em JSON com segundo fator TOTP (obrigatório para admins locais por padrão), autoatendimento (sessões, MFA), CRUD auditado de Users, Groups, RolePermissions e Clusters, prévia do RBAC de uma RolePermission, informações de instalação do agente, quem tem acesso a cada cluster, consulta paginada do audit log e configurações somente leitura.

**Architecture:** Tudo continua em `internal/api` sobre o `http.ServeMux` da Fase 3. O TOTP (RFC 6238) é implementado no próprio `internal/auth`, sem dependência nova, e o segredo fica no mesmo Secret `user-<name>` da senha. O segundo passo do login guarda o desafio num cookie cifrado (AES-256-GCM com chave efêmera do processo), o mesmo mecanismo que passa a proteger o estado do OIDC. O CRUD usa um handler genérico parametrizado por um descritor `kind` (objeto novo, lista, cópia do spec, guardas, efeitos pós-escrita); o formato na rede é o próprio objeto do CRD (`metadata`, `spec`, `status`), com `resourceVersion` obrigatório em atualizações. O audit log ganha um `Querier` com paginação keyset sobre `(time, id)`. As páginas `html/template` só ganham o passo de MFA, para o login da CLI continuar funcionando até a SPA da Fase 4b substituí-las.

**Tech Stack:** Go 1.26, stdlib (`crypto/hmac`, `crypto/sha1`, `crypto/aes`, `crypto/cipher`, `encoding/base32`), controller-runtime v0.24 (client fake nos testes), `k8s.io/client-go/util/retry`, pgx v5, testcontainers-go, envtest.

**Spec:** `docs/superpowers/specs/2026-12-08-k12r-design.md` (seção 3 "User", "Papéis da plataforma"; seção 4 "Autenticação web/API", "Audit log", "Erros da API"; seção 5 "Interface web" e "API").

## Global Constraints

- Go: diretiva `go 1.26` no `go.mod`. Esta fase não adiciona dependências; se algum `go get`/`go mod tidy` mudar a linha, rode `grep '^go ' go.mod` e volte para `go 1.26.0`.
- Módulo `github.com/lbernardo/k12r`; API group `k12r.io/v1alpha1`; namespace da plataforma `k12r-system`.
- Erros da API REST: `{"code": "...", "message": "...", "details": {}}` (helpers `writeError`/`writeJSON` de `internal/api/respond.go`).
- Mutações autenticadas por sessão exigem o header `X-CSRF-Token` (já garantido por `s.authenticated`).
- Endpoints JSON **não autenticados** que criam sessão (`/api/v1/auth/login`, `/api/v1/auth/mfa`) exigem `Content-Type: application/json` e Origin igual à URL externa (ou ausente).
- Papéis: `admin` escreve tudo; `viewer` lê tudo; sem papel só vê o próprio perfil, os próprios eventos de audit e os clusters a que tem acesso.
- Toda mutação feita pela API grava um evento de audit.
- TOTP: SHA-1, 6 dígitos, período de 30s, tolerância de ±1 período, segredo de 160 bits em base32 sem padding. Segredo no Secret `user-<name>`, chave `totp`; último passo usado na chave `totp-last-step` (um código nunca vale duas vezes).
- MFA obrigatório para admins **locais** controlado por `--require-mfa-for-admins` (padrão `true`). Usuários OIDC nunca passam por TOTP no k12r (o IdP cuida disso).
- Textos de API e páginas em inglês.
- Commits em inglês terminando com `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- Depois de editar `*.go`: `make lint-fix` e `make test` (os testes de `internal/auth`, `internal/audit` e `internal/integration` precisam de Docker; o de integração também de `KUBEBUILDER_ASSETS`).

## Decisões desta fase (complementam a spec)

1. **Duas partes.** A Fase 4 foi dividida em 4a (este plano: API e MFA) e 4b (SPA React, identidade visual, login pela SPA, download de kubeconfig com WebCrypto). Ao fim da 4a o produto continua usável pela CLI, agora com MFA.
2. **Login em dois passos.** `POST /api/v1/auth/login {username, password}` responde `{"status": "ok"}` (sessão criada), `{"status": "mfa_required"}` ou `{"status": "mfa_enrollment_required", "enrollment": {"secret", "uri"}}`. Nos dois últimos casos o desafio vai num cookie `k12r_mfa` cifrado (5 min) e o login termina em `POST /api/v1/auth/mfa {code}`. O cadastro forçado acontece quando o usuário local tem papel `admin`, não tem TOTP e `--require-mfa-for-admins` está ligado.
3. **Cookies cifrados.** `seal`/`unseal` (AES-256-GCM, chave aleatória gerada no boot) substituem o HMAC do estado OIDC e protegem o desafio de MFA, que carrega o segredo TOTP em cadastro. Cada cookie tem um propósito (`oidc`, `mfa`) amarrado ao conteúdo; um não serve no lugar do outro. Reiniciar o manager invalida logins em andamento (aceitável com 1 réplica).
4. **Limite de tentativas** em memória: 5 falhas por usuário e 30 por IP a cada 5 minutos, somando senha e código TOTP. Bloqueado → `429 too_many_attempts`, auditado como `auth.login_failed`.
5. **Páginas HTML (provisórias):** `POST /login` passa a usar o mesmo núcleo do login JSON e, quando há segundo fator, redireciona para `/login/mfa` (formulário do código; em cadastro mostra a chave e o link `otpauth://`). A Fase 4b remove as páginas.
6. **Formato do CRUD:** o corpo de criação/atualização é o próprio objeto do CRD. O servidor só aproveita `metadata.name`, `metadata.labels` e `spec`; `status` e o resto de `metadata` são ignorados. `PUT` exige `metadata.resourceVersion` (conflito → `409 conflict`). Respostas sem `managedFields`. Validação do apiserver (CEL/OpenAPI) → `422 invalid` com `details.causes[] {field, message}`.
7. **Guardas de Users:** ninguém apaga nem desativa a si mesmo; não se remove o último admin ativo (apagar, desativar ou tirar o papel → `409 last_admin`); `spec.authProvider` é imutável pela API. Desativar ou apagar um usuário revoga as sessões dele; o admin redefinir a senha de outro também.
8. **Lista de clusters:** `GET /api/v1/clusters` continua aberto a todos e passa a trazer todos os clusters para admin/viewer, com `accessible` indicando se o próprio chamador tem acesso; a CLI filtra por `accessible`. Os demais endpoints de Cluster usam o CRUD genérico (sem rota de lista própria).
9. **Instalação do agente:** `GET /api/v1/clusters/{name}/agent` (admin) devolve token, CA e endereço do túnel (`--tunnel-external-address`, padrão: host da URL externa + porta de `--tunnel-bind-address`). Ler o token é auditado (`cluster.agent_token_viewed`). O comando de instalação em si é montado pela SPA (Helm só na Fase 7).
10. **Audit:** `GET /api/v1/audit` com filtros `user, cluster, type, verb, resource, namespace, status (403 ou 4xx), since, until, limit (≤200), cursor`. Quem não é admin/viewer só vê os próprios eventos (o filtro `user` é forçado). Mutações de CRD gravam `resource` e `name` nas colunas do evento, para filtrar.
11. **Settings** (`GET /api/v1/settings`, admin): URL externa, endereço do túnel, OIDC (sem o client secret), TTLs, retenção, fail-closed e MFA obrigatório.
12. **Limitação conhecida:** a checagem de "último admin" lê a lista de Users e depois grava; duas remoções simultâneas podem passar. O admin inicial e o `kubectl` continuam como saída de emergência.

## Mapa de arquivos

| Arquivo | Responsabilidade |
|---|---|
| `internal/auth/totp.go` | RFC 6238: segredo, código, URI `otpauth://`, verificação com tolerância |
| `internal/auth/credentials.go` | ganha `HasTOTP`, `EnableTOTP`, `VerifyTOTP`, `DisableTOTP` |
| `internal/auth/sessions.go`, `internal/auth/authtest/sessions.go` | `SessionStore` ganha `List`, `DeleteByID`, `DeleteUser`; `SessionID` exportado |
| `internal/auth/limiter.go` | limite de falhas por chave em janela fixa |
| `internal/api/sealed.go` | cookies cifrados com propósito e validade |
| `internal/api/oidc.go` | estado OIDC passa a usar `seal`/`unseal` |
| `internal/api/login.go` | núcleo do login (senha → MFA), cookie de desafio, login JSON, provedores |
| `internal/api/pages.go`, `internal/api/templates/mfa.html` | passo de MFA nas páginas provisórias |
| `internal/api/authz.go` | `s.admin`, `s.reader`, `canRead`, `canWrite` |
| `internal/api/selfservice.go` | `/api/v1/me/*` (MFA e sessões) e ações de admin sobre usuários |
| `internal/api/crud.go` | CRUD genérico, mapeamento de erros do apiserver, audit de CRD |
| `internal/api/kinds.go` | descritores de Users, Groups, RolePermissions e Clusters, guardas |
| `internal/api/clusters.go` | lista de clusters, instalação do agente, acesso por cluster |
| `internal/api/preview.go` | prévia de RolePermission |
| `internal/api/auditlog.go` | consulta do audit pela API |
| `internal/api/settings.go` | configurações somente leitura |
| `internal/controller/access_controller.go` | `LoadInputs` exportado (usado pela prévia) |
| `internal/audit/query.go` | `Querier`, `PGQuerier`, filtros e cursor |
| `internal/apitypes/types.go` | novos tipos JSON |
| `internal/app/manager.go`, `cmd/k12r/manager.go` | opções e flags novas |
| `internal/cli/client.go` | `Clusters` filtra por `accessible` |
| `internal/integration/management_test.go` | fluxo ponta a ponta da API de gestão |

---

### Task 1: TOTP (RFC 6238) e segredo no Secret do usuário

**Files:**
- Create: `internal/auth/totp.go`
- Create: `internal/auth/totp_test.go`
- Modify: `internal/auth/credentials.go`
- Modify: `internal/auth/credentials_test.go`

**Interfaces:**
- Consumes: `auth.Credentials{Client, Namespace}`, `CredentialSecretName`, `UserLabel`, `passwordKey` (Fase 3).
- Produces:
  - `auth.ErrInvalidTOTP error`
  - `auth.NewTOTPSecret() (string, error)`
  - `auth.TOTPCode(secret string, t time.Time) (string, error)`
  - `auth.MatchTOTP(secret, code string, now time.Time) (step int64, ok bool)`
  - `auth.TOTPURI(issuer, account, secret string) string`
  - `(*Credentials).HasTOTP(ctx, username string) (bool, error)`
  - `(*Credentials).EnableTOTP(ctx, user *v1alpha1.User, secret string, step int64) error` — grava o segredo, marca `step` como usado e põe `status.mfaEnabled = true`
  - `(*Credentials).VerifyTOTP(ctx, username, code string, now time.Time) error` — `ErrInvalidTOTP` se não há segredo, o código não confere ou já foi usado
  - `(*Credentials).DisableTOTP(ctx, user *v1alpha1.User) error` — remove o segredo e põe `status.mfaEnabled = false`

- [ ] **Step 1: Write the failing tests**

`internal/auth/totp_test.go`:

```go
package auth_test

import (
	"encoding/base32"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/auth"
)

// rfcSecret is the RFC 6238 SHA-1 test key "12345678901234567890".
var rfcSecret = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))

func TestTOTPMatchesRFC6238Vectors(t *testing.T) {
	// The RFC lists 8-digit codes; a 6-digit code is their last 6 digits.
	for _, tc := range []struct {
		unix int64
		code string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	} {
		at := time.Unix(tc.unix, 0)
		if got, err := auth.TOTPCode(rfcSecret, at); err != nil || got != tc.code {
			t.Errorf("TOTPCode(%d) = %q, %v; want %q", tc.unix, got, err, tc.code)
		}
		step, ok := auth.MatchTOTP(rfcSecret, tc.code, at)
		if !ok || step != tc.unix/30 {
			t.Errorf("MatchTOTP(%d) = %d, %v", tc.unix, step, ok)
		}
	}
}

func TestMatchTOTPAcceptsOneStepOfSkew(t *testing.T) {
	// "287082" belongs to step 1 (t in [30s, 60s)).
	if step, ok := auth.MatchTOTP(rfcSecret, "287082", time.Unix(89, 0)); !ok || step != 1 {
		t.Fatalf("one step late: %d %v", step, ok)
	}
	if step, ok := auth.MatchTOTP(rfcSecret, "287082", time.Unix(15, 0)); !ok || step != 1 {
		t.Fatalf("one step early: %d %v", step, ok)
	}
	if _, ok := auth.MatchTOTP(rfcSecret, "287082", time.Unix(119, 0)); ok {
		t.Fatal("two steps late must be rejected")
	}
	for _, bad := range []string{"", "28708", "2870822", "abcdef"} {
		if _, ok := auth.MatchTOTP(rfcSecret, bad, time.Unix(59, 0)); ok {
			t.Errorf("code %q accepted", bad)
		}
	}
	if _, ok := auth.MatchTOTP("not base32!", "287082", time.Unix(59, 0)); ok {
		t.Fatal("invalid secret accepted")
	}
}

func TestNewTOTPSecretAndURI(t *testing.T) {
	a, err := auth.NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := auth.NewTOTPSecret()
	if len(a) != 32 || a == b || strings.Contains(a, "=") {
		t.Fatalf("secrets %q %q: want 32 base32 chars, random, unpadded", a, b)
	}
	uri, err := url.Parse(auth.TOTPURI("k12r (k12r.example.com)", "alice", a))
	if err != nil {
		t.Fatal(err)
	}
	q := uri.Query()
	if uri.Scheme != "otpauth" || uri.Host != "totp" || q.Get("secret") != a || q.Get("issuer") != "k12r (k12r.example.com)" ||
		q.Get("digits") != "6" || q.Get("period") != "30" || !strings.HasSuffix(uri.Path, ":alice") {
		t.Fatalf("uri = %s", uri)
	}
}
```

Acrescente em `internal/auth/credentials_test.go` (os imports `context`, `errors`, `time`, `metav1`, `types` e `v1alpha1` podem já existir; complete o que faltar):

```go
func TestCredentialsTOTP(t *testing.T) {
	ctx := context.Background()
	alice := &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: "alice", UID: "uid-alice"},
		Spec:       v1alpha1.UserSpec{Email: "alice@acme.com"},
	}
	c := newClient(t, alice)
	creds := &auth.Credentials{Client: c, Namespace: ns}
	if err := creds.SetPassword(ctx, alice, "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if has, err := creds.HasTOTP(ctx, "alice"); err != nil || has {
		t.Fatalf("HasTOTP before enrollment = %v, %v", has, err)
	}

	secret, err := auth.NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	code, _ := auth.TOTPCode(secret, now)
	step, ok := auth.MatchTOTP(secret, code, now)
	if !ok {
		t.Fatal("fresh code must match")
	}
	if err := creds.EnableTOTP(ctx, alice, secret, step); err != nil {
		t.Fatal(err)
	}
	var got v1alpha1.User
	if err := c.Get(ctx, types.NamespacedName{Name: "alice"}, &got); err != nil || !got.Status.MFAEnabled {
		t.Fatalf("status.mfaEnabled = %v, %v", got.Status.MFAEnabled, err)
	}
	if has, _ := creds.HasTOTP(ctx, "alice"); !has {
		t.Fatal("HasTOTP after enrollment = false")
	}

	if err := creds.VerifyTOTP(ctx, "alice", code, now); !errors.Is(err, auth.ErrInvalidTOTP) {
		t.Fatalf("the enrollment code must not be reusable: %v", err)
	}
	next := now.Add(30 * time.Second)
	code2, _ := auth.TOTPCode(secret, next)
	if err := creds.VerifyTOTP(ctx, "alice", code2, next); err != nil {
		t.Fatalf("next code: %v", err)
	}
	if err := creds.VerifyTOTP(ctx, "alice", code2, next); !errors.Is(err, auth.ErrInvalidTOTP) {
		t.Fatalf("replayed code: %v", err)
	}
	if err := creds.Verify(ctx, "alice", "correct horse battery"); err != nil {
		t.Fatalf("the password must survive TOTP changes: %v", err)
	}

	if err := creds.DisableTOTP(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if has, _ := creds.HasTOTP(ctx, "alice"); has {
		t.Fatal("HasTOTP after DisableTOTP = true")
	}
	_ = c.Get(ctx, types.NamespacedName{Name: "alice"}, &got)
	if got.Status.MFAEnabled {
		t.Fatal("status.mfaEnabled still true")
	}
	if err := creds.Verify(ctx, "alice", "correct horse battery"); err != nil {
		t.Fatalf("password lost on DisableTOTP: %v", err)
	}
	if err := creds.VerifyTOTP(ctx, "bob", "123456", now); !errors.Is(err, auth.ErrInvalidTOTP) {
		t.Fatalf("user without secret: %v", err)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/auth/ -run 'TOTP' -v`
Expected: FAIL — `undefined: auth.TOTPCode`, `undefined: auth.MatchTOTP`, `creds.HasTOTP undefined`.

- [ ] **Step 3: Implement TOTP**

`internal/auth/totp.go`:

```go
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 TOTP is defined over HMAC-SHA1
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpPeriod = 30 // seconds
	totpDigits = 6
	totpModulo = 1_000_000 // 10^totpDigits
	totpSkew   = 1         // accepted steps before and after the current one
)

// ErrInvalidTOTP means a TOTP code is wrong, already used, or the user has no
// TOTP secret.
var ErrInvalidTOTP = errors.New("invalid or already used authentication code")

var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a random 160-bit secret, base32-encoded without padding.
func NewTOTPSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return totpEncoding.EncodeToString(b), nil
}

// TOTPURI is the otpauth:// URI authenticator apps import, usually from a QR code.
func TOTPURI(issuer, account, secret string) string {
	q := url.Values{
		"secret": {secret}, "issuer": {issuer},
		"algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"},
	}
	return "otpauth://totp/" + url.PathEscape(issuer+":"+account) + "?" + q.Encode()
}

func decodeTOTPSecret(secret string) ([]byte, error) {
	return totpEncoding.DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
}

// hotp is RFC 4226 with the time step as counter (RFC 6238).
func hotp(key []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step)) //nolint:gosec // steps are positive
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, bin%totpModulo)
}

// TOTPCode returns the code valid at t.
func TOTPCode(secret string, t time.Time) (string, error) {
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return "", fmt.Errorf("invalid TOTP secret: %w", err)
	}
	return hotp(key, t.Unix()/totpPeriod), nil
}

// MatchTOTP finds the time step of code, tolerating one step of clock skew.
func MatchTOTP(secret, code string, now time.Time) (step int64, ok bool) {
	key, err := decodeTOTPSecret(secret)
	code = strings.TrimSpace(code)
	if err != nil || len(key) == 0 || len(code) != totpDigits {
		return 0, false
	}
	cur := now.Unix() / totpPeriod
	for s := cur - totpSkew; s <= cur+totpSkew; s++ {
		if hmac.Equal([]byte(hotp(key, s)), []byte(code)) {
			return s, true
		}
	}
	return 0, false
}
```

- [ ] **Step 4: Store TOTP in the credentials Secret**

Em `internal/auth/credentials.go`:

1. Some ao bloco de imports: `"strconv"`, `"time"` e `"k8s.io/client-go/util/retry"`.
2. Troque o bloco `const` por:

```go
const (
	UserLabel       = "k12r.io/user"
	passwordKey     = "password"
	totpKey         = "totp"
	totpLastStepKey = "totp-last-step"
)
```

3. Acrescente ao fim do arquivo:

```go
func (c *Credentials) secret(ctx context.Context, username string) (*corev1.Secret, error) {
	var s corev1.Secret
	err := c.Client.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: CredentialSecretName(username)}, &s)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read credentials: %w", err)
	}
	return &s, nil
}

// HasTOTP reports whether the user has a confirmed TOTP secret.
func (c *Credentials) HasTOTP(ctx context.Context, username string) (bool, error) {
	s, err := c.secret(ctx, username)
	if err != nil || s == nil {
		return false, err
	}
	return len(s.Data[totpKey]) > 0, nil
}

// EnableTOTP stores a confirmed TOTP secret; step is the step of the code that
// confirmed it, so that code cannot be used again.
func (c *Credentials) EnableTOTP(ctx context.Context, user *v1alpha1.User, secret string, step int64) error {
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: CredentialSecretName(user.Name), Namespace: c.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, c.Client, s, func() error {
		if s.Labels == nil {
			s.Labels = map[string]string{}
		}
		s.Labels[UserLabel] = user.Name
		if s.Data == nil {
			s.Data = map[string][]byte{}
		}
		s.Data[totpKey] = []byte(secret)
		s.Data[totpLastStepKey] = []byte(strconv.FormatInt(step, 10))
		return controllerutil.SetOwnerReference(user, s, c.Client.Scheme())
	})
	if err != nil {
		return fmt.Errorf("store TOTP secret of %s: %w", user.Name, err)
	}
	return c.setMFAStatus(ctx, user, true)
}

// VerifyTOTP checks a code and consumes its time step. Concurrent uses of the
// same code race on the Secret's resourceVersion: only one wins.
func (c *Credentials) VerifyTOTP(ctx context.Context, username, code string, now time.Time) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		s, err := c.secret(ctx, username)
		if err != nil {
			return err
		}
		if s == nil || len(s.Data[totpKey]) == 0 {
			return ErrInvalidTOTP
		}
		step, ok := MatchTOTP(string(s.Data[totpKey]), code, now)
		last, _ := strconv.ParseInt(string(s.Data[totpLastStepKey]), 10, 64)
		if !ok || step <= last {
			return ErrInvalidTOTP
		}
		s.Data[totpLastStepKey] = []byte(strconv.FormatInt(step, 10))
		return c.Client.Update(ctx, s)
	})
}

// DisableTOTP removes the user's TOTP secret.
func (c *Credentials) DisableTOTP(ctx context.Context, user *v1alpha1.User) error {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		s, err := c.secret(ctx, user.Name)
		if err != nil || s == nil {
			return err
		}
		if _, ok := s.Data[totpKey]; !ok {
			return nil
		}
		delete(s.Data, totpKey)
		delete(s.Data, totpLastStepKey)
		return c.Client.Update(ctx, s)
	})
	if err != nil {
		return fmt.Errorf("remove TOTP secret of %s: %w", user.Name, err)
	}
	return c.setMFAStatus(ctx, user, false)
}

func (c *Credentials) setMFAStatus(ctx context.Context, user *v1alpha1.User, enabled bool) error {
	orig := user.DeepCopy()
	user.Status.MFAEnabled = enabled
	if err := c.Client.Status().Patch(ctx, user, client.MergeFrom(orig)); err != nil {
		return fmt.Errorf("update mfaEnabled of %s: %w", user.Name, err)
	}
	return nil
}
```

Se `Verify` (Fase 3) usa um `c.Client.Get` próprio, deixe como está: `secret` é só para os métodos novos.

- [ ] **Step 5: Run the tests to verify they pass**

Run: `go test ./internal/auth/ -run 'TOTP|Credentials' -v`
Expected: PASS (`TestTOTPMatchesRFC6238Vectors`, `TestMatchTOTPAcceptsOneStepOfSkew`, `TestNewTOTPSecretAndURI`, `TestCredentialsTOTP` e os testes de credenciais da Fase 3).

- [ ] **Step 6: Lint and commit**

Run: `make lint-fix && go test ./internal/auth/...`

```bash
git add internal/auth/totp.go internal/auth/totp_test.go internal/auth/credentials.go internal/auth/credentials_test.go
git commit -m "feat(auth): add RFC 6238 TOTP stored in the user's credentials Secret

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 2: Listar e revogar sessões

**Files:**
- Modify: `internal/auth/sessions.go`
- Modify: `internal/auth/authtest/sessions.go`
- Modify: `internal/auth/sessions_test.go`

**Interfaces:**
- Consumes: `auth.SessionStore`, `auth.PGSessions`, `authtest.MemorySessions` (Fase 3); tabela `sessions` (`id, username, created_at, expires_at, last_seen_at, source_ip, user_agent`).
- Produces:
  - `auth.SessionID(token string) string` (substitui o `sessionID` privado; é o SHA-256 em hex, seguro para expor)
  - `auth.SessionInfo{ID, Username string; CreatedAt, ExpiresAt, LastSeenAt time.Time; SourceIP, UserAgent string}`
  - `SessionStore` ganha:
    - `List(ctx, username string) ([]SessionInfo, error)` — só as não expiradas, mais recentes primeiro
    - `DeleteByID(ctx, username, id string) (bool, error)` — `false` se não existe ou é de outro usuário
    - `DeleteUser(ctx, username string) (int64, error)` — apaga todas as sessões do usuário

- [ ] **Step 1: Write the failing test**

Em `internal/auth/sessions_test.go`, apague `TestMemorySessionsMatchesContract` e acrescente (imports: `context`, `errors`, `testing`, `time`, `auth`, `authtest`):

```go
// testSessionListing runs the same checks against every SessionStore.
func testSessionListing(t *testing.T, s auth.SessionStore, setClock func(time.Time), prefix string) {
	t.Helper()
	ctx := context.Background()
	alice, bob := prefix+"alice", prefix+"bob"

	setClock(now)
	t1, _, err := s.Create(ctx, alice, "10.0.0.1", "browser-1")
	if err != nil {
		t.Fatal(err)
	}
	setClock(now.Add(time.Minute))
	t2, _, _ := s.Create(ctx, alice, "10.0.0.2", "browser-2")
	tb, _, _ := s.Create(ctx, bob, "10.0.0.3", "browser-3")

	list, err := s.List(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != auth.SessionID(t2) || list[1].ID != auth.SessionID(t1) {
		t.Fatalf("List = %+v, want t2 then t1", list)
	}
	if l := list[1]; l.Username != alice || l.SourceIP != "10.0.0.1" || l.UserAgent != "browser-1" ||
		!l.CreatedAt.Equal(now) || !l.ExpiresAt.After(now) {
		t.Fatalf("session info = %+v", l)
	}

	if ok, err := s.DeleteByID(ctx, alice, auth.SessionID(tb)); err != nil || ok {
		t.Fatalf("deleting another user's session = %v, %v", ok, err)
	}
	if ok, err := s.DeleteByID(ctx, alice, auth.SessionID(t1)); err != nil || !ok {
		t.Fatalf("DeleteByID = %v, %v", ok, err)
	}
	if _, err := s.Lookup(ctx, t1); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("deleted session still valid: %v", err)
	}

	if n, err := s.DeleteUser(ctx, alice); err != nil || n != 1 {
		t.Fatalf("DeleteUser = %d, %v", n, err)
	}
	if _, err := s.Lookup(ctx, t2); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("revoked session still valid: %v", err)
	}
	if _, err := s.Lookup(ctx, tb); err != nil {
		t.Fatalf("other users' sessions must survive: %v", err)
	}

	setClock(now.Add(48 * time.Hour))
	if list, _ := s.List(ctx, bob); len(list) != 0 {
		t.Fatalf("expired sessions listed: %+v", list)
	}
}

func TestPGSessionsListAndRevoke(t *testing.T) {
	clock := now
	s := &auth.PGSessions{Pool: db.Pool, TTL: time.Hour, Now: func() time.Time { return clock }}
	testSessionListing(t, s, func(t time.Time) { clock = t }, "list-")
}

func TestMemorySessionsListAndRevoke(t *testing.T) {
	m := authtest.NewMemorySessions()
	clock := now
	m.Now = func() time.Time { return clock }
	testSessionListing(t, m, func(t time.Time) { clock = t }, "")

	token, _, _ := m.Create(context.Background(), "carol", "", "")
	if got, err := m.Lookup(context.Background(), token); err != nil || got.Username != "carol" {
		t.Fatalf("Lookup = %+v, %v", got, err)
	}
}
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `go test ./internal/auth/ -run 'Sessions' -v`
Expected: FAIL — `undefined: auth.SessionID`, `s.List undefined`.

- [ ] **Step 3: Extend the store**

Em `internal/auth/sessions.go`:

1. Troque a interface por:

```go
// SessionInfo describes a stored session without its token.
type SessionInfo struct {
	ID         string
	Username   string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastSeenAt time.Time
	SourceIP   string
	UserAgent  string
}

// SessionStore keeps browser sessions; tokens are opaque bearer secrets.
type SessionStore interface {
	Create(ctx context.Context, username, sourceIP, userAgent string) (token string, s Session, err error)
	Lookup(ctx context.Context, token string) (Session, error)
	Delete(ctx context.Context, token string) error
	// List returns the user's unexpired sessions, newest first.
	List(ctx context.Context, username string) ([]SessionInfo, error)
	// DeleteByID deletes one of the user's sessions; false when there is none.
	DeleteByID(ctx context.Context, username, id string) (bool, error)
	// DeleteUser deletes every session of the user.
	DeleteUser(ctx context.Context, username string) (int64, error)
}
```

2. Renomeie `sessionID` para `SessionID` (e todos os usos no arquivo) com o comentário:

```go
// SessionID is the public identifier of a session: the SHA-256 of its token.
func SessionID(token string) string {
```

3. Acrescente os métodos do `PGSessions`:

```go
func (s *PGSessions) List(ctx context.Context, username string) ([]SessionInfo, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT id, username, created_at, expires_at, last_seen_at, source_ip, user_agent
		 FROM sessions WHERE username = $1 AND expires_at > $2 ORDER BY created_at DESC, id`,
		username, s.now())
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (SessionInfo, error) {
		var i SessionInfo
		err := row.Scan(&i.ID, &i.Username, &i.CreatedAt, &i.ExpiresAt, &i.LastSeenAt, &i.SourceIP, &i.UserAgent)
		return i, err
	})
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	return out, nil
}

func (s *PGSessions) DeleteByID(ctx context.Context, username, id string) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1 AND username = $2`, id, username)
	if err != nil {
		return false, fmt.Errorf("delete session: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (s *PGSessions) DeleteUser(ctx context.Context, username string) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE username = $1`, username)
	if err != nil {
		return 0, fmt.Errorf("delete sessions of %s: %w", username, err)
	}
	return tag.RowsAffected(), nil
}
```

- [ ] **Step 4: Extend the in-memory store**

Substitua `internal/auth/authtest/sessions.go` por:

```go
// Package authtest provides in-memory test doubles for package auth.
package authtest

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/lbernardo/k12r/internal/auth"
)

// MemorySessions is an in-memory auth.SessionStore.
type MemorySessions struct {
	mu       sync.Mutex
	sessions map[string]auth.SessionInfo // by token
	Now      func() time.Time
}

func NewMemorySessions() *MemorySessions {
	return &MemorySessions{sessions: map[string]auth.SessionInfo{}, Now: time.Now}
}

func (m *MemorySessions) Create(_ context.Context, username, sourceIP, userAgent string) (string, auth.Session, error) {
	token, err := auth.NewToken()
	if err != nil {
		return "", auth.Session{}, err
	}
	now := m.Now()
	info := auth.SessionInfo{
		ID: auth.SessionID(token), Username: username, CreatedAt: now, LastSeenAt: now,
		ExpiresAt: now.Add(auth.DefaultSessionTTL), SourceIP: sourceIP, UserAgent: userAgent,
	}
	m.mu.Lock()
	m.sessions[token] = info
	m.mu.Unlock()
	return token, auth.Session{Username: username, ExpiresAt: info.ExpiresAt}, nil
}

func (m *MemorySessions) Lookup(_ context.Context, token string) (auth.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[token]
	if !ok || !m.Now().Before(s.ExpiresAt) {
		return auth.Session{}, auth.ErrSessionNotFound
	}
	return auth.Session{Username: s.Username, ExpiresAt: s.ExpiresAt}, nil
}

func (m *MemorySessions) Delete(_ context.Context, token string) error {
	m.mu.Lock()
	delete(m.sessions, token)
	m.mu.Unlock()
	return nil
}

func (m *MemorySessions) List(_ context.Context, username string) ([]auth.SessionInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	var out []auth.SessionInfo
	for _, s := range m.sessions {
		if s.Username == username && now.Before(s.ExpiresAt) {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b auth.SessionInfo) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (m *MemorySessions) DeleteByID(_ context.Context, username, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for token, s := range m.sessions {
		if s.ID == id && s.Username == username {
			delete(m.sessions, token)
			return true, nil
		}
	}
	return false, nil
}

func (m *MemorySessions) DeleteUser(_ context.Context, username string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for token, s := range m.sessions {
		if s.Username == username {
			delete(m.sessions, token)
			n++
		}
	}
	return n, nil
}

// Count is the number of stored sessions.
func (m *MemorySessions) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}
```

- [ ] **Step 5: Run the tests to verify they pass**

Run: `go test ./internal/auth/... ./internal/api/... ./internal/proxy/...`
Expected: PASS (os pacotes que usam `SessionStore` ainda compilam porque só a interface cresceu e as duas implementações a cumprem).

- [ ] **Step 6: Lint and commit**

Run: `make lint-fix`

```bash
git add internal/auth/sessions.go internal/auth/authtest/sessions.go internal/auth/sessions_test.go
git commit -m "feat(auth): list and revoke a user's sessions

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 3: Limite de tentativas e cookies cifrados

**Files:**
- Create: `internal/auth/limiter.go`
- Create: `internal/auth/limiter_test.go`
- Create: `internal/api/sealed.go`
- Create: `internal/api/sealed_internal_test.go`
- Modify: `internal/api/server.go`
- Modify: `internal/api/oidc.go`

**Interfaces:**
- Consumes: `api.Server{cfg, ...}`, `oidcFlow`, `handleOIDCStart`, `handleOIDCCallback`, `setFlowCookie` (Fase 3).
- Produces:
  - `auth.NewLimiter(maxFailures int, window time.Duration) *auth.Limiter`
  - `(*Limiter).Blocked(key string, now time.Time) bool`, `(*Limiter).Fail(key string, now time.Time)`, `(*Limiter).Reset(key string)`
  - `api.newAEAD() (cipher.AEAD, error)`; campo `Server.aead cipher.AEAD` (substitui `Server.flowKey`)
  - `(*Server).seal(purpose string, v any, ttl time.Duration) (string, error)`
  - `(*Server).unseal(purpose, value string, v any) error` — `errSealed` se adulterado, expirado, de outra chave ou de outro propósito
  - constante `purposeOIDC = "oidc"`

- [ ] **Step 1: Write the failing tests**

`internal/auth/limiter_test.go`:

```go
package auth_test

import (
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/auth"
)

func TestLimiter(t *testing.T) {
	l := auth.NewLimiter(3, time.Minute)
	for i := range 3 {
		if l.Blocked("alice", now) {
			t.Fatalf("blocked after %d failures", i)
		}
		l.Fail("alice", now)
	}
	if !l.Blocked("alice", now.Add(30*time.Second)) {
		t.Fatal("not blocked after 3 failures")
	}
	if l.Blocked("bob", now) {
		t.Fatal("keys must be independent")
	}
	if l.Blocked("alice", now.Add(time.Minute)) {
		t.Fatal("still blocked after the window")
	}
	for range 3 {
		l.Fail("alice", now.Add(time.Minute))
	}
	l.Reset("alice")
	if l.Blocked("alice", now.Add(time.Minute)) {
		t.Fatal("still blocked after Reset")
	}
}
```

`internal/api/sealed_internal_test.go`:

```go
package api

import (
	"testing"
	"time"
)

func TestSealedValues(t *testing.T) {
	clock := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	aead, err := newAEAD()
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{cfg: Config{Now: func() time.Time { return clock }}, aead: aead}
	type payload struct {
		User string `json:"u"`
	}

	v, err := s.seal("mfa", payload{User: "alice"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var got payload
	if err := s.unseal("mfa", v, &got); err != nil || got.User != "alice" {
		t.Fatalf("unseal = %+v, %v", got, err)
	}
	if err := s.unseal("oidc", v, &got); err == nil {
		t.Fatal("a value sealed for one purpose must not open for another")
	}
	// Change a character in the middle: the last base64 character may carry
	// unused bits, so changing it could decode to the same bytes.
	b := []byte(v)
	if mid := len(b) / 2; b[mid] == 'A' {
		b[mid] = 'B'
	} else {
		b[mid] = 'A'
	}
	if err := s.unseal("mfa", string(b), &got); err == nil {
		t.Fatal("tampered value accepted")
	}
	otherKey, _ := newAEAD()
	other := &Server{cfg: s.cfg, aead: otherKey}
	if err := other.unseal("mfa", v, &got); err == nil {
		t.Fatal("value opened with another key")
	}
	clock = clock.Add(2 * time.Minute)
	if err := s.unseal("mfa", v, &got); err == nil {
		t.Fatal("expired value accepted")
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/auth/ -run TestLimiter -v; go test ./internal/api/ -run TestSealedValues -v`
Expected: FAIL — `undefined: auth.NewLimiter`; `undefined: newAEAD`, `s.seal undefined`.

- [ ] **Step 3: Implement the limiter**

`internal/auth/limiter.go`:

```go
package auth

import (
	"sync"
	"time"
)

// Limiter counts failures per key (user name, IP) in fixed time windows. It
// lives in memory: the manager runs a single replica.
type Limiter struct {
	maxFailures int
	window      time.Duration

	mu      sync.Mutex
	entries map[string]limiterEntry
}

type limiterEntry struct {
	count int
	start time.Time
}

const limiterPruneAt = 10000

func NewLimiter(maxFailures int, window time.Duration) *Limiter {
	return &Limiter{maxFailures: maxFailures, window: window, entries: map[string]limiterEntry{}}
}

func (l *Limiter) active(e limiterEntry, now time.Time) bool {
	return now.Before(e.start.Add(l.window))
}

// Blocked reports whether key reached the failure limit in the current window.
func (l *Limiter) Blocked(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	return ok && l.active(e, now) && e.count >= l.maxFailures
}

// Fail counts a failure for key.
func (l *Limiter) Fail(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	if !ok || !l.active(e, now) {
		e = limiterEntry{start: now}
	}
	e.count++
	l.entries[key] = e
	if len(l.entries) > limiterPruneAt {
		for k, v := range l.entries {
			if !l.active(v, now) {
				delete(l.entries, k)
			}
		}
	}
}

// Reset forgets the failures of key, after a successful sign-in.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}
```

- [ ] **Step 4: Implement sealed values**

`internal/api/sealed.go`:

```go
package api

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

// errSealed hides why a sealed value was refused.
var errSealed = errors.New("invalid or expired state")

type sealedEnvelope struct {
	Purpose string          `json:"p"`
	Expires int64           `json:"e"`
	Value   json.RawMessage `json:"v"`
}

// newAEAD returns AES-256-GCM with a random key. The key lives only in this
// process: restarting the manager invalidates sign-ins in progress.
func newAEAD() (cipher.AEAD, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// seal encrypts v for a purpose ("oidc", "mfa"); the result is URL-safe and
// only opens with the same purpose before ttl elapses.
func (s *Server) seal(purpose string, v any, ttl time.Duration) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	plain, err := json.Marshal(sealedEnvelope{Purpose: purpose, Expires: s.cfg.Now().Add(ttl).Unix(), Value: raw})
	if err != nil {
		return "", err
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(s.aead.Seal(nonce, nonce, plain, []byte(purpose))), nil
}

// unseal opens a value made by seal into v.
func (s *Server) unseal(purpose, value string, v any) error {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	n := s.aead.NonceSize()
	if err != nil || len(raw) < n {
		return errSealed
	}
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], []byte(purpose))
	if err != nil {
		return errSealed
	}
	var env sealedEnvelope
	if err := json.Unmarshal(plain, &env); err != nil || env.Purpose != purpose || s.cfg.Now().Unix() > env.Expires {
		return errSealed
	}
	if err := json.Unmarshal(env.Value, v); err != nil {
		return errSealed
	}
	return nil
}
```

- [ ] **Step 5: Use it in the server and in the OIDC flow**

Em `internal/api/server.go`:

1. Some ao import `"crypto/cipher"` e remova `"crypto/rand"`.
2. No struct `Server`, troque `flowKey []byte` por `aead cipher.AEAD`.
3. Em `New`, troque o bloco que gera `s.flowKey` por:

```go
	aead, err := newAEAD()
	if err != nil {
		return nil, fmt.Errorf("create state cipher: %w", err)
	}
	s.aead = aead
```

Em `internal/api/oidc.go`:

1. Apague as funções `sign`, `sealFlow` e `openFlow`, e o campo `Expires` de `oidcFlow`.
2. No bloco `const`, acrescente `purposeOIDC = "oidc"`.
3. Em `handleOIDCStart`, troque a construção de `f` e o `sealFlow` por:

```go
	f := oidcFlow{
		State: state, Nonce: nonce, Verifier: oauth2.GenerateVerifier(),
		Next: safeNext(r.URL.Query().Get("next")),
	}
	sealed, err := s.seal(purposeOIDC, f, oidcFlowTTL)
```

4. Em `handleOIDCCallback`, troque

```go
	f, err := s.openFlow(c.Value)
	if err != nil || q.Get("state") != f.State {
```

por

```go
	var f oidcFlow
	if err := s.unseal(purposeOIDC, c.Value, &f); err != nil || q.Get("state") != f.State {
```

5. Remova os imports que ficaram sem uso: `crypto/hmac`, `crypto/sha256`, `encoding/base64`, `encoding/json` e `strings` (confira com `go build ./internal/api/`).

- [ ] **Step 6: Run the tests to verify they pass**

Run: `go test ./internal/auth/ -run TestLimiter -v && go test ./internal/api/...`
Expected: PASS, incluindo `TestSealedValues` e os testes OIDC da Fase 3 (`TestOIDCAutoProvisionsUser`, `TestOIDCRefusals`...), que agora exercitam o estado cifrado.

- [ ] **Step 7: Lint and commit**

Run: `make lint-fix`

```bash
git add internal/auth/limiter.go internal/auth/limiter_test.go internal/api/sealed.go internal/api/sealed_internal_test.go internal/api/server.go internal/api/oidc.go
git commit -m "feat(api): add a failure limiter and encrypted state cookies

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 4: Login em JSON com segundo fator, e o passo de MFA nas páginas

**Files:**
- Create: `internal/api/login.go`
- Create: `internal/api/login_test.go`
- Create: `internal/api/templates/mfa.html`
- Modify: `internal/api/pages.go`
- Modify: `internal/api/server.go`
- Modify: `internal/api/helpers_test.go`
- Modify: `internal/apitypes/types.go`
- Modify: `internal/audit/event.go`

**Interfaces:**
- Consumes: Task 1 (`auth.NewTOTPSecret`, `auth.MatchTOTP`, `auth.TOTPURI`, `Credentials.HasTOTP/EnableTOTP/VerifyTOTP`), Task 3 (`auth.Limiter`, `s.seal`, `s.unseal`), Fase 3 (`s.checkLocalLogin`, `s.startSession`, `s.renderLogin`, `s.render`, `s.sameOrigin`, `safeNext`, `s.record`, `s.secure`).
- Produces:
  - `api.Config.RequireAdminMFA bool`
  - campos `Server.userLimiter`, `Server.ipLimiter *auth.Limiter` (5 e 30 falhas a cada 5 min)
  - tipos e funções em `internal/api/login.go`: `mfaChallenge{User, Mode, Secret, Next}`; modos `mfaVerify`, `mfaEnroll`, `mfaSelfEnroll`; `(*Server).mfaRequired(u) bool`; `(*Server).enableTOTP(r, user, secret, code) error`; `(*Server).enrollment(username, secret) *apitypes.MFAEnrollment`; `(*Server).setMFACookie(w, ch) error`; `(*Server).readMFACookie(r) (mfaChallenge, error)`; `(*Server).clearMFACookie(w)`; `(*Server).rateLimited(username, ip, now) bool`; `(*Server).loginFailed(username, ip, now)`
  - rotas: `GET /api/v1/auth/providers`, `POST /api/v1/auth/login`, `POST /api/v1/auth/mfa`, `GET /login/mfa`, `POST /login/mfa`
  - `apitypes.LoginRequest`, `LoginResponse`, `MFAEnrollment`, `MFACode`, `AuthProviders`; constantes `LoginOK`, `LoginMFARequired`, `LoginMFAEnrollmentRequired`
  - `audit.TypeMFAEnabled = "auth.mfa_enabled"`
  - helpers de teste: `jsonReq`, `withCookies`, `cookie`, `totp`, `(*env).enableTOTP`

- [ ] **Step 1: Add the API types and the audit type**

Em `internal/apitypes/types.go`, acrescente:

```go
// LoginRequest signs in with a local password.
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Login statuses.
const (
	LoginOK                    = "ok"
	LoginMFARequired           = "mfa_required"
	LoginMFAEnrollmentRequired = "mfa_enrollment_required"
)

// LoginResponse tells whether the sign-in is complete or needs a TOTP code
// (POST /api/v1/auth/mfa). Enrollment is set when the user must first add the
// secret to an authenticator app.
type LoginResponse struct {
	Status     string         `json:"status"`
	Enrollment *MFAEnrollment `json:"enrollment,omitempty"`
}

// MFAEnrollment is a new TOTP secret and its otpauth:// URI (for a QR code).
type MFAEnrollment struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
}

// MFACode carries a 6-digit TOTP code.
type MFACode struct {
	Code string `json:"code"`
}

// AuthProviders lists the sign-in methods offered by the login screen.
type AuthProviders struct {
	Local bool `json:"local"`
	OIDC  bool `json:"oidc"`
}
```

Em `internal/audit/event.go`, no bloco de constantes, acrescente:

```go
	TypeMFAEnabled        = "auth.mfa_enabled"
```

- [ ] **Step 2: Add test helpers**

Em `internal/api/helpers_test.go`, acrescente (usa `auth`, `types`, `time` e `v1alpha1`, que o arquivo já importa):

```go
// jsonReq builds a request with a JSON body.
func jsonReq(t *testing.T, method, path string, v any) *http.Request {
	t.Helper()
	r := httptest.NewRequest(method, path, jsonBody(t, v))
	r.Header.Set("Content-Type", "application/json")
	return r
}

// withCookies sends back the cookies a previous response set.
func withCookies(r *http.Request, prev *httptest.ResponseRecorder) *http.Request {
	for _, c := range prev.Result().Cookies() {
		if c.MaxAge >= 0 && c.Value != "" {
			r.AddCookie(c)
		}
	}
	return r
}

// cookie returns the cookie a response set, or nil.
func cookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name && c.MaxAge >= 0 && c.Value != "" {
			return c
		}
	}
	return nil
}

// totp returns the code of secret at a time.
func totp(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	code, err := auth.TOTPCode(secret, at)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// enableTOTP gives the user a TOTP secret whose code at `now` is still unused.
func (e *env) enableTOTP(name string) string {
	e.t.Helper()
	var u v1alpha1.User
	if err := e.client.Get(context.Background(), types.NamespacedName{Name: name}, &u); err != nil {
		e.t.Fatal(err)
	}
	secret, err := auth.NewTOTPSecret()
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.creds.EnableTOTP(context.Background(), &u, secret, now.Unix()/30-2); err != nil {
		e.t.Fatal(err)
	}
	return secret
}
```

- [ ] **Step 3: Write the failing tests**

`internal/api/login_test.go`:

```go
package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

const password = "correct horse battery"

func loginJSON(t *testing.T, username string) *http.Request {
	return jsonReq(t, "POST", "/api/v1/auth/login", apitypes.LoginRequest{Username: username, Password: password})
}

func mfaJSON(t *testing.T, code string, prev *httptest.ResponseRecorder) *http.Request {
	r := jsonReq(t, "POST", "/api/v1/auth/mfa", apitypes.MFACode{Code: code})
	if prev != nil {
		withCookies(r, prev)
	}
	return r
}

func requireMFA(c *api.Config) { c.RequireAdminMFA = true }

func TestAuthProviders(t *testing.T) {
	e := newEnv(t)
	got := decode[apitypes.AuthProviders](t, e.do(httptest.NewRequest("GET", "/api/v1/auth/providers", nil)))
	if !got.Local || got.OIDC {
		t.Fatalf("providers = %+v", got)
	}
}

func TestAPILoginWithoutMFA(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", password)

	rec := e.do(loginJSON(t, "alice"))
	if rec.Code != http.StatusOK || decode[apitypes.LoginResponse](t, rec).Status != apitypes.LoginOK {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	if cookie(rec, auth.SessionCookie) == nil || e.sessions.Count() != 1 {
		t.Fatalf("no session: cookies=%v sessions=%d", rec.Result().Cookies(), e.sessions.Count())
	}
	if ev, ok := e.audit.last(audit.TypeLogin); !ok || ev.Username != "alice" || ev.Details["method"] != "local" {
		t.Fatalf("login event = %+v", ev)
	}
}

func TestAPILoginRefusals(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", password)

	r := httptest.NewRequest("POST", "/api/v1/auth/login", jsonBody(t, apitypes.LoginRequest{Username: "alice", Password: password}))
	r.Header.Set("Content-Type", "text/plain")
	if rec := e.do(r); rec.Code != http.StatusForbidden || decode[apitypes.Error](t, rec).Code != "cross_origin" {
		t.Fatalf("non-JSON body: %d %s", rec.Code, rec.Body)
	}
	r = loginJSON(t, "alice")
	r.Header.Set("Origin", "https://evil.example")
	if rec := e.do(r); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin: %d", rec.Code)
	}

	bad := apitypes.LoginRequest{Username: "alice", Password: "wrong horse battery"}
	for i := range 5 {
		rec := e.do(jsonReq(t, "POST", "/api/v1/auth/login", bad))
		if rec.Code != http.StatusUnauthorized || decode[apitypes.Error](t, rec).Code != "invalid_credentials" {
			t.Fatalf("attempt %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	rec := e.do(loginJSON(t, "alice"))
	if rec.Code != http.StatusTooManyRequests || decode[apitypes.Error](t, rec).Code != "too_many_attempts" {
		t.Fatalf("after 5 failures: %d %s", rec.Code, rec.Body)
	}
	if ev, ok := e.audit.last(audit.TypeLoginFailed); !ok || ev.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("rate limit not audited: %+v", ev)
	}
	if e.sessions.Count() != 0 {
		t.Fatal("a refused login created a session")
	}
}

func TestAPILoginEnrollsAdminInTOTP(t *testing.T) {
	e := newEnv(t, requireMFA)
	e.setPassword("root", password)

	rec := e.do(loginJSON(t, "root"))
	resp := decode[apitypes.LoginResponse](t, rec)
	if rec.Code != http.StatusOK || resp.Status != apitypes.LoginMFAEnrollmentRequired || resp.Enrollment == nil ||
		resp.Enrollment.Secret == "" || !strings.HasPrefix(resp.Enrollment.URI, "otpauth://totp/") {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	if cookie(rec, auth.SessionCookie) != nil || cookie(rec, "k12r_mfa") == nil {
		t.Fatal("the session must wait for the second factor")
	}

	if r := e.do(mfaJSON(t, "000000", rec)); r.Code != http.StatusUnauthorized || decode[apitypes.Error](t, r).Code != "invalid_code" {
		t.Fatalf("wrong code: %d %s", r.Code, r.Body)
	}
	done := e.do(mfaJSON(t, totp(t, resp.Enrollment.Secret, now), rec))
	if done.Code != http.StatusOK || decode[apitypes.LoginResponse](t, done).Status != apitypes.LoginOK || cookie(done, auth.SessionCookie) == nil {
		t.Fatalf("enrollment: %d %s", done.Code, done.Body)
	}

	var root v1alpha1.User
	_ = e.client.Get(context.Background(), types.NamespacedName{Name: "root"}, &root)
	if !root.Status.MFAEnabled {
		t.Fatal("status.mfaEnabled not set")
	}
	if _, ok := e.audit.last(audit.TypeMFAEnabled); !ok {
		t.Fatal("enrollment not audited")
	}
	if ev, _ := e.audit.last(audit.TypeLogin); ev.Details["method"] != "local+totp" {
		t.Fatalf("login method = %v", ev.Details["method"])
	}
}

func TestAPILoginVerifiesTOTP(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", password)
	secret := e.enableTOTP("alice")
	code := totp(t, secret, now)

	rec := e.do(loginJSON(t, "alice"))
	if decode[apitypes.LoginResponse](t, rec).Status != apitypes.LoginMFARequired || cookie(rec, auth.SessionCookie) != nil {
		t.Fatalf("login: %s", rec.Body)
	}
	if r := e.do(mfaJSON(t, code, rec)); r.Code != http.StatusOK {
		t.Fatalf("valid code: %d %s", r.Code, r.Body)
	}

	rec = e.do(loginJSON(t, "alice"))
	if r := e.do(mfaJSON(t, code, rec)); r.Code != http.StatusUnauthorized || decode[apitypes.Error](t, r).Code != "invalid_code" {
		t.Fatalf("replayed code: %d %s", r.Code, r.Body)
	}
	if r := e.do(mfaJSON(t, code, nil)); r.Code != http.StatusUnauthorized || decode[apitypes.Error](t, r).Code != "mfa_expired" {
		t.Fatalf("no challenge: %d %s", r.Code, r.Body)
	}
}

func TestLoginPagesMFAStep(t *testing.T) {
	e := newEnv(t, requireMFA)
	e.setPassword("root", password)

	rec := e.do(loginForm("root", password, "/cli/login?port=9999"))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login/mfa" || cookie(rec, auth.SessionCookie) != nil {
		t.Fatalf("password step: %d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	page := e.do(withCookies(httptest.NewRequest("GET", "/login/mfa", nil), rec))
	body := page.Body.String()
	m := regexp.MustCompile(`<pre class="secret">([A-Z2-7]+)</pre>`).FindStringSubmatch(body)
	if page.Code != http.StatusOK || m == nil || !strings.Contains(body, `name="code"`) || !strings.Contains(body, "otpauth://totp/") {
		t.Fatalf("MFA page: %d\n%s", page.Code, body)
	}

	form := url.Values{"code": {totp(t, m[1], now)}}
	r := httptest.NewRequest("POST", "/login/mfa", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	done := e.do(withCookies(r, rec))
	if done.Code != http.StatusSeeOther || done.Header().Get("Location") != "/cli/login?port=9999" || cookie(done, auth.SessionCookie) == nil {
		t.Fatalf("code step: %d location=%q", done.Code, done.Header().Get("Location"))
	}

	if loc := e.do(httptest.NewRequest("GET", "/login/mfa", nil)).Header().Get("Location"); loc != "/login" {
		t.Fatalf("MFA page without a challenge redirects to %q", loc)
	}
}
```

- [ ] **Step 4: Run the tests to verify they fail**

Run: `go test ./internal/api/ -run 'AuthProviders|APILogin|LoginPagesMFA' -v`
Expected: FAIL — `c.RequireAdminMFA undefined` (o pacote de teste não compila).

- [ ] **Step 5: Implement the login core and JSON endpoints**

`internal/api/login.go`:

```go
package api

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"time"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

const (
	mfaCookie  = "k12r_mfa"
	mfaTTL     = 5 * time.Minute
	purposeMFA = "mfa"

	mfaVerify     = "verify"      // sign-in of a user with TOTP
	mfaEnroll     = "enroll"      // sign-in that must first enroll TOTP
	mfaSelfEnroll = "self-enroll" // enrollment started from the profile
)

var (
	errRateLimited   = errors.New("too many failed attempts")
	errChallenge     = errors.New("no sign-in in progress")
	errLoginInternal = errors.New("internal error")
)

// mfaChallenge is a pending TOTP step, kept in an encrypted cookie.
type mfaChallenge struct {
	User   string `json:"u"`
	Mode   string `json:"m"`
	Secret string `json:"k,omitempty"` // TOTP secret being enrolled
	Next   string `json:"x,omitempty"` // where the HTML flow goes afterwards
}

// loginStep is the outcome of a password check: a complete sign-in (user) or
// a TOTP step (challenge).
type loginStep struct {
	user      *v1alpha1.User
	challenge *mfaChallenge
}

func (s *Server) rateLimited(username, ip string, now time.Time) bool {
	return s.userLimiter.Blocked(username, now) || s.ipLimiter.Blocked(ip, now)
}

func (s *Server) loginFailed(username, ip string, now time.Time) {
	s.userLimiter.Fail(username, now)
	s.ipLimiter.Fail(ip, now)
}

// mfaRequired reports whether the user may only sign in with TOTP.
func (s *Server) mfaRequired(u *v1alpha1.User) bool {
	return s.cfg.RequireAdminMFA && auth.ProviderOf(u) == v1alpha1.AuthProviderLocal && auth.HasRole(u, v1alpha1.RoleAdmin)
}

// passwordStep checks a local password and decides whether a TOTP step follows.
func (s *Server) passwordStep(r *http.Request, username, password, next string) (loginStep, error) {
	now, ip := s.cfg.Now(), audit.SourceIP(r)
	if s.rateLimited(username, ip, now) {
		return loginStep{}, errRateLimited
	}
	user, err := s.checkLocalLogin(r.Context(), username, password)
	if err != nil {
		s.loginFailed(username, ip, now)
		return loginStep{}, err
	}
	hasTOTP, err := s.cfg.Credentials.HasTOTP(r.Context(), user.Name)
	if err != nil {
		return loginStep{}, fmt.Errorf("%w: %w", errLoginInternal, err)
	}
	switch {
	case hasTOTP:
		return loginStep{challenge: &mfaChallenge{User: user.Name, Mode: mfaVerify, Next: next}}, nil
	case s.mfaRequired(user):
		secret, err := auth.NewTOTPSecret()
		if err != nil {
			return loginStep{}, fmt.Errorf("%w: %w", errLoginInternal, err)
		}
		return loginStep{challenge: &mfaChallenge{User: user.Name, Mode: mfaEnroll, Secret: secret, Next: next}}, nil
	}
	s.userLimiter.Reset(username)
	return loginStep{user: user}, nil
}

// mfaStep completes a sign-in challenge with a TOTP code.
func (s *Server) mfaStep(r *http.Request, ch mfaChallenge, code string) (*v1alpha1.User, error) {
	ctx, now, ip := r.Context(), s.cfg.Now(), audit.SourceIP(r)
	if s.rateLimited(ch.User, ip, now) {
		return nil, errRateLimited
	}
	user, err := auth.LoadUser(ctx, s.cfg.Client, ch.User)
	if err != nil {
		return nil, err
	}
	switch ch.Mode {
	case mfaVerify:
		err = s.cfg.Credentials.VerifyTOTP(ctx, user.Name, code, now)
	case mfaEnroll:
		err = s.enableTOTP(r, user, ch.Secret, code)
	default:
		return nil, errChallenge
	}
	if errors.Is(err, auth.ErrInvalidTOTP) {
		s.loginFailed(ch.User, ip, now)
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLoginInternal, err)
	}
	s.userLimiter.Reset(user.Name)
	return user, nil
}

// enableTOTP confirms a new secret with a code from the user's app.
func (s *Server) enableTOTP(r *http.Request, user *v1alpha1.User, secret, code string) error {
	step, ok := auth.MatchTOTP(secret, code, s.cfg.Now())
	if !ok {
		return auth.ErrInvalidTOTP
	}
	if err := s.cfg.Credentials.EnableTOTP(r.Context(), user, secret, step); err != nil {
		return err
	}
	s.record(r, audit.TypeMFAEnabled, user.Name, http.StatusOK, map[string]any{"target": user.Name})
	return nil
}

// failLogin audits a refused sign-in step and maps the error to a response.
func (s *Server) failLogin(r *http.Request, username, method string, err error) (status int, code, message string) {
	status, code, message = http.StatusUnauthorized, "invalid_credentials", "Invalid username or password."
	switch {
	case errors.Is(err, errRateLimited):
		status, code, message = http.StatusTooManyRequests, "too_many_attempts", "Too many failed attempts, try again in a few minutes."
	case errors.Is(err, auth.ErrInvalidTOTP):
		code, message = "invalid_code", "The authentication code is invalid or was already used."
	case errors.Is(err, errChallenge):
		code, message = "mfa_expired", "The sign-in attempt expired, sign in again."
	case errors.Is(err, errLoginInternal):
		s.cfg.Log.Error(err, "Failed to process sign-in", "user", username)
		status, code, message = http.StatusInternalServerError, "internal", "Sign-in failed, try again."
	}
	s.record(r, audit.TypeLoginFailed, username, status, map[string]any{"method": method, "reason": err.Error()})
	return status, code, message
}

func (s *Server) enrollment(username, secret string) *apitypes.MFAEnrollment {
	return &apitypes.MFAEnrollment{
		Secret: secret,
		URI:    auth.TOTPURI("k12r ("+s.cfg.ExternalURL.Host+")", username, secret),
	}
}

func (s *Server) setMFACookie(w http.ResponseWriter, ch mfaChallenge) error {
	v, err := s.seal(purposeMFA, ch, mfaTTL)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: mfaCookie, Value: v, Path: "/", MaxAge: int(mfaTTL.Seconds()),
		HttpOnly: true, Secure: s.secure(), SameSite: http.SameSiteStrictMode,
	})
	return nil
}

func (s *Server) readMFACookie(r *http.Request) (mfaChallenge, error) {
	var ch mfaChallenge
	c, err := r.Cookie(mfaCookie)
	if err != nil || s.unseal(purposeMFA, c.Value, &ch) != nil {
		return mfaChallenge{}, errChallenge
	}
	return ch, nil
}

func (s *Server) clearMFACookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: mfaCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.secure(), SameSite: http.SameSiteStrictMode,
	})
}

// jsonPost guards unauthenticated JSON endpoints against cross-site use: the
// Origin must be ours (or absent) and the body JSON, which a browser cannot
// send cross-site without a CORS preflight.
func (s *Server) jsonPost(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if !s.sameOrigin(r) || mt != "application/json" {
			writeError(w, http.StatusForbidden, "cross_origin", "cross-origin or non-JSON request refused")
			return
		}
		h(w, r)
	}
}

func (s *Server) handleProviders(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, apitypes.AuthProviders{Local: true, OIDC: s.oidcEnabled()})
}

func (s *Server) handleAPILogin(w http.ResponseWriter, r *http.Request) {
	var body apitypes.LoginRequest
	if !readJSON(w, r, &body) {
		return
	}
	username := strings.TrimSpace(body.Username)
	step, err := s.passwordStep(r, username, body.Password, "")
	if err != nil {
		status, code, msg := s.failLogin(r, username, "local", err)
		writeError(w, status, code, msg)
		return
	}
	if step.challenge == nil {
		s.finishAPILogin(w, r, step.user, "local")
		return
	}
	if err := s.setMFACookie(w, *step.challenge); err != nil {
		s.cfg.Log.Error(err, "Failed to start MFA step", "user", username)
		writeError(w, http.StatusInternalServerError, "internal", "Sign-in failed, try again.")
		return
	}
	resp := apitypes.LoginResponse{Status: apitypes.LoginMFARequired}
	if step.challenge.Mode == mfaEnroll {
		resp.Status = apitypes.LoginMFAEnrollmentRequired
		resp.Enrollment = s.enrollment(step.challenge.User, step.challenge.Secret)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAPIMFA(w http.ResponseWriter, r *http.Request) {
	var body apitypes.MFACode
	if !readJSON(w, r, &body) {
		return
	}
	ch, err := s.readMFACookie(r)
	if err == nil && ch.Mode == mfaSelfEnroll {
		err = errChallenge
	}
	if err != nil {
		status, code, msg := s.failLogin(r, "", "totp", err)
		writeError(w, status, code, msg)
		return
	}
	user, err := s.mfaStep(r, ch, body.Code)
	if err != nil {
		status, code, msg := s.failLogin(r, ch.User, "totp", err)
		writeError(w, status, code, msg)
		return
	}
	s.clearMFACookie(w)
	s.finishAPILogin(w, r, user, "local+totp")
}

func (s *Server) finishAPILogin(w http.ResponseWriter, r *http.Request, user *v1alpha1.User, method string) {
	if err := s.startSession(w, r, user, method, nil); err != nil {
		s.cfg.Log.Error(err, "Failed to start session", "user", user.Name)
		writeError(w, http.StatusInternalServerError, "internal", "Sign-in failed, try again.")
		return
	}
	writeJSON(w, http.StatusOK, apitypes.LoginResponse{Status: apitypes.LoginOK})
}
```

- [ ] **Step 6: Wire the server**

Em `internal/api/server.go`:

1. No `Config`, depois de `OIDC`, acrescente:

```go
	// RequireAdminMFA makes local admins enroll and use TOTP.
	RequireAdminMFA bool
```

2. No struct `Server`, acrescente:

```go
	userLimiter *auth.Limiter
	ipLimiter   *auth.Limiter
```

3. Em `New`, na construção de `s`, acrescente:

```go
		userLimiter: auth.NewLimiter(5, 5*time.Minute),
		ipLimiter:   auth.NewLimiter(30, 5*time.Minute),
```

4. Em `routes()`, depois de `POST /api/v1/auth/logout`, acrescente:

```go
	s.mux.HandleFunc("GET /api/v1/auth/providers", s.handleProviders)
	s.mux.HandleFunc("POST /api/v1/auth/login", s.jsonPost(s.handleAPILogin))
	s.mux.HandleFunc("POST /api/v1/auth/mfa", s.jsonPost(s.handleAPIMFA))
	s.mux.HandleFunc("GET /login/mfa", s.handleMFAPage)
	s.mux.HandleFunc("POST /login/mfa", s.handleMFAForm)
```

- [ ] **Step 7: Add the MFA step to the HTML pages**

`internal/api/templates/mfa.html`:

```html
<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Two-factor authentication · k12r</title>
  {{template "style"}}
</head>
<body>
<main>
  <h1>{{if .Enroll}}Set up two-factor authentication{{else}}Two-factor authentication{{end}}</h1>
  {{if .Error}}<p class="error" role="alert">{{.Error}}</p>{{end}}
  {{if .Enroll}}
  <p>Your account requires an authenticator app. Add this key to the app, then enter the 6-digit code it shows.</p>
  <pre class="secret">{{.Secret}}</pre>
  <p><a href="{{.URI}}">Open in an authenticator app</a></p>
  {{end}}
  <form method="post" action="/login/mfa">
    <label>Authentication code <input name="code" inputmode="numeric" autocomplete="one-time-code" pattern="[0-9]{6}" maxlength="6" required autofocus></label>
    <button type="submit">Verify</button>
  </form>
  <a href="/login">Start over</a>
</main>
</body>
</html>
```

Em `internal/api/pages.go`:

1. Acrescente o tipo da página, perto de `loginPage`:

```go
type mfaPage struct {
	Enroll bool
	Secret string
	URI    template.URL
	Error  string
}
```

2. Substitua a função `handleLogin` inteira por:

```go
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		http.Error(w, "cross-origin sign-in refused", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	username := strings.TrimSpace(r.PostForm.Get("username"))
	next := safeNext(r.PostForm.Get("next"))
	step, err := s.passwordStep(r, username, r.PostForm.Get("password"), next)
	if err != nil {
		status, _, msg := s.failLogin(r, username, "local", err)
		s.renderLogin(w, status, next, msg)
		return
	}
	if step.challenge != nil {
		if err := s.setMFACookie(w, *step.challenge); err != nil {
			s.cfg.Log.Error(err, "Failed to start MFA step", "user", username)
			s.renderLogin(w, http.StatusInternalServerError, next, "Sign-in failed, try again.")
			return
		}
		http.Redirect(w, r, "/login/mfa", http.StatusSeeOther)
		return
	}
	if err := s.startSession(w, r, step.user, "local", nil); err != nil {
		s.cfg.Log.Error(err, "Failed to start session", "user", step.user.Name)
		s.renderLogin(w, http.StatusInternalServerError, next, "Sign-in failed, try again.")
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) renderMFA(w http.ResponseWriter, status int, ch mfaChallenge, msg string) {
	p := mfaPage{Enroll: ch.Mode == mfaEnroll, Error: msg}
	if p.Enroll {
		e := s.enrollment(ch.User, ch.Secret)
		p.Secret = e.Secret
		p.URI = template.URL(e.URI) //nolint:gosec // otpauth URI built by the server from a random secret
	}
	s.render(w, status, "mfa.html", p)
}

// signInChallenge returns the pending sign-in challenge, if any.
func (s *Server) signInChallenge(r *http.Request) (mfaChallenge, bool) {
	ch, err := s.readMFACookie(r)
	return ch, err == nil && ch.Mode != mfaSelfEnroll
}

func (s *Server) handleMFAPage(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.signInChallenge(r)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.renderMFA(w, http.StatusOK, ch, "")
}

func (s *Server) handleMFAForm(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		http.Error(w, "cross-origin sign-in refused", http.StatusForbidden)
		return
	}
	ch, ok := s.signInChallenge(r)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	user, err := s.mfaStep(r, ch, r.PostForm.Get("code"))
	if err != nil {
		status, _, msg := s.failLogin(r, ch.User, "totp", err)
		s.renderMFA(w, status, ch, msg)
		return
	}
	s.clearMFACookie(w)
	if err := s.startSession(w, r, user, "local+totp", nil); err != nil {
		s.cfg.Log.Error(err, "Failed to start session", "user", user.Name)
		s.renderLogin(w, http.StatusInternalServerError, ch.Next, "Sign-in failed, try again.")
		return
	}
	http.Redirect(w, r, safeNext(ch.Next), http.StatusSeeOther)
}
```

3. Se o template `style` (em `templates/style.html`) não tiver regra para `pre`, acrescente nele:

```css
pre.secret { font-size: 1.1rem; letter-spacing: .1em; padding: .5rem; background: #f3f4f6; border-radius: 4px; overflow-x: auto; }
```

- [ ] **Step 8: Run the tests to verify they pass**

Run: `go test ./internal/api/... -v -run 'AuthProviders|APILogin|LoginPages|LocalLogin|LoginRefusals|OIDC'`
Expected: PASS — inclusive os testes de login da Fase 3, que continuam valendo (sem `RequireAdminMFA` nada muda para eles).

- [ ] **Step 9: Lint and commit**

Run: `make lint-fix && go test ./internal/api/...`

```bash
git add internal/api/login.go internal/api/login_test.go internal/api/templates/ internal/api/pages.go internal/api/server.go internal/api/helpers_test.go internal/apitypes/types.go internal/audit/event.go
git commit -m "feat(api): sign in with JSON and a TOTP second factor

Local admins must enroll TOTP on their next sign-in when
RequireAdminMFA is set. The HTML pages gain the same step so the CLI
login keeps working until the web UI replaces them.

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 5: Papéis, autoatendimento (MFA e sessões) e ações de admin sobre usuários

**Files:**
- Create: `internal/api/authz.go`
- Create: `internal/api/selfservice.go`
- Create: `internal/api/selfservice_test.go`
- Modify: `internal/api/handlers.go`
- Modify: `internal/api/server.go`
- Modify: `internal/api/helpers_test.go`
- Modify: `internal/apitypes/types.go`
- Modify: `internal/audit/event.go`

**Interfaces:**
- Consumes: Task 1 (`Credentials.HasTOTP/VerifyTOTP/DisableTOTP`, `auth.NewTOTPSecret`), Task 2 (`SessionStore.List/DeleteByID/DeleteUser`, `auth.SessionID`), Task 4 (`mfaChallenge`, `mfaSelfEnroll`, `s.setMFACookie`, `s.readMFACookie`, `s.clearMFACookie`, `s.enableTOTP`, `s.enrollment`, `s.mfaRequired`, `s.rateLimited`, `s.loginFailed`).
- Produces:
  - `canRead(u *v1alpha1.User) bool` (admin ou viewer), `canWrite(u *v1alpha1.User) bool` (admin)
  - `(*Server).reader(h identityHandler) http.HandlerFunc`, `(*Server).admin(h identityHandler) http.HandlerFunc` — autenticam e exigem o papel (`403 forbidden`)
  - `(*Server).revokeSessions(r *http.Request, actor, username string)` — apaga as sessões e audita
  - `(*Server).loadUserParam(w, r) (*v1alpha1.User, bool)` — User de `{name}`, desativado ou não
  - rotas: `POST /api/v1/me/mfa`, `POST /api/v1/me/mfa/confirm`, `POST /api/v1/me/mfa/disable`, `GET /api/v1/me/sessions`, `DELETE /api/v1/me/sessions/{id}`, `DELETE /api/v1/users/{name}/mfa`, `DELETE /api/v1/users/{name}/sessions`
  - `apitypes.Me` ganha `MFAEnabled`, `MFARequired`; novos `apitypes.MFADisable`, `Session`, `SessionList`
  - `audit.TypeMFADisabled = "auth.mfa_disabled"`, `audit.TypeSessionsRevoked = "auth.sessions_revoked"`
  - usuário `vera` (papel `viewer`) nos objetos padrão dos testes de `internal/api`

- [ ] **Step 1: Add the types, the audit types and the viewer test user**

Em `internal/apitypes/types.go`, acrescente ao struct `Me` (depois de `Clusters`):

```go
	MFAEnabled  bool     `json:"mfaEnabled"`
	MFARequired bool     `json:"mfaRequired"`
```

e acrescente os tipos:

```go
// MFADisable turns off the caller's TOTP; both factors are required.
type MFADisable struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

// Session is one of the caller's browser sessions.
type Session struct {
	ID         string    `json:"id"`
	CreatedAt  time.Time `json:"createdAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	SourceIP   string    `json:"sourceIP"`
	UserAgent  string    `json:"userAgent"`
	Current    bool      `json:"current"`
}

type SessionList struct {
	Items []Session `json:"items"`
}
```

Em `internal/audit/event.go`, acrescente:

```go
	TypeMFADisabled       = "auth.mfa_disabled"
	TypeSessionsRevoked   = "auth.sessions_revoked"
```

Em `internal/api/helpers_test.go`, em `defaultObjects`, depois de `root`, acrescente:

```go
		user("vera", func(u *v1alpha1.User) { u.Spec.Roles = []v1alpha1.PlatformRole{v1alpha1.RoleViewer} }),
```

- [ ] **Step 2: Write the failing tests**

`internal/api/selfservice_test.go`:

```go
package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

func TestAdminAndReaderRoles(t *testing.T) {
	e := newEnv(t)
	del := func(actor string) int {
		return e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/alice/sessions", nil), actor)).Code
	}
	if code := del("bob"); code != http.StatusForbidden {
		t.Fatalf("no role: %d", code)
	}
	if code := del("vera"); code != http.StatusForbidden {
		t.Fatalf("viewer: %d", code)
	}
	if code := del("root"); code != http.StatusNoContent {
		t.Fatalf("admin: %d", code)
	}
}

func TestMeReportsMFA(t *testing.T) {
	e := newEnv(t, requireMFA)
	me := decode[apitypes.Me](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/me", nil), "root")))
	if me.MFAEnabled || !me.MFARequired {
		t.Fatalf("root me = %+v", me)
	}
	e.enableTOTP("alice")
	me = decode[apitypes.Me](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/me", nil), "alice")))
	if !me.MFAEnabled || me.MFARequired {
		t.Fatalf("alice me = %+v", me)
	}
}

func TestSelfEnrollMFA(t *testing.T) {
	e := newEnv(t)
	start := e.do(e.asSession(jsonReq(t, "POST", "/api/v1/me/mfa", struct{}{}), "alice"))
	enr := decode[apitypes.MFAEnrollment](t, start)
	if start.Code != http.StatusOK || enr.Secret == "" || cookie(start, "k12r_mfa") == nil {
		t.Fatalf("start: %d %s", start.Code, start.Body)
	}
	confirm := func(code string) *httptest.ResponseRecorder {
		return e.do(e.asSession(withCookies(jsonReq(t, "POST", "/api/v1/me/mfa/confirm", apitypes.MFACode{Code: code}), start), "alice"))
	}
	if rec := confirm("000000"); rec.Code != http.StatusBadRequest || decode[apitypes.Error](t, rec).Code != "invalid_code" {
		t.Fatalf("wrong code: %d %s", rec.Code, rec.Body)
	}
	if rec := confirm(totp(t, enr.Secret, now)); rec.Code != http.StatusNoContent {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	if has, _ := e.creds.HasTOTP(context.Background(), "alice"); !has {
		t.Fatal("TOTP not stored")
	}
	if rec := e.do(e.asSession(jsonReq(t, "POST", "/api/v1/me/mfa", struct{}{}), "alice")); rec.Code != http.StatusConflict {
		t.Fatalf("second enrollment: %d", rec.Code)
	}

	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/me/mfa", struct{}{}), "bob")); rec.Code != http.StatusForbidden ||
		decode[apitypes.Error](t, rec).Code != "session_required" {
		t.Fatalf("certificate: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(e.asSession(jsonReq(t, "POST", "/api/v1/me/mfa", struct{}{}), "dave")); rec.Code != http.StatusBadRequest {
		t.Fatalf("OIDC user: %d", rec.Code)
	}
}

func TestDisableMFA(t *testing.T) {
	e := newEnv(t, requireMFA)
	e.setPassword("alice", password)
	secret := e.enableTOTP("alice")
	disable := func(user string, body apitypes.MFADisable) *httptest.ResponseRecorder {
		return e.do(e.asSession(jsonReq(t, "POST", "/api/v1/me/mfa/disable", body), user))
	}

	if rec := disable("alice", apitypes.MFADisable{Password: "wrong horse battery", Code: totp(t, secret, now)}); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong password: %d", rec.Code)
	}
	if rec := disable("alice", apitypes.MFADisable{Password: password, Code: totp(t, secret, now)}); rec.Code != http.StatusNoContent {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body)
	}
	if has, _ := e.creds.HasTOTP(context.Background(), "alice"); has {
		t.Fatal("TOTP still stored")
	}
	if ev, ok := e.audit.last(audit.TypeMFADisabled); !ok || ev.Username != "alice" {
		t.Fatalf("audit = %+v", ev)
	}

	e.setPassword("root", password)
	rootSecret := e.enableTOTP("root")
	if rec := disable("root", apitypes.MFADisable{Password: password, Code: totp(t, rootSecret, now)}); rec.Code != http.StatusConflict ||
		decode[apitypes.Error](t, rec).Code != "mfa_required" {
		t.Fatalf("admin with required MFA: %d %s", rec.Code, rec.Body)
	}
}

func TestOwnSessions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other, _, _ := e.sessions.Create(ctx, "alice", "10.0.0.9", "other-browser")
	bobs, _, _ := e.sessions.Create(ctx, "bob", "", "")

	list := decode[apitypes.SessionList](t, e.do(e.asSession(httptest.NewRequest("GET", "/api/v1/me/sessions", nil), "alice")))
	if len(list.Items) != 2 {
		t.Fatalf("sessions = %+v", list.Items)
	}
	current := 0
	for _, s := range list.Items {
		if s.Current {
			current++
		}
	}
	if current != 1 {
		t.Fatalf("want exactly one current session: %+v", list.Items)
	}

	del := func(id string) int {
		return e.do(e.asSession(httptest.NewRequest("DELETE", "/api/v1/me/sessions/"+id, nil), "alice")).Code
	}
	if code := del(auth.SessionID(bobs)); code != http.StatusNotFound {
		t.Fatalf("deleting bob's session: %d", code)
	}
	if code := del(auth.SessionID(other)); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if _, err := e.sessions.Lookup(ctx, other); err == nil {
		t.Fatal("session still valid")
	}
	if ev, ok := e.audit.last(audit.TypeSessionsRevoked); !ok || ev.Details["target"] != "alice" {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestAdminUserActions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.enableTOTP("alice")
	_, _, _ = e.sessions.Create(ctx, "alice", "", "")

	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/alice/mfa", nil), "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("reset MFA: %d %s", rec.Code, rec.Body)
	}
	if has, _ := e.creds.HasTOTP(ctx, "alice"); has {
		t.Fatal("TOTP not reset")
	}
	if ev, _ := e.audit.last(audit.TypeMFADisabled); ev.Username != "root" || ev.Details["target"] != "alice" {
		t.Fatalf("audit = %+v", ev)
	}
	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/ghost/mfa", nil), "root")); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown user: %d", rec.Code)
	}

	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/alice/sessions", nil), "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d", rec.Code)
	}
	if list, _ := e.sessions.List(ctx, "alice"); len(list) != 0 {
		t.Fatalf("sessions left: %+v", list)
	}

	_, _, _ = e.sessions.Create(ctx, "alice", "", "")
	put := jsonReq(t, "PUT", "/api/v1/users/alice/password", apitypes.PasswordChange{Password: "set by admin 000"})
	if rec := e.do(asCert(put, "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("password reset: %d", rec.Code)
	}
	if list, _ := e.sessions.List(ctx, "alice"); len(list) != 0 {
		t.Fatal("a password reset by an admin must end the user's sessions")
	}
}
```

- [ ] **Step 3: Run the tests to verify they fail**

Run: `go test ./internal/api/ -run 'AdminAndReader|MeReportsMFA|SelfEnroll|DisableMFA|OwnSessions|AdminUserActions' -v`
Expected: FAIL — `unknown field MFAEnabled in struct literal`/rotas inexistentes (404 em vez dos códigos esperados).

- [ ] **Step 4: Implement the role helpers**

`internal/api/authz.go`:

```go
package api

import (
	"net/http"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
)

// canRead: admins and viewers read every platform object.
func canRead(u *v1alpha1.User) bool {
	return auth.HasRole(u, v1alpha1.RoleAdmin) || auth.HasRole(u, v1alpha1.RoleViewer)
}

// canWrite: only admins change platform objects.
func canWrite(u *v1alpha1.User) bool {
	return auth.HasRole(u, v1alpha1.RoleAdmin)
}

// reader authenticates and requires the admin or viewer role.
func (s *Server) reader(h identityHandler) http.HandlerFunc {
	return s.authenticated(func(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
		if !canRead(id.User) {
			writeError(w, http.StatusForbidden, "forbidden", "this requires the admin or viewer role")
			return
		}
		h(w, r, id)
	})
}

// admin authenticates and requires the admin role.
func (s *Server) admin(h identityHandler) http.HandlerFunc {
	return s.authenticated(func(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
		if !canWrite(id.User) {
			writeError(w, http.StatusForbidden, "forbidden", "this requires the admin role")
			return
		}
		h(w, r, id)
	})
}
```

- [ ] **Step 5: Implement self-service and admin actions**

`internal/api/selfservice.go`:

```go
package api

import (
	"errors"
	"net/http"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

func requireSession(w http.ResponseWriter, id *auth.Identity) bool {
	if id.Method != auth.MethodSession {
		writeError(w, http.StatusForbidden, "session_required", "this is only available from a browser session")
		return false
	}
	return true
}

func requireLocal(w http.ResponseWriter, u *v1alpha1.User) bool {
	if auth.ProviderOf(u) != v1alpha1.AuthProviderLocal {
		writeError(w, http.StatusBadRequest, "not_local_user", "the user signs in with OIDC; MFA is managed by the identity provider")
		return false
	}
	return true
}

func (s *Server) handleMFAStart(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !requireSession(w, id) || !requireLocal(w, id.User) {
		return
	}
	has, err := s.cfg.Credentials.HasTOTP(r.Context(), id.User.Name)
	if err != nil {
		s.cfg.Log.Error(err, "Failed to read credentials", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not read the credentials")
		return
	}
	if has {
		writeError(w, http.StatusConflict, "mfa_already_enabled", "two-factor authentication is already enabled")
		return
	}
	secret, err := auth.NewTOTPSecret()
	if err == nil {
		err = s.setMFACookie(w, mfaChallenge{User: id.User.Name, Mode: mfaSelfEnroll, Secret: secret})
	}
	if err != nil {
		s.cfg.Log.Error(err, "Failed to start MFA enrollment", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not start the enrollment")
		return
	}
	writeJSON(w, http.StatusOK, s.enrollment(id.User.Name, secret))
}

func (s *Server) handleMFAConfirm(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	var body apitypes.MFACode
	if !readJSON(w, r, &body) {
		return
	}
	ch, err := s.readMFACookie(r)
	if err != nil || ch.Mode != mfaSelfEnroll || ch.User != id.User.Name {
		writeError(w, http.StatusConflict, "mfa_expired", "the enrollment expired; start it again")
		return
	}
	if err := s.enableTOTP(r, id.User, ch.Secret, body.Code); err != nil {
		if errors.Is(err, auth.ErrInvalidTOTP) {
			writeError(w, http.StatusBadRequest, "invalid_code", "the authentication code is invalid")
			return
		}
		s.cfg.Log.Error(err, "Failed to enable TOTP", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not enable two-factor authentication")
		return
	}
	s.clearMFACookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMFADisable(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !requireSession(w, id) || !requireLocal(w, id.User) {
		return
	}
	if s.mfaRequired(id.User) {
		writeError(w, http.StatusConflict, "mfa_required", "admins must keep two-factor authentication enabled")
		return
	}
	var body apitypes.MFADisable
	if !readJSON(w, r, &body) {
		return
	}
	ctx, name, now, ip := r.Context(), id.User.Name, s.cfg.Now(), audit.SourceIP(r)
	if s.rateLimited(name, ip, now) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "too many failed attempts, try again in a few minutes")
		return
	}
	if err := s.cfg.Credentials.Verify(ctx, name, body.Password); err != nil {
		s.loginFailed(name, ip, now)
		writeError(w, http.StatusForbidden, "invalid_credentials", "the password is incorrect")
		return
	}
	if err := s.cfg.Credentials.VerifyTOTP(ctx, name, body.Code, now); err != nil {
		if errors.Is(err, auth.ErrInvalidTOTP) {
			s.loginFailed(name, ip, now)
			writeError(w, http.StatusForbidden, "invalid_code", "the authentication code is invalid")
			return
		}
		s.cfg.Log.Error(err, "Failed to verify TOTP", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not verify the code")
		return
	}
	if err := s.cfg.Credentials.DisableTOTP(ctx, id.User); err != nil {
		s.cfg.Log.Error(err, "Failed to disable TOTP", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not disable two-factor authentication")
		return
	}
	s.record(r, audit.TypeMFADisabled, name, http.StatusNoContent, map[string]any{"target": name})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMySessions(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	list, err := s.cfg.Sessions.List(r.Context(), id.User.Name)
	if err != nil {
		s.cfg.Log.Error(err, "Failed to list sessions", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not list sessions")
		return
	}
	current := ""
	if id.Method == auth.MethodSession {
		current = auth.SessionID(id.SessionToken)
	}
	out := apitypes.SessionList{Items: make([]apitypes.Session, 0, len(list))}
	for i := range list {
		si := &list[i]
		out.Items = append(out.Items, apitypes.Session{
			ID: si.ID, CreatedAt: si.CreatedAt, ExpiresAt: si.ExpiresAt, LastSeenAt: si.LastSeenAt,
			SourceIP: si.SourceIP, UserAgent: si.UserAgent, Current: si.ID == current,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRevokeMySession(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	ok, err := s.cfg.Sessions.DeleteByID(r.Context(), id.User.Name, r.PathValue("id"))
	if err != nil {
		s.cfg.Log.Error(err, "Failed to delete session", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not delete the session")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "session not found")
		return
	}
	s.record(r, audit.TypeSessionsRevoked, id.User.Name, http.StatusNoContent, map[string]any{"target": id.User.Name, "count": 1})
	w.WriteHeader(http.StatusNoContent)
}

// loadUserParam loads the User named in the path, disabled or not; on failure
// it writes the response and returns false.
func (s *Server) loadUserParam(w http.ResponseWriter, r *http.Request) (*v1alpha1.User, bool) {
	name := r.PathValue("name")
	u, err := auth.LoadUser(r.Context(), s.cfg.Client, name)
	switch {
	case errors.Is(err, auth.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "not_found", "user not found")
		return nil, false
	case err != nil && !errors.Is(err, auth.ErrUserDisabled):
		s.cfg.Log.Error(err, "Failed to load User", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not load the user")
		return nil, false
	}
	return u, true
}

func (s *Server) handleResetUserMFA(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	target, ok := s.loadUserParam(w, r)
	if !ok || !requireLocal(w, target) {
		return
	}
	if err := s.cfg.Credentials.DisableTOTP(r.Context(), target); err != nil {
		s.cfg.Log.Error(err, "Failed to reset TOTP", "user", target.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not reset two-factor authentication")
		return
	}
	s.record(r, audit.TypeMFADisabled, id.User.Name, http.StatusNoContent, map[string]any{"target": target.Name, "reset": true})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRevokeUserSessions(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	name := r.PathValue("name")
	n, err := s.cfg.Sessions.DeleteUser(r.Context(), name)
	if err != nil {
		s.cfg.Log.Error(err, "Failed to revoke sessions", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not revoke the sessions")
		return
	}
	s.record(r, audit.TypeSessionsRevoked, id.User.Name, http.StatusNoContent, map[string]any{"target": name, "count": n})
	w.WriteHeader(http.StatusNoContent)
}

// revokeSessions ends every session of a user as a side effect of another
// change (disable, delete, password reset); failures are logged, not returned.
func (s *Server) revokeSessions(r *http.Request, actor, username string) {
	n, err := s.cfg.Sessions.DeleteUser(r.Context(), username)
	if err != nil {
		s.cfg.Log.Error(err, "Failed to revoke sessions", "user", username)
		return
	}
	if n > 0 {
		s.record(r, audit.TypeSessionsRevoked, actor, http.StatusOK, map[string]any{"target": username, "count": n})
	}
}
```

- [ ] **Step 6: Wire it**

Em `internal/api/handlers.go`:

1. Em `handleMe`, na construção de `me`, acrescente os campos:

```go
		MFAEnabled: u.Status.MFAEnabled, MFARequired: s.mfaRequired(u),
```

2. Em `handlePassword`, logo antes de `s.record(r, audit.TypePasswordChanged, ...)`, acrescente:

```go
	if !self {
		s.revokeSessions(r, id.User.Name, name)
	}
```

Em `internal/api/server.go`, em `routes()`, acrescente:

```go
	s.mux.HandleFunc("POST /api/v1/me/mfa", s.authenticated(s.handleMFAStart))
	s.mux.HandleFunc("POST /api/v1/me/mfa/confirm", s.authenticated(s.handleMFAConfirm))
	s.mux.HandleFunc("POST /api/v1/me/mfa/disable", s.authenticated(s.handleMFADisable))
	s.mux.HandleFunc("GET /api/v1/me/sessions", s.authenticated(s.handleMySessions))
	s.mux.HandleFunc("DELETE /api/v1/me/sessions/{id}", s.authenticated(s.handleRevokeMySession))
	s.mux.HandleFunc("DELETE /api/v1/users/{name}/mfa", s.admin(s.handleResetUserMFA))
	s.mux.HandleFunc("DELETE /api/v1/users/{name}/sessions", s.admin(s.handleRevokeUserSessions))
```

- [ ] **Step 7: Run the tests to verify they pass**

Run: `go test ./internal/api/...`
Expected: PASS (incluindo `TestMe` e `TestPasswordChange` da Fase 3: `mfaEnabled`/`mfaRequired` são `false` para alice).

- [ ] **Step 8: Lint and commit**

Run: `make lint-fix`

```bash
git add internal/api/authz.go internal/api/selfservice.go internal/api/selfservice_test.go internal/api/handlers.go internal/api/server.go internal/api/helpers_test.go internal/apitypes/types.go internal/audit/event.go
git commit -m "feat(api): add role checks, MFA and session self-service, admin user actions

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 6: CRUD genérico auditado — Groups e RolePermissions

**Files:**
- Create: `internal/api/crud.go`
- Create: `internal/api/kinds.go`
- Create: `internal/api/crud_test.go`
- Create: `internal/api/crud_internal_test.go`
- Modify: `internal/api/server.go`
- Modify: `internal/audit/event.go`

**Interfaces:**
- Consumes: Task 5 (`s.reader`, `s.admin`), Fase 3 (`identityHandler`, `readJSON`, `writeJSON`, `writeError`, `apitypes.Error`).
- Produces:
  - `kind{resource, newObject, newList, copySpec, check, afterWrite}` e `apiError{status, code, message}` com `(*apiError).write(w)`
  - `(*Server).registerKind(k kind, withList bool)` — registra `GET /api/v1/<resource>` (reader, se `withList`), `GET .../{name}` (reader), `POST /api/v1/<resource>` (admin), `PUT .../{name}` (admin), `DELETE .../{name}` (admin; `?resourceVersion=` opcional como pré-condição)
  - `(*Server).kubeError(w, err error, resource, name string)` — 404 `not_found`, 409 `already_exists`/`conflict`, 422 `invalid` com `details.causes[] {field, message}`, 500 `internal`
  - `(*Server).recordCRD(r, id, typ, resource, name string, status int)`
  - `groupKind() kind`, `rolePermissionKind() kind`
  - `audit.TypeCRDCreate = "crd.create"`, `TypeCRDUpdate = "crd.update"`, `TypeCRDDelete = "crd.delete"`
  - marcador RBAC do manager: `users;groups;rolepermissions;clusters` com `get;list;watch;create;update;patch;delete`

- [ ] **Step 1: Write the failing tests**

`internal/api/crud_test.go`:

```go
package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
)

type itemList[T any] struct {
	Items []T `json:"items"`
}

func TestCRUDRequiresRoles(t *testing.T) {
	e := newEnv(t)
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/groups", nil), "bob")); rec.Code != http.StatusForbidden {
		t.Fatalf("no role listing: %d", rec.Code)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/groups", nil), "vera")); rec.Code != http.StatusOK {
		t.Fatalf("viewer listing: %d", rec.Code)
	}
	body := v1alpha1.Group{ObjectMeta: metav1.ObjectMeta{Name: "devs"}}
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/groups", body), "vera")); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer creating: %d", rec.Code)
	}
}

func TestGroupLifecycle(t *testing.T) {
	e := newEnv(t)
	create := v1alpha1.Group{
		ObjectMeta: metav1.ObjectMeta{Name: "devs", Labels: map[string]string{"team": "a"}, Annotations: map[string]string{"x": "y"}},
		Spec:       v1alpha1.GroupSpec{Members: []string{"alice"}},
	}
	rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/groups", create), "root"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	got := decode[v1alpha1.Group](t, rec)
	if got.ResourceVersion == "" || got.Labels["team"] != "a" || len(got.Annotations) != 0 || len(got.Spec.Members) != 1 {
		t.Fatalf("created = %+v", got)
	}
	if ev, ok := e.audit.last(audit.TypeCRDCreate); !ok || ev.Username != "root" || ev.Resource != "groups" || ev.Name != "devs" || ev.StatusCode != http.StatusCreated {
		t.Fatalf("create event = %+v", ev)
	}
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/groups", create), "root")); rec.Code != http.StatusConflict ||
		decode[apitypes.Error](t, rec).Code != "already_exists" {
		t.Fatalf("duplicate: %d %s", rec.Code, rec.Body)
	}

	groups := decode[itemList[v1alpha1.Group]](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/groups", nil), "vera")))
	if len(groups.Items) != 1 || groups.Items[0].Name != "devs" || groups.Items[0].ManagedFields != nil {
		t.Fatalf("list = %+v", groups.Items)
	}

	put := func(g v1alpha1.Group) *httptest.ResponseRecorder {
		return e.do(asCert(jsonReq(t, "PUT", "/api/v1/groups/devs", g), "root"))
	}
	update := got
	update.Spec.Members = []string{"alice", "bob"}
	stale := update
	stale.ResourceVersion = "999"
	if rec := put(stale); rec.Code != http.StatusConflict || decode[apitypes.Error](t, rec).Code != "conflict" {
		t.Fatalf("stale update: %d %s", rec.Code, rec.Body)
	}
	noRV := update
	noRV.ResourceVersion = ""
	if rec := put(noRV); rec.Code != http.StatusBadRequest || decode[apitypes.Error](t, rec).Code != "resource_version_required" {
		t.Fatalf("update without resourceVersion: %d %s", rec.Code, rec.Body)
	}
	renamed := update
	renamed.Name = "other"
	if rec := put(renamed); rec.Code != http.StatusBadRequest {
		t.Fatalf("name mismatch: %d", rec.Code)
	}
	rec = put(update)
	if rec.Code != http.StatusOK || len(decode[v1alpha1.Group](t, rec).Spec.Members) != 2 {
		t.Fatalf("update: %d %s", rec.Code, rec.Body)
	}
	if ev, ok := e.audit.last(audit.TypeCRDUpdate); !ok || ev.Name != "devs" {
		t.Fatalf("update event = %+v", ev)
	}

	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/groups/devs", nil), "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if ev, ok := e.audit.last(audit.TypeCRDDelete); !ok || ev.Name != "devs" {
		t.Fatalf("delete event = %+v", ev)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/groups/devs", nil), "vera")); rec.Code != http.StatusNotFound ||
		decode[apitypes.Error](t, rec).Code != "not_found" {
		t.Fatalf("get after delete: %d %s", rec.Code, rec.Body)
	}
}

func TestCRUDBodyHandling(t *testing.T) {
	e := newEnv(t)
	r := httptest.NewRequest("POST", "/api/v1/rolepermissions", strings.NewReader(`{"metadata":{"name":"x"},"spec":{"bogus":1}}`))
	if rec := e.do(asCert(r, "root")); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", rec.Code)
	}
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/rolepermissions", v1alpha1.RolePermission{}), "root")); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing name: %d", rec.Code)
	}

	rp := v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: "dev-view"},
		Spec: v1alpha1.RolePermissionSpec{
			Clusters:   v1alpha1.ClusterSelection{Names: []string{"dev"}},
			Namespaces: []string{"default"},
			Rules:      []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}}},
		},
		Status: v1alpha1.RolePermissionStatus{MatchedClusters: []string{"forged"}},
	}
	rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/rolepermissions", rp), "root"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if got := decode[v1alpha1.RolePermission](t, rec); len(got.Status.MatchedClusters) != 0 || len(got.Spec.Rules) != 1 {
		t.Fatalf("status must be ignored: %+v", got)
	}
}
```

`internal/api/crud_internal_test.go`:

```go
package api

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/go-logr/logr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lbernardo/k12r/internal/apitypes"
)

func TestKubeErrorMapping(t *testing.T) {
	s := &Server{cfg: Config{Log: logr.Discard()}}
	gr := schema.GroupResource{Group: "k12r.io", Resource: "users"}
	gk := schema.GroupKind{Group: "k12r.io", Kind: "User"}
	invalid := apierrors.NewInvalid(gk, "x", field.ErrorList{field.Required(field.NewPath("spec", "email"), "email is required")})

	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{apierrors.NewNotFound(gr, "x"), 404, "not_found"},
		{apierrors.NewAlreadyExists(gr, "x"), 409, "already_exists"},
		{apierrors.NewConflict(gr, "x", errors.New("changed")), 409, "conflict"},
		{invalid, 422, "invalid"},
		{errors.New("boom"), 500, "internal"},
	} {
		rec := httptest.NewRecorder()
		s.kubeError(rec, tc.err, "users", "x")
		var body apitypes.Error
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if rec.Code != tc.status || body.Code != tc.code {
			t.Errorf("%v: %d %q, want %d %q", tc.err, rec.Code, body.Code, tc.status, tc.code)
		}
	}

	rec := httptest.NewRecorder()
	s.kubeError(rec, invalid, "users", "x")
	var body struct {
		Details struct {
			Causes []map[string]string `json:"causes"`
		} `json:"details"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if len(body.Details.Causes) != 1 || body.Details.Causes[0]["field"] != "spec.email" {
		t.Fatalf("causes = %+v", body.Details.Causes)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/api/ -run 'CRUD|GroupLifecycle|KubeError' -v`
Expected: FAIL — `s.kubeError undefined` (o pacote interno não compila).

- [ ] **Step 3: Implement the generic CRUD**

Em `internal/audit/event.go`, acrescente:

```go
	TypeCRDCreate         = "crd.create"
	TypeCRDUpdate         = "crd.update"
	TypeCRDDelete         = "crd.delete"
```

`internal/api/crud.go`:

```go
package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

// +kubebuilder:rbac:groups=k12r.io,resources=users;groups;rolepermissions;clusters,verbs=get;list;watch;create;update;patch;delete

// kind describes a k12r CRD served by the generic CRUD handlers.
type kind struct {
	resource  string // URL segment and audit resource, e.g. "groups"
	newObject func() client.Object
	newList   func() client.ObjectList
	// copySpec copies the editable part (spec) of src into dst.
	copySpec func(dst, src client.Object)
	// check refuses a write; old is nil on create and updated is nil on delete.
	check func(ctx context.Context, id *auth.Identity, old, updated client.Object) *apiError
	// afterWrite runs after a successful write, with the same nil rules as check.
	afterWrite func(r *http.Request, id *auth.Identity, old, updated client.Object)
}

func (k kind) runCheck(ctx context.Context, id *auth.Identity, old, updated client.Object) *apiError {
	if k.check == nil {
		return nil
	}
	return k.check(ctx, id, old, updated)
}

func (k kind) runAfterWrite(r *http.Request, id *auth.Identity, old, updated client.Object) {
	if k.afterWrite != nil {
		k.afterWrite(r, id, old, updated)
	}
}

// apiError is an error response decided by a handler.
type apiError struct {
	status  int
	code    string
	message string
}

func (e *apiError) write(w http.ResponseWriter) { writeError(w, e.status, e.code, e.message) }

type objectList struct {
	Items []client.Object `json:"items"`
}

// registerKind serves list (optional), get, create, update and delete.
func (s *Server) registerKind(k kind, withList bool) {
	base := "/api/v1/" + k.resource
	if withList {
		s.mux.HandleFunc("GET "+base, s.reader(s.listObjects(k)))
	}
	s.mux.HandleFunc("GET "+base+"/{name}", s.reader(s.getObject(k)))
	s.mux.HandleFunc("POST "+base, s.admin(s.createObject(k)))
	s.mux.HandleFunc("PUT "+base+"/{name}", s.admin(s.updateObject(k)))
	s.mux.HandleFunc("DELETE "+base+"/{name}", s.admin(s.deleteObject(k)))
}

// clean drops what the web UI never needs.
func clean(obj client.Object) client.Object {
	obj.SetManagedFields(nil)
	return obj
}

func (s *Server) listObjects(k kind) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
		l := k.newList()
		if err := s.cfg.Client.List(r.Context(), l); err != nil {
			s.kubeError(w, err, k.resource, "")
			return
		}
		raw, err := meta.ExtractList(l)
		if err != nil {
			s.kubeError(w, err, k.resource, "")
			return
		}
		items := make([]client.Object, 0, len(raw))
		for _, o := range raw {
			items = append(items, clean(o.(client.Object)))
		}
		slices.SortFunc(items, func(a, b client.Object) int { return strings.Compare(a.GetName(), b.GetName()) })
		writeJSON(w, http.StatusOK, objectList{Items: items})
	}
}

func (s *Server) getObject(k kind) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
		name := r.PathValue("name")
		obj := k.newObject()
		if err := s.cfg.Client.Get(r.Context(), client.ObjectKey{Name: name}, obj); err != nil {
			s.kubeError(w, err, k.resource, name)
			return
		}
		writeJSON(w, http.StatusOK, clean(obj))
	}
}

func (s *Server) createObject(k kind) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
		in := k.newObject()
		if !readJSON(w, r, in) {
			return
		}
		if in.GetName() == "" {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "metadata.name is required")
			return
		}
		obj := k.newObject()
		obj.SetName(in.GetName())
		obj.SetLabels(in.GetLabels())
		k.copySpec(obj, in)
		if e := k.runCheck(r.Context(), id, nil, obj); e != nil {
			e.write(w)
			return
		}
		if err := s.cfg.Client.Create(r.Context(), obj); err != nil {
			s.kubeError(w, err, k.resource, obj.GetName())
			return
		}
		s.recordCRD(r, id, audit.TypeCRDCreate, k.resource, obj.GetName(), http.StatusCreated)
		k.runAfterWrite(r, id, nil, obj)
		writeJSON(w, http.StatusCreated, clean(obj))
	}
}

func (s *Server) updateObject(k kind) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
		name := r.PathValue("name")
		in := k.newObject()
		if !readJSON(w, r, in) {
			return
		}
		if in.GetName() != "" && in.GetName() != name {
			writeError(w, http.StatusBadRequest, "name_mismatch", "metadata.name does not match the URL")
			return
		}
		if in.GetResourceVersion() == "" {
			writeError(w, http.StatusBadRequest, "resource_version_required",
				"metadata.resourceVersion is required so concurrent changes are not overwritten")
			return
		}
		old := k.newObject()
		if err := s.cfg.Client.Get(r.Context(), client.ObjectKey{Name: name}, old); err != nil {
			s.kubeError(w, err, k.resource, name)
			return
		}
		updated := old.DeepCopyObject().(client.Object)
		updated.SetLabels(in.GetLabels())
		updated.SetResourceVersion(in.GetResourceVersion())
		k.copySpec(updated, in)
		if e := k.runCheck(r.Context(), id, old, updated); e != nil {
			e.write(w)
			return
		}
		if err := s.cfg.Client.Update(r.Context(), updated); err != nil {
			s.kubeError(w, err, k.resource, name)
			return
		}
		s.recordCRD(r, id, audit.TypeCRDUpdate, k.resource, name, http.StatusOK)
		k.runAfterWrite(r, id, old, updated)
		writeJSON(w, http.StatusOK, clean(updated))
	}
}

func (s *Server) deleteObject(k kind) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
		name := r.PathValue("name")
		old := k.newObject()
		if err := s.cfg.Client.Get(r.Context(), client.ObjectKey{Name: name}, old); err != nil {
			s.kubeError(w, err, k.resource, name)
			return
		}
		if e := k.runCheck(r.Context(), id, old, nil); e != nil {
			e.write(w)
			return
		}
		var opts []client.DeleteOption
		if rv := r.URL.Query().Get("resourceVersion"); rv != "" {
			opts = append(opts, client.Preconditions{ResourceVersion: &rv})
		}
		if err := s.cfg.Client.Delete(r.Context(), old, opts...); err != nil {
			s.kubeError(w, err, k.resource, name)
			return
		}
		s.recordCRD(r, id, audit.TypeCRDDelete, k.resource, name, http.StatusNoContent)
		k.runAfterWrite(r, id, old, nil)
		w.WriteHeader(http.StatusNoContent)
	}
}

// recordCRD audits a write; resource and name go to their own columns so the
// audit log can be filtered by them.
func (s *Server) recordCRD(r *http.Request, id *auth.Identity, typ, resource, name string, status int) {
	s.cfg.Audit.Record(audit.Event{
		Time: s.cfg.Now(), Type: typ, Username: id.User.Name, Resource: resource, Name: name,
		StatusCode: status, SourceIP: audit.SourceIP(r), UserAgent: r.UserAgent(),
		Details: map[string]any{"method": string(id.Method)},
	})
}

// kubeError maps an apiserver error to the API error format.
func (s *Server) kubeError(w http.ResponseWriter, err error, resource, name string) {
	what := strings.TrimSpace(resource + " " + name)
	switch {
	case apierrors.IsNotFound(err):
		writeError(w, http.StatusNotFound, "not_found", what+" not found")
	case apierrors.IsAlreadyExists(err):
		writeError(w, http.StatusConflict, "already_exists", what+" already exists")
	case apierrors.IsConflict(err):
		writeError(w, http.StatusConflict, "conflict", what+" was changed by someone else; reload and try again")
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		causes := []map[string]string{}
		var st apierrors.APIStatus
		if errors.As(err, &st) && st.Status().Details != nil {
			for _, c := range st.Status().Details.Causes {
				causes = append(causes, map[string]string{"field": c.Field, "message": c.Message})
			}
		}
		writeJSON(w, http.StatusUnprocessableEntity, apitypes.Error{
			Code: "invalid", Message: err.Error(), Details: map[string]any{"causes": causes},
		})
	default:
		s.cfg.Log.Error(err, "Failed to access Kubernetes object", "resource", resource, "name", name)
		writeError(w, http.StatusInternalServerError, "internal", "the Kubernetes API request failed")
	}
}
```

`internal/api/kinds.go`:

```go
package api

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func groupKind() kind {
	return kind{
		resource:  "groups",
		newObject: func() client.Object { return &v1alpha1.Group{} },
		newList:   func() client.ObjectList { return &v1alpha1.GroupList{} },
		copySpec:  func(dst, src client.Object) { dst.(*v1alpha1.Group).Spec = src.(*v1alpha1.Group).Spec },
	}
}

func rolePermissionKind() kind {
	return kind{
		resource:  "rolepermissions",
		newObject: func() client.Object { return &v1alpha1.RolePermission{} },
		newList:   func() client.ObjectList { return &v1alpha1.RolePermissionList{} },
		copySpec: func(dst, src client.Object) {
			dst.(*v1alpha1.RolePermission).Spec = src.(*v1alpha1.RolePermission).Spec
		},
	}
}
```

Em `internal/api/server.go`, no fim de `routes()` (antes do bloco do `Proxy`), acrescente:

```go
	s.registerKind(groupKind(), true)
	s.registerKind(rolePermissionKind(), true)
```

- [ ] **Step 4: Regenerate RBAC and run the tests**

Run: `make manifests && grep -A12 'k12r.io' config/rbac/role.yaml | head -40`
Expected: a regra de `users`, `groups`, `rolepermissions` e `clusters` lista `create`, `delete`, `get`, `list`, `patch`, `update`, `watch`.

Run: `go test ./internal/api/...`
Expected: PASS.

- [ ] **Step 5: Lint and commit**

Run: `make lint-fix`

```bash
git add internal/api/crud.go internal/api/kinds.go internal/api/crud_test.go internal/api/crud_internal_test.go internal/api/server.go internal/audit/event.go config/rbac/role.yaml
git commit -m "feat(api): add audited CRUD for groups and role permissions

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 7: Users e Clusters — guardas, lista com `accessible`, instalação do agente e acesso por cluster

**Files:**
- Modify: `internal/api/kinds.go`
- Create: `internal/api/clusters.go`
- Create: `internal/api/users_test.go`
- Create: `internal/api/clusters_test.go`
- Modify: `internal/api/handlers.go` (remove `handleClusters`)
- Modify: `internal/api/handlers_test.go` (remove `TestClusters`)
- Modify: `internal/api/server.go`
- Modify: `internal/api/helpers_test.go`
- Modify: `internal/apitypes/types.go`
- Modify: `internal/audit/event.go`
- Modify: `internal/cli/client.go`
- Modify: `internal/cli/cli_test.go`

**Interfaces:**
- Consumes: Task 5 (`s.revokeSessions`, `canRead`, `s.admin`, `s.reader`), Task 6 (`kind`, `apiError`, `s.registerKind`, `s.kubeError`), `controller.AgentTokenSecretName(c *v1alpha1.Cluster) string` (Fase 2), `auth.HasClusterAccess` (Fase 3).
- Produces:
  - `api.Config.Namespace string` (padrão: `Credentials.Namespace`) e `api.Config.TunnelAddress string`
  - `(*Server).userKind() kind`, `clusterKind() kind`
  - rotas: CRUD de `users` (com lista) e de `clusters` (sem lista); `GET /api/v1/clusters` (todos autenticados); `GET /api/v1/clusters/{name}/agent` (admin); `GET /api/v1/clusters/{name}/access` (reader)
  - `apitypes.Cluster` ganha `Description`, `Labels`, `Accessible`, `LastHeartbeat`, `KubernetesVersion`, `AgentVersion`; novos `apitypes.AgentInstall`, `ClusterAccess`, `ClusterAccessList`
  - `audit.TypeAgentTokenViewed = "cluster.agent_token_viewed"`
  - `cli.API.Clusters` só devolve clusters com `Accessible`

- [ ] **Step 1: Add the types**

Em `internal/apitypes/types.go`, substitua o tipo `Cluster` por:

```go
// Cluster is a cluster as listed by GET /api/v1/clusters. Admins and viewers
// see every cluster; other users only those they can access. Accessible tells
// whether the caller can reach it through the proxy.
type Cluster struct {
	Name              string            `json:"name"`
	DisplayName       string            `json:"displayName,omitempty"`
	Description       string            `json:"description,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	Phase             string            `json:"phase"`
	Server            string            `json:"server"`
	Accessible        bool              `json:"accessible"`
	LastHeartbeat     *time.Time        `json:"lastHeartbeat,omitempty"`
	KubernetesVersion string            `json:"kubernetesVersion,omitempty"`
	AgentVersion      string            `json:"agentVersion,omitempty"`
}
```

e acrescente:

```go
// AgentInstall is what an agent needs to connect a cluster.
type AgentInstall struct {
	Cluster       string `json:"cluster"`
	Token         string `json:"token"`
	TunnelAddress string `json:"tunnelAddress"`
	CACert        string `json:"caCert"`
}

// ClusterAccess is one user's grant on a cluster.
type ClusterAccess struct {
	User           string     `json:"user"`
	RolePermission string     `json:"rolePermission"`
	Source         string     `json:"source"`
	ExpiresAt      *time.Time `json:"expiresAt,omitempty"`
}

type ClusterAccessList struct {
	Items []ClusterAccess `json:"items"`
}
```

Em `internal/audit/event.go`, acrescente:

```go
	TypeAgentTokenViewed  = "cluster.agent_token_viewed"
```

Em `internal/api/helpers_test.go`, no `cfg` de `newEnv`, acrescente `Namespace: ns, TunnelAddress: "k12r.example.com:7443",`.

- [ ] **Step 2: Write the failing tests**

`internal/api/users_test.go`:

```go
package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
)

func (e *env) getUser(name string) v1alpha1.User {
	e.t.Helper()
	rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/users/"+name, nil), "vera"))
	if rec.Code != http.StatusOK {
		e.t.Fatalf("get user %s: %d %s", name, rec.Code, rec.Body)
	}
	return decode[v1alpha1.User](e.t, rec)
}

func (e *env) putUser(actor string, u v1alpha1.User) *httptest.ResponseRecorder {
	return e.do(asCert(jsonReq(e.t, "PUT", "/api/v1/users/"+u.Name, u), actor))
}

func errCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	return decode[apitypes.Error](t, rec).Code
}

func TestUserGuards(t *testing.T) {
	e := newEnv(t)

	root := e.getUser("root")
	root.Spec.Disabled = true
	if rec := e.putUser("root", root); errCode(t, rec) != "cannot_disable_self" {
		t.Fatalf("self disable: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/root", nil), "root")); errCode(t, rec) != "cannot_delete_self" {
		t.Fatalf("self delete: %d %s", rec.Code, rec.Body)
	}
	root = e.getUser("root")
	root.Spec.Roles = nil
	if rec := e.putUser("root", root); rec.Code != http.StatusConflict || errCode(t, rec) != "last_admin" {
		t.Fatalf("dropping the last admin: %d %s", rec.Code, rec.Body)
	}
	alice := e.getUser("alice")
	alice.Spec.AuthProvider = v1alpha1.AuthProviderOIDC
	if rec := e.putUser("root", alice); rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "immutable_field" {
		t.Fatalf("changing authProvider: %d %s", rec.Code, rec.Body)
	}

	ana := v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: "ana"},
		Spec:       v1alpha1.UserSpec{Email: "ana@acme.com", Roles: []v1alpha1.PlatformRole{v1alpha1.RoleAdmin}},
	}
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/users", ana), "root")); rec.Code != http.StatusCreated {
		t.Fatalf("create ana: %d %s", rec.Code, rec.Body)
	}
	if rec := e.putUser("root", root); rec.Code != http.StatusOK {
		t.Fatalf("with a second admin root may drop the role: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/ana", nil), "root")); rec.Code != http.StatusForbidden {
		t.Fatalf("root is no longer an admin: %d", rec.Code)
	}
}

func TestDisablingOrDeletingUserRevokesSessions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, _, _ = e.sessions.Create(ctx, "alice", "", "")
	_, _, _ = e.sessions.Create(ctx, "bob", "", "")

	alice := e.getUser("alice")
	alice.Spec.Disabled = true
	if rec := e.putUser("root", alice); rec.Code != http.StatusOK {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body)
	}
	if l, _ := e.sessions.List(ctx, "alice"); len(l) != 0 {
		t.Fatalf("alice sessions = %+v", l)
	}
	if ev, ok := e.audit.last(audit.TypeSessionsRevoked); !ok || ev.Details["target"] != "alice" {
		t.Fatalf("audit = %+v", ev)
	}

	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/bob", nil), "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("delete bob: %d %s", rec.Code, rec.Body)
	}
	if l, _ := e.sessions.List(ctx, "bob"); len(l) != 0 {
		t.Fatalf("bob sessions = %+v", l)
	}
}
```

`internal/api/clusters_test.go`:

```go
package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
)

func TestClusterList(t *testing.T) {
	e := newEnv(t)
	get := func(user string) apitypes.ClusterList {
		return decode[apitypes.ClusterList](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters", nil), user)))
	}
	dev := apitypes.Cluster{Name: "dev", DisplayName: "Dev", Phase: "Connected", Server: "https://k12r.example.com/k8s/dev"}
	prod := apitypes.Cluster{Name: "prod", Server: "https://k12r.example.com/k8s/prod"}

	aliceDev := dev
	aliceDev.Accessible = true
	if diff := cmp.Diff(apitypes.ClusterList{Items: []apitypes.Cluster{aliceDev}}, get("alice")); diff != "" {
		t.Fatalf("alice (-want +got):\n%s", diff)
	}
	if got := get("bob"); len(got.Items) != 0 {
		t.Fatalf("bob sees %+v", got.Items)
	}
	if diff := cmp.Diff(apitypes.ClusterList{Items: []apitypes.Cluster{dev, prod}}, get("vera")); diff != "" {
		t.Fatalf("viewer (-want +got):\n%s", diff)
	}
}

func TestClusterCRUD(t *testing.T) {
	e := newEnv(t)
	c := v1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "staging", Labels: map[string]string{"env": "stg"}},
		Spec:       v1alpha1.ClusterSpec{DisplayName: "Staging"},
	}
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/clusters", c), "root")); rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters/staging", nil), "vera")); rec.Code != http.StatusOK ||
		decode[v1alpha1.Cluster](t, rec).Labels["env"] != "stg" {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters/staging", nil), "alice")); rec.Code != http.StatusForbidden {
		t.Fatalf("no role: %d", rec.Code)
	}
}

func TestAgentInstall(t *testing.T) {
	e := newEnv(t)
	get := func(user, cluster string) *httptest.ResponseRecorder {
		return e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters/"+cluster+"/agent", nil), user))
	}
	if rec := get("vera", "dev"); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d", rec.Code)
	}
	if rec := get("root", "dev"); rec.Code != http.StatusConflict || errCode(t, rec) != "token_pending" {
		t.Fatalf("no token yet: %d %s", rec.Code, rec.Body)
	}
	if rec := get("root", "ghost"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown cluster: %d", rec.Code)
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "dev-agent-token", Namespace: ns},
		Data:       map[string][]byte{"token": []byte("s3cret")},
	}
	if err := e.client.Create(context.Background(), secret); err != nil {
		t.Fatal(err)
	}
	rec := get("root", "dev")
	want := apitypes.AgentInstall{Cluster: "dev", Token: "s3cret", TunnelAddress: "k12r.example.com:7443", CACert: string(e.ca.CertPEM)}
	if diff := cmp.Diff(want, decode[apitypes.AgentInstall](t, rec)); diff != "" {
		t.Fatalf("install (-want +got):\n%s", diff)
	}
	if ev, ok := e.audit.last(audit.TypeAgentTokenViewed); !ok || ev.Username != "root" || ev.Cluster != "dev" {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestClusterAccess(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var bob v1alpha1.User
	_ = e.client.Get(ctx, types.NamespacedName{Name: "bob"}, &bob)
	expired := metav1.NewTime(now.Add(-time.Hour))
	bob.Status.EffectivePermissions = []v1alpha1.EffectivePermission{{Cluster: "dev", RolePermission: "old", Source: "direct", ExpiresAt: &expired}}
	if err := e.client.Status().Update(ctx, &bob); err != nil {
		t.Fatal(err)
	}

	rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters/dev/access", nil), "vera"))
	want := apitypes.ClusterAccessList{Items: []apitypes.ClusterAccess{{User: "alice", RolePermission: "dev-edit", Source: "group:devs"}}}
	if diff := cmp.Diff(want, decode[apitypes.ClusterAccessList](t, rec)); diff != "" {
		t.Fatalf("access (-want +got):\n%s", diff)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters/dev/access", nil), "alice")); rec.Code != http.StatusForbidden {
		t.Fatalf("no role: %d", rec.Code)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters/ghost/access", nil), "vera")); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown cluster: %d", rec.Code)
	}
}
```

Em `internal/api/handlers_test.go`, apague `TestClusters` (substituído por `TestClusterList`).

- [ ] **Step 3: Run the tests to verify they fail**

Run: `go test ./internal/api/ -run 'UserGuards|RevokesSessions|ClusterList|ClusterCRUD|AgentInstall|ClusterAccess' -v`
Expected: FAIL — `unknown field Namespace in struct literal of type api.Config`.

- [ ] **Step 4: Implement the user and cluster kinds**

Acrescente a `internal/api/kinds.go` (imports novos: `context`, `net/http`, `auth`):

```go
func asUser(o client.Object) *v1alpha1.User {
	if o == nil {
		return nil
	}
	return o.(*v1alpha1.User)
}

func activeAdmin(u *v1alpha1.User) bool {
	return u != nil && !u.Spec.Disabled && auth.HasRole(u, v1alpha1.RoleAdmin)
}

func (s *Server) userKind() kind {
	return kind{
		resource:   "users",
		newObject:  func() client.Object { return &v1alpha1.User{} },
		newList:    func() client.ObjectList { return &v1alpha1.UserList{} },
		copySpec:   func(dst, src client.Object) { dst.(*v1alpha1.User).Spec = src.(*v1alpha1.User).Spec },
		check:      s.checkUserWrite,
		afterWrite: s.afterUserWrite,
	}
}

// checkUserWrite keeps the platform manageable: nobody locks themselves out
// and at least one enabled admin remains.
func (s *Server) checkUserWrite(ctx context.Context, id *auth.Identity, oldObj, updatedObj client.Object) *apiError {
	old, updated := asUser(oldObj), asUser(updatedObj)
	self := old != nil && old.Name == id.User.Name
	switch {
	case self && updated == nil:
		return &apiError{http.StatusBadRequest, "cannot_delete_self", "you cannot delete your own user"}
	case self && updated.Spec.Disabled:
		return &apiError{http.StatusBadRequest, "cannot_disable_self", "you cannot disable your own user"}
	case old != nil && updated != nil && auth.ProviderOf(old) != auth.ProviderOf(updated):
		return &apiError{http.StatusUnprocessableEntity, "immutable_field", "spec.authProvider cannot be changed"}
	}
	if !activeAdmin(old) || activeAdmin(updated) {
		return nil
	}
	var users v1alpha1.UserList
	if err := s.cfg.Client.List(ctx, &users); err != nil {
		s.cfg.Log.Error(err, "Failed to list Users")
		return &apiError{http.StatusInternalServerError, "internal", "could not list users"}
	}
	for i := range users.Items {
		if users.Items[i].Name != old.Name && activeAdmin(&users.Items[i]) {
			return nil
		}
	}
	return &apiError{http.StatusConflict, "last_admin", "at least one enabled admin must remain"}
}

// afterUserWrite ends the sessions of users that were disabled or deleted.
func (s *Server) afterUserWrite(r *http.Request, id *auth.Identity, oldObj, updatedObj client.Object) {
	old, updated := asUser(oldObj), asUser(updatedObj)
	if old != nil && (updated == nil || (!old.Spec.Disabled && updated.Spec.Disabled)) {
		s.revokeSessions(r, id.User.Name, old.Name)
	}
}

func clusterKind() kind {
	return kind{
		resource:  "clusters",
		newObject: func() client.Object { return &v1alpha1.Cluster{} },
		newList:   func() client.ObjectList { return &v1alpha1.ClusterList{} },
		copySpec:  func(dst, src client.Object) { dst.(*v1alpha1.Cluster).Spec = src.(*v1alpha1.Cluster).Spec },
	}
}
```

Atenção: nos handlers genéricos, `old`/`updated` ausentes são passados como `nil` literal (interface nula), nunca como `(*v1alpha1.User)(nil)`; é o que faz `asUser` funcionar.

- [ ] **Step 5: Implement the cluster endpoints**

Em `internal/api/handlers.go`, apague `handleClusters` (e os imports que ficarem sem uso, como `slices` e `strings`; confira com `go build ./internal/api/`).

`internal/api/clusters.go`:

```go
package api

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/controller"
)

func (s *Server) handleClusters(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	var list v1alpha1.ClusterList
	if err := s.cfg.Client.List(r.Context(), &list); err != nil {
		s.kubeError(w, err, "clusters", "")
		return
	}
	now, all := s.cfg.Now(), canRead(id.User)
	out := apitypes.ClusterList{Items: []apitypes.Cluster{}}
	for i := range list.Items {
		c := &list.Items[i]
		accessible := auth.HasClusterAccess(id.User, c.Name, now)
		if !accessible && !all {
			continue
		}
		item := apitypes.Cluster{
			Name: c.Name, DisplayName: c.Spec.DisplayName, Description: c.Spec.Description, Labels: c.Labels,
			Phase: string(c.Status.Phase), Server: s.cfg.ExternalURL.JoinPath("k8s", c.Name).String(),
			Accessible: accessible, KubernetesVersion: c.Status.KubernetesVersion, AgentVersion: c.Status.AgentVersion,
		}
		if hb := c.Status.LastHeartbeat; hb != nil {
			t := hb.Time
			item.LastHeartbeat = &t
		}
		out.Items = append(out.Items, item)
	}
	slices.SortFunc(out.Items, func(a, b apitypes.Cluster) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAgentInstall(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	name := r.PathValue("name")
	var c v1alpha1.Cluster
	if err := s.cfg.Client.Get(r.Context(), types.NamespacedName{Name: name}, &c); err != nil {
		s.kubeError(w, err, "clusters", name)
		return
	}
	var token corev1.Secret
	err := s.cfg.Client.Get(r.Context(), types.NamespacedName{Namespace: s.cfg.Namespace, Name: controller.AgentTokenSecretName(&c)}, &token)
	if apierrors.IsNotFound(err) || (err == nil && len(token.Data["token"]) == 0) {
		writeError(w, http.StatusConflict, "token_pending", "the agent token has not been generated yet; retry in a few seconds")
		return
	}
	if err != nil {
		s.kubeError(w, err, "secrets", token.Name)
		return
	}
	s.cfg.Audit.Record(audit.Event{
		Time: s.cfg.Now(), Type: audit.TypeAgentTokenViewed, Username: id.User.Name, Cluster: c.Name,
		StatusCode: http.StatusOK, SourceIP: audit.SourceIP(r), UserAgent: r.UserAgent(),
	})
	writeJSON(w, http.StatusOK, apitypes.AgentInstall{
		Cluster: c.Name, Token: string(token.Data["token"]),
		TunnelAddress: s.cfg.TunnelAddress, CACert: string(s.cfg.CA.CertPEM),
	})
}

func (s *Server) handleClusterAccess(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	name := r.PathValue("name")
	var c v1alpha1.Cluster
	if err := s.cfg.Client.Get(r.Context(), types.NamespacedName{Name: name}, &c); err != nil {
		s.kubeError(w, err, "clusters", name)
		return
	}
	var users v1alpha1.UserList
	if err := s.cfg.Client.List(r.Context(), &users); err != nil {
		s.kubeError(w, err, "users", "")
		return
	}
	now := s.cfg.Now()
	out := apitypes.ClusterAccessList{Items: []apitypes.ClusterAccess{}}
	for i := range users.Items {
		u := &users.Items[i]
		if u.Spec.Disabled {
			continue
		}
		for _, p := range u.Status.EffectivePermissions {
			if p.Cluster != name || (p.ExpiresAt != nil && !p.ExpiresAt.After(now)) {
				continue
			}
			a := apitypes.ClusterAccess{User: u.Name, RolePermission: p.RolePermission, Source: p.Source}
			if p.ExpiresAt != nil {
				t := p.ExpiresAt.Time
				a.ExpiresAt = &t
			}
			out.Items = append(out.Items, a)
		}
	}
	slices.SortFunc(out.Items, func(a, b apitypes.ClusterAccess) int {
		return cmp.Or(strings.Compare(a.User, b.User), strings.Compare(a.RolePermission, b.RolePermission), strings.Compare(a.Source, b.Source))
	})
	writeJSON(w, http.StatusOK, out)
}
```

- [ ] **Step 6: Wire the server**

Em `internal/api/server.go`:

1. No `Config`, acrescente:

```go
	// Namespace holds the platform Secrets (agent tokens); default Credentials.Namespace.
	Namespace string
	// TunnelAddress is where agents reach the tunnel (host:port), shown in install info.
	TunnelAddress string
```

2. Em `New`, depois dos defaults existentes:

```go
	if cfg.Namespace == "" {
		cfg.Namespace = cfg.Credentials.Namespace
	}
```

3. Em `routes()`, mantenha `GET /api/v1/clusters` (agora servido por `clusters.go`) e acrescente, junto aos outros `registerKind`:

```go
	s.registerKind(s.userKind(), true)
	s.registerKind(clusterKind(), false)
	s.mux.HandleFunc("GET /api/v1/clusters/{name}/agent", s.admin(s.handleAgentInstall))
	s.mux.HandleFunc("GET /api/v1/clusters/{name}/access", s.reader(s.handleClusterAccess))
```

- [ ] **Step 7: Make the CLI keep listing only reachable clusters**

Em `internal/cli/client.go`, substitua `Clusters` por:

```go
// Clusters lists the clusters the caller can reach through the proxy.
func (a *API) Clusters(ctx context.Context) ([]apitypes.Cluster, error) {
	var list apitypes.ClusterList
	if err := doJSON(ctx, a.client, http.MethodGet, a.base.JoinPath("api/v1/clusters").String(), nil, &list); err != nil {
		return nil, err
	}
	out := make([]apitypes.Cluster, 0, len(list.Items))
	for _, c := range list.Items {
		if c.Accessible {
			out = append(out, c)
		}
	}
	return out, nil
}
```

Em `internal/cli/cli_test.go`, no handler falso de `GET /api/v1/clusters`, troque a lista por:

```go
		_ = json.NewEncoder(w).Encode(apitypes.ClusterList{Items: []apitypes.Cluster{
			{Name: "dev", Phase: "Connected", Server: m.srv.URL + "/k8s/dev", Accessible: true},
			{Name: "prod", Phase: "Connected", Server: m.srv.URL + "/k8s/prod"},
		}})
```

(o teste existente já espera um único cluster `dev`, o que agora prova o filtro).

- [ ] **Step 8: Run the tests to verify they pass**

Run: `go test ./internal/api/... ./internal/cli/...`
Expected: PASS.

- [ ] **Step 9: Lint and commit**

Run: `make lint-fix`

```bash
git add internal/api/ internal/apitypes/types.go internal/audit/event.go internal/cli/client.go internal/cli/cli_test.go
git commit -m "feat(api): manage users and clusters, show agent install info and cluster access

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 8: Prévia de RolePermission

**Files:**
- Modify: `internal/controller/access_controller.go`
- Create: `internal/api/preview.go`
- Create: `internal/api/preview_test.go`
- Modify: `internal/api/server.go`
- Modify: `internal/apitypes/types.go`

**Interfaces:**
- Consumes: `rbac.Inputs`, `rbac.Grant`, `rbac.MatchClusters`, `rbac.ComputeGrants`, `rbac.DesiredRBAC` (Fase 1); Task 5 (`s.reader`); Task 6 (`s.kubeError`).
- Produces:
  - `controller.LoadInputs(ctx context.Context, r client.Reader, now time.Time) (rbac.Inputs, error)` (substitui o método privado `loadInputs`)
  - rota `POST /api/v1/rolepermissions/preview` (reader): corpo = RolePermission (nome opcional, padrão `preview`)
  - `apitypes.RolePermissionPreview{MatchedClusters []string; Grants []PreviewGrant; Objects map[string][]any}` e `apitypes.PreviewGrant{User, Cluster, Source string; ExpiresAt *time.Time}`

- [ ] **Step 1: Export the input loader**

Em `internal/controller/access_controller.go`, substitua o método `loadInputs` por uma função exportada:

```go
// LoadInputs reads every object that access decisions depend on.
func LoadInputs(ctx context.Context, r client.Reader, now time.Time) (rbac.Inputs, error) {
	var (
		clusters v1alpha1.ClusterList
		users    v1alpha1.UserList
		groups   v1alpha1.GroupList
		rps      v1alpha1.RolePermissionList
		ars      v1alpha1.AccessRequestList
	)
	for _, l := range []client.ObjectList{&clusters, &users, &groups, &rps, &ars} {
		if err := r.List(ctx, l); err != nil {
			return rbac.Inputs{}, fmt.Errorf("list %T: %w", l, err)
		}
	}
	return rbac.Inputs{
		Clusters:        clusters.Items,
		Users:           users.Items,
		Groups:          groups.Items,
		RolePermissions: rps.Items,
		AccessRequests:  ars.Items,
		Now:             now,
	}, nil
}
```

e, em `Reconcile`, troque `in, err := r.loadInputs(ctx)` por `in, err := LoadInputs(ctx, r.Client, r.Now())`.

Run: `go test ./internal/controller/...` (com `KUBEBUILDER_ASSETS=$(pwd)/bin/k8s/1.36.2-darwin-arm64`)
Expected: PASS (refatoração pura).

- [ ] **Step 2: Add the types**

Em `internal/apitypes/types.go`, acrescente:

```go
// PreviewGrant is a grant the previewed RolePermission would produce.
type PreviewGrant struct {
	User      string     `json:"user"`
	Cluster   string     `json:"cluster"`
	Source    string     `json:"source"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// RolePermissionPreview shows what a RolePermission would do if saved:
// matched clusters, who gets it, and the RBAC objects per cluster.
type RolePermissionPreview struct {
	MatchedClusters []string         `json:"matchedClusters"`
	Grants          []PreviewGrant   `json:"grants"`
	Objects         map[string][]any `json:"objects"`
}
```

- [ ] **Step 3: Write the failing test**

`internal/api/preview_test.go`:

```go
package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
)

func TestRolePermissionPreview(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.client.Create(ctx, &v1alpha1.Group{
		ObjectMeta: metav1.ObjectMeta{Name: "devs"},
		Spec:       v1alpha1.GroupSpec{Members: []string{"alice"}, RolePermissions: []string{"dev-edit"}},
	}); err != nil {
		t.Fatal(err)
	}
	rules := []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}}}
	// The stored version targets another namespace: the preview must use the body.
	if err := e.client.Create(ctx, &v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: "dev-edit"},
		Spec: v1alpha1.RolePermissionSpec{
			Clusters: v1alpha1.ClusterSelection{Names: []string{"dev"}}, Namespaces: []string{"other"}, Rules: rules,
		},
	}); err != nil {
		t.Fatal(err)
	}

	candidate := v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: "dev-edit"},
		Spec: v1alpha1.RolePermissionSpec{
			Clusters: v1alpha1.ClusterSelection{Names: []string{"dev", "prod"}}, Namespaces: []string{"team-a"}, Rules: rules,
		},
	}
	rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/rolepermissions/preview", candidate), "vera"))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	got := decode[apitypes.RolePermissionPreview](t, rec)
	if !slices.Equal(got.MatchedClusters, []string{"dev", "prod"}) {
		t.Fatalf("matched = %v", got.MatchedClusters)
	}
	if len(got.Grants) != 2 || got.Grants[0].User != "alice" || got.Grants[0].Source != "group:devs" {
		t.Fatalf("grants = %+v", got.Grants)
	}

	type object struct {
		Kind     string `json:"kind"`
		Metadata struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
	}
	objects := decode[struct {
		Objects map[string][]object `json:"objects"`
	}](t, rec).Objects
	dev := objects["dev"]
	if len(dev) != 2 || dev[0].Kind != "ClusterRole" || dev[0].Metadata.Name != "k12r:dev-edit" ||
		dev[1].Kind != "RoleBinding" || dev[1].Metadata.Namespace != "team-a" {
		t.Fatalf("dev objects = %+v", dev)
	}

	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/rolepermissions/preview", candidate), "bob")); rec.Code != http.StatusForbidden {
		t.Fatalf("no role: %d", rec.Code)
	}
	both := candidate
	both.Spec.ClusterRoleRef = "view"
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/rolepermissions/preview", both), "vera")); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("rules and clusterRoleRef together: %d", rec.Code)
	}
}
```

- [ ] **Step 4: Run the test to verify it fails**

Run: `go test ./internal/api/ -run TestRolePermissionPreview -v`
Expected: FAIL — `preview: 404` (rota inexistente; o `POST /api/v1/rolepermissions/preview` ainda não existe).

- [ ] **Step 5: Implement the preview**

`internal/api/preview.go`:

```go
package api

import (
	"net/http"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/controller"
	"github.com/lbernardo/k12r/internal/rbac"
)

// handlePreview computes, without saving, what a RolePermission would grant:
// the stored one with the same name is replaced by the request body.
func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	var rp v1alpha1.RolePermission
	if !readJSON(w, r, &rp) {
		return
	}
	if rp.Name == "" {
		rp.Name = "preview"
	}
	if (len(rp.Spec.Rules) == 0) == (rp.Spec.ClusterRoleRef == "") {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "exactly one of spec.rules or spec.clusterRoleRef must be set")
		return
	}
	if len(rp.Spec.Namespaces) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "spec.namespaces must not be empty")
		return
	}
	in, err := controller.LoadInputs(r.Context(), s.cfg.Client, s.cfg.Now())
	if err != nil {
		s.kubeError(w, err, "rolepermissions", rp.Name)
		return
	}
	others := in.RolePermissions[:0]
	for i := range in.RolePermissions {
		if in.RolePermissions[i].Name != rp.Name {
			others = append(others, in.RolePermissions[i])
		}
	}
	in.RolePermissions = append(others, rp)

	matched, err := rbac.MatchClusters(&rp, in.Clusters)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	var grants []rbac.Grant
	for _, g := range rbac.ComputeGrants(in) {
		if g.RolePermission == rp.Name {
			grants = append(grants, g)
		}
	}
	out := apitypes.RolePermissionPreview{
		MatchedClusters: orEmpty(matched), Grants: []apitypes.PreviewGrant{}, Objects: map[string][]any{},
	}
	for _, g := range grants {
		out.Grants = append(out.Grants, apitypes.PreviewGrant{User: g.User, Cluster: g.Cluster, Source: g.Source, ExpiresAt: g.ExpiresAt})
	}
	for _, c := range matched {
		items := []any{}
		for _, o := range rbac.DesiredRBAC(c, []v1alpha1.RolePermission{rp}, grants) {
			items = append(items, o)
		}
		out.Objects[c] = items
	}
	writeJSON(w, http.StatusOK, out)
}
```

Em `internal/api/server.go`, em `routes()`, acrescente:

```go
	s.mux.HandleFunc("POST /api/v1/rolepermissions/preview", s.reader(s.handlePreview))
```

- [ ] **Step 6: Run the tests to verify they pass**

Run: `go test ./internal/api/... && KUBEBUILDER_ASSETS=$(pwd)/bin/k8s/1.36.2-darwin-arm64 go test ./internal/controller/...`
Expected: PASS. Se a ordem de `Grants` vier diferente (ex.: `prod` antes de `dev`), confira a ordem de saída de `rbac.ComputeGrants`; o teste só exige que o primeiro seja de `alice` vindo de `group:devs`.

- [ ] **Step 7: Lint and commit**

Run: `make lint-fix`

```bash
git add internal/controller/access_controller.go internal/api/preview.go internal/api/preview_test.go internal/api/server.go internal/apitypes/types.go
git commit -m "feat(api): preview the grants and RBAC objects of a role permission

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 9: Consulta do audit log

**Files:**
- Create: `internal/audit/query.go`
- Create: `internal/audit/query_test.go`
- Create: `internal/api/auditlog.go`
- Create: `internal/api/auditlog_test.go`
- Modify: `internal/api/server.go`
- Modify: `internal/apitypes/types.go`

**Interfaces:**
- Consumes: tabela `audit_events` (índices `time DESC`, `(username, time DESC)`, `(cluster, time DESC)`), `audit.Event`, `audit.PGSink` (Fase 3); Task 5 (`canRead`).
- Produces:
  - `audit.StoredEvent{ID int64; Event}`
  - `audit.Filter{Username, Cluster, Type, Verb, Resource, Namespace string; StatusMin, StatusMax int; Since, Until time.Time; Cursor string; Limit int}`
  - `audit.Page{Events []StoredEvent; Next string}`
  - `audit.Querier` interface: `Query(ctx, Filter) (Page, error)`, `Get(ctx, id int64) (StoredEvent, error)`
  - `audit.PGQuerier{Pool *pgxpool.Pool}`; `audit.ErrEventNotFound`, `audit.ErrBadCursor`; `audit.DefaultQueryLimit = 50`, `audit.MaxQueryLimit = 200`
  - `api.Config.AuditLog audit.Querier` (nil → `503 audit_unavailable`)
  - rotas `GET /api/v1/audit` e `GET /api/v1/audit/{id}` (autenticadas; quem não é admin/viewer só vê os próprios eventos)
  - `apitypes.AuditEvent`, `apitypes.AuditPage`

- [ ] **Step 1: Write the failing store test**

`internal/audit/query_test.go` (usa o `db` do `TestMain` de `postgres_test.go`):

```go
package audit_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/audit"
)

func TestPGQuerierFiltersAndPages(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
	var events []audit.Event
	for i := range 5 {
		events = append(events, audit.Event{
			Time: base.Add(time.Duration(i) * time.Minute), Type: audit.TypeKubeRequest,
			Username: "q-alice", Cluster: "q-dev", Verb: "get", StatusCode: 200,
		})
	}
	events = append(events, audit.Event{
		Time: base, Type: audit.TypeKubeRequest, Username: "q-bob", Groups: []string{"ops"}, Cluster: "q-prod",
		Verb: "delete", Resource: "pods", StatusCode: 403, Latency: 7 * time.Millisecond, Details: map[string]any{"path": "/x"},
	})
	if err := (audit.PGSink{Pool: db.Pool}).Insert(ctx, events); err != nil {
		t.Fatal(err)
	}
	q := audit.PGQuerier{Pool: db.Pool}

	var seen []time.Time
	cursor := ""
	for page := 0; ; page++ {
		p, err := q.Query(ctx, audit.Filter{Username: "q-alice", Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Events) > 2 || page > 3 {
			t.Fatalf("page %d has %d events", page, len(p.Events))
		}
		for _, e := range p.Events {
			seen = append(seen, e.Time)
		}
		if p.Next == "" {
			break
		}
		cursor = p.Next
	}
	if len(seen) != 5 || !seen[0].Equal(base.Add(4*time.Minute)) || !seen[4].Equal(base) {
		t.Fatalf("pages returned %v", seen)
	}

	p, err := q.Query(ctx, audit.Filter{Cluster: "q-prod", StatusMin: 400, StatusMax: 499})
	if err != nil || len(p.Events) != 1 || p.Next != "" {
		t.Fatalf("status filter = %+v, %v", p, err)
	}
	bob := p.Events[0]
	if bob.Username != "q-bob" || bob.Groups[0] != "ops" || bob.Latency != 7*time.Millisecond || bob.Details["path"] != "/x" {
		t.Fatalf("event = %+v", bob)
	}
	if p, _ := q.Query(ctx, audit.Filter{Username: "q-alice", Since: base.Add(3 * time.Minute)}); len(p.Events) != 2 {
		t.Fatalf("since filter: %d events", len(p.Events))
	}
	if p, _ := q.Query(ctx, audit.Filter{Username: "q-alice", Until: base.Add(time.Minute)}); len(p.Events) != 1 {
		t.Fatalf("until filter: %d events", len(p.Events))
	}

	got, err := q.Get(ctx, bob.ID)
	if err != nil || got.Resource != "pods" || got.Verb != "delete" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if _, err := q.Get(ctx, -1); !errors.Is(err, audit.ErrEventNotFound) {
		t.Fatalf("Get(-1): %v", err)
	}
	if _, err := q.Query(ctx, audit.Filter{Cursor: "%%%"}); !errors.Is(err, audit.ErrBadCursor) {
		t.Fatalf("bad cursor: %v", err)
	}
}
```

Run: `go test ./internal/audit/ -run TestPGQuerier -v`
Expected: FAIL — `undefined: audit.PGQuerier`.

- [ ] **Step 2: Implement the querier**

`internal/audit/query.go`:

```go
package audit

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	DefaultQueryLimit = 50
	MaxQueryLimit     = 200
)

var (
	ErrEventNotFound = errors.New("audit event not found")
	ErrBadCursor     = errors.New("invalid cursor")
)

// StoredEvent is an event read back from the audit log.
type StoredEvent struct {
	ID int64
	Event
}

// Filter selects events; zero fields match everything.
type Filter struct {
	Username, Cluster, Type, Verb, Resource, Namespace string
	StatusMin, StatusMax                               int       // inclusive; 0 = unbounded
	Since, Until                                       time.Time // Since inclusive, Until exclusive
	Cursor                                             string    // Page.Next of the previous page
	Limit                                              int       // default DefaultQueryLimit, at most MaxQueryLimit
}

// Page is a slice of events, newest first.
type Page struct {
	Events []StoredEvent
	Next   string // empty on the last page
}

// Querier reads the audit log.
type Querier interface {
	Query(ctx context.Context, f Filter) (Page, error)
	Get(ctx context.Context, id int64) (StoredEvent, error)
}

// PGQuerier reads audit_events with keyset pagination on (time, id).
type PGQuerier struct {
	Pool *pgxpool.Pool
}

const selectEvents = `SELECT id, time, type, username, groups, cluster, verb, resource, subresource,
	namespace, name, status_code, latency_ms, source_ip, user_agent, request_id, details FROM audit_events`

func (q PGQuerier) Query(ctx context.Context, f Filter) (Page, error) {
	var (
		conds []string
		args  []any
	)
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	for _, eq := range []struct{ col, v string }{
		{"username", f.Username}, {"cluster", f.Cluster}, {"type", f.Type},
		{"verb", f.Verb}, {"resource", f.Resource}, {"namespace", f.Namespace},
	} {
		if eq.v != "" {
			add(eq.col+" = $%d", eq.v)
		}
	}
	if f.StatusMin > 0 {
		add("status_code >= $%d", f.StatusMin)
	}
	if f.StatusMax > 0 {
		add("status_code <= $%d", f.StatusMax)
	}
	if !f.Since.IsZero() {
		add("time >= $%d", f.Since)
	}
	if !f.Until.IsZero() {
		add("time < $%d", f.Until)
	}
	if f.Cursor != "" {
		t, id, err := decodeCursor(f.Cursor)
		if err != nil {
			return Page{}, ErrBadCursor
		}
		args = append(args, t, id)
		conds = append(conds, fmt.Sprintf("(time, id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultQueryLimit
	}
	limit = min(limit, MaxQueryLimit)

	query := selectEvents
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, limit+1)
	query += fmt.Sprintf(" ORDER BY time DESC, id DESC LIMIT $%d", len(args))

	rows, err := q.Pool.Query(ctx, query, args...) //nolint:gosec // conditions are constants; values are bound parameters
	if err != nil {
		return Page{}, fmt.Errorf("query audit events: %w", err)
	}
	events, err := pgx.CollectRows(rows, scanEvent)
	if err != nil {
		return Page{}, fmt.Errorf("read audit events: %w", err)
	}
	page := Page{Events: events}
	if len(events) > limit {
		page.Events = events[:limit]
		last := page.Events[limit-1]
		page.Next = encodeCursor(last.Time, last.ID)
	}
	return page, nil
}

func (q PGQuerier) Get(ctx context.Context, id int64) (StoredEvent, error) {
	rows, err := q.Pool.Query(ctx, selectEvents+" WHERE id = $1", id)
	if err != nil {
		return StoredEvent{}, fmt.Errorf("query audit event: %w", err)
	}
	e, err := pgx.CollectExactlyOneRow(rows, scanEvent)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredEvent{}, ErrEventNotFound
	}
	if err != nil {
		return StoredEvent{}, fmt.Errorf("read audit event: %w", err)
	}
	return e, nil
}

func scanEvent(row pgx.CollectableRow) (StoredEvent, error) {
	var (
		e               StoredEvent
		status, latency int32
	)
	err := row.Scan(&e.ID, &e.Time, &e.Type, &e.Username, &e.Groups, &e.Cluster, &e.Verb, &e.Resource,
		&e.Subresource, &e.Namespace, &e.Name, &status, &latency, &e.SourceIP, &e.UserAgent, &e.RequestID, &e.Details)
	e.StatusCode = int(status)
	e.Latency = time.Duration(latency) * time.Millisecond
	return e, err
}

// The cursor is the (time, id) of the last event of a page; PostgreSQL keeps
// microseconds, so the time is encoded in microseconds.
func encodeCursor(t time.Time, id int64) string {
	raw := strconv.FormatInt(t.UnixMicro(), 10) + ":" + strconv.FormatInt(id, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeCursor(c string) (time.Time, int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, 0, err
	}
	us, ids, ok := strings.Cut(string(raw), ":")
	if !ok {
		return time.Time{}, 0, ErrBadCursor
	}
	micros, err1 := strconv.ParseInt(us, 10, 64)
	id, err2 := strconv.ParseInt(ids, 10, 64)
	if err := errors.Join(err1, err2); err != nil {
		return time.Time{}, 0, err
	}
	return time.UnixMicro(micros).UTC(), id, nil
}
```

Run: `go test ./internal/audit/ -v`
Expected: PASS.

- [ ] **Step 3: Add the API types**

Em `internal/apitypes/types.go`, acrescente:

```go
// AuditEvent is an audit log entry.
type AuditEvent struct {
	ID          int64          `json:"id"`
	Time        time.Time      `json:"time"`
	Type        string         `json:"type"`
	Username    string         `json:"username"`
	Groups      []string       `json:"groups"`
	Cluster     string         `json:"cluster,omitempty"`
	Verb        string         `json:"verb,omitempty"`
	Resource    string         `json:"resource,omitempty"`
	Subresource string         `json:"subresource,omitempty"`
	Namespace   string         `json:"namespace,omitempty"`
	Name        string         `json:"name,omitempty"`
	StatusCode  int            `json:"statusCode"`
	LatencyMs   int64          `json:"latencyMs"`
	SourceIP    string         `json:"sourceIP,omitempty"`
	UserAgent   string         `json:"userAgent,omitempty"`
	RequestID   string         `json:"requestID,omitempty"`
	Details     map[string]any `json:"details"`
}

// AuditPage is a page of events, newest first; pass Next as ?cursor= for the next one.
type AuditPage struct {
	Items []AuditEvent `json:"items"`
	Next  string       `json:"next,omitempty"`
}
```

- [ ] **Step 4: Write the failing API test**

`internal/api/auditlog_test.go`:

```go
package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
)

type fakeAuditLog struct {
	mu     sync.Mutex
	last   audit.Filter
	events []audit.StoredEvent
}

func (f *fakeAuditLog) Query(_ context.Context, flt audit.Filter) (audit.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.last = flt
	if flt.Cursor == "bad" {
		return audit.Page{}, audit.ErrBadCursor
	}
	return audit.Page{Events: f.events, Next: "n1"}, nil
}

func (f *fakeAuditLog) Get(_ context.Context, id int64) (audit.StoredEvent, error) {
	for _, e := range f.events {
		if e.ID == id {
			return e, nil
		}
	}
	return audit.StoredEvent{}, audit.ErrEventNotFound
}

func TestAuditQuery(t *testing.T) {
	log := &fakeAuditLog{events: []audit.StoredEvent{
		{ID: 7, Event: audit.Event{Time: now, Type: audit.TypeLogin, Username: "alice", Latency: 3 * time.Millisecond}},
		{ID: 8, Event: audit.Event{Time: now, Type: audit.TypeLogin, Username: "root"}},
	}}
	e := newEnv(t, func(c *api.Config) { c.AuditLog = log })
	get := func(user, path string) *httptest.ResponseRecorder {
		return e.do(asCert(httptest.NewRequest("GET", path, nil), user))
	}

	rec := get("vera", "/api/v1/audit?user=root&cluster=dev&type=kube.request&verb=delete&resource=pods&namespace=a&status=4xx&since=2026-12-01T00:00:00Z&until=2026-12-09T00:00:00Z&limit=10&cursor=c1")
	page := decode[apitypes.AuditPage](t, rec)
	if rec.Code != http.StatusOK || len(page.Items) != 2 || page.Next != "n1" || page.Items[0].ID != 7 ||
		page.Items[0].LatencyMs != 3 || page.Items[0].Groups == nil || page.Items[0].Details == nil {
		t.Fatalf("page: %d %+v", rec.Code, page)
	}
	want := audit.Filter{
		Username: "root", Cluster: "dev", Type: "kube.request", Verb: "delete", Resource: "pods", Namespace: "a",
		StatusMin: 400, StatusMax: 499, Since: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		Until: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), Limit: 10, Cursor: "c1",
	}
	if diff := cmp.Diff(want, log.last); diff != "" {
		t.Fatalf("filter (-want +got):\n%s", diff)
	}
	if get("vera", "/api/v1/audit?status=403"); log.last.StatusMin != 403 || log.last.StatusMax != 403 {
		t.Fatalf("exact status: %+v", log.last)
	}

	if get("alice", "/api/v1/audit?user=root"); log.last.Username != "alice" {
		t.Fatalf("a user without role must only query their own events: %+v", log.last)
	}
	for _, q := range []string{"status=4x", "status=700", "since=yesterday", "limit=0", "limit=500", "cursor=bad"} {
		if rec := get("vera", "/api/v1/audit?"+q); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, rec.Code)
		}
	}

	if rec := get("alice", "/api/v1/audit/7"); rec.Code != http.StatusOK || decode[apitypes.AuditEvent](t, rec).Username != "alice" {
		t.Fatalf("own event: %d", rec.Code)
	}
	if rec := get("alice", "/api/v1/audit/8"); rec.Code != http.StatusNotFound {
		t.Fatalf("someone else's event: %d", rec.Code)
	}
	if rec := get("vera", "/api/v1/audit/8"); rec.Code != http.StatusOK {
		t.Fatalf("viewer: %d", rec.Code)
	}
	if rec := get("vera", "/api/v1/audit/99"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d", rec.Code)
	}
	if rec := get("vera", "/api/v1/audit/abc"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", rec.Code)
	}
}

func TestAuditQueryUnavailable(t *testing.T) {
	e := newEnv(t)
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/audit", nil), "vera")); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no querier: %d", rec.Code)
	}
}
```

Run: `go test ./internal/api/ -run TestAuditQuery -v`
Expected: FAIL — `c.AuditLog undefined`.

- [ ] **Step 5: Implement the endpoints**

`internal/api/auditlog.go`:

```go
package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

// parseAuditFilter reads ?user=&cluster=&type=&verb=&resource=&namespace=
// &status=403|4xx&since=&until= (RFC 3339)&limit=&cursor=.
func parseAuditFilter(q url.Values) (audit.Filter, error) {
	f := audit.Filter{
		Username: q.Get("user"), Cluster: q.Get("cluster"), Type: q.Get("type"), Verb: q.Get("verb"),
		Resource: q.Get("resource"), Namespace: q.Get("namespace"), Cursor: q.Get("cursor"),
	}
	if v := q.Get("status"); v != "" {
		if len(v) == 3 && strings.HasSuffix(v, "xx") && v[0] >= '1' && v[0] <= '5' {
			class := int(v[0]-'0') * 100
			f.StatusMin, f.StatusMax = class, class+99
		} else if n, err := strconv.Atoi(v); err == nil && n >= 100 && n <= 599 {
			f.StatusMin, f.StatusMax = n, n
		} else {
			return f, errors.New("status must be a code such as 403 or a class such as 4xx")
		}
	}
	for _, p := range []struct {
		name string
		dst  *time.Time
	}{{"since", &f.Since}, {"until", &f.Until}} {
		if v := q.Get(p.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return f, fmt.Errorf("%s must be an RFC 3339 time", p.name)
			}
			*p.dst = t
		}
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > audit.MaxQueryLimit {
			return f, fmt.Errorf("limit must be between 1 and %d", audit.MaxQueryLimit)
		}
		f.Limit = n
	}
	return f, nil
}

func toAPIEvent(e *audit.StoredEvent) apitypes.AuditEvent {
	groups := e.Groups
	if groups == nil {
		groups = []string{}
	}
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	return apitypes.AuditEvent{
		ID: e.ID, Time: e.Time, Type: e.Type, Username: e.Username, Groups: groups, Cluster: e.Cluster,
		Verb: e.Verb, Resource: e.Resource, Subresource: e.Subresource, Namespace: e.Namespace, Name: e.Name,
		StatusCode: e.StatusCode, LatencyMs: e.Latency.Milliseconds(), SourceIP: e.SourceIP,
		UserAgent: e.UserAgent, RequestID: e.RequestID, Details: details,
	}
}

func (s *Server) auditAvailable(w http.ResponseWriter) bool {
	if s.cfg.AuditLog == nil {
		writeError(w, http.StatusServiceUnavailable, "audit_unavailable", "the audit log cannot be queried")
		return false
	}
	return true
}

func (s *Server) handleAuditQuery(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !s.auditAvailable(w) {
		return
	}
	f, err := parseAuditFilter(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if !canRead(id.User) {
		f.Username = id.User.Name
	}
	page, err := s.cfg.AuditLog.Query(r.Context(), f)
	if errors.Is(err, audit.ErrBadCursor) {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid cursor")
		return
	}
	if err != nil {
		s.cfg.Log.Error(err, "Failed to query audit events")
		writeError(w, http.StatusInternalServerError, "internal", "could not query the audit log")
		return
	}
	out := apitypes.AuditPage{Items: make([]apitypes.AuditEvent, 0, len(page.Events)), Next: page.Next}
	for i := range page.Events {
		out.Items = append(out.Items, toAPIEvent(&page.Events[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAuditEvent(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !s.auditAvailable(w) {
		return
	}
	n, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "the event id must be a number")
		return
	}
	e, err := s.cfg.AuditLog.Get(r.Context(), n)
	if errors.Is(err, audit.ErrEventNotFound) || (err == nil && !canRead(id.User) && e.Username != id.User.Name) {
		writeError(w, http.StatusNotFound, "not_found", "audit event not found")
		return
	}
	if err != nil {
		s.cfg.Log.Error(err, "Failed to read audit event", "id", n)
		writeError(w, http.StatusInternalServerError, "internal", "could not read the audit event")
		return
	}
	writeJSON(w, http.StatusOK, toAPIEvent(&e))
}
```

Em `internal/api/server.go`:

1. No `Config`, acrescente:

```go
	// AuditLog answers audit queries; nil makes them return 503.
	AuditLog audit.Querier
```

2. Em `routes()`, acrescente:

```go
	s.mux.HandleFunc("GET /api/v1/audit", s.authenticated(s.handleAuditQuery))
	s.mux.HandleFunc("GET /api/v1/audit/{id}", s.authenticated(s.handleAuditEvent))
```

- [ ] **Step 6: Run the tests to verify they pass**

Run: `go test ./internal/audit/... ./internal/api/...`
Expected: PASS.

- [ ] **Step 7: Lint and commit**

Run: `make lint-fix`

```bash
git add internal/audit/query.go internal/audit/query_test.go internal/api/auditlog.go internal/api/auditlog_test.go internal/api/server.go internal/apitypes/types.go
git commit -m "feat(audit): query the audit log with filters and keyset pagination

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 10: Configurações, opções do manager e flags

**Files:**
- Create: `internal/api/settings.go`
- Create: `internal/api/settings_test.go`
- Modify: `internal/api/server.go`
- Modify: `internal/apitypes/types.go`
- Modify: `internal/app/manager.go`
- Modify: `cmd/k12r/manager.go`

**Interfaces:**
- Consumes: Tasks 4–9 (`Config.RequireAdminMFA`, `Config.Namespace`, `Config.TunnelAddress`, `Config.AuditLog`, `audit.PGQuerier`), `auth.OIDCConfig` (Fase 3).
- Produces:
  - `api.Config.Settings apitypes.Settings` (o handler completa URL externa, túnel, TTL de certificado, MFA e `oidc.enabled` a partir do próprio `Config`)
  - rota `GET /api/v1/settings` (admin)
  - `apitypes.Settings`, `apitypes.OIDCSettings`
  - `app.Options.RequireAdminMFA bool`, `app.Options.TunnelExternalAddress string` (padrão: host de `ExternalURL` + porta do listener do túnel)
  - flags `--require-mfa-for-admins` (padrão `true`) e `--tunnel-external-address`

- [ ] **Step 1: Add the types**

Em `internal/apitypes/types.go`, acrescente:

```go
// OIDCSettings is the single sign-on configuration, without secrets.
type OIDCSettings struct {
	Enabled       bool     `json:"enabled"`
	IssuerURL     string   `json:"issuerURL,omitempty"`
	ClientID      string   `json:"clientID,omitempty"`
	GroupsClaim   string   `json:"groupsClaim,omitempty"`
	Scopes        []string `json:"scopes,omitempty"`
	AutoProvision bool     `json:"autoProvision"`
}

// Settings is the read-only manager configuration shown to admins. Durations
// use Go syntax ("8h0m0s").
type Settings struct {
	ExternalURL     string       `json:"externalURL"`
	TunnelAddress   string       `json:"tunnelAddress"`
	CertTTL         string       `json:"certTTL"`
	SessionTTL      string       `json:"sessionTTL"`
	AuditRetention  string       `json:"auditRetention"`
	AuditFailClosed bool         `json:"auditFailClosed"`
	RequireAdminMFA bool         `json:"requireAdminMFA"`
	OIDC            OIDCSettings `json:"oidc"`
}
```

- [ ] **Step 2: Write the failing test**

`internal/api/settings_test.go`:

```go
package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
)

func TestSettings(t *testing.T) {
	e := newEnv(t, requireMFA, func(c *api.Config) {
		c.Settings = apitypes.Settings{SessionTTL: "12h0m0s", AuditRetention: "2160h0m0s", OIDC: apitypes.OIDCSettings{GroupsClaim: "groups"}}
	})
	rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/settings", nil), "root"))
	want := apitypes.Settings{
		ExternalURL: "https://k12r.example.com", TunnelAddress: "k12r.example.com:7443", CertTTL: "8h0m0s",
		SessionTTL: "12h0m0s", AuditRetention: "2160h0m0s", RequireAdminMFA: true,
		OIDC: apitypes.OIDCSettings{GroupsClaim: "groups"},
	}
	if diff := cmp.Diff(want, decode[apitypes.Settings](t, rec)); diff != "" {
		t.Fatalf("settings (-want +got):\n%s", diff)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/settings", nil), "vera")); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d", rec.Code)
	}
}
```

Run: `go test ./internal/api/ -run TestSettings -v`
Expected: FAIL — `c.Settings undefined`.

- [ ] **Step 3: Implement the endpoint**

`internal/api/settings.go`:

```go
package api

import (
	"net/http"

	"github.com/lbernardo/k12r/internal/auth"
)

func (s *Server) handleSettings(w http.ResponseWriter, _ *http.Request, _ *auth.Identity) {
	st := s.cfg.Settings
	st.ExternalURL = s.cfg.ExternalURL.String()
	st.TunnelAddress = s.cfg.TunnelAddress
	st.CertTTL = s.cfg.CertTTL.String()
	st.RequireAdminMFA = s.cfg.RequireAdminMFA
	st.OIDC.Enabled = s.cfg.OIDC != nil
	writeJSON(w, http.StatusOK, st)
}
```

Em `internal/api/server.go`: acrescente ao `Config`

```go
	// Settings holds the values GET /api/v1/settings reports that the API
	// does not know by itself (session TTL, retention, OIDC details).
	Settings apitypes.Settings
```

(importe `github.com/lbernardo/k12r/internal/apitypes`) e, em `routes()`:

```go
	s.mux.HandleFunc("GET /api/v1/settings", s.admin(s.handleSettings))
```

Run: `go test ./internal/api/...`
Expected: PASS.

- [ ] **Step 4: Wire the manager**

Em `internal/app/manager.go`:

1. Em `Options`, depois de `ServerHostnames`, acrescente:

```go
	// TunnelExternalAddress is where agents reach the tunnel (host:port);
	// default: the host of ExternalURL with the tunnel listener's port.
	TunnelExternalAddress string
```

e, depois de `AuditFailClosed`:

```go
	RequireAdminMFA bool
```

2. Acrescente as funções (imports novos: `apitypes`):

```go
func tunnelExternalAddress(o Options) string {
	if o.TunnelExternalAddress != "" {
		return o.TunnelExternalAddress
	}
	addr := o.TunnelAddr
	if o.TunnelListener != nil {
		addr = o.TunnelListener.Addr().String()
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	return net.JoinHostPort(o.ExternalURL.Hostname(), port)
}

func settings(o Options) apitypes.Settings {
	sessionTTL := o.SessionTTL
	if sessionTTL <= 0 {
		sessionTTL = auth.DefaultSessionTTL
	}
	st := apitypes.Settings{
		SessionTTL: sessionTTL.String(), AuditRetention: o.AuditRetention.String(), AuditFailClosed: o.AuditFailClosed,
	}
	if o.OIDC != nil {
		st.OIDC = apitypes.OIDCSettings{
			IssuerURL: o.OIDC.IssuerURL, ClientID: o.OIDC.ClientID, GroupsClaim: o.OIDC.GroupsClaim,
			Scopes: o.OIDC.Scopes, AutoProvision: o.OIDC.AutoProvision,
		}
	}
	return st
}
```

3. Na chamada `api.New(api.Config{...})`, acrescente:

```go
		Namespace:       o.Namespace,
		TunnelAddress:   tunnelExternalAddress(o),
		RequireAdminMFA: o.RequireAdminMFA,
		AuditLog:        audit.PGQuerier{Pool: db.Pool},
		Settings:        settings(o),
```

Em `cmd/k12r/manager.go`:

1. Em `managerOptions`, acrescente `tunnelExternalAddress string` e `requireMFAForAdmins bool`.
2. Em `newManagerCommand`, depois da flag `--tunnel-hostnames`:

```go
	f.StringVar(&o.tunnelExternalAddress, "tunnel-external-address", "",
		"host:port agents use to reach the tunnel; default: host of --external-url with the --tunnel-bind-address port")
```

e depois de `--audit-fail-closed`:

```go
	f.BoolVar(&o.requireMFAForAdmins, "require-mfa-for-admins", true,
		"Make local admins enroll and use TOTP at sign-in")
```

3. Em `runManager`, no literal `appOpts`, acrescente:

```go
		TunnelExternalAddress: o.tunnelExternalAddress,
		RequireAdminMFA:       o.requireMFAForAdmins,
```

- [ ] **Step 5: Build and check the flags**

Run: `go build ./... && go run ./cmd/k12r manager --help | grep -E 'require-mfa-for-admins|tunnel-external-address'`
Expected: as duas flags aparecem, `--require-mfa-for-admins` com padrão `true`.

- [ ] **Step 6: Lint and commit**

Run: `make lint-fix && go test ./internal/api/...`

```bash
git add internal/api/settings.go internal/api/settings_test.go internal/api/server.go internal/apitypes/types.go internal/app/manager.go cmd/k12r/manager.go
git commit -m "feat(manager): expose settings and wire MFA, tunnel address and audit queries

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 11: Teste de integração da API de gestão

**Files:**
- Modify: `internal/integration/access_test.go` (`startManager` aceita opções)
- Create: `internal/integration/management_test.go`

**Interfaces:**
- Consumes: tudo das Tasks 1–10; helpers da Fase 3 em `internal/integration` (`stack{k8s, url, caFile, tunnel, comps}`, `startManager`, `waitUntil`, `upsert`, `ns`, `restCfg`, `db`).
- Produces: `startManager(ctx, t, opts ...func(*app.Options)) *stack`; `TestManagementAPI`.

- [ ] **Step 1: Let tests adjust the manager options**

Em `internal/integration/access_test.go`, mude a assinatura para

```go
func startManager(ctx context.Context, t *testing.T, opts ...func(*app.Options)) *stack {
```

e troque a chamada `comps, err := app.Setup(ctx, mgr, k8s, db, app.Options{...})` por:

```go
	o := app.Options{
		Namespace:       ns,
		TunnelListener:  tunnelLis,
		TunnelHostnames: []string{"127.0.0.1"},
		Listener:        httpLis,
		ExternalURL:     ext,
		ServerHostnames: []string{"127.0.0.1"},
		CertTTL:         time.Hour,
		SessionTTL:      time.Hour,
		AuditRetention:  24 * time.Hour,
		Log:             logr.Discard(),
	}
	for _, f := range opts {
		f(&o)
	}
	comps, err := app.Setup(ctx, mgr, k8s, db, o)
```

- [ ] **Step 2: Write the test**

`internal/integration/management_test.go`:

```go
package integration

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"strconv"
	"strings"
	"testing"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/app"
	"github.com/lbernardo/k12r/internal/auth"
)

// web is a browser-like API client: a cookie jar and the CSRF header.
type web struct {
	t    *testing.T
	c    *http.Client
	base string
	csrf string
}

func (s *stack) web(t *testing.T) *web {
	jar, _ := cookiejar.New(nil)
	return &web{t: t, base: s.url.String(), c: &http.Client{
		Jar: jar, Timeout: 10 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: s.comps.CA.CertPool(), MinVersion: tls.VersionTLS12}},
	}}
}

// call sends JSON and decodes a successful JSON answer into out.
func (w *web) call(method, path string, in, out any) int {
	w.t.Helper()
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			w.t.Fatal(err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, w.base+path, body)
	if err != nil {
		w.t.Fatal(err)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if w.csrf != "" {
		req.Header.Set(apitypes.CSRFHeader, w.csrf)
	}
	resp, err := w.c.Do(req)
	if err != nil {
		w.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		w.t.Logf("%s %s -> %d %s", method, path, resp.StatusCode, raw)
	} else if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			w.t.Fatalf("%s %s: decode %s: %v", method, path, raw, err)
		}
	}
	return resp.StatusCode
}

// signIn logs in through the JSON API, enrolling TOTP when asked.
func (w *web) signIn(username, password string) {
	w.t.Helper()
	var resp apitypes.LoginResponse
	if st := w.call("POST", "/api/v1/auth/login", apitypes.LoginRequest{Username: username, Password: password}, &resp); st != http.StatusOK {
		w.t.Fatalf("login %s: %d", username, st)
	}
	switch resp.Status {
	case apitypes.LoginOK:
	case apitypes.LoginMFAEnrollmentRequired:
		code, err := auth.TOTPCode(resp.Enrollment.Secret, time.Now())
		if err != nil {
			w.t.Fatal(err)
		}
		if st := w.call("POST", "/api/v1/auth/mfa", apitypes.MFACode{Code: code}, &resp); st != http.StatusOK || resp.Status != apitypes.LoginOK {
			w.t.Fatalf("TOTP enrollment of %s: %d %+v", username, st, resp)
		}
	default:
		w.t.Fatalf("login %s: unexpected status %q", username, resp.Status)
	}
	var me apitypes.Me
	if st := w.call("GET", "/api/v1/me", nil, &me); st != http.StatusOK || me.Username != username {
		w.t.Fatalf("me after login: %d %+v", st, me)
	}
	w.csrf = me.CSRFToken
}

func TestManagementAPI(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := startManager(ctx, t, func(o *app.Options) { o.RequireAdminMFA = true })

	// Unique names keep the test repeatable (-count=N) against one API server.
	sfx := strconv.FormatInt(time.Now().UnixNano()%1_000_000_000, 36)
	cluster, rp, alice, group := "mgmt-dev-"+sfx, "mgmt-view-"+sfx, "mgmt-alice-"+sfx, "mgmt-devs-"+sfx

	// An admin without TOTP must enroll at sign-in.
	admin := &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: "mgmt-admin"},
		Spec:       v1alpha1.UserSpec{Email: "mgmt-admin@acme.com", Roles: []v1alpha1.PlatformRole{v1alpha1.RoleAdmin}},
	}
	upsert(ctx, t, s.k8s, admin)
	creds := &auth.Credentials{Client: s.k8s, Namespace: ns}
	if err := creds.SetPassword(ctx, admin, "admin password 123"); err != nil {
		t.Fatal(err)
	}
	if err := creds.DisableTOTP(ctx, admin); err != nil {
		t.Fatal(err)
	}
	aw := s.web(t)
	aw.signIn("mgmt-admin", "admin password 123")

	// Create everything the way the web UI will.
	for _, c := range []struct {
		path string
		obj  any
	}{
		{"/api/v1/clusters", v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: cluster, Labels: map[string]string{"mgmt": sfx}}}},
		{"/api/v1/rolepermissions", v1alpha1.RolePermission{
			ObjectMeta: metav1.ObjectMeta{Name: rp},
			Spec: v1alpha1.RolePermissionSpec{
				Clusters:   v1alpha1.ClusterSelection{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"mgmt": sfx}}},
				Namespaces: []string{"default"},
				Rules:      []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list"}}},
			},
		}},
		{"/api/v1/users", v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: alice}, Spec: v1alpha1.UserSpec{Email: alice + "@acme.com"}}},
		{"/api/v1/groups", v1alpha1.Group{
			ObjectMeta: metav1.ObjectMeta{Name: group},
			Spec:       v1alpha1.GroupSpec{Members: []string{alice}, RolePermissions: []string{rp}},
		}},
	} {
		if st := aw.call("POST", c.path, c.obj, nil); st != http.StatusCreated {
			t.Fatalf("POST %s: %d", c.path, st)
		}
	}
	if st := aw.call("PUT", "/api/v1/users/"+alice+"/password", apitypes.PasswordChange{Password: "alice password 123"}, nil); st != http.StatusNoContent {
		t.Fatalf("set password: %d", st)
	}

	// The controllers grant alice the RolePermission on the cluster.
	waitUntil(t, 20*time.Second, "access of "+alice, func() error {
		var list apitypes.ClusterAccessList
		if st := aw.call("GET", "/api/v1/clusters/"+cluster+"/access", nil, &list); st != http.StatusOK {
			return fmt.Errorf("status %d", st)
		}
		for _, a := range list.Items {
			if a.User == alice && a.RolePermission == rp && a.Source == "group:"+group {
				return nil
			}
		}
		return fmt.Errorf("access = %+v", list.Items)
	})

	// The preview agrees with the controller.
	var preview apitypes.RolePermissionPreview
	var stored v1alpha1.RolePermission
	if st := aw.call("GET", "/api/v1/rolepermissions/"+rp, nil, &stored); st != http.StatusOK {
		t.Fatalf("get rolepermission: %d", st)
	}
	if st := aw.call("POST", "/api/v1/rolepermissions/preview", stored, &preview); st != http.StatusOK ||
		len(preview.MatchedClusters) != 1 || preview.MatchedClusters[0] != cluster || len(preview.Grants) != 1 || preview.Grants[0].User != alice {
		t.Fatalf("preview: %d %+v", st, preview)
	}

	// The agent install info shows up once the controller made the token.
	var install apitypes.AgentInstall
	waitUntil(t, 15*time.Second, "agent token of "+cluster, func() error {
		if st := aw.call("GET", "/api/v1/clusters/"+cluster+"/agent", nil, &install); st != http.StatusOK {
			return fmt.Errorf("status %d", st)
		}
		return nil
	})
	_, tunnelPort, _ := net.SplitHostPort(s.tunnel)
	if install.Token == "" || !strings.Contains(install.CACert, "BEGIN CERTIFICATE") || !strings.HasSuffix(install.TunnelAddress, ":"+tunnelPort) {
		t.Fatalf("install = %+v", install)
	}

	// alice (no role, no MFA) signs in and sees only what she can reach.
	uw := s.web(t)
	uw.signIn(alice, "alice password 123")
	var clusters apitypes.ClusterList
	if st := uw.call("GET", "/api/v1/clusters", nil, &clusters); st != http.StatusOK {
		t.Fatalf("alice clusters: %d", st)
	}
	found := false
	for _, c := range clusters.Items {
		if !c.Accessible {
			t.Fatalf("alice sees an inaccessible cluster: %+v", c)
		}
		found = found || c.Name == cluster
	}
	if !found {
		t.Fatalf("alice does not see %s: %+v", cluster, clusters.Items)
	}
	if st := uw.call("GET", "/api/v1/users", nil, nil); st != http.StatusForbidden {
		t.Fatalf("alice listing users: %d", st)
	}

	// Every mutation reached the audit log.
	waitUntil(t, 15*time.Second, "audit of the mutations", func() error {
		var page apitypes.AuditPage
		if st := aw.call("GET", "/api/v1/audit?type=crd.create&user=mgmt-admin&limit=200", nil, &page); st != http.StatusOK {
			return fmt.Errorf("status %d", st)
		}
		want := map[string]bool{"clusters/" + cluster: false, "rolepermissions/" + rp: false, "users/" + alice: false, "groups/" + group: false}
		for _, e := range page.Items {
			if _, ok := want[e.Resource+"/"+e.Name]; ok {
				want[e.Resource+"/"+e.Name] = true
			}
		}
		for k, seen := range want {
			if !seen {
				return fmt.Errorf("no crd.create for %s", k)
			}
		}
		return nil
	})

	// Disabling alice ends her session at once.
	var u v1alpha1.User
	if st := aw.call("GET", "/api/v1/users/"+alice, nil, &u); st != http.StatusOK {
		t.Fatalf("get alice: %d", st)
	}
	u.Spec.Disabled = true
	if st := aw.call("PUT", "/api/v1/users/"+alice, u, nil); st != http.StatusOK {
		t.Fatalf("disable alice: %d", st)
	}
	if st := uw.call("GET", "/api/v1/me", nil, nil); st != http.StatusUnauthorized {
		t.Fatalf("alice's session after disable: %d, want 401", st)
	}
}
```

- [ ] **Step 3: Run it**

Run: `KUBEBUILDER_ASSETS=$(pwd)/bin/k8s/1.36.2-darwin-arm64 go test ./internal/integration/ -run 'TestManagementAPI|TestUserAccessThroughProxy' -v -count=1`
Expected: PASS nos dois (o teste da Fase 3 não liga `RequireAdminMFA` e segue igual). Se `TestManagementAPI` falhar na espera do acesso, confira que o `AccessReconciler` observa `Group` e `RolePermission` (Fase 1) e que o Cluster criado pela API recebeu o label `mgmt`.

Run de novo com `-count=2` para provar que o teste é repetível.

- [ ] **Step 4: Commit**

```bash
git add internal/integration/access_test.go internal/integration/management_test.go
git commit -m "test: cover MFA sign-in, CRUD, access, preview and audit queries end to end

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 12: README e verificação final

**Files:**
- Modify: `README.md`

- [ ] **Step 1: Document the management API and MFA**

Em `README.md`, logo antes de `Testes: make test ...` na seção "Acesso de usuários", acrescente:

````markdown
MFA: admins locais precisam de TOTP (`--require-mfa-for-admins`, padrão ligado). No próximo login
o k12r mostra a chave (e o link `otpauth://`) para cadastrar num app autenticador e pede o código.
Usuários sem papel de admin podem ativar o TOTP pela API (`POST /api/v1/me/mfa`). Um admin
reseta o TOTP de outro usuário com `DELETE /api/v1/users/<nome>/mfa`. Usuários OIDC usam o MFA do IdP.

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
````

Os nomes de arquivo do exemplo vêm de `cli.Paths` (`internal/cli/paths.go`); `$K12R_HOME` substitui `~/.k12r`. Sem `server-ca.crt` (certificado público), omita `--cacert`.

- [ ] **Step 2: Full verification**

Run: `make manifests generate && git status --short config/`
Expected: nenhuma mudança além das já commitadas na Task 6.

Run: `make lint-fix && make lint`
Expected: sem achados novos nos arquivos desta fase.

Run: `make test`
Expected: PASS em todos os pacotes (requer Docker).

Run: `KUBEBUILDER_ASSETS=$(pwd)/bin/k8s/1.36.2-darwin-arm64 go test ./internal/integration/ -count=1`
Expected: PASS.

Run: `grep '^go ' go.mod`
Expected: `go 1.26.0`.

- [ ] **Step 3: Commit**

```bash
git add README.md
git commit -m "docs: describe MFA and the management API

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

- [ ] **Step 4 (opcional, pedir ao usuário antes de criar recursos externos): verificação manual no kind**

Com o ambiente da Fase 3 (manager local apontando para o kind), confira:

1. Login da CLI como `admin` (`k12r login`): a página pede o cadastro do TOTP; com o código de um app autenticador o login termina e `k12r clusters` funciona.
2. Com a sessão do browser, `GET /api/v1/settings` mostra `requireAdminMFA: true` e o endereço do túnel.
3. `curl` com o certificado da CLI: criar um Group por `POST /api/v1/groups` e ver o evento em `GET /api/v1/audit?type=crd.create`.
