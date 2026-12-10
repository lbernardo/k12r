# k12r Fase 3 — Autenticação, CA, proxy kube, CLI e audit: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Um usuário faz `k12r login` (senha local ou OIDC), recebe um certificado client de curta duração, roda `k12r use <cluster>` e usa `kubectl` normalmente contra qualquer cluster conectado: o manager valida o certificado, confere as permissões efetivas, injeta `Impersonate-*` e manda a requisição pelo túnel até o agente, que a repassa ao apiserver local. Cada requisição e cada evento de autenticação vão para o audit log no PostgreSQL. É o produto funcional ponta a ponta via CLI.

**Architecture:** O manager ganha um servidor HTTPS (`:8443`, certificado emitido pela CA do k12r, `VerifyClientCertIfGiven`) que serve: páginas mínimas de login (`html/template`), a API REST `/api/v1` e o proxy `/k8s/<cluster>/...`. A identidade vem do certificado client (`CN=<user>`) ou do cookie de sessão (sessões no Postgres). Senhas locais ficam em bcrypt no Secret `user-<name>`; OIDC usa authorization code + PKCE. O login da CLI abre o browser em `/cli/login`, recebe um código de uso único num callback em `127.0.0.1` e troca código + CSR por um certificado (PKCE entre CLI e manager). O proxy é um `httputil.ReverseProxy` cujo transporte abre streams yamux no túnel da Fase 2; o agente ganha um segundo `ReverseProxy` para o apiserver local (`/kube/...`). O audit é assíncrono, em lotes (`CopyFrom`), fail-open por padrão.

**Tech Stack:** Go 1.26, `golang.org/x/crypto/bcrypt`, `github.com/coreos/go-oidc/v3`, `golang.org/x/oauth2`, `golang.org/x/term`, `github.com/go-jose/go-jose/v4` (IdP falso nos testes), `k8s.io/client-go/tools/clientcmd`, pgx v5, testcontainers-go, envtest.

**Spec:** `docs/superpowers/specs/2026-12-08-k12r-design.md` (seção 2 "Fluxo de uma requisição kubectl"; seção 4 "Autenticação web/API", "CA e certificados", "Proxy kube", "Audit log").

## Global Constraints

- Go: diretiva `go 1.26` no `go.mod` (o `go mod tidy` grava `go 1.26.0`). Depois de **cada** `go get`, rode `grep '^go ' go.mod`; se subir para 1.27+, fixe uma versão anterior da dependência que causou a mudança.
- Módulo `github.com/lbernardo/k12r`; API group `k12r.io/v1alpha1`; namespace da plataforma `k12r-system`.
- Subjects/impersonation: `k12r:<user>` e `k12r:<group>` (constante `rbac.SubjectPrefix`).
- Certificado de usuário: `CN=<user>`, `ExtKeyUsage=ClientAuth`, TTL padrão 8h.
- Senha: bcrypt (custo 12), 12 a 72 bytes; hash no Secret `user-<name>` (chave `password`, label `k12r.io/user`), **nunca** no spec do User.
- Cookie de sessão `k12r_session`: `HttpOnly`, `Secure` (quando a URL externa é https), `SameSite=Lax`. Mutações autenticadas por sessão exigem o header `X-CSRF-Token`.
- Erros da API REST: `{"code": "...", "message": "...", "details": {}}`. Erros do proxy para o kubectl: sempre `metav1.Status`.
- O proxy remove do cliente `Authorization`, `Cookie`, `X-CSRF-Token` e todo header `Impersonate-*` antes de injetar os seus.
- Audit: escrita assíncrona em lotes; fail-open por padrão (`--audit-fail-closed` faz o proxy responder 503 quando o audit não está saudável); retenção padrão 90 dias.
- Nenhum marcador `+kubebuilder:rbac` em `internal/agent`; o RBAC do agente fica em `config/agent/rbac.yaml`.
- Textos das páginas e mensagens de erro em inglês (o idioma da UI é decidido na Fase 4).
- Commits em inglês terminando com `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Decisões desta fase (complementam a spec)

1. **Primeiro admin e senhas sem UI:** no primeiro boot, se não houver nenhum User com papel `admin` nem o Secret `k12r-initial-admin`, o manager cria o User `admin` e grava uma senha aleatória nesse Secret (chaves `username`, `password`). Admins definem a senha de outros usuários com `k12r admin set-password <user>`; cada usuário troca a própria com `k12r passwd`. Ambos chamam `PUT /api/v1/users/{name}/password`.
2. **TOTP fica para a Fase 4**, junto com a tela "Meu perfil" (cadastro com QR code, verificação no login e "obrigatório para admin").
3. **Certificado de agente com rotação: adiado para depois do MVP.** O agente continua se autenticando com o token do Cluster sobre TLS validado pela CA (Fase 2).
4. **Login da CLI:** `k12r login` abre `/cli/login?port=&challenge=&state=`. Sem sessão, o manager manda para `/login` (ou SSO) e volta. Com sessão, gera um código de uso único (2 min) e redireciona para `http://127.0.0.1:<port>/callback`. A CLI troca `code + verifier + CSR` em `POST /api/v1/cli/exchange`. O par chave/CSR é gerado na CLI; a chave nunca sai da máquina.
5. **Proxy só por certificado nesta fase.** A spec permite sessão web no proxy (para o browser de recursos e o terminal); isso entra na Fase 6, junto com a checagem de Origin do WebSocket.
6. **OIDC:** o usuário é casado por e-mail. Contas `authProvider: local` não podem entrar por OIDC (evita que o IdP assuma uma conta local com o mesmo e-mail). Com `--oidc-auto-provision` (padrão), o primeiro login cria o User com nome derivado do e-mail (`alice@acme.com` → `alice-acme-com`). O claim de grupos vai para `User.status.idpGroups`, que o controller da Fase 1 já mapeia via `Group.spec.oidcGroups`.
7. **Configuração por flags/env** (`--oidc-issuer-url`, `K12R_OIDC_CLIENT_SECRET`, ...). O Helm da Fase 7 mapeia ConfigMap/Secret para essas flags.
8. **Exec/attach/port-forward:** upgrades (WebSocket e SPDY) atravessam os dois `ReverseProxy`. No agente, requisições com upgrade usam um transporte HTTP/1.1 dedicado (o HTTP/2 não suporta upgrade).
9. **Manifests do manager:** o Deployment ganha as portas 8443 (usuários) e 7443 (túnel) e um Service `k12r-server`; as métricas saem da 8443 e vão para a 8444 (Task 12). O Helm fica para a Fase 7, e a verificação manual roda o manager localmente, como na Fase 2.
10. **Limitação conhecida:** sair (`k12r logout`) apaga o certificado local, mas um certificado já emitido continua válido até expirar (8h). Desativar o User (`spec.disabled`) bloqueia o acesso imediatamente, porque o proxy revalida o User a cada requisição.

## Mapa de arquivos

| Arquivo | Responsabilidade |
|---|---|
| `internal/proxy/requestinfo.go` | extrai verbo/recurso/namespace/nome de um caminho da API kube |
| `internal/store/storetest/storetest.go` | Postgres descartável para testes (testcontainers) |
| `internal/store/janitor.go` | jobs periódicos de limpeza (retenção do audit, sessões expiradas) |
| `internal/audit/{event,writer,postgres}.go` | eventos, writer assíncrono, sink Postgres e job de retenção |
| `internal/pki/client.go` | assina CSR como certificado client |
| `internal/auth/{passwords,credentials,sessions}.go` | bcrypt, Secret `user-<name>`, sessões no Postgres |
| `internal/auth/authtest/sessions.go` | `SessionStore` em memória para testes |
| `internal/auth/{users,identity,bootstrap}.go` | carga/validação de User, autenticação de requisições, admin inicial |
| `internal/auth/oidc.go`, `internal/auth/oidctest/provider.go` | cliente OIDC e IdP falso para testes |
| `internal/apitypes/types.go` | tipos JSON da API, compartilhados com a CLI |
| `internal/api/*.go`, `internal/api/templates/*.html` | servidor HTTP: páginas, API REST, login da CLI, OIDC |
| `internal/proxy/proxy.go` | proxy `/k8s/<cluster>/...` |
| `internal/agent/kubeproxy.go` | repasse do agente ao apiserver local |
| `internal/tunnel/registry.go` | ganha `Transport(cluster)` |
| `internal/cli/*.go` | login, config local, kubeconfig, chamadas à API |
| `cmd/k12r/cli.go` | comandos `login`, `clusters`, `use`, `logout`, `passwd`, `admin set-password` |
| `internal/api/httpserver.go` | runnable HTTPS do manager |
| `internal/app/manager.go` | monta CA, túnel, fleet, controllers, audit, janitor, admin inicial e HTTPS (usado pelo comando e pelo teste de integração) |
| `cmd/k12r/manager.go`, `cmd/k12r/agent.go` | flags e chamada de `app.Setup`; agente com proxy kube |
| `config/agent/rbac.yaml`, `config/manager/*`, `config/default/*` | impersonate no agente; portas, Service e métricas em 8444 |
| `internal/integration/access_test.go` | teste ponta a ponta em processo |

---

### Task 1: `proxy.ParseRequestInfo` — verbo e alvo de uma requisição kube

**Files:**
- Create: `internal/proxy/requestinfo.go`
- Test: `internal/proxy/requestinfo_test.go`

**Interfaces:**
- Produces: `type RequestInfo struct { IsResourceRequest bool; Verb, APIGroup, APIVersion, Namespace, Resource, Subresource, Name string }` e `func ParseRequestInfo(method, path string, query url.Values) RequestInfo`, onde `path` é relativo à raiz do apiserver (ex.: `/api/v1/namespaces/a/pods`). Requisições que não são de recurso (`/version`, `/apis`, `/api/v1`) têm `IsResourceRequest=false` e `Verb` = método em minúsculas.

- [ ] **Step 1: Escrever o teste (falha)**

`internal/proxy/requestinfo_test.go`:

```go
package proxy_test

import (
	"net/url"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/lbernardo/k12r/internal/proxy"
)

func TestParseRequestInfo(t *testing.T) {
	type ri = proxy.RequestInfo
	tests := []struct {
		method, path, query string
		want                ri
	}{
		{"GET", "/api/v1/namespaces/team-a/pods", "", ri{IsResourceRequest: true, Verb: "list", APIVersion: "v1", Namespace: "team-a", Resource: "pods"}},
		{"GET", "/api/v1/namespaces/team-a/pods", "watch=true", ri{IsResourceRequest: true, Verb: "watch", APIVersion: "v1", Namespace: "team-a", Resource: "pods"}},
		{"GET", "/api/v1/namespaces/team-a/pods/web-0", "", ri{IsResourceRequest: true, Verb: "get", APIVersion: "v1", Namespace: "team-a", Resource: "pods", Name: "web-0"}},
		{"GET", "/api/v1/namespaces/team-a/pods/web-0/log", "follow=true", ri{IsResourceRequest: true, Verb: "get", APIVersion: "v1", Namespace: "team-a", Resource: "pods", Name: "web-0", Subresource: "log"}},
		{"POST", "/api/v1/namespaces/team-a/pods/web-0/exec", "command=sh", ri{IsResourceRequest: true, Verb: "create", APIVersion: "v1", Namespace: "team-a", Resource: "pods", Name: "web-0", Subresource: "exec"}},
		{"GET", "/apis/apps/v1/namespaces/team-a/deployments", "", ri{IsResourceRequest: true, Verb: "list", APIGroup: "apps", APIVersion: "v1", Namespace: "team-a", Resource: "deployments"}},
		{"DELETE", "/apis/apps/v1/namespaces/team-a/deployments", "", ri{IsResourceRequest: true, Verb: "deletecollection", APIGroup: "apps", APIVersion: "v1", Namespace: "team-a", Resource: "deployments"}},
		{"DELETE", "/apis/apps/v1/namespaces/team-a/deployments/web", "", ri{IsResourceRequest: true, Verb: "delete", APIGroup: "apps", APIVersion: "v1", Namespace: "team-a", Resource: "deployments", Name: "web"}},
		{"PATCH", "/apis/apps/v1/namespaces/team-a/deployments/web/scale", "", ri{IsResourceRequest: true, Verb: "patch", APIGroup: "apps", APIVersion: "v1", Namespace: "team-a", Resource: "deployments", Name: "web", Subresource: "scale"}},
		{"GET", "/api/v1/namespaces", "", ri{IsResourceRequest: true, Verb: "list", APIVersion: "v1", Resource: "namespaces"}},
		{"GET", "/api/v1/namespaces/team-a", "", ri{IsResourceRequest: true, Verb: "get", APIVersion: "v1", Namespace: "team-a", Resource: "namespaces", Name: "team-a"}},
		{"PUT", "/api/v1/nodes/n1", "", ri{IsResourceRequest: true, Verb: "update", APIVersion: "v1", Resource: "nodes", Name: "n1"}},
		{"POST", "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", "", ri{IsResourceRequest: true, Verb: "create", APIGroup: "authorization.k8s.io", APIVersion: "v1", Resource: "selfsubjectaccessreviews"}},
		{"GET", "/version", "", ri{Verb: "get"}},
		{"GET", "/apis", "", ri{Verb: "get"}},
		{"GET", "/api/v1", "", ri{Verb: "get"}},
		{"GET", "/apis/apps/v1", "", ri{Verb: "get"}},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path+"?"+tt.query, func(t *testing.T) {
			q, err := url.ParseQuery(tt.query)
			if err != nil {
				t.Fatal(err)
			}
			got := proxy.ParseRequestInfo(tt.method, tt.path, q)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Fatalf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
```

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/proxy/...` → FAIL (pacote inexistente).

- [ ] **Step 3: Implementar `internal/proxy/requestinfo.go`**

```go
// Package proxy implements the kube proxy: /k8s/<cluster>/... requests are
// authenticated, checked against the user's effective permissions, audited and
// forwarded through the cluster's tunnel with impersonation headers.
package proxy

import (
	"net/http"
	"net/url"
	"strings"
)

// RequestInfo describes a Kubernetes API request for auditing.
type RequestInfo struct {
	IsResourceRequest bool
	Verb              string
	APIGroup          string
	APIVersion        string
	Namespace         string
	Resource          string
	Subresource       string
	Name              string
}

// ParseRequestInfo extracts the Kubernetes verb and target from a path relative
// to the API server root, such as /api/v1/namespaces/a/pods/b/log.
func ParseRequestInfo(method, path string, query url.Values) RequestInfo {
	info := RequestInfo{Verb: strings.ToLower(method)}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	var rest []string
	switch {
	case len(parts) >= 3 && parts[0] == "api":
		info.APIVersion = parts[1]
		rest = parts[2:]
	case len(parts) >= 4 && parts[0] == "apis":
		info.APIGroup, info.APIVersion = parts[1], parts[2]
		rest = parts[3:]
	default:
		return info // discovery, /version, /healthz, ...
	}
	info.IsResourceRequest = true

	if rest[0] == "namespaces" && len(rest) > 1 {
		info.Namespace = rest[1]
		if len(rest) > 2 {
			rest = rest[2:]
		} else {
			rest = []string{"namespaces", rest[1]} // the Namespace object itself
		}
	}
	info.Resource = rest[0]
	if len(rest) > 1 {
		info.Name = rest[1]
	}
	if len(rest) > 2 {
		info.Subresource = strings.Join(rest[2:], "/")
	}

	switch method {
	case http.MethodGet, http.MethodHead:
		switch {
		case query.Get("watch") == "true" || query.Get("watch") == "1":
			info.Verb = "watch"
		case info.Name == "":
			info.Verb = "list"
		default:
			info.Verb = "get"
		}
	case http.MethodPost:
		info.Verb = "create"
	case http.MethodPut:
		info.Verb = "update"
	case http.MethodPatch:
		info.Verb = "patch"
	case http.MethodDelete:
		if info.Name == "" {
			info.Verb = "deletecollection"
		} else {
			info.Verb = "delete"
		}
	}
	return info
}
```

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/proxy/...` → PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/proxy
git commit -m "feat(proxy): parse kube request info for auditing

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 2: Audit log — writer assíncrono, Postgres e limpeza periódica

**Files:**
- Create: `internal/store/storetest/storetest.go`, `internal/store/janitor.go`, `internal/audit/event.go`, `internal/audit/writer.go`, `internal/audit/postgres.go`
- Test: `internal/store/janitor_test.go`, `internal/audit/writer_test.go`, `internal/audit/postgres_test.go`

**Interfaces:**
- Consumes: `store.Open`, tabela `audit_events` (Fase 1).
- Produces:
  - `storetest.Start(ctx) (*store.Store, func(), error)` — sobe `postgres:17-alpine`, aplica migrações; a função devolvida fecha o pool e remove o container.
  - `type store.Janitor struct { Interval time.Duration; Jobs map[string]func(context.Context) (int64, error); Log logr.Logger }` com `Start(ctx) error`, `RunOnce(ctx)`, `NeedLeaderElection() bool` (true).
  - `type audit.Event struct { Time time.Time; Type, Username string; Groups []string; Cluster, Verb, Resource, Subresource, Namespace, Name string; StatusCode int; Latency time.Duration; SourceIP, UserAgent, RequestID string; Details map[string]any }`.
  - Tipos de evento: `TypeKubeRequest="kube.request"`, `TypeKubeWatchOpen="kube.watch.open"`, `TypeKubeWatchClose="kube.watch.close"`, `TypeKubeSessionStart="kube.session.start"`, `TypeKubeSessionEnd="kube.session.end"`, `TypeLogin="auth.login"`, `TypeLoginFailed="auth.login_failed"`, `TypeLogout="auth.logout"`, `TypeCertificateIssued="auth.certificate_issued"`, `TypePasswordChanged="auth.password_changed"`.
  - `type audit.Recorder interface { Record(Event) }`; `func audit.SourceIP(r *http.Request) string`.
  - `type audit.Sink interface { Insert(ctx context.Context, events []Event) error }`; `type audit.PGSink struct { Pool *pgxpool.Pool }`.
  - `audit.NewWriter(sink Sink, o WriterOptions) *Writer` com `WriterOptions{BufferSize, BatchSize int; FlushInterval time.Duration; Now func() time.Time; Log logr.Logger}` (padrões 10000, 500, 1s); `(*Writer).Record(Event)` (não bloqueia; descarta e conta se o buffer estiver cheio), `Healthy() bool`, `Start(ctx) error`, `NeedLeaderElection() bool` (false).
  - `audit.PruneJob(pool *pgxpool.Pool, retention time.Duration, now func() time.Time) func(context.Context) (int64, error)`.
  - Métricas Prometheus: `k12r_audit_events_dropped_total`, `k12r_audit_write_failures_total`.

- [ ] **Step 1: Helper de Postgres para testes**

`internal/store/storetest/storetest.go`:

```go
// Package storetest starts a disposable PostgreSQL for tests. It needs Docker.
package storetest

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/lbernardo/k12r/internal/store"
)

// Start runs PostgreSQL 17 in a container and returns a migrated Store and a
// function that closes it and removes the container.
func Start(ctx context.Context) (*store.Store, func(), error) {
	pg, err := postgres.Run(ctx, "postgres:17-alpine",
		postgres.WithDatabase("k12r"),
		postgres.WithUsername("k12r"),
		postgres.WithPassword("k12r"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("start postgres: %w", err)
	}
	terminate := func() { _ = testcontainers.TerminateContainer(pg) }
	dsn, err := pg.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		terminate()
		return nil, nil, fmt.Errorf("connection string: %w", err)
	}
	s, err := store.Open(ctx, dsn)
	if err != nil {
		terminate()
		return nil, nil, err
	}
	return s, func() { s.Close(); terminate() }, nil
}
```

- [ ] **Step 2: Testes (falham)**

`internal/store/janitor_test.go`:

```go
package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lbernardo/k12r/internal/store"
)

func TestJanitorRunsEveryJobEvenWhenOneFails(t *testing.T) {
	var ran []string
	j := &store.Janitor{Jobs: map[string]func(context.Context) (int64, error){
		"a": func(context.Context) (int64, error) { ran = append(ran, "a"); return 0, errors.New("boom") },
		"b": func(context.Context) (int64, error) { ran = append(ran, "b"); return 3, nil },
	}}
	j.RunOnce(context.Background())
	if len(ran) != 2 || ran[0] != "a" || ran[1] != "b" {
		t.Fatalf("jobs ran = %v, want [a b] in name order", ran)
	}
	if !j.NeedLeaderElection() {
		t.Fatal("cleanup must run on the leader only")
	}
}
```

`internal/audit/writer_test.go`:

```go
package audit_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/audit"
)

type fakeSink struct {
	mu      sync.Mutex
	batches [][]audit.Event
	err     error
}

func (s *fakeSink) Insert(_ context.Context, events []audit.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.batches = append(s.batches, append([]audit.Event(nil), events...))
	return nil
}

func (s *fakeSink) setErr(err error) { s.mu.Lock(); s.err = err; s.mu.Unlock() }

func (s *fakeSink) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, b := range s.batches {
		n += len(b)
	}
	return n
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestWriterBatchesAndFlushesOnStop(t *testing.T) {
	sink := &fakeSink{}
	w := audit.NewWriter(sink, audit.WriterOptions{BatchSize: 2, FlushInterval: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Start(ctx); close(done) }()

	for range 3 {
		w.Record(audit.Event{Type: audit.TypeKubeRequest, Username: "alice"})
	}
	eventually(t, "first full batch", func() bool { return sink.total() == 2 })
	cancel()
	<-done
	if sink.total() != 3 {
		t.Fatalf("events persisted = %d, want 3 (the partial batch must be flushed on stop)", sink.total())
	}
	if sink.batches[0][0].Time.IsZero() {
		t.Fatal("Record must stamp events without a time")
	}
}

func TestWriterFlushesOnInterval(t *testing.T) {
	sink := &fakeSink{}
	w := audit.NewWriter(sink, audit.WriterOptions{BatchSize: 100, FlushInterval: 20 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = w.Start(ctx) }()
	w.Record(audit.Event{Type: audit.TypeLogin})
	eventually(t, "interval flush", func() bool { return sink.total() == 1 })
}

func TestWriterDropsWhenBufferIsFull(t *testing.T) {
	w := audit.NewWriter(&fakeSink{}, audit.WriterOptions{BufferSize: 1})
	w.Record(audit.Event{Type: audit.TypeLogin})
	w.Record(audit.Event{Type: audit.TypeLogin}) // dropped, must not block
	if w.Healthy() {
		t.Fatal("a full buffer must report unhealthy")
	}
}

func TestWriterHealthFollowsSinkErrors(t *testing.T) {
	sink := &fakeSink{err: errors.New("db down")}
	w := audit.NewWriter(sink, audit.WriterOptions{BatchSize: 1, FlushInterval: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = w.Start(ctx) }()

	w.Record(audit.Event{Type: audit.TypeLogin})
	eventually(t, "unhealthy", func() bool { return !w.Healthy() })
	sink.setErr(nil)
	w.Record(audit.Event{Type: audit.TypeLogin})
	eventually(t, "healthy again", func() bool { return w.Healthy() })
}
```

`internal/audit/postgres_test.go`:

```go
package audit_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/store"
	"github.com/lbernardo/k12r/internal/store/storetest"
)

var db *store.Store

func TestMain(m *testing.M) {
	s, stop, err := storetest.Start(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	db = s
	code := m.Run()
	stop()
	os.Exit(code)
}

func TestPGSinkInsertsAndPruneJobDeletesOldEvents(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	err := audit.PGSink{Pool: db.Pool}.Insert(ctx, []audit.Event{
		{Time: now.Add(-100 * 24 * time.Hour), Type: audit.TypeKubeRequest, Username: "old"},
		{
			Time: now, Type: audit.TypeKubeRequest, Username: "alice", Groups: []string{"devs"},
			Cluster: "dev", Verb: "list", Resource: "pods", Namespace: "team-a", StatusCode: 200,
			Latency: 42 * time.Millisecond, SourceIP: "10.0.0.1", RequestID: "r1",
			Details: map[string]any{"path": "/api/v1/namespaces/team-a/pods"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var groups []string
	var latency int32
	var path string
	err = db.Pool.QueryRow(ctx,
		`SELECT groups, latency_ms, details->>'path' FROM audit_events WHERE request_id = 'r1'`).
		Scan(&groups, &latency, &path)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0] != "devs" || latency != 42 || path != "/api/v1/namespaces/team-a/pods" {
		t.Fatalf("stored row: groups=%v latency=%d path=%q", groups, latency, path)
	}

	deleted, err := audit.PruneJob(db.Pool, 90*24*time.Hour, func() time.Time { return now })(ctx)
	if err != nil || deleted != 1 {
		t.Fatalf("PruneJob deleted %d (err %v), want 1", deleted, err)
	}
}
```

- [ ] **Step 3: Rodar e ver falhar**

Run: `go test ./internal/store/... ./internal/audit/...` → FAIL (`store.Janitor` e pacote `audit` inexistentes).

- [ ] **Step 4: Implementar `internal/store/janitor.go`**

```go
package store

import (
	"context"
	"slices"
	"time"

	"github.com/go-logr/logr"
)

// Janitor runs cleanup jobs (audit retention, expired sessions) periodically.
// It implements manager.Runnable and runs on the leader only.
type Janitor struct {
	Interval time.Duration // default 1h
	Jobs     map[string]func(ctx context.Context) (int64, error)
	Log      logr.Logger
}

func (j *Janitor) NeedLeaderElection() bool { return true }

func (j *Janitor) Start(ctx context.Context) error {
	interval := j.Interval
	if interval <= 0 {
		interval = time.Hour
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		j.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// RunOnce runs every job once, in name order; a failing job does not stop the others.
func (j *Janitor) RunOnce(ctx context.Context) {
	log := j.Log
	if log.GetSink() == nil {
		log = logr.Discard()
	}
	names := make([]string, 0, len(j.Jobs))
	for name := range j.Jobs {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		n, err := j.Jobs[name](ctx)
		if err != nil {
			log.Error(err, "Cleanup job failed", "job", name)
			continue
		}
		if n > 0 {
			log.Info("Cleanup job removed rows", "job", name, "rows", n)
		}
	}
}
```

- [ ] **Step 5: Implementar `internal/audit/event.go`**

```go
// Package audit records who did what, where and when: kube requests through the
// proxy and platform events such as logins and certificate issuance.
package audit

import (
	"net"
	"net/http"
	"time"
)

const (
	TypeKubeRequest       = "kube.request"
	TypeKubeWatchOpen     = "kube.watch.open"
	TypeKubeWatchClose    = "kube.watch.close"
	TypeKubeSessionStart  = "kube.session.start"
	TypeKubeSessionEnd    = "kube.session.end"
	TypeLogin             = "auth.login"
	TypeLoginFailed       = "auth.login_failed"
	TypeLogout            = "auth.logout"
	TypeCertificateIssued = "auth.certificate_issued"
	TypePasswordChanged   = "auth.password_changed"
)

// Event is one audit record (table audit_events).
type Event struct {
	Time        time.Time
	Type        string
	Username    string
	Groups      []string
	Cluster     string
	Verb        string
	Resource    string
	Subresource string
	Namespace   string
	Name        string
	StatusCode  int
	Latency     time.Duration
	SourceIP    string
	UserAgent   string
	RequestID   string
	Details     map[string]any
}

// Recorder accepts audit events.
type Recorder interface {
	Record(Event)
}

// SourceIP returns the client address of a request, without the port.
func SourceIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
```

- [ ] **Step 6: Implementar `internal/audit/writer.go`**

```go
package audit

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

var (
	droppedEvents = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "k12r_audit_events_dropped_total",
		Help: "Audit events dropped because the buffer was full.",
	})
	writeFailures = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "k12r_audit_write_failures_total",
		Help: "Failed attempts to persist a batch of audit events.",
	})
)

func init() {
	metrics.Registry.MustRegister(droppedEvents, writeFailures)
}

// Sink persists batches of events.
type Sink interface {
	Insert(ctx context.Context, events []Event) error
}

// WriterOptions tunes the Writer; zero values take the defaults.
type WriterOptions struct {
	BufferSize    int           // default 10000
	BatchSize     int           // default 500
	FlushInterval time.Duration // default 1s
	Now           func() time.Time
	Log           logr.Logger
}

// Writer buffers events in memory and persists them in batches. Recording never
// blocks the caller: when the buffer is full the event is dropped and counted
// (fail-open). A batch that fails to persist is retried on every flush
// interval. Healthy reports whether events are currently being persisted.
type Writer struct {
	sink    Sink
	opts    WriterOptions
	events  chan Event
	failing atomic.Bool
}

func NewWriter(sink Sink, o WriterOptions) *Writer {
	if o.BufferSize <= 0 {
		o.BufferSize = 10000
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 500
	}
	if o.FlushInterval <= 0 {
		o.FlushInterval = time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log.GetSink() == nil {
		o.Log = logr.Discard()
	}
	return &Writer{sink: sink, opts: o, events: make(chan Event, o.BufferSize)}
}

func (w *Writer) Record(e Event) {
	if e.Time.IsZero() {
		e.Time = w.opts.Now()
	}
	select {
	case w.events <- e:
	default:
		droppedEvents.Inc()
		w.opts.Log.Error(nil, "Dropped audit event because the buffer is full", "type", e.Type, "user", e.Username)
	}
}

// Healthy is false while the last write failed or the buffer is full.
func (w *Writer) Healthy() bool {
	return !w.failing.Load() && len(w.events) < cap(w.events)
}

func (w *Writer) NeedLeaderElection() bool { return false }

func (w *Writer) Start(ctx context.Context) error {
	t := time.NewTicker(w.opts.FlushInterval)
	defer t.Stop()
	batch := make([]Event, 0, w.opts.BatchSize)
	flush := func(fctx context.Context) {
		if len(batch) == 0 {
			return
		}
		if err := w.sink.Insert(fctx, batch); err != nil {
			w.failing.Store(true)
			writeFailures.Inc()
			w.opts.Log.Error(err, "Failed to write audit events; will retry", "count", len(batch))
			// Keep the batch for the next tick, bounded by the buffer size:
			// the oldest events are dropped first.
			if extra := len(batch) - w.opts.BufferSize; extra > 0 {
				droppedEvents.Add(float64(extra))
				batch = append(batch[:0], batch[extra:]...)
			}
			return
		}
		w.failing.Store(false)
		batch = batch[:0]
	}
	for {
		select {
		case e := <-w.events:
			batch = append(batch, e)
			// While failing, retries only happen on the ticker.
			if len(batch) >= w.opts.BatchSize && !w.failing.Load() {
				flush(ctx)
			}
		case <-t.C:
			flush(ctx)
		case <-ctx.Done():
			drainCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			for {
				select {
				case e := <-w.events:
					batch = append(batch, e)
					if len(batch) >= w.opts.BatchSize {
						flush(drainCtx)
					}
				default:
					flush(drainCtx)
					return nil
				}
			}
		}
	}
}
```

- [ ] **Step 7: Implementar `internal/audit/postgres.go`**

```go
package audit

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var columns = []string{
	"time", "type", "username", "groups", "cluster", "verb", "resource", "subresource",
	"namespace", "name", "status_code", "latency_ms", "source_ip", "user_agent", "request_id", "details",
}

// PGSink writes events to the audit_events table with COPY.
type PGSink struct {
	Pool *pgxpool.Pool
}

func (s PGSink) Insert(ctx context.Context, events []Event) error {
	rows := make([][]any, 0, len(events))
	for _, e := range events {
		groups := e.Groups
		if groups == nil {
			groups = []string{}
		}
		details := e.Details
		if details == nil {
			details = map[string]any{}
		}
		rows = append(rows, []any{
			e.Time, e.Type, e.Username, groups, e.Cluster, e.Verb, e.Resource, e.Subresource,
			e.Namespace, e.Name, int32(e.StatusCode), int32(e.Latency.Milliseconds()), //nolint:gosec // bounded values
			e.SourceIP, e.UserAgent, e.RequestID, details,
		})
	}
	if _, err := s.Pool.CopyFrom(ctx, pgx.Identifier{"audit_events"}, columns, pgx.CopyFromRows(rows)); err != nil {
		return fmt.Errorf("copy audit events: %w", err)
	}
	return nil
}

// PruneJob deletes events older than retention; meant for store.Janitor.
func PruneJob(pool *pgxpool.Pool, retention time.Duration, now func() time.Time) func(context.Context) (int64, error) {
	return func(ctx context.Context) (int64, error) {
		tag, err := pool.Exec(ctx, `DELETE FROM audit_events WHERE time < $1`, now().Add(-retention))
		if err != nil {
			return 0, fmt.Errorf("prune audit events: %w", err)
		}
		return tag.RowsAffected(), nil
	}
}
```

Se o `CopyFrom` recusar o `map[string]any` na coluna `jsonb`, troque `details` por `json.Marshal(details)` e passe a string resultante.

- [ ] **Step 8: Rodar e ver passar**

Run: `go test -race ./internal/store/... ./internal/audit/...` → PASS (precisa de Docker).

- [ ] **Step 9: Commit**

```bash
git add internal/store internal/audit go.mod go.sum
git commit -m "feat(audit): add async batched audit writer backed by postgres

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 3: `pki.IssueClientCert` — certificado client a partir de CSR

**Files:**
- Create: `internal/pki/client.go`
- Test: `internal/pki/client_test.go`

**Interfaces:**
- Consumes: `CA`, `randSerial`, `pemEncode` (Fase 2).
- Produces: `func (ca *CA) IssueClientCert(csrPEM []byte, username string, ttl time.Duration, now time.Time) (certPEM []byte, notAfter time.Time, err error)` — confere a assinatura do CSR, aceita só ECDSA P-256/P-384, RSA ≥ 2048 e Ed25519, **ignora o subject do CSR** e grava `CN=<username>`, `O=k12r`, `ExtKeyUsage=ClientAuth`.

- [ ] **Step 1: Escrever o teste (falha)**

`internal/pki/client_test.go`:

```go
package pki_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/pki"
)

func csrFor(t *testing.T, key crypto.Signer, cn string) []byte {
	t.Helper()
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: cn}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

func TestIssueClientCertUsesAuthenticatedUsername(t *testing.T) {
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	certPEM, notAfter, err := ca.IssueClientCert(csrFor(t, key, "mallory"), "alice", 8*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(certPEM)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if cert.Subject.CommonName != "alice" {
		t.Fatalf("CN = %q: the CSR subject must be ignored", cert.Subject.CommonName)
	}
	if !notAfter.Equal(now.Add(8*time.Hour)) || !cert.NotAfter.Equal(notAfter) {
		t.Fatalf("notAfter = %v, cert.NotAfter = %v", notAfter, cert.NotAfter)
	}
	_, err = cert.Verify(x509.VerifyOptions{
		Roots:       ca.CertPool(),
		CurrentTime: now.Add(time.Hour),
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	if err != nil {
		t.Fatalf("client cert does not verify for client auth: %v", err)
	}
}

func TestIssueClientCertRejectsBadInput(t *testing.T) {
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ca.IssueClientCert([]byte("junk"), "alice", time.Hour, now); err == nil {
		t.Fatal("expected error for invalid PEM")
	}
	weak, _ := rsa.GenerateKey(rand.Reader, 1024)
	if _, _, err := ca.IssueClientCert(csrFor(t, weak, "alice"), "alice", time.Hour, now); err == nil {
		t.Fatal("expected error for a 1024-bit RSA key")
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tampered := csrFor(t, key, "alice")
	block, _ := pem.Decode(tampered)
	block.Bytes[len(block.Bytes)-1] ^= 0xff
	if _, _, err := ca.IssueClientCert(pem.EncodeToMemory(block), "alice", time.Hour, now); err == nil {
		t.Fatal("expected error for a CSR with a broken signature")
	}
}
```

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/pki/...` → FAIL (`IssueClientCert` indefinido).

- [ ] **Step 3: Implementar `internal/pki/client.go`**

```go
package pki

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"time"
)

// IssueClientCert signs a CSR as a client certificate for username. The CSR's
// subject is ignored: the identity always comes from the authenticated caller.
func (ca *CA) IssueClientCert(csrPEM []byte, username string, ttl time.Duration, now time.Time) ([]byte, time.Time, error) {
	block, _ := pem.Decode(csrPEM)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		return nil, time.Time{}, errors.New("invalid CSR PEM")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("parse CSR: %w", err)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, time.Time{}, fmt.Errorf("invalid CSR signature: %w", err)
	}
	if err := checkPublicKey(csr.PublicKey); err != nil {
		return nil, time.Time{}, err
	}
	serial, err := randSerial()
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("generate serial: %w", err)
	}
	notAfter := now.Add(ttl).Truncate(time.Second)
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: username, Organization: []string{"k12r"}},
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, csr.PublicKey, ca.Key)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("create client certificate: %w", err)
	}
	return pemEncode("CERTIFICATE", der), notAfter, nil
}

func checkPublicKey(key any) error {
	switch k := key.(type) {
	case *ecdsa.PublicKey:
		if k.Curve != elliptic.P256() && k.Curve != elliptic.P384() {
			return errors.New("unsupported ECDSA curve: use P-256 or P-384")
		}
	case *rsa.PublicKey:
		if k.N.BitLen() < 2048 {
			return errors.New("RSA keys must have at least 2048 bits")
		}
	case ed25519.PublicKey:
	default:
		return fmt.Errorf("unsupported public key type %T", key)
	}
	return nil
}
```

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/pki/...` → PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/pki
git commit -m "feat(pki): issue short-lived client certificates from CSRs

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 4: `internal/auth` — senhas locais e sessões

**Files:**
- Create: `internal/auth/passwords.go`, `internal/auth/credentials.go`, `internal/auth/sessions.go`, `internal/auth/authtest/sessions.go`
- Test: `internal/auth/main_test.go`, `internal/auth/credentials_test.go`, `internal/auth/sessions_test.go`

**Interfaces:**
- Consumes: `storetest.Start` (Task 2); tabela `sessions` (Fase 1).
- Produces:
  - `const MinPasswordLength = 12`; `var ErrWeakPassword`; `func HashPassword(password string) ([]byte, error)`.
  - `const UserLabel = "k12r.io/user"`; `var ErrInvalidCredentials`; `func CredentialSecretName(username string) string` (`user-<name>`).
  - `type Credentials struct { Client client.Client; Namespace string }` com `SetPassword(ctx, user *v1alpha1.User, password string) error` (Secret com owner reference para o User) e `Verify(ctx, username, password string) error` (sempre roda bcrypt, mesmo sem Secret, para não vazar quais usuários existem).
  - `type Session struct { Username string; ExpiresAt time.Time }`; `var ErrSessionNotFound`.
  - `type SessionStore interface { Create(ctx, username, sourceIP, userAgent string) (token string, s Session, err error); Lookup(ctx, token string) (Session, error); Delete(ctx, token string) error }`.
  - `func NewToken() (string, error)` (32 bytes, base64url), `func CSRFToken(sessionToken string) string`.
  - `const DefaultSessionTTL = 12 * time.Hour`; `type PGSessions struct { Pool *pgxpool.Pool; TTL time.Duration; Now func() time.Time }` com os métodos de `SessionStore` e `DeleteExpired(ctx) (int64, error)`. O banco guarda só o SHA-256 do token.
  - `authtest.NewMemorySessions() *authtest.MemorySessions` (implementa `SessionStore`; campo `Now func() time.Time`; método `Count() int`).

- [ ] **Step 1: Dependência**

```bash
go get golang.org/x/crypto
grep '^go ' go.mod
```

Expected: `go 1.26.0`.

- [ ] **Step 2: Testes (falham)**

`internal/auth/main_test.go`:

```go
package auth_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/store"
	"github.com/lbernardo/k12r/internal/store/storetest"
)

const ns = "k12r-system"

var (
	db  *store.Store
	now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
)

func TestMain(m *testing.M) {
	s, stop, err := storetest.Start(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	db = s
	code := m.Run()
	stop()
	os.Exit(code)
}

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&v1alpha1.User{}).Build()
}
```

`internal/auth/credentials_test.go`:

```go
package auth_test

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
)

func TestCredentials(t *testing.T) {
	alice := &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", UID: "uid-alice"}, Spec: v1alpha1.UserSpec{Email: "alice@acme.com"}}
	c := newClient(t, alice)
	creds := &auth.Credentials{Client: c, Namespace: ns}
	ctx := context.Background()

	if err := creds.SetPassword(ctx, alice, "short"); !errors.Is(err, auth.ErrWeakPassword) {
		t.Fatalf("short password: got %v, want ErrWeakPassword", err)
	}
	if err := creds.Verify(ctx, "alice", "whatever-password"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("no secret yet: got %v", err)
	}
	if err := creds.SetPassword(ctx, alice, "correct horse battery"); err != nil {
		t.Fatal(err)
	}

	var s corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: "user-alice"}, &s); err != nil {
		t.Fatal(err)
	}
	if s.Labels[auth.UserLabel] != "alice" || len(s.OwnerReferences) != 1 || s.OwnerReferences[0].Name != "alice" {
		t.Fatalf("secret metadata: labels=%v owners=%v", s.Labels, s.OwnerReferences)
	}
	if string(s.Data["password"]) == "correct horse battery" {
		t.Fatal("password stored in clear text")
	}

	if err := creds.Verify(ctx, "alice", "correct horse battery"); err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
	if err := creds.Verify(ctx, "alice", "wrong horse battery"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("wrong password: got %v", err)
	}

	if err := creds.SetPassword(ctx, alice, "another long password"); err != nil {
		t.Fatal(err)
	}
	if err := creds.Verify(ctx, "alice", "another long password"); err != nil {
		t.Fatalf("updated password rejected: %v", err)
	}
}
```

`internal/auth/sessions_test.go`:

```go
package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/authtest"
)

func TestPGSessions(t *testing.T) {
	ctx := context.Background()
	clock := now
	s := &auth.PGSessions{Pool: db.Pool, TTL: time.Hour, Now: func() time.Time { return clock }}

	token, sess, err := s.Create(ctx, "alice", "10.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if sess.Username != "alice" || !sess.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("session = %+v", sess)
	}
	var stored string
	if err := db.Pool.QueryRow(ctx, `SELECT id FROM sessions WHERE username = 'alice'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == token {
		t.Fatal("the raw token must not be stored")
	}

	got, err := s.Lookup(ctx, token)
	if err != nil || got.Username != "alice" {
		t.Fatalf("Lookup = %+v, %v", got, err)
	}
	if _, err := s.Lookup(ctx, "unknown"); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("unknown token: %v", err)
	}

	clock = now.Add(2 * time.Hour)
	if _, err := s.Lookup(ctx, token); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("expired session must not be found: %v", err)
	}
	if n, err := s.DeleteExpired(ctx); err != nil || n != 1 {
		t.Fatalf("DeleteExpired = %d, %v", n, err)
	}

	clock = now
	token2, _, err := s.Create(ctx, "bob", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, token2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup(ctx, token2); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("deleted session still found: %v", err)
	}
}

func TestMemorySessionsMatchesContract(t *testing.T) {
	ctx := context.Background()
	m := authtest.NewMemorySessions()
	token, _, err := m.Create(ctx, "alice", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Lookup(ctx, token); err != nil || got.Username != "alice" {
		t.Fatalf("Lookup = %+v, %v", got, err)
	}
	_ = m.Delete(ctx, token)
	if _, err := m.Lookup(ctx, token); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("deleted: %v", err)
	}
}

func TestCSRFTokenIsBoundToSession(t *testing.T) {
	a, b := auth.CSRFToken("token-a"), auth.CSRFToken("token-b")
	if a == "" || a == b || a == auth.CSRFToken("token-b") || a != auth.CSRFToken("token-a") {
		t.Fatal("CSRF tokens must be deterministic per session and differ between sessions")
	}
}
```

- [ ] **Step 3: Rodar e ver falhar**

Run: `go test ./internal/auth/...` → FAIL (pacote inexistente).

- [ ] **Step 4: Implementar `internal/auth/passwords.go`**

```go
// Package auth authenticates people: local passwords, OIDC, browser sessions and
// client certificates, and resolves them to k12r Users.
package auth

import (
	"errors"

	"golang.org/x/crypto/bcrypt"
)

const (
	MinPasswordLength = 12
	maxPasswordLength = 72 // bcrypt limit
	bcryptCost        = 12
)

var ErrWeakPassword = errors.New("password must have between 12 and 72 bytes")

// HashPassword returns the bcrypt hash of a password that meets the length policy.
func HashPassword(password string) ([]byte, error) {
	if len(password) < MinPasswordLength || len(password) > maxPasswordLength {
		return nil, ErrWeakPassword
	}
	return bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
}
```

- [ ] **Step 5: Implementar `internal/auth/credentials.go`**

```go
package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"golang.org/x/crypto/bcrypt"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=k12r.io,resources=users,verbs=get;list;watch;create
// +kubebuilder:rbac:groups=k12r.io,resources=users/status,verbs=get;update;patch

const (
	UserLabel   = "k12r.io/user"
	passwordKey = "password"
)

var ErrInvalidCredentials = errors.New("invalid username or password")

// dummyHash keeps Verify's timing constant for users without a password.
var dummyHash = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte("k12r-dummy-password"), bcryptCost)
	return h
})

// CredentialSecretName is the Secret holding a local user's password hash.
func CredentialSecretName(username string) string { return "user-" + username }

// Credentials stores local passwords as bcrypt hashes in Secrets.
type Credentials struct {
	Client    client.Client
	Namespace string
}

// SetPassword hashes and stores a password; the Secret is owned by the User so
// it is garbage-collected with it.
func (c *Credentials) SetPassword(ctx context.Context, user *v1alpha1.User, password string) error {
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: CredentialSecretName(user.Name), Namespace: c.Namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, c.Client, s, func() error {
		if s.Labels == nil {
			s.Labels = map[string]string{}
		}
		s.Labels[UserLabel] = user.Name
		if s.Data == nil {
			s.Data = map[string][]byte{}
		}
		s.Data[passwordKey] = hash
		return controllerutil.SetOwnerReference(user, s, c.Client.Scheme())
	})
	if err != nil {
		return fmt.Errorf("store password of %s: %w", user.Name, err)
	}
	return nil
}

// Verify checks a password. It returns ErrInvalidCredentials when the user has
// no password or it does not match.
func (c *Credentials) Verify(ctx context.Context, username, password string) error {
	var s corev1.Secret
	err := c.Client.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: CredentialSecretName(username)}, &s)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("read credentials: %w", err)
	}
	hash := s.Data[passwordKey]
	found := err == nil && len(hash) > 0
	if !found {
		hash = dummyHash()
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil || !found {
		return ErrInvalidCredentials
	}
	return nil
}
```

- [ ] **Step 6: Implementar `internal/auth/sessions.go`**

```go
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const DefaultSessionTTL = 12 * time.Hour

var ErrSessionNotFound = errors.New("session not found or expired")

// Session is a browser login.
type Session struct {
	Username  string
	ExpiresAt time.Time
}

// SessionStore keeps browser sessions; tokens are opaque bearer secrets.
type SessionStore interface {
	Create(ctx context.Context, username, sourceIP, userAgent string) (token string, s Session, err error)
	Lookup(ctx context.Context, token string) (Session, error)
	Delete(ctx context.Context, token string) error
}

// NewToken returns 32 random bytes, base64url-encoded.
func NewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func sessionID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// CSRFToken derives the anti-CSRF token of a session.
func CSRFToken(sessionToken string) string {
	sum := sha256.Sum256([]byte("k12r-csrf:" + sessionToken))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// PGSessions stores sessions in PostgreSQL, keyed by the SHA-256 of the token.
type PGSessions struct {
	Pool *pgxpool.Pool
	TTL  time.Duration
	Now  func() time.Time
}

func (s *PGSessions) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *PGSessions) Create(ctx context.Context, username, sourceIP, userAgent string) (string, Session, error) {
	token, err := NewToken()
	if err != nil {
		return "", Session{}, err
	}
	ttl := s.TTL
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	now := s.now()
	sess := Session{Username: username, ExpiresAt: now.Add(ttl)}
	_, err = s.Pool.Exec(ctx,
		`INSERT INTO sessions (id, username, created_at, expires_at, last_seen_at, source_ip, user_agent)
		 VALUES ($1, $2, $3, $4, $3, $5, $6)`,
		sessionID(token), username, now, sess.ExpiresAt, sourceIP, userAgent)
	if err != nil {
		return "", Session{}, fmt.Errorf("create session: %w", err)
	}
	return token, sess, nil
}

func (s *PGSessions) Lookup(ctx context.Context, token string) (Session, error) {
	now := s.now()
	id := sessionID(token)
	var sess Session
	err := s.Pool.QueryRow(ctx,
		`SELECT username, expires_at FROM sessions WHERE id = $1 AND expires_at > $2`, id, now).
		Scan(&sess.Username, &sess.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrSessionNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("lookup session: %w", err)
	}
	_, _ = s.Pool.Exec(ctx, `UPDATE sessions SET last_seen_at = $2 WHERE id = $1`, id, now)
	return sess, nil
}

func (s *PGSessions) Delete(ctx context.Context, token string) error {
	if _, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, sessionID(token)); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteExpired removes expired sessions; meant for store.Janitor.
func (s *PGSessions) DeleteExpired(ctx context.Context) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= $1`, s.now())
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return tag.RowsAffected(), nil
}
```

- [ ] **Step 7: Implementar `internal/auth/authtest/sessions.go`**

```go
// Package authtest provides in-memory test doubles for package auth.
package authtest

import (
	"context"
	"sync"
	"time"

	"github.com/lbernardo/k12r/internal/auth"
)

// MemorySessions is an in-memory auth.SessionStore.
type MemorySessions struct {
	mu       sync.Mutex
	sessions map[string]auth.Session
	Now      func() time.Time
}

func NewMemorySessions() *MemorySessions {
	return &MemorySessions{sessions: map[string]auth.Session{}, Now: time.Now}
}

func (m *MemorySessions) Create(_ context.Context, username, _, _ string) (string, auth.Session, error) {
	token, err := auth.NewToken()
	if err != nil {
		return "", auth.Session{}, err
	}
	s := auth.Session{Username: username, ExpiresAt: m.Now().Add(auth.DefaultSessionTTL)}
	m.mu.Lock()
	m.sessions[token] = s
	m.mu.Unlock()
	return token, s, nil
}

func (m *MemorySessions) Lookup(_ context.Context, token string) (auth.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[token]
	if !ok || !m.Now().Before(s.ExpiresAt) {
		return auth.Session{}, auth.ErrSessionNotFound
	}
	return s, nil
}

func (m *MemorySessions) Delete(_ context.Context, token string) error {
	m.mu.Lock()
	delete(m.sessions, token)
	m.mu.Unlock()
	return nil
}

// Count is the number of stored sessions.
func (m *MemorySessions) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}
```

- [ ] **Step 8: Rodar e ver passar**

Run: `go test ./internal/auth/...` → PASS (precisa de Docker).

- [ ] **Step 9: Commit**

```bash
git add internal/auth go.mod go.sum
git commit -m "feat(auth): store local passwords in secrets and sessions in postgres

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 5: `internal/auth` — usuários, autenticação de requisições e admin inicial

**Files:**
- Create: `internal/auth/users.go`, `internal/auth/identity.go`, `internal/auth/bootstrap.go`
- Test: `internal/auth/users_test.go`, `internal/auth/identity_test.go`, `internal/auth/bootstrap_test.go`

**Interfaces:**
- Consumes: `Credentials`, `SessionStore`, `authtest.MemorySessions` (Task 4).
- Produces:
  - `var ErrUnauthenticated, ErrUserNotFound, ErrUserDisabled`.
  - `func LoadUser(ctx, r client.Reader, name string) (*v1alpha1.User, error)` — para um User desativado devolve o User **e** `ErrUserDisabled`.
  - `func ProviderOf(u *v1alpha1.User) v1alpha1.AuthProvider` (vazio = `local`), `func HasRole(u, role v1alpha1.PlatformRole) bool`.
  - `func HasClusterAccess(u *v1alpha1.User, cluster string, now time.Time) bool`, `func AccessibleClusters(u *v1alpha1.User, now time.Time) []string` (ordenado, sem repetição) — ambos leem `status.effectivePermissions` e ignoram entradas com `expiresAt` vencido.
  - `func FindUserByEmail(ctx, r client.Reader, email string) (*v1alpha1.User, error)` (nil, nil se não achar; compara sem diferenciar maiúsculas).
  - `func UserNameFromEmail(email string) string` (DNS-1123, até 63 caracteres).
  - `const SessionCookie = "k12r_session"`; `type Method string` com `MethodCertificate`, `MethodSession`; `type Identity struct { User *v1alpha1.User; Method Method; SessionToken string }`.
  - `type Authenticator struct { Reader client.Reader; Sessions SessionStore }` com `Authenticate(r *http.Request) (*Identity, error)` — primeiro o certificado client verificado (`r.TLS.VerifiedChains[0][0]`, CN = usuário), depois o cookie de sessão.
  - `const InitialAdminSecret = "k12r-initial-admin"`, `InitialAdminName = "admin"`; `func EnsureInitialAdmin(ctx, c client.Client, creds *Credentials, namespace string) (bool, error)`.

- [ ] **Step 1: Testes (falham)**

`internal/auth/users_test.go`:

```go
package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
)

func userWithPerms(perms ...v1alpha1.EffectivePermission) *v1alpha1.User {
	return &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: "alice"},
		Spec:       v1alpha1.UserSpec{Email: "Alice@Acme.com"},
		Status:     v1alpha1.UserStatus{EffectivePermissions: perms},
	}
}

func TestClusterAccess(t *testing.T) {
	past := metav1.NewTime(now.Add(-time.Minute))
	future := metav1.NewTime(now.Add(time.Hour))
	u := userWithPerms(
		v1alpha1.EffectivePermission{Cluster: "dev", RolePermission: "a", Source: "direct"},
		v1alpha1.EffectivePermission{Cluster: "dev", RolePermission: "b", Source: "group:devs"},
		v1alpha1.EffectivePermission{Cluster: "prod", RolePermission: "c", Source: "request:x", ExpiresAt: &future},
		v1alpha1.EffectivePermission{Cluster: "stage", RolePermission: "d", Source: "request:y", ExpiresAt: &past},
	)
	for cluster, want := range map[string]bool{"dev": true, "prod": true, "stage": false, "other": false} {
		if got := auth.HasClusterAccess(u, cluster, now); got != want {
			t.Errorf("HasClusterAccess(%s) = %v, want %v", cluster, got, want)
		}
	}
	if diff := cmp.Diff([]string{"dev", "prod"}, auth.AccessibleClusters(u, now)); diff != "" {
		t.Fatalf("AccessibleClusters (-want +got):\n%s", diff)
	}
}

func TestLoadUser(t *testing.T) {
	c := newClient(t,
		&v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "alice"}, Spec: v1alpha1.UserSpec{Email: "alice@acme.com"}},
		&v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "carol"}, Spec: v1alpha1.UserSpec{Email: "carol@acme.com", Disabled: true}},
	)
	ctx := context.Background()
	if u, err := auth.LoadUser(ctx, c, "alice"); err != nil || u.Name != "alice" {
		t.Fatalf("alice: %v %v", u, err)
	}
	if _, err := auth.LoadUser(ctx, c, "ghost"); !errors.Is(err, auth.ErrUserNotFound) {
		t.Fatalf("ghost: %v", err)
	}
	if _, err := auth.LoadUser(ctx, c, ""); !errors.Is(err, auth.ErrUserNotFound) {
		t.Fatalf("empty name: %v", err)
	}
	if u, err := auth.LoadUser(ctx, c, "carol"); !errors.Is(err, auth.ErrUserDisabled) || u == nil {
		t.Fatalf("carol: %v %v", u, err)
	}

	found, err := auth.FindUserByEmail(ctx, c, "ALICE@acme.com")
	if err != nil || found == nil || found.Name != "alice" {
		t.Fatalf("FindUserByEmail = %v, %v", found, err)
	}
	if none, err := auth.FindUserByEmail(ctx, c, "nobody@acme.com"); err != nil || none != nil {
		t.Fatalf("unknown email = %v, %v", none, err)
	}
}

func TestUserNameFromEmail(t *testing.T) {
	for in, want := range map[string]string{
		"alice@acme.com":         "alice-acme-com",
		"Bob.Smith+k8s@Acme.io":  "bob-smith-k8s-acme-io",
		"--weird__@@x--":         "weird-x",
		"@":                      "user",
	} {
		if got := auth.UserNameFromEmail(in); got != want {
			t.Errorf("UserNameFromEmail(%q) = %q, want %q", in, got, want)
		}
	}
	long := auth.UserNameFromEmail("a123456789a123456789a123456789a123456789a123456789a123456789a123456789@x.io")
	if len(long) > 63 || long[len(long)-1] == '-' {
		t.Errorf("long name %q is not a valid DNS label", long)
	}
}
```

`internal/auth/identity_test.go`:

```go
package auth_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/authtest"
)

func withClientCert(r *http.Request, cn string) *http.Request {
	r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{Subject: pkix.Name{CommonName: cn}}}}}
	return r
}

func TestAuthenticator(t *testing.T) {
	c := newClient(t,
		&v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "alice"}, Spec: v1alpha1.UserSpec{Email: "alice@acme.com"}},
		&v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "carol"}, Spec: v1alpha1.UserSpec{Email: "carol@acme.com", Disabled: true}},
	)
	sessions := authtest.NewMemorySessions()
	a := &auth.Authenticator{Reader: c, Sessions: sessions}

	id, err := a.Authenticate(withClientCert(httptest.NewRequest("GET", "/", nil), "alice"))
	if err != nil || id.User.Name != "alice" || id.Method != auth.MethodCertificate {
		t.Fatalf("certificate: %+v %v", id, err)
	}

	token, _, _ := sessions.Create(context.Background(), "alice", "", "")
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
	id, err = a.Authenticate(r)
	if err != nil || id.Method != auth.MethodSession || id.SessionToken != token {
		t.Fatalf("session: %+v %v", id, err)
	}

	if _, err := a.Authenticate(httptest.NewRequest("GET", "/", nil)); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("anonymous: %v", err)
	}
	r = httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: "forged"})
	if _, err := a.Authenticate(r); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("forged session: %v", err)
	}
	if _, err := a.Authenticate(withClientCert(httptest.NewRequest("GET", "/", nil), "carol")); !errors.Is(err, auth.ErrUserDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	if _, err := a.Authenticate(withClientCert(httptest.NewRequest("GET", "/", nil), "ghost")); !errors.Is(err, auth.ErrUserNotFound) {
		t.Fatalf("deleted user: %v", err)
	}
}
```

`internal/auth/bootstrap_test.go`:

```go
package auth_test

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
)

func TestEnsureInitialAdmin(t *testing.T) {
	c := newClient(t)
	creds := &auth.Credentials{Client: c, Namespace: ns}
	ctx := context.Background()

	created, err := auth.EnsureInitialAdmin(ctx, c, creds, ns)
	if err != nil || !created {
		t.Fatalf("first boot: created=%v err=%v", created, err)
	}
	var admin v1alpha1.User
	if err := c.Get(ctx, types.NamespacedName{Name: auth.InitialAdminName}, &admin); err != nil {
		t.Fatal(err)
	}
	if !auth.HasRole(&admin, v1alpha1.RoleAdmin) {
		t.Fatalf("admin roles = %v", admin.Spec.Roles)
	}
	var s corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: auth.InitialAdminSecret}, &s); err != nil {
		t.Fatal(err)
	}
	if err := creds.Verify(ctx, "admin", string(s.Data["password"])); err != nil {
		t.Fatalf("initial password does not verify: %v", err)
	}

	created, err = auth.EnsureInitialAdmin(ctx, c, creds, ns)
	if err != nil || created {
		t.Fatalf("second boot must be a no-op: created=%v err=%v", created, err)
	}
}

func TestEnsureInitialAdminSkipsWhenAnAdminExists(t *testing.T) {
	c := newClient(t, &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: "root"},
		Spec:       v1alpha1.UserSpec{Email: "root@acme.com", Roles: []v1alpha1.PlatformRole{v1alpha1.RoleAdmin}},
	})
	created, err := auth.EnsureInitialAdmin(context.Background(), c, &auth.Credentials{Client: c, Namespace: ns}, ns)
	if err != nil || created {
		t.Fatalf("created=%v err=%v", created, err)
	}
}
```

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/auth/...` → FAIL (funções indefinidas).

- [ ] **Step 3: Implementar `internal/auth/users.go`**

```go
package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

var (
	ErrUnauthenticated = errors.New("authentication required")
	ErrUserNotFound    = errors.New("user not found")
	ErrUserDisabled    = errors.New("user is disabled")
)

// LoadUser reads a User. A disabled user is returned together with ErrUserDisabled.
func LoadUser(ctx context.Context, r client.Reader, name string) (*v1alpha1.User, error) {
	if name == "" {
		return nil, ErrUserNotFound
	}
	var u v1alpha1.User
	if err := r.Get(ctx, types.NamespacedName{Name: name}, &u); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("get user %q: %w", name, err)
	}
	if u.Spec.Disabled {
		return &u, ErrUserDisabled
	}
	return &u, nil
}

// ProviderOf returns how the user authenticates (local when unset).
func ProviderOf(u *v1alpha1.User) v1alpha1.AuthProvider {
	if u.Spec.AuthProvider == "" {
		return v1alpha1.AuthProviderLocal
	}
	return u.Spec.AuthProvider
}

func HasRole(u *v1alpha1.User, role v1alpha1.PlatformRole) bool {
	return slices.Contains(u.Spec.Roles, role)
}

// HasClusterAccess reports whether the user holds an unexpired effective
// permission on the cluster.
func HasClusterAccess(u *v1alpha1.User, cluster string, now time.Time) bool {
	for _, p := range u.Status.EffectivePermissions {
		if p.Cluster == cluster && (p.ExpiresAt == nil || p.ExpiresAt.After(now)) {
			return true
		}
	}
	return false
}

// AccessibleClusters lists the clusters the user can reach, sorted.
func AccessibleClusters(u *v1alpha1.User, now time.Time) []string {
	var out []string
	for _, p := range u.Status.EffectivePermissions {
		if p.ExpiresAt == nil || p.ExpiresAt.After(now) {
			out = append(out, p.Cluster)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// FindUserByEmail returns the User with that e-mail, or nil when none matches.
func FindUserByEmail(ctx context.Context, r client.Reader, email string) (*v1alpha1.User, error) {
	var users v1alpha1.UserList
	if err := r.List(ctx, &users); err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	for i := range users.Items {
		if strings.EqualFold(users.Items[i].Spec.Email, email) {
			return &users.Items[i], nil
		}
	}
	return nil, nil
}

// UserNameFromEmail derives a valid object name from an e-mail address.
func UserNameFromEmail(email string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(email) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	name := b.String()
	if len(name) > 63 {
		name = name[:63]
	}
	name = strings.Trim(name, "-")
	if name == "" {
		return "user"
	}
	return name
}
```

- [ ] **Step 4: Implementar `internal/auth/identity.go`**

```go
package auth

import (
	"errors"
	"net/http"

	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

const SessionCookie = "k12r_session"

// Method is how a request was authenticated.
type Method string

const (
	MethodCertificate Method = "certificate"
	MethodSession     Method = "session"
)

// Identity is the authenticated caller of a request.
type Identity struct {
	User         *v1alpha1.User
	Method       Method
	SessionToken string // set for MethodSession
}

// Authenticator resolves a request to a User, from a verified k12r client
// certificate or from the session cookie.
type Authenticator struct {
	Reader   client.Reader
	Sessions SessionStore
}

func (a *Authenticator) Authenticate(r *http.Request) (*Identity, error) {
	ctx := r.Context()
	if r.TLS != nil && len(r.TLS.VerifiedChains) > 0 && len(r.TLS.VerifiedChains[0]) > 0 {
		u, err := LoadUser(ctx, a.Reader, r.TLS.VerifiedChains[0][0].Subject.CommonName)
		if err != nil {
			return nil, err
		}
		return &Identity{User: u, Method: MethodCertificate}, nil
	}
	c, err := r.Cookie(SessionCookie)
	if err != nil || c.Value == "" {
		return nil, ErrUnauthenticated
	}
	s, err := a.Sessions.Lookup(ctx, c.Value)
	if errors.Is(err, ErrSessionNotFound) {
		return nil, ErrUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	u, err := LoadUser(ctx, a.Reader, s.Username)
	if err != nil {
		return nil, err
	}
	return &Identity{User: u, Method: MethodSession, SessionToken: c.Value}, nil
}
```

- [ ] **Step 5: Implementar `internal/auth/bootstrap.go`**

```go
package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

const (
	InitialAdminSecret = "k12r-initial-admin"
	InitialAdminName   = "admin"
)

// EnsureInitialAdmin creates the "admin" User with a random password, stored in
// the k12r-initial-admin Secret, when no admin exists yet. It runs at most once:
// once the Secret exists (or any admin exists) it does nothing.
func EnsureInitialAdmin(ctx context.Context, c client.Client, creds *Credentials, namespace string) (bool, error) {
	err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: InitialAdminSecret}, &corev1.Secret{})
	if err == nil {
		return false, nil
	}
	if !apierrors.IsNotFound(err) {
		return false, fmt.Errorf("get initial admin secret: %w", err)
	}
	var users v1alpha1.UserList
	if err := c.List(ctx, &users); err != nil {
		return false, fmt.Errorf("list users: %w", err)
	}
	for i := range users.Items {
		if HasRole(&users.Items[i], v1alpha1.RoleAdmin) {
			return false, nil
		}
	}

	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return false, err
	}
	password := base64.RawURLEncoding.EncodeToString(raw) // 24 characters

	admin := &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: InitialAdminName},
		Spec: v1alpha1.UserSpec{
			Email:        "admin@k12r.local",
			DisplayName:  "Administrator",
			AuthProvider: v1alpha1.AuthProviderLocal,
			Roles:        []v1alpha1.PlatformRole{v1alpha1.RoleAdmin},
		},
	}
	if err := c.Create(ctx, admin); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return false, nil // a non-admin "admin" user exists: leave it alone
		}
		return false, fmt.Errorf("create initial admin: %w", err)
	}
	if err := creds.SetPassword(ctx, admin, password); err != nil {
		return false, err
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: InitialAdminSecret, Namespace: namespace},
		Data:       map[string][]byte{"username": []byte(InitialAdminName), "password": []byte(password)},
	}
	if err := c.Create(ctx, secret); err != nil {
		return false, fmt.Errorf("create initial admin secret: %w", err)
	}
	return true, nil
}
```

- [ ] **Step 6: Rodar e ver passar**

Run: `go test ./internal/auth/...` → PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/auth
git commit -m "feat(auth): authenticate requests and bootstrap the initial admin

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 6: `internal/api` — núcleo da API REST

**Files:**
- Create: `internal/apitypes/types.go`, `internal/api/server.go`, `internal/api/respond.go`, `internal/api/middleware.go`, `internal/api/cookies.go`, `internal/api/handlers.go`
- Test: `internal/api/helpers_test.go`, `internal/api/handlers_test.go`

**Interfaces:**
- Consumes: `auth.Authenticator`, `auth.Credentials`, `auth.SessionStore`, `auth.LoadUser`, `auth.HasRole`, `auth.HasClusterAccess`, `auth.AccessibleClusters`, `auth.ProviderOf`, `auth.CSRFToken`, `authtest.NewMemorySessions` (Tasks 4–5); `audit.Recorder`, `audit.SourceIP` (Task 2); `pki.CA` (Fase 2).
- Produces:
  - `apitypes`: `const CSRFHeader = "X-CSRF-Token"`; `Error{Code, Message string; Details map[string]any}`; `Me{Username, Email, DisplayName, AuthProvider, AuthMethod string; Roles, Groups, Clusters []string; CSRFToken string}`; `Cluster{Name, DisplayName, Phase, Server string}`; `ClusterList{Items []Cluster}`; `PasswordChange{Password, CurrentPassword string}`; `CertificateRequest{CSR string}`; `Certificate{Username, Certificate, ServerCA string; ExpiresAt time.Time; Server string}`; `CLIExchange{Code, Verifier, CSR string}`.
  - `api.Config{Client client.Client; Credentials *auth.Credentials; Sessions auth.SessionStore; CA *pki.CA; ServerCA []byte; ExternalURL *url.URL; CertTTL time.Duration; OIDC *auth.OIDC; Audit audit.Recorder; Proxy http.Handler; Now func() time.Time; Log logr.Logger}` — `OIDC` só é usado a partir da Task 8 (o tipo `auth.OIDC` é criado lá; nesta task o campo ainda **não** existe).
  - `api.New(cfg Config) (*Server, error)`; `*Server` implementa `http.Handler`.
  - Rotas: `GET /ca.crt`; `GET /api/v1/me`; `GET /api/v1/clusters`; `POST /api/v1/auth/logout`; `PUT /api/v1/users/{name}/password`; `/k8s/` → `cfg.Proxy` (quando não nulo).
  - Helpers internos usados pelas tasks seguintes: `s.authenticated(h)`, `s.record(r, typ, username, status, details)`, `writeJSON`, `writeError`, `readJSON`, `s.setSessionCookie`, `s.clearSessionCookie`, `s.secure()`.

- [ ] **Step 1: Tipos compartilhados `internal/apitypes/types.go`**

```go
// Package apitypes holds the JSON types of the k12r REST API, shared by the
// server and the CLI.
package apitypes

import "time"

// CSRFHeader must carry the session's CSRF token on mutating requests
// authenticated by a browser session.
const CSRFHeader = "X-CSRF-Token"

// Error is the body of every API error.
type Error struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details"`
}

// Me describes the caller.
type Me struct {
	Username     string   `json:"username"`
	Email        string   `json:"email"`
	DisplayName  string   `json:"displayName,omitempty"`
	AuthProvider string   `json:"authProvider"`
	AuthMethod   string   `json:"authMethod"`
	Roles        []string `json:"roles"`
	Groups       []string `json:"groups"`
	Clusters     []string `json:"clusters"`
	CSRFToken    string   `json:"csrfToken,omitempty"`
}

// Cluster is a cluster the caller can reach through the proxy.
type Cluster struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName,omitempty"`
	Phase       string `json:"phase"`
	Server      string `json:"server"`
}

type ClusterList struct {
	Items []Cluster `json:"items"`
}

// PasswordChange sets a local user's password. CurrentPassword is required
// when users change their own password.
type PasswordChange struct {
	Password        string `json:"password"`
	CurrentPassword string `json:"currentPassword,omitempty"`
}

// CertificateRequest asks for a client certificate for the caller.
type CertificateRequest struct {
	CSR string `json:"csr"`
}

// Certificate is an issued client certificate. ServerCA is the PEM bundle that
// verifies the manager's TLS certificate; empty when it is publicly trusted.
type Certificate struct {
	Username    string    `json:"username"`
	Certificate string    `json:"certificate"`
	ServerCA    string    `json:"serverCA,omitempty"`
	ExpiresAt   time.Time `json:"expiresAt"`
	Server      string    `json:"server"`
}

// CLIExchange trades a one-time CLI login code for a certificate.
type CLIExchange struct {
	Code     string `json:"code"`
	Verifier string `json:"verifier"`
	CSR      string `json:"csr"`
}
```

- [ ] **Step 2: Helpers de teste `internal/api/helpers_test.go`**

```go
package api_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/authtest"
	"github.com/lbernardo/k12r/internal/pki"
)

const ns = "k12r-system"

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

type recorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *recorder) Record(e audit.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

// last returns the most recent event of a type.
func (r *recorder) last(typ string) (audit.Event, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.events) - 1; i >= 0; i-- {
		if r.events[i].Type == typ {
			return r.events[i], true
		}
	}
	return audit.Event{}, false
}

type env struct {
	t        *testing.T
	server   *api.Server
	client   client.Client
	sessions *authtest.MemorySessions
	creds    *auth.Credentials
	audit    *recorder
	ca       *pki.CA
}

func user(name string, mutate ...func(*v1alpha1.User)) *v1alpha1.User {
	u := &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: name, UID: types.UID("uid-" + name)},
		Spec:       v1alpha1.UserSpec{Email: name + "@acme.com"},
	}
	for _, m := range mutate {
		m(u)
	}
	return u
}

func defaultObjects() []client.Object {
	return []client.Object{
		user("alice", func(u *v1alpha1.User) {
			u.Status.Groups = []string{"devs"}
			u.Status.EffectivePermissions = []v1alpha1.EffectivePermission{{Cluster: "dev", RolePermission: "dev-edit", Source: "group:devs"}}
		}),
		user("bob"),
		user("root", func(u *v1alpha1.User) { u.Spec.Roles = []v1alpha1.PlatformRole{v1alpha1.RoleAdmin} }),
		user("carol", func(u *v1alpha1.User) { u.Spec.Disabled = true }),
		user("dave", func(u *v1alpha1.User) { u.Spec.AuthProvider = v1alpha1.AuthProviderOIDC }),
		&v1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "dev"},
			Spec:       v1alpha1.ClusterSpec{DisplayName: "Dev"},
			Status:     v1alpha1.ClusterStatus{Phase: v1alpha1.ClusterPhaseConnected},
		},
		&v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "prod"}},
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func newEnv(t *testing.T, mutate ...func(*api.Config)) *env {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(defaultObjects()...).
		WithStatusSubresource(&v1alpha1.User{}, &v1alpha1.Cluster{}).Build()
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{
		t: t, client: c, sessions: authtest.NewMemorySessions(),
		creds: &auth.Credentials{Client: c, Namespace: ns}, audit: &recorder{}, ca: ca,
	}
	e.sessions.Now = func() time.Time { return now }
	cfg := api.Config{
		Client: c, Credentials: e.creds, Sessions: e.sessions, CA: ca, ServerCA: ca.CertPEM,
		ExternalURL: mustURL(t, "https://k12r.example.com"), Audit: e.audit,
		Now: func() time.Time { return now },
	}
	for _, m := range mutate {
		m(&cfg)
	}
	if e.server, err = api.New(cfg); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) setPassword(name, password string) {
	e.t.Helper()
	var u v1alpha1.User
	if err := e.client.Get(context.Background(), types.NamespacedName{Name: name}, &u); err != nil {
		e.t.Fatal(err)
	}
	if err := e.creds.SetPassword(context.Background(), &u, password); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) do(r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.server.ServeHTTP(rec, r)
	return rec
}

// asCert marks the request as carrying a verified k12r client certificate.
func asCert(r *http.Request, username string) *http.Request {
	r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{Subject: pkix.Name{CommonName: username}}}}}
	return r
}

// asSession logs the user in and attaches the session cookie and CSRF header.
func (e *env) asSession(r *http.Request, username string) *http.Request {
	e.t.Helper()
	token, _, err := e.sessions.Create(context.Background(), username, "", "")
	if err != nil {
		e.t.Fatal(err)
	}
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
	r.Header.Set(apitypes.CSRFHeader, auth.CSRFToken(token))
	return r
}

func jsonBody(t *testing.T, v any) io.Reader {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(raw)
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %T from %q: %v", v, rec.Body.String(), err)
	}
	return v
}
```

- [ ] **Step 3: Testes dos handlers (falham)**

`internal/api/handlers_test.go`:

```go
package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

func TestMe(t *testing.T) {
	e := newEnv(t)

	rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/me", nil), "alice"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	me := decode[apitypes.Me](t, rec)
	want := apitypes.Me{
		Username: "alice", Email: "alice@acme.com", AuthProvider: "local", AuthMethod: "certificate",
		Roles: []string{}, Groups: []string{"devs"}, Clusters: []string{"dev"},
	}
	if diff := cmp.Diff(want, me); diff != "" {
		t.Fatalf("me (-want +got):\n%s", diff)
	}

	rec = e.do(e.asSession(httptest.NewRequest("GET", "/api/v1/me", nil), "alice"))
	if me := decode[apitypes.Me](t, rec); me.AuthMethod != "session" || me.CSRFToken == "" {
		t.Fatalf("session me = %+v", me)
	}
}

func TestAuthenticationErrors(t *testing.T) {
	e := newEnv(t)
	rec := e.do(httptest.NewRequest("GET", "/api/v1/me", nil))
	if rec.Code != http.StatusUnauthorized || decode[apitypes.Error](t, rec).Code != "unauthenticated" {
		t.Fatalf("anonymous: %d %s", rec.Code, rec.Body)
	}
	rec = e.do(asCert(httptest.NewRequest("GET", "/api/v1/me", nil), "carol"))
	if rec.Code != http.StatusForbidden || decode[apitypes.Error](t, rec).Code != "user_disabled" {
		t.Fatalf("disabled: %d %s", rec.Code, rec.Body)
	}
}

func TestClusters(t *testing.T) {
	e := newEnv(t)
	got := decode[apitypes.ClusterList](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters", nil), "alice")))
	want := apitypes.ClusterList{Items: []apitypes.Cluster{{Name: "dev", DisplayName: "Dev", Phase: "Connected", Server: "https://k12r.example.com/k8s/dev"}}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("clusters (-want +got):\n%s", diff)
	}
	if got := decode[apitypes.ClusterList](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters", nil), "bob"))); len(got.Items) != 0 {
		t.Fatalf("bob sees %v", got.Items)
	}
}

func TestPasswordChange(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", "old password 123")
	put := func(target string, body apitypes.PasswordChange) *http.Request {
		return httptest.NewRequest("PUT", "/api/v1/users/"+target+"/password", jsonBody(t, body))
	}

	r := e.asSession(put("alice", apitypes.PasswordChange{Password: "new password 456", CurrentPassword: "old password 123"}), "alice")
	r.Header.Del(apitypes.CSRFHeader)
	if rec := e.do(r); rec.Code != http.StatusForbidden || decode[apitypes.Error](t, rec).Code != "csrf" {
		t.Fatalf("missing CSRF: %d %s", rec.Code, rec.Body)
	}

	if rec := e.do(e.asSession(put("alice", apitypes.PasswordChange{Password: "new password 456", CurrentPassword: "wrong"}), "alice")); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong current password: %d", rec.Code)
	}
	if rec := e.do(e.asSession(put("alice", apitypes.PasswordChange{Password: "new password 456", CurrentPassword: "old password 123"}), "alice")); rec.Code != http.StatusNoContent {
		t.Fatalf("self change: %d %s", rec.Code, rec.Body)
	}
	if err := e.creds.Verify(context.Background(), "alice", "new password 456"); err != nil {
		t.Fatalf("new password not stored: %v", err)
	}

	if rec := e.do(asCert(put("alice", apitypes.PasswordChange{Password: "bob was here 789"}), "bob")); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin changing someone else: %d", rec.Code)
	}
	if rec := e.do(asCert(put("alice", apitypes.PasswordChange{Password: "set by admin 000"}), "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("admin reset: %d %s", rec.Code, rec.Body)
	}
	if ev, ok := e.audit.last(audit.TypePasswordChanged); !ok || ev.Username != "root" || ev.Details["target"] != "alice" {
		t.Fatalf("audit event = %+v", ev)
	}
	if rec := e.do(asCert(put("dave", apitypes.PasswordChange{Password: "oidc users have none"}), "root")); rec.Code != http.StatusBadRequest {
		t.Fatalf("oidc user: %d", rec.Code)
	}
	if rec := e.do(asCert(put("alice", apitypes.PasswordChange{Password: "short"}), "root")); rec.Code != http.StatusBadRequest || decode[apitypes.Error](t, rec).Code != "weak_password" {
		t.Fatalf("weak password: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(asCert(put("ghost", apitypes.PasswordChange{Password: "nobody home 1234"}), "root")); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown user: %d", rec.Code)
	}
}

func TestLogoutEndsSession(t *testing.T) {
	e := newEnv(t)
	rec := e.do(e.asSession(httptest.NewRequest("POST", "/api/v1/auth/logout", nil), "alice"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d", rec.Code)
	}
	if e.sessions.Count() != 0 {
		t.Fatal("session not deleted")
	}
	if c := rec.Result().Cookies(); len(c) != 1 || c[0].Name != auth.SessionCookie || c[0].MaxAge >= 0 {
		t.Fatalf("cookie not cleared: %+v", c)
	}
	if _, ok := e.audit.last(audit.TypeLogout); !ok {
		t.Fatal("logout not audited")
	}
}

func TestCACertificate(t *testing.T) {
	e := newEnv(t)
	rec := e.do(httptest.NewRequest("GET", "/ca.crt", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != string(e.ca.CertPEM) {
		t.Fatalf("GET /ca.crt: %d", rec.Code)
	}
}
```

- [ ] **Step 4: Rodar e ver falhar**

Run: `go test ./internal/api/...` → FAIL (pacote inexistente).

- [ ] **Step 5: Implementar `internal/api/server.go`**

```go
// Package api serves the k12r HTTP endpoints: login pages, the REST API under
// /api/v1 and, mounted from package proxy, the kube proxy under /k8s/.
package api

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/go-logr/logr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/pki"
)

// Config wires the HTTP server.
type Config struct {
	Client      client.Client
	Credentials *auth.Credentials
	Sessions    auth.SessionStore
	CA          *pki.CA
	// ServerCA verifies the manager's TLS certificate; it goes into kubeconfigs.
	// Empty when the server certificate is publicly trusted.
	ServerCA    []byte
	ExternalURL *url.URL
	CertTTL     time.Duration // default 8h
	Audit       audit.Recorder
	Proxy       http.Handler // mounted on /k8s/
	Now         func() time.Time
	Log         logr.Logger
}

// Server is the manager's HTTP handler.
type Server struct {
	cfg  Config
	auth *auth.Authenticator
	mux  *http.ServeMux
}

func New(cfg Config) (*Server, error) {
	if cfg.Client == nil || cfg.Credentials == nil || cfg.Sessions == nil || cfg.CA == nil || cfg.ExternalURL == nil || cfg.Audit == nil {
		return nil, errors.New("api: Client, Credentials, Sessions, CA, ExternalURL and Audit are required")
	}
	if cfg.CertTTL <= 0 {
		cfg.CertTTL = 8 * time.Hour
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log.GetSink() == nil {
		cfg.Log = logr.Discard()
	}
	s := &Server{
		cfg:  cfg,
		auth: &auth.Authenticator{Reader: cfg.Client, Sessions: cfg.Sessions},
		mux:  http.NewServeMux(),
	}
	s.routes()
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /ca.crt", s.handleCA)
	s.mux.HandleFunc("GET /api/v1/me", s.authenticated(s.handleMe))
	s.mux.HandleFunc("GET /api/v1/clusters", s.authenticated(s.handleClusters))
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.authenticated(s.handleLogout))
	s.mux.HandleFunc("PUT /api/v1/users/{name}/password", s.authenticated(s.handlePassword))
	if s.cfg.Proxy != nil {
		s.mux.Handle("/k8s/", s.cfg.Proxy)
	}
}
```

- [ ] **Step 6: Implementar `internal/api/respond.go`**

```go
package api

import (
	"encoding/json"
	"net/http"

	"github.com/lbernardo/k12r/internal/apitypes"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, apitypes.Error{Code: code, Message: message, Details: map[string]any{}})
}

// readJSON decodes a request body (max 1 MiB, unknown fields rejected); on
// failure it writes the error response and returns false.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body: "+err.Error())
		return false
	}
	return true
}
```

- [ ] **Step 7: Implementar `internal/api/middleware.go`**

```go
package api

import (
	"crypto/subtle"
	"errors"
	"net/http"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

type identityHandler func(http.ResponseWriter, *http.Request, *auth.Identity)

// authenticated requires a certificate or a session; mutating requests made
// with a session must carry the CSRF header.
func (s *Server) authenticated(h identityHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := s.auth.Authenticate(r)
		switch {
		case err == nil:
		case errors.Is(err, auth.ErrUserDisabled):
			writeError(w, http.StatusForbidden, "user_disabled", "the user is disabled")
			return
		case errors.Is(err, auth.ErrUnauthenticated), errors.Is(err, auth.ErrUserNotFound):
			writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
			return
		default:
			s.cfg.Log.Error(err, "Failed to authenticate request")
			writeError(w, http.StatusInternalServerError, "internal", "authentication failed")
			return
		}
		if id.Method == auth.MethodSession && !safeMethod(r.Method) &&
			subtle.ConstantTimeCompare([]byte(r.Header.Get(apitypes.CSRFHeader)), []byte(auth.CSRFToken(id.SessionToken))) != 1 {
			writeError(w, http.StatusForbidden, "csrf", "missing or invalid CSRF token")
			return
		}
		h(w, r, id)
	}
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// record writes a platform audit event.
func (s *Server) record(r *http.Request, typ, username string, status int, details map[string]any) {
	s.cfg.Audit.Record(audit.Event{
		Time: s.cfg.Now(), Type: typ, Username: username, StatusCode: status,
		SourceIP: audit.SourceIP(r), UserAgent: r.UserAgent(), Details: details,
	})
}
```

- [ ] **Step 8: Implementar `internal/api/cookies.go`**

```go
package api

import (
	"net/http"
	"time"

	"github.com/lbernardo/k12r/internal/auth"
)

func (s *Server) secure() bool { return s.cfg.ExternalURL.Scheme == "https" }

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: auth.SessionCookie, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: s.secure(), SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: auth.SessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.secure(), SameSite: http.SameSiteLaxMode,
	})
}
```

- [ ] **Step 9: Implementar `internal/api/handlers.go`**

```go
package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (s *Server) handleCA(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/x-pem-file")
	_, _ = w.Write(s.cfg.CA.CertPEM)
}

func (s *Server) handleMe(w http.ResponseWriter, _ *http.Request, id *auth.Identity) {
	u := id.User
	roles := make([]string, 0, len(u.Spec.Roles))
	for _, role := range u.Spec.Roles {
		roles = append(roles, string(role))
	}
	me := apitypes.Me{
		Username: u.Name, Email: u.Spec.Email, DisplayName: u.Spec.DisplayName,
		AuthProvider: string(auth.ProviderOf(u)), AuthMethod: string(id.Method),
		Roles: roles, Groups: orEmpty(u.Status.Groups),
		Clusters: orEmpty(auth.AccessibleClusters(u, s.cfg.Now())),
	}
	if id.Method == auth.MethodSession {
		me.CSRFToken = auth.CSRFToken(id.SessionToken)
	}
	writeJSON(w, http.StatusOK, me)
}

func (s *Server) handleClusters(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	var list v1alpha1.ClusterList
	if err := s.cfg.Client.List(r.Context(), &list); err != nil {
		s.cfg.Log.Error(err, "Failed to list Clusters")
		writeError(w, http.StatusInternalServerError, "internal", "could not list clusters")
		return
	}
	now := s.cfg.Now()
	out := apitypes.ClusterList{Items: []apitypes.Cluster{}}
	for _, c := range list.Items {
		if !auth.HasClusterAccess(id.User, c.Name, now) {
			continue
		}
		out.Items = append(out.Items, apitypes.Cluster{
			Name: c.Name, DisplayName: c.Spec.DisplayName, Phase: string(c.Status.Phase),
			Server: s.cfg.ExternalURL.JoinPath("k8s", c.Name).String(),
		})
	}
	slices.SortFunc(out.Items, func(a, b apitypes.Cluster) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if id.Method == auth.MethodSession {
		if err := s.cfg.Sessions.Delete(r.Context(), id.SessionToken); err != nil {
			s.cfg.Log.Error(err, "Failed to delete session", "user", id.User.Name)
		}
		s.clearSessionCookie(w)
	}
	s.record(r, audit.TypeLogout, id.User.Name, http.StatusNoContent, map[string]any{"method": string(id.Method)})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	name := r.PathValue("name")
	self := id.User.Name == name
	if !self && !auth.HasRole(id.User, v1alpha1.RoleAdmin) {
		writeError(w, http.StatusForbidden, "forbidden", "only admins can set another user's password")
		return
	}
	var body apitypes.PasswordChange
	if !readJSON(w, r, &body) {
		return
	}
	target, err := auth.LoadUser(r.Context(), s.cfg.Client, name)
	switch {
	case errors.Is(err, auth.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "not_found", "user not found")
		return
	case err != nil && !errors.Is(err, auth.ErrUserDisabled):
		s.cfg.Log.Error(err, "Failed to load User", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not load user")
		return
	}
	if auth.ProviderOf(target) != v1alpha1.AuthProviderLocal {
		writeError(w, http.StatusBadRequest, "not_local_user", "the user signs in with OIDC and has no local password")
		return
	}
	if self {
		if err := s.cfg.Credentials.Verify(r.Context(), name, body.CurrentPassword); err != nil {
			writeError(w, http.StatusForbidden, "invalid_credentials", "the current password is incorrect")
			return
		}
	}
	if err := s.cfg.Credentials.SetPassword(r.Context(), target, body.Password); err != nil {
		if errors.Is(err, auth.ErrWeakPassword) {
			writeError(w, http.StatusBadRequest, "weak_password", err.Error())
			return
		}
		s.cfg.Log.Error(err, "Failed to store password", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not store the password")
		return
	}
	s.record(r, audit.TypePasswordChanged, id.User.Name, http.StatusNoContent, map[string]any{"target": name})
	w.WriteHeader(http.StatusNoContent)
}
```

- [ ] **Step 10: Rodar e ver passar**

Run: `go test ./internal/api/...` → PASS.

- [ ] **Step 11: Commit**

```bash
git add internal/apitypes internal/api
git commit -m "feat(api): add authenticated REST core with CSRF protection

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 7: Login local por páginas HTML

**Files:**
- Create: `internal/api/templates/style.html`, `internal/api/templates/login.html`, `internal/api/templates/home.html`, `internal/api/pages.go`
- Modify: `internal/api/server.go` (rotas)
- Test: `internal/api/pages_test.go`

**Interfaces:**
- Consumes: `auth.LoadUser`, `auth.ProviderOf`, `Credentials.Verify`, `SessionStore.Create/Lookup/Delete`, `auth.CSRFToken` (Tasks 4–5); helpers da Task 6.
- Produces:
  - Rotas: `GET /{$}` (página inicial; sem sessão → `303 /login`), `GET /login`, `POST /login` (form `username`, `password`, `next`), `POST /logout` (form com `csrf`).
  - `func safeNext(next string) string` — aceita só caminhos relativos (`/...`, não `//` nem `/\`); senão `/`.
  - `func (s *Server) startSession(w, r, user *v1alpha1.User, method string, idpGroups []string) error` — cria a sessão, grava o cookie, atualiza `status.lastLogin` (e `status.idpGroups` quando `idpGroups != nil`) e audita `auth.login`. Usado também pelo OIDC (Task 8).
  - `func (s *Server) renderLogin(w, status int, next, msg string)` e `func (s *Server) oidcEnabled() bool` (nesta task devolve `false`; a Task 8 troca por `s.cfg.OIDC != nil`).
  - `POST /login` recusa `Origin` diferente da URL externa (403) e nunca revela se o usuário existe: usuário inexistente, desativado, OIDC ou senha errada dão a mesma resposta 401.

- [ ] **Step 1: Teste (falha)**

`internal/api/pages_test.go`:

```go
package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

func loginForm(username, password, next string) *http.Request {
	form := url.Values{"username": {username}, "password": {password}, "next": {next}}
	r := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

func TestLoginPage(t *testing.T) {
	e := newEnv(t)
	rec := e.do(httptest.NewRequest("GET", "/login?next=/cli/login%3Fport%3D9999", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `name="password"`) || !strings.Contains(body, `value="/cli/login?port=9999"`) {
		t.Fatalf("login page: %d\n%s", rec.Code, body)
	}
	if strings.Contains(body, "/auth/oidc/start") {
		t.Fatal("SSO link shown without OIDC configured")
	}
}

func TestLocalLogin(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", "correct horse battery")

	rec := e.do(loginForm("alice", "wrong horse battery", "/"))
	if rec.Code != http.StatusUnauthorized || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("wrong password: %d cookies=%v", rec.Code, rec.Result().Cookies())
	}
	if ev, ok := e.audit.last(audit.TypeLoginFailed); !ok || ev.Username != "alice" {
		t.Fatalf("failed login not audited: %+v", ev)
	}

	rec = e.do(loginForm("alice", "correct horse battery", "/cli/login?port=9999"))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/cli/login?port=9999" {
		t.Fatalf("login: %d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != auth.SessionCookie || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("session cookie = %+v", cookies)
	}
	if e.sessions.Count() != 1 {
		t.Fatalf("sessions = %d", e.sessions.Count())
	}
	if _, ok := e.audit.last(audit.TypeLogin); !ok {
		t.Fatal("login not audited")
	}
	var alice v1alpha1.User
	_ = e.client.Get(context.Background(), types.NamespacedName{Name: "alice"}, &alice)
	if alice.Status.LastLogin == nil || !alice.Status.LastLogin.Time.Equal(now) {
		t.Fatalf("lastLogin = %v", alice.Status.LastLogin)
	}
	if alice.Status.Groups == nil {
		t.Fatal("the status patch must not wipe computed fields")
	}
}

func TestLoginRefusals(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", "correct horse battery")
	e.setPassword("carol", "correct horse battery")

	if rec := e.do(loginForm("alice", "correct horse battery", "//evil.example/x")); rec.Header().Get("Location") != "/" {
		t.Fatalf("open redirect: Location=%q", rec.Header().Get("Location"))
	}
	for _, name := range []string{"carol", "dave", "ghost"} {
		if rec := e.do(loginForm(name, "correct horse battery", "/")); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, rec.Code)
		}
	}
	r := loginForm("alice", "correct horse battery", "/")
	r.Header.Set("Origin", "https://evil.example")
	if rec := e.do(r); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin login: %d", rec.Code)
	}
}

func TestHomeAndLogoutForm(t *testing.T) {
	e := newEnv(t)
	if rec := e.do(httptest.NewRequest("GET", "/", nil)); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("anonymous home: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	token, _, _ := e.sessions.Create(context.Background(), "alice", "", "")
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
	rec := e.do(r)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "alice") || !strings.Contains(rec.Body.String(), auth.CSRFToken(token)) {
		t.Fatalf("home: %d\n%s", rec.Code, rec.Body)
	}

	post := func(csrf string) *http.Request {
		r := httptest.NewRequest("POST", "/logout", strings.NewReader(url.Values{"csrf": {csrf}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
		return r
	}
	e.do(post("forged"))
	if e.sessions.Count() != 1 {
		t.Fatal("logout without a valid CSRF token must keep the session")
	}
	if rec := e.do(post(auth.CSRFToken(token))); rec.Code != http.StatusSeeOther || e.sessions.Count() != 0 {
		t.Fatalf("logout: %d sessions=%d", rec.Code, e.sessions.Count())
	}
}
```

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/api/...` → FAIL (`/login` responde 404).

- [ ] **Step 3: Templates**

`internal/api/templates/style.html`:

```html
{{define "style"}}<style>
  :root { color-scheme: light dark; font-family: system-ui, sans-serif; }
  body { margin: 0; min-height: 100vh; display: grid; place-items: center; background: Canvas; }
  main { width: min(24rem, 90vw); padding: 2rem; border: 1px solid #8884; border-radius: 8px; }
  h1 { margin-top: 0; font-size: 1.4rem; }
  label { display: block; margin-top: 1rem; font-size: .9rem; }
  input { width: 100%; box-sizing: border-box; padding: .5rem; font: inherit; }
  button, .sso { display: block; width: 100%; box-sizing: border-box; margin-top: 1.25rem; padding: .6rem; font: inherit; text-align: center; }
  .error { color: #c62828; }
  pre { padding: .75rem; overflow-x: auto; border: 1px solid #8884; border-radius: 4px; }
</style>{{end}}
```

`internal/api/templates/login.html`:

```html
<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Sign in · k12r</title>
  {{template "style"}}
</head>
<body>
<main>
  <h1>Sign in to k12r</h1>
  {{if .Error}}<p class="error" role="alert">{{.Error}}</p>{{end}}
  <form method="post" action="/login">
    <input type="hidden" name="next" value="{{.Next}}">
    <label>Username <input name="username" autocomplete="username" required autofocus></label>
    <label>Password <input name="password" type="password" autocomplete="current-password" required></label>
    <button type="submit">Sign in</button>
  </form>
  {{if .OIDCEnabled}}<a class="sso" href="/auth/oidc/start?next={{.Next}}">Sign in with SSO</a>{{end}}
</main>
</body>
</html>
```

`internal/api/templates/home.html`:

```html
<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>k12r</title>
  {{template "style"}}
</head>
<body>
<main>
  <h1>k12r</h1>
  <p>Signed in as <strong>{{.Username}}</strong>{{if .DisplayName}} ({{.DisplayName}}){{end}}.</p>
  <p>Get kubectl access with the CLI:</p>
  <pre>k12r login --server {{.Server}}
k12r clusters
k12r use &lt;cluster&gt;</pre>
  <form method="post" action="/logout">
    <input type="hidden" name="csrf" value="{{.CSRF}}">
    <button type="submit">Sign out</button>
  </form>
</main>
</body>
</html>
```

- [ ] **Step 4: Implementar `internal/api/pages.go`**

```go
package api

import (
	"context"
	"crypto/subtle"
	"embed"
	"errors"
	"html/template"
	"net/http"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

//go:embed templates/*.html
var templateFS embed.FS

var pages = template.Must(template.ParseFS(templateFS, "templates/*.html"))

type loginPage struct {
	Next        string
	Error       string
	OIDCEnabled bool
}

type homePage struct {
	Username    string
	DisplayName string
	CSRF        string
	Server      string
}

func (s *Server) oidcEnabled() bool { return false }

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.WriteHeader(status)
	if err := pages.ExecuteTemplate(w, name, data); err != nil {
		s.cfg.Log.Error(err, "Failed to render page", "page", name)
	}
}

func (s *Server) renderLogin(w http.ResponseWriter, status int, next, msg string) {
	s.render(w, status, "login.html", loginPage{Next: next, Error: msg, OIDCEnabled: s.oidcEnabled()})
}

// safeNext only allows same-site relative redirects.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, `/\`) {
		return "/"
	}
	return next
}

func (s *Server) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	return origin == "" || origin == s.cfg.ExternalURL.Scheme+"://"+s.cfg.ExternalURL.Host
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	s.renderLogin(w, http.StatusOK, safeNext(r.URL.Query().Get("next")), "")
}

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
	user, err := s.checkLocalLogin(r.Context(), username, r.PostForm.Get("password"))
	if err != nil {
		s.record(r, audit.TypeLoginFailed, username, http.StatusUnauthorized, map[string]any{"method": "local", "reason": err.Error()})
		s.renderLogin(w, http.StatusUnauthorized, next, "Invalid username or password.")
		return
	}
	if err := s.startSession(w, r, user, "local", nil); err != nil {
		s.cfg.Log.Error(err, "Failed to start session", "user", user.Name)
		s.renderLogin(w, http.StatusInternalServerError, next, "Sign-in failed, try again.")
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// checkLocalLogin always runs bcrypt so response time does not reveal which
// users exist.
func (s *Server) checkLocalLogin(ctx context.Context, username, password string) (*v1alpha1.User, error) {
	user, err := auth.LoadUser(ctx, s.cfg.Client, username)
	verifyErr := s.cfg.Credentials.Verify(ctx, username, password)
	switch {
	case err != nil:
		return nil, err
	case auth.ProviderOf(user) != v1alpha1.AuthProviderLocal:
		return nil, errors.New("user signs in with OIDC")
	case verifyErr != nil:
		return nil, verifyErr
	}
	return user, nil
}

// startSession logs the user in: session cookie, status.lastLogin (and
// status.idpGroups for OIDC) and an audit event.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, user *v1alpha1.User, method string, idpGroups []string) error {
	token, sess, err := s.cfg.Sessions.Create(r.Context(), user.Name, audit.SourceIP(r), r.UserAgent())
	if err != nil {
		return err
	}
	s.setSessionCookie(w, token, sess.ExpiresAt)

	orig := user.DeepCopy()
	lastLogin := metav1.NewTime(s.cfg.Now())
	user.Status.LastLogin = &lastLogin
	if idpGroups != nil {
		user.Status.IdPGroups = idpGroups
	}
	if err := s.cfg.Client.Status().Patch(r.Context(), user, client.MergeFrom(orig)); err != nil {
		s.cfg.Log.Error(err, "Failed to record last login", "user", user.Name)
	}
	s.record(r, audit.TypeLogin, user.Name, http.StatusOK, map[string]any{"method": method})
	return nil
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	id, err := s.auth.Authenticate(r)
	if err != nil || id.Method != auth.MethodSession {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.render(w, http.StatusOK, "home.html", homePage{
		Username: id.User.Name, DisplayName: id.User.Spec.DisplayName,
		CSRF: auth.CSRFToken(id.SessionToken), Server: s.cfg.ExternalURL.String(),
	})
}

func (s *Server) handleLogoutForm(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.SessionCookie); err == nil && c.Value != "" {
		if subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(auth.CSRFToken(c.Value))) != 1 {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		if sess, err := s.cfg.Sessions.Lookup(r.Context(), c.Value); err == nil {
			s.record(r, audit.TypeLogout, sess.Username, http.StatusSeeOther, map[string]any{"method": "session"})
		}
		if err := s.cfg.Sessions.Delete(r.Context(), c.Value); err != nil {
			s.cfg.Log.Error(err, "Failed to delete session")
		}
	}
	s.clearSessionCookie(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
```

- [ ] **Step 5: Registrar as rotas**

Em `internal/api/server.go`, no fim de `routes()` (antes do bloco do `Proxy`), acrescente:

```go
	s.mux.HandleFunc("GET /{$}", s.handleHome)
	s.mux.HandleFunc("GET /login", s.handleLoginPage)
	s.mux.HandleFunc("POST /login", s.handleLogin)
	s.mux.HandleFunc("POST /logout", s.handleLogoutForm)
```

- [ ] **Step 6: Rodar e ver passar**

Run: `go test ./internal/api/...` → PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/api
git commit -m "feat(api): add local sign-in pages backed by sessions

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 8: Login OIDC (authorization code + PKCE)

**Files:**
- Create: `internal/auth/oidc.go`, `internal/auth/oidctest/provider.go`, `internal/api/oidc.go`
- Modify: `internal/api/server.go` (campo `OIDC`, chave HMAC, rotas), `internal/api/pages.go` (`oidcEnabled`)
- Test: `internal/auth/oidc_test.go`, `internal/api/oidc_test.go`

**Interfaces:**
- Consumes: `startSession`, `renderLogin`, `safeNext` (Task 7); `auth.FindUserByEmail`, `auth.UserNameFromEmail`, `auth.ProviderOf`, `auth.NewToken` (Tasks 4–5).
- Produces:
  - `type auth.OIDCConfig struct { IssuerURL, ClientID, ClientSecret, RedirectURL string; Scopes []string; GroupsClaim string; AutoProvision bool }` (padrões: escopos `openid email profile`, claim `groups`).
  - `auth.NewOIDC(ctx, cfg) (*OIDC, error)` (faz discovery no issuer); `(*OIDC).AuthCodeURL(state, nonce, verifier string) string`; `(*OIDC).Exchange(ctx, code, verifier, nonce string) (Claims, error)`; `(*OIDC).AutoProvision() bool`.
  - `type auth.Claims struct { Subject, Email, Name string; Groups []string }` — `Exchange` recusa token sem `email`, com `email_verified=false` ou com nonce diferente; `Groups` nunca é nil.
  - `oidctest.New(t) *Provider` — IdP falso (discovery, JWKS, `/authorize` que aprova na hora, `/token` que confere o PKCE); campos `Email`, `Name`, `Groups`, `EmailVerified`; método `Issuer() string`.
  - `api.Config.OIDC *auth.OIDC` (nil = OIDC desligado); rotas `GET /auth/oidc/start?next=` e `GET /auth/oidc/callback`. O estado do fluxo (state, nonce, verifier, next) vai num cookie `k12r_oidc` assinado com HMAC (chave aleatória por processo, validade 10 min).

- [ ] **Step 1: Dependências**

```bash
go get github.com/coreos/go-oidc/v3 golang.org/x/oauth2 github.com/go-jose/go-jose/v4
grep '^go ' go.mod
```

Expected: `go 1.26.0`.

- [ ] **Step 2: IdP falso `internal/auth/oidctest/provider.go`**

```go
// Package oidctest runs a minimal OpenID Connect provider for tests. Its
// /authorize endpoint approves every request immediately.
package oidctest

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
)

type authRequest struct {
	nonce     string
	challenge string
}

// Provider is a fake IdP. Set Email, Name, Groups and EmailVerified before the
// login under test.
type Provider struct {
	Server *httptest.Server

	mu            sync.Mutex
	Email         string
	Name          string
	Groups        []string
	EmailVerified bool

	key   *rsa.PrivateKey
	codes map[string]authRequest
}

func New(t testing.TB) *Provider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &Provider{
		key: key, codes: map[string]authRequest{},
		Email: "erin@example.com", Name: "Erin", Groups: []string{"acme:eng"}, EmailVerified: true,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("GET /jwks", p.jwks)
	mux.HandleFunc("GET /authorize", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Server.Close)
	return p
}

func (p *Provider) Issuer() string { return p.Server.URL }

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (p *Provider) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"issuer":                                p.Issuer(),
		"authorization_endpoint":                p.Issuer() + "/authorize",
		"token_endpoint":                        p.Issuer() + "/token",
		"jwks_uri":                              p.Issuer() + "/jwks",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
	})
}

func (p *Provider) jwks(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &p.key.PublicKey, KeyID: "test", Algorithm: "RS256", Use: "sig"}}})
}

func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || q.Get("code_challenge_method") != "S256" {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	code := hex.EncodeToString(b)
	p.mu.Lock()
	p.codes[code] = authRequest{nonce: q.Get("nonce"), challenge: q.Get("code_challenge")}
	p.mu.Unlock()
	rq := redirect.Query()
	rq.Set("code", code)
	rq.Set("state", q.Get("state"))
	redirect.RawQuery = rq.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	req, ok := p.codes[r.PostForm.Get("code")]
	delete(p.codes, r.PostForm.Get("code"))
	email, name, groups, verified := p.Email, p.Name, p.Groups, p.EmailVerified
	p.mu.Unlock()
	if !ok || oauth2.S256ChallengeFromVerifier(r.PostForm.Get("code_verifier")) != req.challenge {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid_grant"})
		return
	}
	clientID, _, hasBasic := r.BasicAuth()
	if !hasBasic {
		clientID = r.PostForm.Get("client_id")
	}
	now := time.Now()
	claims := map[string]any{
		"iss": p.Issuer(), "sub": email, "aud": clientID,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "nonce": req.nonce,
		"email": email, "email_verified": verified, "name": name, "groups": groups,
	}
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: p.key, KeyID: "test", Algorithm: "RS256"}},
		(&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	payload, _ := json.Marshal(claims)
	jws, err := signer.Sign(payload)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	idToken, _ := jws.CompactSerialize()
	writeJSON(w, map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 3600, "id_token": idToken})
}
```

- [ ] **Step 3: Testes (falham)**

`internal/auth/oidc_test.go`:

```go
package auth_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"golang.org/x/oauth2"

	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/oidctest"
)

// authorize runs the IdP's authorize step and returns the code.
func authorize(t *testing.T, authURL string) string {
	t.Helper()
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return loc.Query().Get("code")
}

func TestOIDCExchange(t *testing.T) {
	idp := oidctest.New(t)
	ctx := context.Background()
	o, err := auth.NewOIDC(ctx, auth.OIDCConfig{
		IssuerURL: idp.Issuer(), ClientID: "k12r", ClientSecret: "s3cret",
		RedirectURL: "http://127.0.0.1:1/auth/oidc/callback",
	})
	if err != nil {
		t.Fatal(err)
	}

	verifier := oauth2.GenerateVerifier()
	claims, err := o.Exchange(ctx, authorize(t, o.AuthCodeURL("st", "n1", verifier)), verifier, "n1")
	if err != nil {
		t.Fatal(err)
	}
	if claims.Email != "erin@example.com" || claims.Name != "Erin" || len(claims.Groups) != 1 || claims.Groups[0] != "acme:eng" {
		t.Fatalf("claims = %+v", claims)
	}

	if _, err := o.Exchange(ctx, authorize(t, o.AuthCodeURL("st", "n1", verifier)), verifier, "other"); err == nil {
		t.Fatal("nonce mismatch must fail")
	}
	if _, err := o.Exchange(ctx, authorize(t, o.AuthCodeURL("st", "n1", verifier)), oauth2.GenerateVerifier(), "n1"); err == nil {
		t.Fatal("wrong PKCE verifier must fail")
	}
	idp.EmailVerified = false
	if _, err := o.Exchange(ctx, authorize(t, o.AuthCodeURL("st", "n1", verifier)), verifier, "n1"); err == nil {
		t.Fatal("unverified e-mail must fail")
	}
}
```

`internal/api/oidc_test.go`:

```go
package api_test

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/oidctest"
)

func newOIDCEnv(t *testing.T, idp *oidctest.Provider, autoProvision bool) (*env, string) {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	base := "http://" + srv.Listener.Addr().String()
	o, err := auth.NewOIDC(context.Background(), auth.OIDCConfig{
		IssuerURL: idp.Issuer(), ClientID: "k12r", ClientSecret: "s3cret",
		RedirectURL: base + "/auth/oidc/callback", AutoProvision: autoProvision,
	})
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, func(c *api.Config) {
		c.ExternalURL = mustURL(t, base)
		c.OIDC = o
	})
	srv.Config.Handler = e.server
	srv.Start()
	t.Cleanup(srv.Close)
	return e, base
}

// ssoLogin drives a browser through /auth/oidc/start and returns the final page.
func ssoLogin(t *testing.T, base string) (int, string) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	resp, err := browser.Get(base + "/auth/oidc/start?next=/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestOIDCAutoProvisionsUser(t *testing.T) {
	idp := oidctest.New(t)
	e, base := newOIDCEnv(t, idp, true)

	if rec := e.do(httptest.NewRequest("GET", "/login", nil)); !strings.Contains(rec.Body.String(), "/auth/oidc/start") {
		t.Fatal("login page must offer SSO when OIDC is configured")
	}

	status, body := ssoLogin(t, base)
	if status != http.StatusOK || !strings.Contains(body, "erin-example-com") {
		t.Fatalf("final page: %d\n%s", status, body)
	}
	var u v1alpha1.User
	if err := e.client.Get(context.Background(), types.NamespacedName{Name: "erin-example-com"}, &u); err != nil {
		t.Fatal(err)
	}
	if u.Spec.Email != "erin@example.com" || u.Spec.AuthProvider != v1alpha1.AuthProviderOIDC ||
		len(u.Status.IdPGroups) != 1 || u.Status.IdPGroups[0] != "acme:eng" || u.Status.LastLogin == nil {
		t.Fatalf("provisioned user = %+v", u)
	}
	if ev, ok := e.audit.last(audit.TypeLogin); !ok || ev.Details["method"] != "oidc" {
		t.Fatalf("login event = %+v", ev)
	}
}

func TestOIDCMatchesExistingUserByEmail(t *testing.T) {
	idp := oidctest.New(t)
	idp.Email = "DAVE@acme.com"
	_, base := newOIDCEnv(t, idp, true)
	if status, body := ssoLogin(t, base); status != http.StatusOK || !strings.Contains(body, "<strong>dave</strong>") {
		t.Fatalf("dave: %d\n%s", status, body)
	}
}

func TestOIDCRefusals(t *testing.T) {
	idp := oidctest.New(t)
	idp.Email = "alice@acme.com" // a local account
	e, base := newOIDCEnv(t, idp, true)
	if status, _ := ssoLogin(t, base); status != http.StatusForbidden {
		t.Fatalf("local account through OIDC: %d", status)
	}
	if e.sessions.Count() != 0 {
		t.Fatal("no session may be created")
	}
	if _, ok := e.audit.last(audit.TypeLoginFailed); !ok {
		t.Fatal("refusal not audited")
	}

	idp2 := oidctest.New(t)
	idp2.Email = "stranger@example.com"
	_, base2 := newOIDCEnv(t, idp2, false)
	if status, _ := ssoLogin(t, base2); status != http.StatusForbidden {
		t.Fatalf("unknown user without auto-provisioning: %d", status)
	}

	resp, err := http.Get(base + "/auth/oidc/callback?state=forged&code=x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("callback without flow cookie: %d", resp.StatusCode)
	}
}
```

- [ ] **Step 4: Rodar e ver falhar**

Run: `go test ./internal/auth/... ./internal/api/...` → FAIL (`auth.NewOIDC` e `api.Config.OIDC` indefinidos).

- [ ] **Step 5: Implementar `internal/auth/oidc.go`**

```go
package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// OIDCConfig configures single sign-on.
type OIDCConfig struct {
	IssuerURL     string
	ClientID      string
	ClientSecret  string
	RedirectURL   string
	Scopes        []string // default openid, email, profile
	GroupsClaim   string   // default "groups"
	AutoProvision bool
}

// OIDC runs the authorization code flow with PKCE against an OpenID provider.
type OIDC struct {
	cfg      OIDCConfig
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
}

// Claims is what k12r uses from the ID token.
type Claims struct {
	Subject string
	Email   string
	Name    string
	Groups  []string
}

func NewOIDC(ctx context.Context, cfg OIDCConfig) (*OIDC, error) {
	provider, err := oidc.NewProvider(ctx, cfg.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("discover OIDC provider %s: %w", cfg.IssuerURL, err)
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{oidc.ScopeOpenID, "email", "profile"}
	}
	if !slices.Contains(cfg.Scopes, oidc.ScopeOpenID) {
		cfg.Scopes = append([]string{oidc.ScopeOpenID}, cfg.Scopes...)
	}
	if cfg.GroupsClaim == "" {
		cfg.GroupsClaim = "groups"
	}
	return &OIDC{
		cfg: cfg,
		oauth: oauth2.Config{
			ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret,
			Endpoint: provider.Endpoint(), RedirectURL: cfg.RedirectURL, Scopes: cfg.Scopes,
		},
		verifier: provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
	}, nil
}

func (o *OIDC) AutoProvision() bool { return o.cfg.AutoProvision }

// AuthCodeURL is where the browser is sent to sign in.
func (o *OIDC) AuthCodeURL(state, nonce, verifier string) string {
	return o.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
}

// Exchange redeems the code and validates the ID token.
func (o *OIDC) Exchange(ctx context.Context, code, verifier, nonce string) (Claims, error) {
	tok, err := o.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return Claims{}, fmt.Errorf("exchange authorization code: %w", err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return Claims{}, errors.New("token response has no id_token")
	}
	idt, err := o.verifier.Verify(ctx, raw)
	if err != nil {
		return Claims{}, fmt.Errorf("verify id token: %w", err)
	}
	if idt.Nonce != nonce {
		return Claims{}, errors.New("id token nonce mismatch")
	}
	var all map[string]any
	if err := idt.Claims(&all); err != nil {
		return Claims{}, fmt.Errorf("decode id token claims: %w", err)
	}
	c := Claims{Subject: idt.Subject, Groups: []string{}}
	c.Email, _ = all["email"].(string)
	c.Name, _ = all["name"].(string)
	if c.Email == "" {
		return Claims{}, errors.New("id token has no email claim")
	}
	if verified, ok := all["email_verified"].(bool); ok && !verified {
		return Claims{}, errors.New("email is not verified by the identity provider")
	}
	switch g := all[o.cfg.GroupsClaim].(type) {
	case []any:
		for _, v := range g {
			if s, ok := v.(string); ok {
				c.Groups = append(c.Groups, s)
			}
		}
	case string:
		c.Groups = append(c.Groups, g)
	}
	return c, nil
}
```

- [ ] **Step 6: Ajustes em `internal/api/server.go` e `pages.go`**

Em `Config`, depois de `CertTTL`:

```go
	OIDC        *auth.OIDC // nil disables single sign-on
```

Em `Server`, acrescente o campo `flowKey []byte`. Em `New`, depois de montar `s` e antes de `s.routes()`:

```go
	s.flowKey = make([]byte, 32)
	if _, err := rand.Read(s.flowKey); err != nil {
		return nil, fmt.Errorf("generate OIDC state key: %w", err)
	}
```

(importe `crypto/rand` e `fmt`). Em `routes()`, junto das rotas de login:

```go
	s.mux.HandleFunc("GET /auth/oidc/start", s.handleOIDCStart)
	s.mux.HandleFunc("GET /auth/oidc/callback", s.handleOIDCCallback)
```

Em `internal/api/pages.go`, troque `oidcEnabled` por:

```go
func (s *Server) oidcEnabled() bool { return s.cfg.OIDC != nil }
```

- [ ] **Step 7: Implementar `internal/api/oidc.go`**

```go
package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"golang.org/x/oauth2"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

const (
	oidcFlowCookie = "k12r_oidc"
	oidcFlowTTL    = 10 * time.Minute
)

// oidcFlow is kept in a signed cookie between /start and /callback.
type oidcFlow struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Next     string `json:"x"`
	Expires  int64  `json:"e"`
}

func (s *Server) sign(payload string) string {
	mac := hmac.New(sha256.New, s.flowKey)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) sealFlow(f oidcFlow) (string, error) {
	raw, err := json.Marshal(f)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return payload + "." + s.sign(payload), nil
}

func (s *Server) openFlow(value string) (oidcFlow, error) {
	payload, sig, ok := strings.Cut(value, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(s.sign(payload))) {
		return oidcFlow{}, errors.New("invalid sign-in state")
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return oidcFlow{}, err
	}
	var f oidcFlow
	if err := json.Unmarshal(raw, &f); err != nil {
		return oidcFlow{}, err
	}
	if s.cfg.Now().Unix() > f.Expires {
		return oidcFlow{}, errors.New("sign-in state expired")
	}
	return f, nil
}

func (s *Server) setFlowCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: oidcFlowCookie, Value: value, Path: "/auth/oidc", MaxAge: maxAge,
		HttpOnly: true, Secure: s.secure(), SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	if s.cfg.OIDC == nil {
		http.NotFound(w, r)
		return
	}
	state, err1 := auth.NewToken()
	nonce, err2 := auth.NewToken()
	if err := errors.Join(err1, err2); err != nil {
		http.Error(w, "could not start sign-in", http.StatusInternalServerError)
		return
	}
	f := oidcFlow{
		State: state, Nonce: nonce, Verifier: oauth2.GenerateVerifier(),
		Next: safeNext(r.URL.Query().Get("next")), Expires: s.cfg.Now().Add(oidcFlowTTL).Unix(),
	}
	sealed, err := s.sealFlow(f)
	if err != nil {
		http.Error(w, "could not start sign-in", http.StatusInternalServerError)
		return
	}
	s.setFlowCookie(w, sealed, int(oidcFlowTTL.Seconds()))
	http.Redirect(w, r, s.cfg.OIDC.AuthCodeURL(f.State, f.Nonce, f.Verifier), http.StatusFound)
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if s.cfg.OIDC == nil {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	c, err := r.Cookie(oidcFlowCookie)
	if err != nil {
		s.renderLogin(w, http.StatusBadRequest, "/", "Your sign-in session expired, try again.")
		return
	}
	f, err := s.openFlow(c.Value)
	if err != nil || q.Get("state") != f.State {
		s.renderLogin(w, http.StatusBadRequest, "/", "Your sign-in session expired, try again.")
		return
	}
	s.setFlowCookie(w, "", -1)

	fail := func(status int, username, reason string) {
		s.record(r, audit.TypeLoginFailed, username, status, map[string]any{"method": "oidc", "reason": reason})
		s.renderLogin(w, status, f.Next, "Single sign-on failed: your account is not allowed to sign in.")
	}
	if e := q.Get("error"); e != "" {
		fail(http.StatusUnauthorized, "", "identity provider error: "+e)
		return
	}
	claims, err := s.cfg.OIDC.Exchange(r.Context(), q.Get("code"), f.Verifier, f.Nonce)
	if err != nil {
		fail(http.StatusUnauthorized, "", err.Error())
		return
	}
	user, err := s.oidcUser(r.Context(), claims)
	if err != nil {
		fail(http.StatusForbidden, claims.Email, err.Error())
		return
	}
	if err := s.startSession(w, r, user, "oidc", claims.Groups); err != nil {
		s.cfg.Log.Error(err, "Failed to start session", "user", user.Name)
		s.renderLogin(w, http.StatusInternalServerError, f.Next, "Sign-in failed, try again.")
		return
	}
	http.Redirect(w, r, f.Next, http.StatusSeeOther)
}

// oidcUser finds the User for the claims, provisioning it when allowed. Local
// accounts can never be taken over through OIDC.
func (s *Server) oidcUser(ctx context.Context, claims auth.Claims) (*v1alpha1.User, error) {
	u, err := auth.FindUserByEmail(ctx, s.cfg.Client, claims.Email)
	if err != nil {
		return nil, err
	}
	if u == nil {
		if !s.cfg.OIDC.AutoProvision() {
			return nil, errors.New("user is not provisioned")
		}
		u = &v1alpha1.User{
			ObjectMeta: metav1.ObjectMeta{Name: auth.UserNameFromEmail(claims.Email)},
			Spec: v1alpha1.UserSpec{
				Email: claims.Email, DisplayName: claims.Name, AuthProvider: v1alpha1.AuthProviderOIDC,
			},
		}
		if err := s.cfg.Client.Create(ctx, u); err != nil {
			return nil, fmt.Errorf("provision user: %w", err)
		}
		return u, nil
	}
	if auth.ProviderOf(u) != v1alpha1.AuthProviderOIDC {
		return nil, errors.New("e-mail belongs to a local account")
	}
	if u.Spec.Disabled {
		return nil, auth.ErrUserDisabled
	}
	return u, nil
}
```

- [ ] **Step 8: Rodar e ver passar**

Run: `go test ./internal/auth/... ./internal/api/...` → PASS.

- [ ] **Step 9: Commit**

```bash
git add internal/auth internal/api go.mod go.sum
git commit -m "feat(auth): add OIDC single sign-on with PKCE and auto-provisioning

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 9: Login da CLI e emissão de certificados

**Files:**
- Create: `internal/api/certificates.go`
- Modify: `internal/api/server.go` (campo `codes`, rotas)
- Test: `internal/api/certificates_test.go`

**Interfaces:**
- Consumes: `pki.CA.IssueClientCert` (Task 3); `auth.NewToken`, `auth.LoadUser` (Tasks 4–5); `apitypes.CLIExchange`, `apitypes.CertificateRequest`, `apitypes.Certificate` (Task 6).
- Produces:
  - `GET /cli/login?port=<1024-65535>&challenge=<S256, 43 chars>&state=<≤128 chars>` — sem sessão: `303 /login?next=<esta URL>`; com sessão: gera um código de uso único (2 min) e responde `303 http://127.0.0.1:<port>/callback?code=…&state=…`.
  - `POST /api/v1/cli/exchange` (sem autenticação; o código + verifier provam a sessão) com `apitypes.CLIExchange` → `apitypes.Certificate`. Código inválido, expirado, reutilizado ou verifier errado → `400 invalid_code`.
  - `POST /api/v1/certificates` (só sessão, com CSRF) com `apitypes.CertificateRequest` → `apitypes.Certificate`; com certificado → `403 session_required` (um certificado não pode renovar a si mesmo).
  - Toda emissão gera o evento `auth.certificate_issued` com `details.via` (`cli`/`web`) e `details.expiresAt`.

- [ ] **Step 1: Teste (falha)**

`internal/api/certificates_test.go`:

```go
package api_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

func newCSR(t *testing.T) string {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "k12r-cli"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

func certCN(t *testing.T, certPEM string) string {
	t.Helper()
	block, _ := pem.Decode([]byte(certPEM))
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert.Subject.CommonName
}

func cliLoginURL(port, challenge, state string) string {
	return "/cli/login?" + url.Values{"port": {port}, "challenge": {challenge}, "state": {state}}.Encode()
}

func TestCLILoginFlow(t *testing.T) {
	e := newEnv(t)
	verifier := oauth2.GenerateVerifier()
	challenge := oauth2.S256ChallengeFromVerifier(verifier)
	target := cliLoginURL("49152", challenge, "st-1")

	rec := e.do(httptest.NewRequest("GET", target, nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?next="+url.QueryEscape(target) {
		t.Fatalf("anonymous: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	token, _, _ := e.sessions.Create(context.Background(), "alice", "", "")
	r := httptest.NewRequest("GET", target, nil)
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
	rec = e.do(r)
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || rec.Code != http.StatusSeeOther || loc.Scheme != "http" || loc.Host != "127.0.0.1:49152" || loc.Path != "/callback" || loc.Query().Get("state") != "st-1" {
		t.Fatalf("callback redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	code := loc.Query().Get("code")

	exchange := func(code, verifier string) *httptest.ResponseRecorder {
		return e.do(httptest.NewRequest("POST", "/api/v1/cli/exchange", jsonBody(t, apitypes.CLIExchange{Code: code, Verifier: verifier, CSR: newCSR(t)})))
	}
	if rec := exchange(code, oauth2.GenerateVerifier()); rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong verifier: %d", rec.Code)
	}

	// The failed attempt consumed the code: start over.
	rec = e.do(r)
	loc, _ = url.Parse(rec.Header().Get("Location"))
	code = loc.Query().Get("code")
	rec = exchange(code, verifier)
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange: %d %s", rec.Code, rec.Body)
	}
	cert := decode[apitypes.Certificate](t, rec)
	if cert.Username != "alice" || certCN(t, cert.Certificate) != "alice" || cert.ServerCA != string(e.ca.CertPEM) ||
		!cert.ExpiresAt.Equal(now.Add(8*time.Hour)) || cert.Server != "https://k12r.example.com" {
		t.Fatalf("certificate response = %+v", cert)
	}
	if ev, ok := e.audit.last(audit.TypeCertificateIssued); !ok || ev.Username != "alice" || ev.Details["via"] != "cli" {
		t.Fatalf("audit = %+v", ev)
	}
	if rec := exchange(code, verifier); rec.Code != http.StatusBadRequest {
		t.Fatalf("code reuse: %d", rec.Code)
	}
}

func TestCLILoginRejectsBadParameters(t *testing.T) {
	e := newEnv(t)
	challenge := oauth2.S256ChallengeFromVerifier(oauth2.GenerateVerifier())
	for _, target := range []string{
		cliLoginURL("80", challenge, "s"),
		cliLoginURL("abc", challenge, "s"),
		cliLoginURL("49152", "short", "s"),
		cliLoginURL("49152", challenge, ""),
	} {
		if rec := e.do(e.asSession(httptest.NewRequest("GET", target, nil), "alice")); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", target, rec.Code)
		}
	}
}

func TestCertificateEndpointRequiresSession(t *testing.T) {
	e := newEnv(t)
	rec := e.do(e.asSession(httptest.NewRequest("POST", "/api/v1/certificates", jsonBody(t, apitypes.CertificateRequest{CSR: newCSR(t)})), "alice"))
	if rec.Code != http.StatusOK || certCN(t, decode[apitypes.Certificate](t, rec).Certificate) != "alice" {
		t.Fatalf("session: %d %s", rec.Code, rec.Body)
	}
	rec = e.do(asCert(httptest.NewRequest("POST", "/api/v1/certificates", jsonBody(t, apitypes.CertificateRequest{CSR: newCSR(t)})), "alice"))
	if rec.Code != http.StatusForbidden || decode[apitypes.Error](t, rec).Code != "session_required" {
		t.Fatalf("certificate renewing itself: %d %s", rec.Code, rec.Body)
	}
	rec = e.do(e.asSession(httptest.NewRequest("POST", "/api/v1/certificates", jsonBody(t, apitypes.CertificateRequest{CSR: "junk"})), "alice"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid CSR: %d", rec.Code)
	}
}
```

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/api/...` → FAIL (rotas inexistentes).

- [ ] **Step 3: Implementar `internal/api/certificates.go`**

```go
package api

import (
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"golang.org/x/oauth2"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

const cliCodeTTL = 2 * time.Minute

type cliCode struct {
	username  string
	challenge string
	expires   time.Time
}

// codeStore holds one-time CLI login codes in memory (single replica).
type codeStore struct {
	mu    sync.Mutex
	codes map[string]cliCode
}

func newCodeStore() *codeStore { return &codeStore{codes: map[string]cliCode{}} }

func (c *codeStore) put(code string, v cliCode, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, old := range c.codes {
		if now.After(old.expires) {
			delete(c.codes, k)
		}
	}
	c.codes[code] = v
}

// take returns and removes a code: every code is single-use, even on failure.
func (c *codeStore) take(code string, now time.Time) (cliCode, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.codes[code]
	delete(c.codes, code)
	if !ok || now.After(v.expires) {
		return cliCode{}, false
	}
	return v, true
}

func (s *Server) handleCLILogin(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	port, err := strconv.Atoi(q.Get("port"))
	challenge, state := q.Get("challenge"), q.Get("state")
	if err != nil || port < 1024 || port > 65535 || len(challenge) != 43 || state == "" || len(state) > 128 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid CLI login parameters")
		return
	}
	id, err := s.auth.Authenticate(r)
	if err != nil || id.Method != auth.MethodSession {
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
		return
	}
	code, err := auth.NewToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not create a login code")
		return
	}
	now := s.cfg.Now()
	s.codes.put(code, cliCode{username: id.User.Name, challenge: challenge, expires: now.Add(cliCodeTTL)}, now)
	callback := url.URL{
		Scheme:   "http",
		Host:     net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
		Path:     "/callback",
		RawQuery: url.Values{"code": {code}, "state": {state}}.Encode(),
	}
	http.Redirect(w, r, callback.String(), http.StatusSeeOther)
}

func (s *Server) handleCLIExchange(w http.ResponseWriter, r *http.Request) {
	var req apitypes.CLIExchange
	if !readJSON(w, r, &req) {
		return
	}
	v, ok := s.codes.take(req.Code, s.cfg.Now())
	if !ok || subtle.ConstantTimeCompare([]byte(oauth2.S256ChallengeFromVerifier(req.Verifier)), []byte(v.challenge)) != 1 {
		writeError(w, http.StatusBadRequest, "invalid_code", "the login code is invalid, expired or already used")
		return
	}
	user, err := auth.LoadUser(r.Context(), s.cfg.Client, v.username)
	if err != nil {
		if errors.Is(err, auth.ErrUserDisabled) || errors.Is(err, auth.ErrUserNotFound) {
			writeError(w, http.StatusForbidden, "user_disabled", "the user can no longer sign in")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal", "could not load the user")
		return
	}
	s.issueCertificate(w, r, user, req.CSR, "cli")
}

func (s *Server) handleCertificate(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if id.Method != auth.MethodSession {
		writeError(w, http.StatusForbidden, "session_required", "certificates can only be requested from a browser session")
		return
	}
	var req apitypes.CertificateRequest
	if !readJSON(w, r, &req) {
		return
	}
	s.issueCertificate(w, r, id.User, req.CSR, "web")
}

func (s *Server) issueCertificate(w http.ResponseWriter, r *http.Request, user *v1alpha1.User, csrPEM, via string) {
	certPEM, notAfter, err := s.cfg.CA.IssueClientCert([]byte(csrPEM), user.Name, s.cfg.CertTTL, s.cfg.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_csr", err.Error())
		return
	}
	s.record(r, audit.TypeCertificateIssued, user.Name, http.StatusOK, map[string]any{
		"via": via, "expiresAt": notAfter.UTC().Format(time.RFC3339),
	})
	writeJSON(w, http.StatusOK, apitypes.Certificate{
		Username: user.Name, Certificate: string(certPEM), ServerCA: string(s.cfg.ServerCA),
		ExpiresAt: notAfter, Server: s.cfg.ExternalURL.String(),
	})
}
```

- [ ] **Step 4: Ligar no servidor**

Em `internal/api/server.go`: campo `codes *codeStore` em `Server`, inicializado em `New` com `codes: newCodeStore()`. Em `routes()`:

```go
	s.mux.HandleFunc("GET /cli/login", s.handleCLILogin)
	s.mux.HandleFunc("POST /api/v1/cli/exchange", s.handleCLIExchange)
	s.mux.HandleFunc("POST /api/v1/certificates", s.authenticated(s.handleCertificate))
```

- [ ] **Step 5: Rodar e ver passar**

Run: `go test ./internal/api/...` → PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/api
git commit -m "feat(api): issue client certificates through the CLI login flow

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 10: Proxy kube — manager e agente

**Files:**
- Create: `internal/agentapi/kube.go`, `internal/agent/kubeproxy.go`, `internal/proxy/proxy.go`
- Modify: `internal/agent/handler.go` (opções), `internal/agent/applier_test.go` (guardar o `rest.Config`), `internal/tunnel/registry.go` (`Transport`)
- Test: `internal/agent/kubeproxy_test.go`, `internal/proxy/proxy_test.go`, `internal/tunnel/tunnel_test.go` (acréscimo)

**Interfaces:**
- Consumes: `auth.Authenticator`, `auth.HasClusterAccess`, `auth.ErrUserDisabled` (Task 5); `audit.Recorder`, `audit.SourceIP`, tipos de evento (Task 2); `ParseRequestInfo` (Task 1); `rbac.SubjectPrefix` (Fase 1); `tunnel.Registry` (Fase 2).
- Produces:
  - `agentapi.KubePathPrefix = "/kube"`; `func agentapi.IsUpgrade(h http.Header) bool`.
  - `agent.NewHandler(applier RBACApplier, info InfoFunc, opts ...HandlerOption) http.Handler` (os chamadores existentes continuam compilando); `func agent.WithKubeProxy(h http.Handler) HandlerOption`.
  - `func agent.NewKubeProxy(cfg *rest.Config) (http.Handler, error)` — `/kube/<path>` → apiserver local com as credenciais do agente; mantém os `Impersonate-*` que vieram do manager; upgrades usam um transporte HTTP/1.1 separado.
  - `func (r *tunnel.Registry) Transport(cluster string) (http.RoundTripper, bool)`; `HTTPClient` passa a usá-lo.
  - `proxy.PathPrefix = "/k8s/"`, `proxy.RequestIDHeader = "X-K12r-Request-Id"`; `type proxy.Tunnels interface { Transport(cluster string) (http.RoundTripper, bool) }`.
  - `type proxy.Handler struct { Auth *auth.Authenticator; Tunnels Tunnels; Audit audit.Recorder; AuditHealthy func() bool; Now func() time.Time; Log logr.Logger }` — só aceita certificado client (401 senão); 403 sem permissão efetiva no cluster; 503 se `AuditHealthy` (quando não nil) for falso ou o cluster não estiver conectado; todo erro sai como `metav1.Status`. Audit: `kube.request` por requisição; `kube.watch.open`/`close` para watch; `kube.session.start`/`end` para upgrades (exec, attach, port-forward), com `details.container` e `details.command`.

- [ ] **Step 1: `internal/agentapi/kube.go`**

```go
package agentapi

import (
	"net/http"
	"strings"
)

// KubePathPrefix is where the agent exposes its local API server over the tunnel.
const KubePathPrefix = "/kube"

// IsUpgrade reports whether a request asks for a protocol upgrade (exec,
// attach, port-forward over WebSocket or SPDY).
func IsUpgrade(h http.Header) bool {
	if h.Get("Upgrade") == "" {
		return false
	}
	for _, v := range h.Values("Connection") {
		for _, token := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return false
}
```

- [ ] **Step 2: Testes do agente (falham)**

Em `internal/agent/applier_test.go`, guarde a configuração do envtest: declare `var targetCfg *rest.Config` (import `"k8s.io/client-go/rest"`) e, em `TestMain`, logo depois de `cfg, err := env.Start()` e da checagem de erro, acrescente `targetCfg = cfg`.

`internal/agent/kubeproxy_test.go`:

```go
package agent_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/client-go/rest"

	"github.com/lbernardo/k12r/internal/agent"
	"github.com/lbernardo/k12r/internal/agentapi"
)

func noInfo(context.Context) (agentapi.Info, error) { return agentapi.Info{}, nil }

func TestKubeProxyForwardsWithImpersonation(t *testing.T) {
	kp, err := agent.NewKubeProxy(targetCfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(agent.NewHandler(&fakeApplier{}, noInfo, agent.WithKubeProxy(kp)))
	defer srv.Close()

	get := func(path, impersonate string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		if impersonate != "" {
			req.Header.Set("Impersonate-User", impersonate)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	if code, body := get("/kube/api/v1/namespaces", ""); code != http.StatusOK || !strings.Contains(body, `"kind":"NamespaceList"`) {
		t.Fatalf("as the agent: %d %s", code, body)
	}
	if code, body := get("/kube/api/v1/namespaces", "k12r:nobody"); code != http.StatusForbidden || !strings.Contains(body, "k12r:nobody") {
		t.Fatalf("impersonated user without RBAC: %d %s", code, body)
	}
	if code, _ := get("/kube/version", ""); code != http.StatusOK {
		t.Fatalf("/version: %d", code)
	}
}

// echoUpgradeServer accepts any upgrade and echoes bytes back.
func echoUpgradeServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !agentapi.IsUpgrade(r.Header) {
			http.Error(w, "upgrade required", http.StatusUpgradeRequired)
			return
		}
		conn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: k12r-echo\r\n\r\n")
		_ = brw.Flush()
		_, _ = io.Copy(conn, brw)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestKubeProxyCarriesUpgrades(t *testing.T) {
	upstream := echoUpgradeServer(t)
	kp, err := agent.NewKubeProxy(&rest.Config{Host: upstream.URL})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(agent.NewHandler(&fakeApplier{}, noInfo, agent.WithKubeProxy(kp)))
	defer srv.Close()

	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprint(conn, "GET /kube/api/v1/namespaces/a/pods/p/exec?command=sh HTTP/1.1\r\nHost: agent\r\nConnection: Upgrade\r\nUpgrade: k12r-echo\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade response: %v %v", resp, err)
	}
	fmt.Fprint(conn, "ping\n")
	if line, err := br.ReadString('\n'); err != nil || line != "ping\n" {
		t.Fatalf("echo = %q, %v", line, err)
	}
}
```

- [ ] **Step 3: Teste do registro (falha)**

Acrescente a `internal/tunnel/tunnel_test.go`:

```go
func TestTransportOnlyForConnectedClusters(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := startServer(t, ctx)
	if _, ok := e.registry.Transport("dev"); ok {
		t.Fatal("transport for a disconnected cluster")
	}
	go func() { _ = tunnel.Serve(ctx, e.client, pong(), logr.Discard()) }()
	var rt http.RoundTripper
	waitFor(t, "session", func() bool {
		var ok bool
		rt, ok = e.registry.Transport("dev")
		return ok
	})
	resp, err := (&http.Client{Transport: rt}).Get("http://agent/x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
}
```

- [ ] **Step 4: Testes do proxy (falham)**

`internal/proxy/proxy_test.go`:

```go
package proxy_test

import (
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/authtest"
	"github.com/lbernardo/k12r/internal/proxy"
)

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

type recorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *recorder) Record(e audit.Event) { r.mu.Lock(); r.events = append(r.events, e); r.mu.Unlock() }

func (r *recorder) all() []audit.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]audit.Event(nil), r.events...)
}

// redirect sends every request to the test upstream, standing in for the tunnel.
type redirect struct{ target *url.URL }

func (rt redirect) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = rt.target.Scheme, rt.target.Host
	return http.DefaultTransport.RoundTrip(r)
}

type tunnels map[string]*url.URL

func (t tunnels) Transport(cluster string) (http.RoundTripper, bool) {
	u, ok := t[cluster]
	if !ok {
		return nil, false
	}
	return redirect{u}, true
}

type upstream struct {
	mu   sync.Mutex
	hits int
	last *http.Request
	srv  *httptest.Server
}

func newUpstream(t *testing.T) *upstream {
	u := &upstream{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.hits++
		u.last = r.Clone(r.Context())
		u.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"PodList","items":[]}`))
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *upstream) url() *url.URL { parsed, _ := url.Parse(u.srv.URL); return parsed }

type fixture struct {
	handler  *proxy.Handler
	upstream *upstream
	audit    *recorder
	sessions *authtest.MemorySessions
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	users := []*v1alpha1.User{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "alice"},
			Status: v1alpha1.UserStatus{
				Groups: []string{"devs"},
				EffectivePermissions: []v1alpha1.EffectivePermission{
					{Cluster: "dev", RolePermission: "dev-edit", Source: "group:devs"},
					{Cluster: "offline", RolePermission: "dev-edit", Source: "group:devs"},
				},
			},
		},
		{ObjectMeta: metav1.ObjectMeta{Name: "bob"}},
		{ObjectMeta: metav1.ObjectMeta{Name: "carol"}, Spec: v1alpha1.UserSpec{Disabled: true}},
	}
	b := fake.NewClientBuilder().WithScheme(scheme)
	for _, u := range users {
		b = b.WithObjects(u)
	}
	f := &fixture{upstream: newUpstream(t), audit: &recorder{}, sessions: authtest.NewMemorySessions()}
	f.handler = &proxy.Handler{
		Auth:    &auth.Authenticator{Reader: b.Build(), Sessions: f.sessions},
		Tunnels: tunnels{"dev": f.upstream.url()},
		Audit:   f.audit,
		Now:     func() time.Time { return now },
	}
	return f
}

func asCert(r *http.Request, user string) *http.Request {
	r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{Subject: pkix.Name{CommonName: user}}}}}
	return r
}

func (f *fixture) serve(r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, r)
	return rec
}

func status(t *testing.T, rec *httptest.ResponseRecorder) metav1.Status {
	t.Helper()
	var st metav1.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || st.Kind != "Status" {
		t.Fatalf("body is not a metav1.Status: %q (%v)", rec.Body.String(), err)
	}
	return st
}

func TestProxyForwardsWithImpersonation(t *testing.T) {
	f := newFixture(t)
	r := asCert(httptest.NewRequest("GET", "/k8s/dev/api/v1/namespaces/team-a/pods?limit=5", nil), "alice")
	r.Header.Set("Authorization", "Bearer stolen")
	r.Header.Set("Cookie", "k12r_session=x")
	r.Header.Set("Impersonate-User", "system:admin")
	r.Header.Add("Impersonate-Group", "system:masters")
	r.Header.Set("Impersonate-Extra-Scopes", "all")

	rec := f.serve(r)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "PodList") {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	got := f.upstream.last
	if got.URL.Path != "/kube/api/v1/namespaces/team-a/pods" || got.URL.RawQuery != "limit=5" {
		t.Fatalf("forwarded to %s?%s", got.URL.Path, got.URL.RawQuery)
	}
	if got.Header.Get("Impersonate-User") != "k12r:alice" || strings.Join(got.Header.Values("Impersonate-Group"), ",") != "k12r:devs" {
		t.Fatalf("impersonation headers: user=%q groups=%v", got.Header.Get("Impersonate-User"), got.Header.Values("Impersonate-Group"))
	}
	for _, h := range []string{"Authorization", "Cookie", "Impersonate-Extra-Scopes"} {
		if got.Header.Get(h) != "" {
			t.Errorf("client header %s leaked upstream", h)
		}
	}
	if rec.Header().Get(proxy.RequestIDHeader) == "" {
		t.Fatal("missing request id header")
	}

	events := f.audit.all()
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	ev := events[0]
	if ev.Type != audit.TypeKubeRequest || ev.Username != "alice" || ev.Cluster != "dev" || ev.Verb != "list" ||
		ev.Resource != "pods" || ev.Namespace != "team-a" || ev.StatusCode != 200 || ev.RequestID == "" || len(ev.Groups) != 1 {
		t.Fatalf("audit event = %+v", ev)
	}
}

func TestProxyDeniesWithoutAccess(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct{ user, path string }{
		{"bob", "/k8s/dev/api/v1/pods"},
		{"alice", "/k8s/prod/api/v1/pods"},
	} {
		rec := f.serve(asCert(httptest.NewRequest("GET", tc.path, nil), tc.user))
		if rec.Code != http.StatusForbidden || status(t, rec).Reason != metav1.StatusReasonForbidden {
			t.Errorf("%s %s: %d %s", tc.user, tc.path, rec.Code, rec.Body)
		}
	}
	if f.upstream.hits != 0 {
		t.Fatal("denied requests must never reach the cluster")
	}
	if events := f.audit.all(); len(events) != 2 || events[0].StatusCode != 403 {
		t.Fatalf("denials must be audited: %+v", events)
	}
}

func TestProxyRequiresAClientCertificate(t *testing.T) {
	f := newFixture(t)
	if rec := f.serve(httptest.NewRequest("GET", "/k8s/dev/api/v1/pods", nil)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", rec.Code)
	}
	token, _, _ := f.sessions.Create(t.Context(), "alice", "", "")
	r := httptest.NewRequest("GET", "/k8s/dev/api/v1/pods", nil)
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
	if rec := f.serve(r); rec.Code != http.StatusUnauthorized {
		t.Fatalf("browser session: %d", rec.Code)
	}
	if rec := f.serve(asCert(httptest.NewRequest("GET", "/k8s/dev/api/v1/pods", nil), "carol")); rec.Code != http.StatusForbidden {
		t.Fatalf("disabled user: %d", rec.Code)
	}
	if rec := f.serve(asCert(httptest.NewRequest("GET", "/k8s/", nil), "alice")); rec.Code != http.StatusNotFound {
		t.Fatalf("missing cluster: %d", rec.Code)
	}
}

func TestProxyUnavailable(t *testing.T) {
	f := newFixture(t)
	rec := f.serve(asCert(httptest.NewRequest("GET", "/k8s/offline/api/v1/pods", nil), "alice"))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(status(t, rec).Message, "not connected") {
		t.Fatalf("disconnected cluster: %d %s", rec.Code, rec.Body)
	}
	f.handler.AuditHealthy = func() bool { return false }
	rec = f.serve(asCert(httptest.NewRequest("GET", "/k8s/dev/api/v1/pods", nil), "alice"))
	if rec.Code != http.StatusServiceUnavailable || f.upstream.hits != 0 {
		t.Fatalf("fail-closed audit: %d hits=%d", rec.Code, f.upstream.hits)
	}
}

func TestProxyAuditsWatchOpenAndClose(t *testing.T) {
	f := newFixture(t)
	f.serve(asCert(httptest.NewRequest("GET", "/k8s/dev/api/v1/namespaces/team-a/pods?watch=true", nil), "alice"))
	events := f.audit.all()
	if len(events) != 2 || events[0].Type != audit.TypeKubeWatchOpen || events[1].Type != audit.TypeKubeWatchClose || events[1].Verb != "watch" {
		t.Fatalf("watch events = %+v", events)
	}
}
```

- [ ] **Step 5: Rodar e ver falhar**

Run: `make test` → FAIL na compilação (`agent.WithKubeProxy`, `agent.NewKubeProxy`, `Registry.Transport`, `proxy.Handler` indefinidos).

- [ ] **Step 6: Opções do handler do agente**

Em `internal/agent/handler.go`, troque a assinatura e o final de `NewHandler`:

```go
// HandlerOption extends the agent's HTTP API.
type HandlerOption func(mux *http.ServeMux)

// WithKubeProxy serves the local API server under agentapi.KubePathPrefix.
func WithKubeProxy(h http.Handler) HandlerOption {
	return func(mux *http.ServeMux) { mux.Handle(agentapi.KubePathPrefix+"/", h) }
}

// NewHandler returns the HTTP API the manager calls over the tunnel.
func NewHandler(applier RBACApplier, info InfoFunc, opts ...HandlerOption) http.Handler {
```

e, imediatamente antes do `return mux`:

```go
	for _, opt := range opts {
		opt(mux)
	}
```

- [ ] **Step 7: Implementar `internal/agent/kubeproxy.go`**

```go
package agent

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"strings"

	"k8s.io/client-go/rest"

	"github.com/lbernardo/k12r/internal/agentapi"
)

// NewKubeProxy forwards /kube/<path> to the local API server with the agent's
// credentials. Impersonate-* headers set by the manager pass through: the
// agent's ServiceAccount may impersonate users and groups.
func NewKubeProxy(cfg *rest.Config) (http.Handler, error) {
	target, _, err := rest.DefaultServerUrlFor(cfg)
	if err != nil {
		return nil, fmt.Errorf("API server URL: %w", err)
	}
	normal, err := rest.TransportFor(cfg)
	if err != nil {
		return nil, fmt.Errorf("API server transport: %w", err)
	}
	// HTTP/2 cannot carry protocol upgrades: exec, attach and port-forward go
	// through an HTTP/1.1-only transport.
	h1 := rest.CopyConfig(cfg)
	h1.TLSClientConfig.NextProtos = []string{"http/1.1"}
	upgrade, err := rest.TransportFor(h1)
	if err != nil {
		return nil, fmt.Errorf("API server upgrade transport: %w", err)
	}
	base := strings.TrimSuffix(target.Path, "/")
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = target.Scheme
			pr.Out.URL.Host = target.Host
			pr.Out.URL.Path = base + strings.TrimPrefix(pr.In.URL.Path, agentapi.KubePathPrefix)
			pr.Out.URL.RawPath = ""
			pr.Out.Host = target.Host
			pr.Out.Header.Del("Authorization")
		},
		Transport:     upgradeAware{normal: normal, upgrade: upgrade},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, "k12r agent could not reach the API server: "+err.Error(), http.StatusBadGateway)
		},
	}, nil
}

type upgradeAware struct{ normal, upgrade http.RoundTripper }

func (t upgradeAware) RoundTrip(r *http.Request) (*http.Response, error) {
	if agentapi.IsUpgrade(r.Header) {
		return t.upgrade.RoundTrip(r)
	}
	return t.normal.RoundTrip(r)
}
```

- [ ] **Step 8: `Registry.Transport` em `internal/tunnel/registry.go`**

Substitua `HTTPClient` por:

```go
// Transport returns a RoundTripper whose connections are streams on the
// cluster's tunnel. The request host is ignored.
func (r *Registry) Transport(cluster string) (http.RoundTripper, bool) {
	r.mu.RLock()
	s, ok := r.sessions[cluster]
	r.mu.RUnlock()
	if !ok || s.IsClosed() {
		return nil, false
	}
	return &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return s.Open()
		},
		DisableKeepAlives: true,
	}, true
}

// HTTPClient returns a client that talks to the cluster's agent.
func (r *Registry) HTTPClient(cluster string) (*http.Client, bool) {
	rt, ok := r.Transport(cluster)
	if !ok {
		return nil, false
	}
	return &http.Client{Transport: rt}, true
}
```

- [ ] **Step 9: Implementar `internal/proxy/proxy.go`**

Acrescente ao arquivo novo (o `package proxy` e o comentário do pacote já estão em `requestinfo.go`):

```go
package proxy

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/rbac"
)

const (
	PathPrefix      = "/k8s/"
	RequestIDHeader = "X-K12r-Request-Id"
)

// Tunnels gives access to connected clusters (*tunnel.Registry).
type Tunnels interface {
	Transport(cluster string) (http.RoundTripper, bool)
}

// Handler serves /k8s/<cluster>/... for kubectl.
type Handler struct {
	Auth    *auth.Authenticator
	Tunnels Tunnels
	Audit   audit.Recorder
	// AuditHealthy, when set, makes the proxy fail closed: requests are refused
	// while it returns false.
	AuditHealthy func() bool
	Now          func() time.Time
	Log          logr.Logger
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *Handler) log() logr.Logger {
	if h.Log.GetSink() == nil {
		return logr.Discard()
	}
	return h.Log
}

func splitClusterPath(p string) (cluster, rest string, ok bool) {
	trimmed, found := strings.CutPrefix(p, PathPrefix)
	if !found {
		return "", "", false
	}
	cluster, rest, _ = strings.Cut(trimmed, "/")
	if cluster == "" {
		return "", "", false
	}
	return cluster, "/" + rest, true
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := h.now()
	cluster, rest, ok := splitClusterPath(r.URL.Path)
	if !ok {
		writeStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "expected /k8s/<cluster>/<kubernetes API path>")
		return
	}
	id, err := h.Auth.Authenticate(r)
	switch {
	case errors.Is(err, auth.ErrUserDisabled):
		writeStatus(w, http.StatusForbidden, metav1.StatusReasonForbidden, "user is disabled")
		return
	case err != nil || id.Method != auth.MethodCertificate:
		writeStatus(w, http.StatusUnauthorized, metav1.StatusReasonUnauthorized, "a valid k12r client certificate is required: run `k12r login`")
		return
	}
	user := id.User

	info := ParseRequestInfo(r.Method, rest, r.URL.Query())
	ev := audit.Event{
		Time: start, Type: audit.TypeKubeRequest, Username: user.Name, Groups: user.Status.Groups,
		Cluster: cluster, Verb: info.Verb, Resource: info.Resource, Subresource: info.Subresource,
		Namespace: info.Namespace, Name: info.Name, SourceIP: audit.SourceIP(r),
		UserAgent: r.UserAgent(), RequestID: newRequestID(),
	}
	if !info.IsResourceRequest {
		ev.Details = map[string]any{"path": rest}
	}
	w.Header().Set(RequestIDHeader, ev.RequestID)

	if !auth.HasClusterAccess(user, cluster, start) {
		ev.StatusCode = http.StatusForbidden
		h.Audit.Record(ev)
		writeStatus(w, http.StatusForbidden, metav1.StatusReasonForbidden, fmt.Sprintf("user %q has no access to cluster %q", user.Name, cluster))
		return
	}
	if h.AuditHealthy != nil && !h.AuditHealthy() {
		writeStatus(w, http.StatusServiceUnavailable, metav1.StatusReasonServiceUnavailable, "the audit log is unavailable and k12r is configured to fail closed")
		return
	}
	rt, ok := h.Tunnels.Transport(cluster)
	if !ok {
		ev.StatusCode = http.StatusServiceUnavailable
		h.Audit.Record(ev)
		writeStatus(w, http.StatusServiceUnavailable, metav1.StatusReasonServiceUnavailable, fmt.Sprintf("cluster %q is not connected", cluster))
		return
	}

	upgrade := agentapi.IsUpgrade(r.Header)
	long := upgrade || info.Verb == "watch"
	if long {
		open := ev
		open.Type = audit.TypeKubeWatchOpen
		if upgrade {
			open.Type = audit.TypeKubeSessionStart
		}
		open.Details = sessionDetails(r, rest, upgrade)
		h.Audit.Record(open)
	}

	rec := &statusRecorder{ResponseWriter: w}
	// ReverseProxy aborts with panic(http.ErrAbortHandler) when the client goes
	// away mid-stream (a stopped watch, an interrupted exec), so the final event
	// is recorded in a defer, which also runs while that panic unwinds.
	defer func() {
		ev.StatusCode = rec.code(upgrade)
		ev.Latency = h.now().Sub(start)
		if long {
			ev.Type = audit.TypeKubeWatchClose
			if upgrade {
				ev.Type = audit.TypeKubeSessionEnd
			}
			ev.Details = sessionDetails(r, rest, upgrade)
		}
		h.Audit.Record(ev)
	}()
	(&httputil.ReverseProxy{
		Rewrite:       func(pr *httputil.ProxyRequest) { rewrite(pr, rest, user) },
		Transport:     rt,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			h.log().Error(err, "Failed to reach cluster through the tunnel", "cluster", cluster)
			writeStatus(w, http.StatusBadGateway, metav1.StatusReasonServiceUnavailable, fmt.Sprintf("cluster %q did not answer: %v", cluster, err))
		},
	}).ServeHTTP(rec, r)
}

// rewrite targets the agent's kube endpoint and replaces any client-supplied
// identity with the authenticated user's impersonation headers.
func rewrite(pr *httputil.ProxyRequest, rest string, user *v1alpha1.User) {
	pr.Out.URL.Scheme = "http"
	pr.Out.URL.Host = "agent"
	pr.Out.URL.Path = agentapi.KubePathPrefix + rest
	pr.Out.URL.RawPath = ""
	pr.Out.URL.RawQuery = pr.In.URL.RawQuery
	pr.Out.Host = "agent"
	for key := range pr.Out.Header {
		if strings.HasPrefix(key, "Impersonate-") {
			pr.Out.Header.Del(key)
		}
	}
	pr.Out.Header.Del("Authorization")
	pr.Out.Header.Del("Cookie")
	pr.Out.Header.Del(apitypes.CSRFHeader)
	pr.Out.Header.Set("Impersonate-User", rbac.SubjectPrefix+user.Name)
	for _, g := range user.Status.Groups {
		pr.Out.Header.Add("Impersonate-Group", rbac.SubjectPrefix+g)
	}
}

func sessionDetails(r *http.Request, rest string, upgrade bool) map[string]any {
	d := map[string]any{"path": rest}
	if upgrade {
		q := r.URL.Query()
		if c := q.Get("container"); c != "" {
			d["container"] = c
		}
		if cmd := q["command"]; len(cmd) > 0 {
			d["command"] = cmd
		}
	}
	return d
}

func newRequestID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeStatus answers kubectl with a metav1.Status it can display.
func writeStatus(w http.ResponseWriter, code int, reason metav1.StatusReason, message string) {
	st := metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure, Message: message, Reason: reason, Code: int32(code), //nolint:gosec // HTTP status
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(st)
}

// statusRecorder captures the response status; Unwrap lets ReverseProxy hijack
// the connection for upgrades.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Flush() { _ = http.NewResponseController(s.ResponseWriter).Flush() }

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *statusRecorder) code(upgrade bool) int {
	switch {
	case s.status != 0:
		return s.status
	case upgrade:
		return http.StatusSwitchingProtocols // hijacked: the 101 was written on the raw connection
	default:
		return http.StatusOK
	}
}
```

- [ ] **Step 10: Rodar e ver passar**

Run: `make test`
Expected: PASS em `internal/agent`, `internal/proxy`, `internal/tunnel` e nos demais.

- [ ] **Step 11: Commit**

```bash
git add internal/agentapi internal/agent internal/proxy internal/tunnel
git commit -m "feat(proxy): forward kubectl requests through the tunnel with impersonation

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 11: CLI — login, kubeconfig, clusters e senhas

**Files:**
- Create: `internal/cli/paths.go`, `internal/cli/client.go`, `internal/cli/login.go`, `internal/cli/kubeconfig.go`, `cmd/k12r/cli.go`
- Modify: `cmd/k12r/main.go` (registrar os comandos)
- Test: `internal/cli/cli_test.go`

**Interfaces:**
- Consumes: `apitypes.*` e `apitypes.CSRFHeader` (Task 6); rotas `GET /cli/login`, `POST /api/v1/cli/exchange` (Task 9), `GET /api/v1/clusters`, `PUT /api/v1/users/{name}/password` (Task 6); `pki.NewCA`, `IssueServerCert`, `IssueClientCert`, `CA.CertPEM` (testes).
- Produces:
  - `type cli.Paths struct { Dir string }`; `func cli.DefaultPaths() (Paths, error)` (`$K12R_HOME` ou `~/.k12r`); métodos `Config()`, `Key()`, `Cert()`, `ServerCA()` → caminhos de `config.json`, `client.key`, `client.crt`, `server-ca.crt`.
  - `type cli.Config struct { Server, Username string; ExpiresAt time.Time }`; `func cli.LoadConfig(p Paths) (Config, error)`; `var cli.ErrNotLoggedIn`.
  - `type cli.API struct` com `func cli.NewAPI(p Paths) (*API, Config, error)`, `Clusters(ctx) ([]apitypes.Cluster, error)`, `SetPassword(ctx, user string, change apitypes.PasswordChange) error`. Erros da API viram `*cli.APIError{Status int; Body apitypes.Error}`.
  - `type cli.LoginOptions struct { Server, CAFile string; Paths Paths; OpenBrowser func(url string) error; Out io.Writer; Timeout time.Duration }`; `func cli.Login(ctx, LoginOptions) (Config, error)`.
  - `func cli.UseCluster(kubeconfig string, p Paths, cfg Config, cluster apitypes.Cluster) (contextName string, err error)`; `func cli.RemoveFromKubeconfig(kubeconfig string, cfg Config) error`; `func cli.Logout(p Paths, kubeconfig string) error`. Nomes no kubeconfig: user `k12r@<host>`, cluster e contexto `k12r-<cluster>`; certificado e chave referenciados por caminho (renovar com `k12r login` não exige reescrever o kubeconfig).
  - Comandos: `k12r login --server URL [--ca-file F] [--no-browser]`, `k12r clusters`, `k12r use <cluster>`, `k12r logout`, `k12r passwd`, `k12r admin set-password <user>`.

- [ ] **Step 1: Testes (falham)**

`internal/cli/cli_test.go`:

```go
package cli_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/oauth2"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/cli"
	"github.com/lbernardo/k12r/internal/pki"
)

// fakeManager implements the manager endpoints the CLI uses, for a user
// that already has a browser session.
type fakeManager struct {
	srv       *httptest.Server
	ca        *pki.CA
	challenge string
	passwords map[string]apitypes.PasswordChange
	caFile    string
}

func newFakeManager(t *testing.T) *fakeManager {
	t.Helper()
	now := time.Now()
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := ca.IssueServerCert([]string{"127.0.0.1"}, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	m := &fakeManager{ca: ca, passwords: map[string]apitypes.PasswordChange{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /cli/login", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		m.challenge = q.Get("challenge")
		cb := url.URL{Scheme: "http", Host: "127.0.0.1:" + q.Get("port"), Path: "/callback",
			RawQuery: url.Values{"code": {"code-1"}, "state": {q.Get("state")}}.Encode()}
		http.Redirect(w, r, cb.String(), http.StatusSeeOther)
	})
	mux.HandleFunc("POST /api/v1/cli/exchange", func(w http.ResponseWriter, r *http.Request) {
		var req apitypes.CLIExchange
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Code != "code-1" || oauth2.S256ChallengeFromVerifier(req.Verifier) != m.challenge {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(apitypes.Error{Code: "invalid_code", Message: "bad code"})
			return
		}
		certPEM, exp, err := ca.IssueClientCert([]byte(req.CSR), "alice", time.Hour, time.Now())
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(apitypes.Certificate{
			Username: "alice", Certificate: string(certPEM), ServerCA: string(ca.CertPEM),
			ExpiresAt: exp, Server: m.srv.URL,
		})
	})
	requireCert := func(w http.ResponseWriter, r *http.Request) bool {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || r.TLS.VerifiedChains[0][0].Subject.CommonName != "alice" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(apitypes.Error{Code: "unauthenticated", Message: "no cert"})
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/v1/clusters", func(w http.ResponseWriter, r *http.Request) {
		if !requireCert(w, r) {
			return
		}
		_ = json.NewEncoder(w).Encode(apitypes.ClusterList{Items: []apitypes.Cluster{
			{Name: "dev", Phase: "Connected", Server: m.srv.URL + "/k8s/dev"},
		}})
	})
	mux.HandleFunc("PUT /api/v1/users/{name}/password", func(w http.ResponseWriter, r *http.Request) {
		if !requireCert(w, r) {
			return
		}
		var body apitypes.PasswordChange
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.passwords[r.PathValue("name")] = body
		w.WriteHeader(http.StatusNoContent)
	})
	m.srv = httptest.NewUnstartedServer(mux)
	m.srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{cert}, ClientCAs: ca.CertPool(),
		ClientAuth: tls.VerifyClientCertIfGiven, MinVersion: tls.VersionTLS12,
	}
	m.srv.StartTLS()
	t.Cleanup(m.srv.Close)
	m.caFile = filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(m.caFile, ca.CertPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return m
}

// browser follows the login redirect like a signed-in browser would.
func (m *fakeManager) browser(t *testing.T) func(string) error {
	return func(u string) error {
		go func() {
			c := m.srv.Client()
			c.CheckRedirect = nil
			resp, err := c.Get(u)
			if err != nil {
				t.Errorf("browser: %v", err)
				return
			}
			resp.Body.Close()
		}()
		return nil
	}
}

func login(t *testing.T, m *fakeManager) (cli.Paths, cli.Config) {
	t.Helper()
	paths := cli.Paths{Dir: t.TempDir()}
	cfg, err := cli.Login(context.Background(), cli.LoginOptions{
		Server: m.srv.URL, CAFile: m.caFile, Paths: paths, OpenBrowser: m.browser(t),
		Out: os.Stderr, Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths, cfg
}

func TestLoginStoresKeyAndCertificate(t *testing.T) {
	m := newFakeManager(t)
	paths, cfg := login(t, m)
	if cfg.Username != "alice" || cfg.Server != m.srv.URL || cfg.ExpiresAt.IsZero() {
		t.Fatalf("config = %+v", cfg)
	}
	loaded, err := cli.LoadConfig(paths)
	if err != nil || loaded.Username != "alice" {
		t.Fatalf("LoadConfig = %+v, %v", loaded, err)
	}
	info, err := os.Stat(paths.Key())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("private key must be 0600: %v %v", info, err)
	}
	if _, err := tls.LoadX509KeyPair(paths.Cert(), paths.Key()); err != nil {
		t.Fatalf("stored certificate does not match the key: %v", err)
	}
	raw, _ := os.ReadFile(paths.Cert())
	block, _ := pem.Decode(raw)
	cert, _ := x509.ParseCertificate(block.Bytes)
	if cert.Subject.CommonName != "alice" {
		t.Fatalf("CN = %q", cert.Subject.CommonName)
	}
}

func TestLoginRejectsMismatchedState(t *testing.T) {
	m := newFakeManager(t)
	paths := cli.Paths{Dir: t.TempDir()}
	evil := func(u string) error {
		parsed, _ := url.Parse(u)
		port := parsed.Query().Get("port")
		go func() {
			resp, err := http.Get("http://127.0.0.1:" + port + "/callback?code=x&state=forged")
			if err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
	_, err := cli.Login(context.Background(), cli.LoginOptions{
		Server: m.srv.URL, CAFile: m.caFile, Paths: paths, OpenBrowser: evil, Out: os.Stderr, Timeout: 5 * time.Second,
	})
	if err == nil {
		t.Fatal("a callback with a forged state must fail the login")
	}
	if _, err := cli.LoadConfig(paths); err != cli.ErrNotLoggedIn {
		t.Fatalf("nothing should be stored: %v", err)
	}
}

func TestAPIUsesTheClientCertificate(t *testing.T) {
	m := newFakeManager(t)
	paths, _ := login(t, m)
	api, _, err := cli.NewAPI(paths)
	if err != nil {
		t.Fatal(err)
	}
	clusters, err := api.Clusters(context.Background())
	if err != nil || len(clusters) != 1 || clusters[0].Name != "dev" {
		t.Fatalf("Clusters = %+v, %v", clusters, err)
	}
	if err := api.SetPassword(context.Background(), "bob", apitypes.PasswordChange{Password: "n3w-passw0rd!"}); err != nil {
		t.Fatal(err)
	}
	if m.passwords["bob"].Password != "n3w-passw0rd!" {
		t.Fatalf("passwords = %+v", m.passwords)
	}
}

func TestNotLoggedIn(t *testing.T) {
	if _, _, err := cli.NewAPI(cli.Paths{Dir: t.TempDir()}); err != cli.ErrNotLoggedIn {
		t.Fatalf("err = %v", err)
	}
}

func TestUseClusterAndLogout(t *testing.T) {
	m := newFakeManager(t)
	paths, cfg := login(t, m)
	kubeconfig := filepath.Join(t.TempDir(), "config")
	// A pre-existing, unrelated context must survive.
	if err := os.WriteFile(kubeconfig, []byte(`apiVersion: v1
kind: Config
clusters: [{name: other, cluster: {server: "https://other:6443"}}]
users: [{name: other, user: {token: x}}]
contexts: [{name: other, context: {cluster: other, user: other}}]
current-context: other
`), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := cli.UseCluster(kubeconfig, paths, cfg, apitypes.Cluster{Name: "dev", Server: m.srv.URL + "/k8s/dev"})
	if err != nil || name != "k12r-dev" {
		t.Fatalf("UseCluster = %q, %v", name, err)
	}
	kc, err := clientcmd.LoadFromFile(kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	host := mustHost(t, m.srv.URL)
	user := kc.AuthInfos["k12r@"+host]
	if kc.CurrentContext != "k12r-dev" || kc.Clusters["k12r-dev"].Server != m.srv.URL+"/k8s/dev" ||
		kc.Clusters["k12r-dev"].CertificateAuthority != paths.ServerCA() ||
		user == nil || user.ClientCertificate != paths.Cert() || user.ClientKey != paths.Key() ||
		kc.Contexts["k12r-dev"].AuthInfo != "k12r@"+host || kc.Contexts["other"] == nil {
		t.Fatalf("kubeconfig = %+v", kc)
	}

	if err := cli.Logout(paths, kubeconfig); err != nil {
		t.Fatal(err)
	}
	kc, _ = clientcmd.LoadFromFile(kubeconfig)
	if kc.Contexts["k12r-dev"] != nil || kc.AuthInfos["k12r@"+host] != nil || kc.Contexts["other"] == nil || kc.CurrentContext != "" {
		t.Fatalf("after logout: %+v", kc)
	}
	if _, err := os.Stat(paths.Key()); !os.IsNotExist(err) {
		t.Fatal("logout must delete the private key")
	}
}

func mustHost(t *testing.T, raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Hostname() + "-" + strconv.Itoa(portOf(u))
}

func portOf(u *url.URL) int { p, _ := strconv.Atoi(u.Port()); return p }
```

(O nome do user no kubeconfig usa `host` e, quando a URL tem porta explícita, `host-porta` — duas instalações no mesmo host não colidem.)

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/cli/...` → FAIL (pacote não existe).

- [ ] **Step 3: `internal/cli/paths.go`**

```go
// Package cli implements the k12r command-line client.
package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ErrNotLoggedIn means there is no stored login: run `k12r login`.
var ErrNotLoggedIn = errors.New("not logged in: run `k12r login --server <url>`")

// Paths locates the CLI's state.
type Paths struct{ Dir string }

// DefaultPaths uses $K12R_HOME, or ~/.k12r.
func DefaultPaths() (Paths, error) {
	if dir := os.Getenv("K12R_HOME"); dir != "" {
		return Paths{Dir: dir}, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("home directory: %w", err)
	}
	return Paths{Dir: filepath.Join(home, ".k12r")}, nil
}

func (p Paths) Config() string   { return filepath.Join(p.Dir, "config.json") }
func (p Paths) Key() string      { return filepath.Join(p.Dir, "client.key") }
func (p Paths) Cert() string     { return filepath.Join(p.Dir, "client.crt") }
func (p Paths) ServerCA() string { return filepath.Join(p.Dir, "server-ca.crt") }

// Config is the stored login.
type Config struct {
	Server    string    `json:"server"`
	Username  string    `json:"username"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func LoadConfig(p Paths) (Config, error) {
	raw, err := os.ReadFile(p.Config())
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, ErrNotLoggedIn
	}
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("%s: %w", p.Config(), err)
	}
	return cfg, nil
}

func saveConfig(p Paths, cfg Config) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(p.Config(), raw)
}

// writeFile replaces path atomically with an owner-only (0600) file.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // gone after the rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
```

- [ ] **Step 4: `internal/cli/client.go`**

```go
package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/lbernardo/k12r/internal/apitypes"
)

// APIError is an error answered by the manager.
type APIError struct {
	Status int
	Body   apitypes.Error
}

func (e *APIError) Error() string {
	if e.Body.Message == "" {
		return fmt.Sprintf("k12r server answered %d", e.Status)
	}
	return fmt.Sprintf("%s (%d)", e.Body.Message, e.Status)
}

// tlsConfig trusts caFile when set (else the system roots) and presents the
// stored client certificate when withCert is true.
func tlsConfig(caFile string, p Paths, withCert bool) (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if caFile != "" {
		raw, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("server CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(raw) {
			return nil, fmt.Errorf("%s contains no PEM certificate", caFile)
		}
		cfg.RootCAs = pool
	}
	if withCert {
		cert, err := tls.LoadX509KeyPair(p.Cert(), p.Key())
		if err != nil {
			return nil, fmt.Errorf("client certificate: %w (run `k12r login`)", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg, nil
}

func httpClient(tlsCfg *tls.Config) *http.Client {
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsCfg, Proxy: http.ProxyFromEnvironment},
	}
}

func doJSON(ctx context.Context, c *http.Client, method, u string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		apiErr := &APIError{Status: resp.StatusCode}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&apiErr.Body)
		return apiErr
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// API calls the manager with the stored client certificate.
type API struct {
	base   *url.URL
	client *http.Client
}

// NewAPI loads the stored login.
func NewAPI(p Paths) (*API, Config, error) {
	cfg, err := LoadConfig(p)
	if err != nil {
		return nil, Config{}, err
	}
	base, err := url.Parse(cfg.Server)
	if err != nil {
		return nil, Config{}, fmt.Errorf("stored server URL: %w", err)
	}
	caFile := p.ServerCA()
	if _, err := os.Stat(caFile); errors.Is(err, os.ErrNotExist) {
		caFile = ""
	}
	tlsCfg, err := tlsConfig(caFile, p, true)
	if err != nil {
		return nil, Config{}, err
	}
	return &API{base: base, client: httpClient(tlsCfg)}, cfg, nil
}

func (a *API) Clusters(ctx context.Context) ([]apitypes.Cluster, error) {
	var list apitypes.ClusterList
	if err := doJSON(ctx, a.client, http.MethodGet, a.base.JoinPath("api/v1/clusters").String(), nil, &list); err != nil {
		return nil, err
	}
	return list.Items, nil
}

func (a *API) SetPassword(ctx context.Context, user string, change apitypes.PasswordChange) error {
	u := a.base.JoinPath("api/v1/users", user, "password").String()
	return doJSON(ctx, a.client, http.MethodPut, u, change, nil)
}
```

- [ ] **Step 5: `internal/cli/login.go`**

```go
package cli

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/subtle"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"golang.org/x/oauth2"

	"github.com/lbernardo/k12r/internal/apitypes"
)

// LoginOptions configures Login.
type LoginOptions struct {
	Server string
	// CAFile verifies the manager's TLS certificate; empty uses the system roots.
	CAFile string
	Paths  Paths
	// OpenBrowser opens the login URL; Login prints it to Out either way.
	OpenBrowser func(url string) error
	Out         io.Writer
	Timeout     time.Duration // default 5m
}

type callbackResult struct {
	code string
	err  error
}

// Login runs the browser login and stores a fresh key and certificate. The
// private key never leaves this machine: only its CSR is sent.
func Login(ctx context.Context, opts LoginOptions) (Config, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 5 * time.Minute
	}
	base, err := url.Parse(opts.Server)
	if err != nil || base.Scheme != "https" || base.Host == "" {
		return Config{}, fmt.Errorf("--server must be an https URL, got %q", opts.Server)
	}
	tlsCfg, err := tlsConfig(opts.CAFile, opts.Paths, false)
	if err != nil {
		return Config{}, err
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Config{}, err
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "k12r-cli"}}, key)
	if err != nil {
		return Config{}, err
	}
	verifier := oauth2.GenerateVerifier()
	stateBytes := make([]byte, 16)
	if _, err := rand.Read(stateBytes); err != nil {
		return Config{}, err
	}
	state := hex.EncodeToString(stateBytes)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Config{}, fmt.Errorf("local callback listener: %w", err)
	}
	results := make(chan callbackResult, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		res := callbackResult{code: q.Get("code")}
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 || res.code == "" {
			res = callbackResult{err: errors.New("login callback with an invalid state")}
			http.Error(w, "Invalid login callback. Run `k12r login` again.", http.StatusBadRequest)
		} else {
			_, _ = io.WriteString(w, "k12r login complete. You can close this tab.")
		}
		select {
		case results <- res:
		default:
		}
	})}
	go func() { _ = srv.Serve(lis) }()
	defer srv.Close()

	port := lis.Addr().(*net.TCPAddr).Port
	loginURL := base.JoinPath("cli/login")
	loginURL.RawQuery = url.Values{
		"port": {strconv.Itoa(port)}, "challenge": {oauth2.S256ChallengeFromVerifier(verifier)}, "state": {state},
	}.Encode()
	fmt.Fprintf(opts.Out, "Open this URL to sign in:\n\n  %s\n\n", loginURL)
	if opts.OpenBrowser != nil {
		if err := opts.OpenBrowser(loginURL.String()); err != nil {
			fmt.Fprintf(opts.Out, "Could not open a browser (%v); open the URL manually.\n", err)
		}
	}

	ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	var res callbackResult
	select {
	case res = <-results:
	case <-ctx.Done():
		return Config{}, fmt.Errorf("timed out waiting for the browser login")
	}
	if res.err != nil {
		return Config{}, res.err
	}

	var cert apitypes.Certificate
	exchange := apitypes.CLIExchange{
		Code: res.code, Verifier: verifier,
		CSR: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})),
	}
	if err := doJSON(ctx, httpClient(tlsCfg), http.MethodPost, base.JoinPath("api/v1/cli/exchange").String(), exchange, &cert); err != nil {
		return Config{}, fmt.Errorf("exchange login code: %w", err)
	}

	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return Config{}, err
	}
	p := opts.Paths
	if err := writeFile(p.Key(), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})); err != nil {
		return Config{}, err
	}
	if err := writeFile(p.Cert(), []byte(cert.Certificate)); err != nil {
		return Config{}, err
	}
	serverCA := []byte(cert.ServerCA)
	if opts.CAFile != "" {
		if serverCA, err = os.ReadFile(opts.CAFile); err != nil {
			return Config{}, err
		}
	}
	if len(serverCA) > 0 {
		if err := writeFile(p.ServerCA(), serverCA); err != nil {
			return Config{}, err
		}
	} else {
		_ = os.Remove(p.ServerCA())
	}
	cfg := Config{Server: opts.Server, Username: cert.Username, ExpiresAt: cert.ExpiresAt}
	if err := saveConfig(p, cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}
```

(A CA informada em `--ca-file` tem prioridade sobre a que o servidor devolve: ela foi verificada fora de banda.)

- [ ] **Step 6: `internal/cli/kubeconfig.go`**

```go
package cli

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/lbernardo/k12r/internal/apitypes"
)

const contextPrefix = "k12r-"

func userEntry(cfg Config) (string, error) {
	u, err := url.Parse(cfg.Server)
	if err != nil {
		return "", err
	}
	host := u.Hostname()
	if port := u.Port(); port != "" {
		host += "-" + port
	}
	return "k12r@" + host, nil
}

func pathOptions(kubeconfig string) *clientcmd.PathOptions {
	po := clientcmd.NewDefaultPathOptions()
	if kubeconfig != "" {
		po.LoadingRules.ExplicitPath = kubeconfig
		po.GlobalFile = kubeconfig
		po.EnvVar = ""
	}
	return po
}

// UseCluster adds (or refreshes) the cluster's context and makes it current.
func UseCluster(kubeconfig string, p Paths, cfg Config, cluster apitypes.Cluster) (string, error) {
	user, err := userEntry(cfg)
	if err != nil {
		return "", err
	}
	po := pathOptions(kubeconfig)
	kc, err := po.GetStartingConfig()
	if err != nil {
		return "", fmt.Errorf("load kubeconfig: %w", err)
	}
	name := contextPrefix + cluster.Name
	c := clientcmdapi.NewCluster()
	c.Server = cluster.Server
	if _, err := os.Stat(p.ServerCA()); err == nil {
		c.CertificateAuthority = p.ServerCA()
	}
	kc.Clusters[name] = c
	a := clientcmdapi.NewAuthInfo()
	a.ClientCertificate, a.ClientKey = p.Cert(), p.Key()
	kc.AuthInfos[user] = a
	ctx := clientcmdapi.NewContext()
	ctx.Cluster, ctx.AuthInfo = name, user
	kc.Contexts[name] = ctx
	kc.CurrentContext = name
	if err := clientcmd.ModifyConfig(po, *kc, false); err != nil {
		return "", fmt.Errorf("write kubeconfig: %w", err)
	}
	return name, nil
}

// RemoveFromKubeconfig drops every k12r context, cluster and user of this server.
func RemoveFromKubeconfig(kubeconfig string, cfg Config) error {
	user, err := userEntry(cfg)
	if err != nil {
		return err
	}
	po := pathOptions(kubeconfig)
	kc, err := po.GetStartingConfig()
	if err != nil {
		return fmt.Errorf("load kubeconfig: %w", err)
	}
	for name, ctx := range kc.Contexts {
		if ctx.AuthInfo != user {
			continue
		}
		delete(kc.Contexts, name)
		if strings.HasPrefix(ctx.Cluster, contextPrefix) {
			delete(kc.Clusters, ctx.Cluster)
		}
		if kc.CurrentContext == name {
			kc.CurrentContext = ""
		}
	}
	delete(kc.AuthInfos, user)
	return clientcmd.ModifyConfig(po, *kc, false)
}

// Logout removes the kubeconfig entries and the stored key and certificate.
func Logout(p Paths, kubeconfig string) error {
	cfg, err := LoadConfig(p)
	if err != nil {
		return err
	}
	if err := RemoveFromKubeconfig(kubeconfig, cfg); err != nil {
		return err
	}
	for _, f := range []string{p.Key(), p.Cert(), p.ServerCA(), p.Config()} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
```

- [ ] **Step 7: Rodar e ver passar**

Run: `go test ./internal/cli/...` → PASS.

- [ ] **Step 8: Comandos em `cmd/k12r/cli.go`**

```go
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/cli"
)

func cliCommands() []*cobra.Command {
	var kubeconfig string
	paths := func() (cli.Paths, error) { return cli.DefaultPaths() }

	var server, caFile string
	var noBrowser bool
	login := &cobra.Command{
		Use:   "login",
		Short: "Sign in through the browser and get a client certificate",
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			if server == "" {
				if cfg, err := cli.LoadConfig(p); err == nil {
					server = cfg.Server
				}
			}
			if server == "" {
				return errors.New("--server is required on the first login")
			}
			opts := cli.LoginOptions{Server: server, CAFile: caFile, Paths: p, Out: cmd.ErrOrStderr()}
			if !noBrowser {
				opts.OpenBrowser = openBrowser
			}
			cfg, err := cli.Login(cmd.Context(), opts)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Logged in as %s; certificate valid until %s\n", cfg.Username, cfg.ExpiresAt.Local().Format("2006-01-02 15:04"))
			return nil
		},
	}
	login.Flags().StringVar(&server, "server", "", "k12r URL, e.g. https://k12r.example.com")
	login.Flags().StringVar(&caFile, "ca-file", "", "CA bundle that verifies the server (default: system roots)")
	login.Flags().BoolVar(&noBrowser, "no-browser", false, "only print the login URL")

	clusters := &cobra.Command{
		Use:   "clusters",
		Short: "List the clusters you can access",
		RunE: func(cmd *cobra.Command, _ []string) error {
			api, err := newAPI(paths)
			if err != nil {
				return err
			}
			items, err := api.Clusters(cmd.Context())
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tSTATUS\tDISPLAY NAME")
			for _, c := range items {
				fmt.Fprintf(tw, "%s\t%s\t%s\n", c.Name, c.Phase, c.DisplayName)
			}
			return tw.Flush()
		},
	}

	use := &cobra.Command{
		Use:   "use <cluster>",
		Short: "Add the cluster to your kubeconfig and switch to it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			api, cfg, err := cli.NewAPI(p)
			if err != nil {
				return err
			}
			items, err := api.Clusters(cmd.Context())
			if err != nil {
				return err
			}
			for _, c := range items {
				if c.Name == args[0] {
					name, err := cli.UseCluster(kubeconfig, p, cfg, c)
					if err != nil {
						return err
					}
					fmt.Fprintf(cmd.OutOrStdout(), "Switched to context %q\n", name)
					return nil
				}
			}
			return fmt.Errorf("cluster %q not found or not accessible: see `k12r clusters`", args[0])
		},
	}

	logout := &cobra.Command{
		Use:   "logout",
		Short: "Remove your certificate and the k12r kubeconfig entries",
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			if err := cli.Logout(p, kubeconfig); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Logged out")
			return nil
		},
	}

	passwd := &cobra.Command{
		Use:   "passwd",
		Short: "Change your local password",
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			api, cfg, err := cli.NewAPI(p)
			if err != nil {
				return err
			}
			in := newPrompter(cmd.InOrStdin(), cmd.ErrOrStderr())
			current, err := in.secret("Current password: ")
			if err != nil {
				return err
			}
			next, err := in.newPassword()
			if err != nil {
				return err
			}
			if err := api.SetPassword(cmd.Context(), cfg.Username, apitypes.PasswordChange{Password: next, CurrentPassword: current}); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Password changed")
			return nil
		},
	}

	setPassword := &cobra.Command{
		Use:   "set-password <user>",
		Short: "Set a local user's password (admins only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := newAPI(paths)
			if err != nil {
				return err
			}
			next, err := newPrompter(cmd.InOrStdin(), cmd.ErrOrStderr()).newPassword()
			if err != nil {
				return err
			}
			if err := api.SetPassword(cmd.Context(), args[0], apitypes.PasswordChange{Password: next}); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Password set for %s\n", args[0])
			return nil
		},
	}
	admin := &cobra.Command{Use: "admin", Short: "Administrative commands"}
	admin.AddCommand(setPassword)

	cmds := []*cobra.Command{login, clusters, use, logout, passwd, admin}
	for _, c := range []*cobra.Command{use, logout} {
		c.Flags().StringVar(&kubeconfig, "kubeconfig", "", "kubeconfig file (default: $KUBECONFIG or ~/.kube/config)")
	}
	return cmds
}

func newAPI(paths func() (cli.Paths, error)) (*cli.API, error) {
	p, err := paths()
	if err != nil {
		return nil, err
	}
	api, _, err := cli.NewAPI(p)
	return api, err
}

// prompter reads passwords from the terminal without echo, or one per line
// from stdin when it is not a terminal (scripts, tests).
type prompter struct {
	in    io.Reader
	lines *bufio.Scanner
	out   io.Writer
}

func newPrompter(in io.Reader, out io.Writer) *prompter {
	return &prompter{in: in, lines: bufio.NewScanner(in), out: out}
}

func (p *prompter) secret(prompt string) (string, error) {
	if f, ok := p.in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(p.out, prompt)
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(p.out)
		return string(b), err
	}
	if !p.lines.Scan() {
		if err := p.lines.Err(); err != nil {
			return "", err
		}
		return "", io.ErrUnexpectedEOF
	}
	return strings.TrimRight(p.lines.Text(), "\r"), nil
}

func (p *prompter) newPassword() (string, error) {
	first, err := p.secret("New password: ")
	if err != nil {
		return "", err
	}
	again, err := p.secret("Repeat new password: ")
	if err != nil {
		return "", err
	}
	if first != again {
		return "", errors.New("passwords do not match")
	}
	return first, nil
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(context.Background(), "open", url)
	case "windows":
		cmd = exec.CommandContext(context.Background(), "rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.CommandContext(context.Background(), "xdg-open", url)
	}
	return cmd.Start()
}
```

Em `cmd/k12r/main.go`, depois de registrar `manager` e `agent`: `root.AddCommand(cliCommands()...)`. Torne `golang.org/x/term` dependência direta:

```bash
go get golang.org/x/term
go mod tidy
```

- [ ] **Step 9: Conferir os comandos**

Run: `go build -o bin/k12r ./cmd/k12r && bin/k12r --help && bin/k12r admin set-password --help`
Expected: `login`, `clusters`, `use`, `logout`, `passwd`, `admin` listados; `K12R_HOME=$(mktemp -d) bin/k12r clusters` falha com "not logged in: run `k12r login --server <url>`".

- [ ] **Step 10: Commit**

```bash
make lint-fix
git add internal/cli cmd/k12r go.mod go.sum
git commit -m "feat(cli): add browser login, kubeconfig integration and password commands

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 12: Montagem — manager, agente e manifests

**Files:**
- Create: `internal/api/httpserver.go`, `internal/app/manager.go`
- Modify: `cmd/k12r/manager.go` (flags e uso de `app.Setup`), `cmd/k12r/agent.go` (`WithKubeProxy`), `config/agent/rbac.yaml` (impersonate), `config/manager/manager.yaml` e `config/manager/kustomization.yaml` (portas e Service), `config/default/manager_metrics_patch.yaml`, `config/default/metrics_service.yaml`, `config/network-policy/allow-metrics-traffic.yaml` (métricas em `:8444`)
- Test: `internal/api/httpserver_test.go`

**Interfaces:**
- Consumes: tudo das Tasks 2–10; `tunnel.Server`, `tunnel.NewRegistry`, `fleet.New`, `fleet.SecretAuthenticator`, `controller.Setup` (Fase 2); `pki.EnsureCA`.
- Produces:
  - `type api.HTTPServer struct { Addr string; Listener net.Listener; Handler http.Handler; TLS *tls.Config; Log logr.Logger }` — `manager.Runnable`; `Start(ctx)` serve TLS e faz shutdown gracioso (10s) quando `ctx` termina; `NeedLeaderElection() bool` = false.
  - `type app.Options struct` (abaixo) e `func app.Setup(ctx context.Context, mgr manager.Manager, setupClient client.Client, db *store.Store, o Options) (*Components, error)` — cria a CA, o servidor do túnel, o fleet, os controllers, o audit, o janitor, o admin inicial e o servidor HTTPS; adiciona tudo ao `mgr`. `type app.Components struct { CA *pki.CA; Registry *tunnel.Registry; Audit *audit.Writer }`. Usado pelo comando `manager` e pelo teste de integração da Task 13.
  - Flags novas do `k12r manager`: `--listen-address` (`:8443`), `--external-url` (env `K12R_EXTERNAL_URL`, padrão `https://localhost:8443`), `--server-hostnames` (`localhost,127.0.0.1`), `--tls-cert-file`/`--tls-key-file`, `--cert-ttl` (`8h`), `--session-ttl` (`12h`), `--audit-retention` (`2160h` = 90 dias), `--audit-fail-closed` (false), `--oidc-issuer-url` (env `K12R_OIDC_ISSUER_URL`), `--oidc-client-id` (env `K12R_OIDC_CLIENT_ID`), segredo só por env `K12R_OIDC_CLIENT_SECRET`, `--oidc-groups-claim` (`groups`), `--oidc-auto-provision` (true), `--oidc-scopes` (`openid,email,profile`).

- [ ] **Step 1: Teste do servidor HTTPS (falha)**

`internal/api/httpserver_test.go`:

```go
package api_test

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/go-logr/logr"

	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/pki"
)

func TestHTTPServerServesTLSAndStops(t *testing.T) {
	now := time.Now()
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := ca.IssueServerCert([]string{"127.0.0.1"}, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &api.HTTPServer{
		Listener: lis,
		Handler:  http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }),
		TLS:      &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		Log:      logr.Discard(),
	}
	if srv.NeedLeaderElection() {
		t.Fatal("the HTTP server must run on every replica")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Start(ctx) }()

	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: ca.CertPool(), MinVersion: tls.VersionTLS12}}}
	var resp *http.Response
	for i := 0; i < 50; i++ {
		if resp, err = c.Get("https://" + lis.Addr().String()); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "ok" {
		t.Fatalf("body = %q", body)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Start returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop")
	}
}
```

Run: `go test ./internal/api/ -run TestHTTPServer` → FAIL (`api.HTTPServer` indefinido).

- [ ] **Step 2: Implementar `internal/api/httpserver.go`**

```go
package api

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/go-logr/logr"
)

// HTTPServer serves the API, the login pages and the kube proxy over TLS.
type HTTPServer struct {
	Addr     string
	Listener net.Listener // optional; overrides Addr (tests)
	Handler  http.Handler
	TLS      *tls.Config
	Log      logr.Logger
}

// NeedLeaderElection is false: every replica serves users.
func (s *HTTPServer) NeedLeaderElection() bool { return false }

func (s *HTTPServer) Start(ctx context.Context) error {
	lis := s.Listener
	if lis == nil {
		var err error
		if lis, err = net.Listen("tcp", s.Addr); err != nil {
			return err
		}
	}
	srv := &http.Server{
		Handler:           s.Handler,
		TLSConfig:         s.TLS,
		ReadHeaderTimeout: 10 * time.Second,
		// No WriteTimeout: watches and exec sessions are long-lived.
		IdleTimeout: 2 * time.Minute,
		ErrorLog:    nil,
	}
	errs := make(chan error, 1)
	go func() { errs <- srv.Serve(tls.NewListener(lis, s.TLS)) }()
	s.Log.Info("Serving HTTPS", "address", lis.Addr().String())
	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}
```

`http.Server.Shutdown` não espera conexões sequestradas (exec, port-forward): elas morrem com o processo, como esperado.

Run: `go test ./internal/api/ -run TestHTTPServer` → PASS.

- [ ] **Step 3: `internal/app/manager.go`**

```go
// Package app assembles the k12r manager from its parts.
package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/url"
	"time"

	"github.com/go-logr/logr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/controller"
	"github.com/lbernardo/k12r/internal/fleet"
	"github.com/lbernardo/k12r/internal/pki"
	"github.com/lbernardo/k12r/internal/proxy"
	"github.com/lbernardo/k12r/internal/store"
	"github.com/lbernardo/k12r/internal/tunnel"
)

// Options configures the manager's components.
type Options struct {
	Namespace string

	TunnelAddr      string
	TunnelListener  net.Listener // optional, overrides TunnelAddr
	TunnelHostnames []string

	ListenAddr      string
	Listener        net.Listener // optional, overrides ListenAddr
	ExternalURL     *url.URL
	ServerHostnames []string
	// TLSCert, when set, replaces the CA-issued server certificate; it is
	// assumed to be publicly trusted, so no server CA goes into kubeconfigs.
	TLSCert *tls.Certificate

	CertTTL         time.Duration
	SessionTTL      time.Duration
	AuditRetention  time.Duration
	AuditFailClosed bool
	OIDC            *auth.OIDCConfig // nil disables single sign-on

	Log logr.Logger
}

// Components exposes what tests need to reach.
type Components struct {
	CA       *pki.CA
	Registry *tunnel.Registry
	Audit    *audit.Writer
}

// Setup creates every component and adds it to mgr. setupClient must not be
// cache-backed: it is used before the manager starts.
func Setup(ctx context.Context, mgr manager.Manager, setupClient client.Client, db *store.Store, o Options) (*Components, error) {
	if o.ExternalURL == nil {
		return nil, errors.New("app: ExternalURL is required")
	}
	log := o.Log
	if log.GetSink() == nil {
		log = logr.Discard()
	}
	now := time.Now()

	ca, err := pki.EnsureCA(ctx, setupClient, o.Namespace, now)
	if err != nil {
		return nil, fmt.Errorf("ensure CA: %w", err)
	}

	// Tunnel and fleet (Phase 2).
	tunnelCert, err := ca.IssueServerCert(o.TunnelHostnames, 365*24*time.Hour, now)
	if err != nil {
		return nil, fmt.Errorf("issue tunnel certificate: %w", err)
	}
	registry := tunnel.NewRegistry()
	fl := fleet.New(mgr.GetClient(), registry, fleet.Options{Log: log.WithName("fleet")})
	registry.SetHooks(fl.OnConnect, fl.OnDisconnect)
	if err := mgr.Add(fl); err != nil {
		return nil, fmt.Errorf("add fleet: %w", err)
	}
	if err := mgr.Add(&tunnel.Server{
		Addr:     o.TunnelAddr,
		Listener: o.TunnelListener,
		TLS:      &tls.Config{Certificates: []tls.Certificate{tunnelCert}, MinVersion: tls.VersionTLS13},
		Auth:     fleet.SecretAuthenticator{Reader: mgr.GetClient(), Namespace: o.Namespace},
		Registry: registry,
		Log:      log.WithName("tunnel"),
	}); err != nil {
		return nil, fmt.Errorf("add tunnel server: %w", err)
	}
	if err := controller.Setup(mgr, controller.Options{Namespace: o.Namespace, Publisher: fl}); err != nil {
		return nil, err
	}

	// Audit and housekeeping.
	writer := audit.NewWriter(audit.PGSink{Pool: db.Pool}, audit.WriterOptions{Log: log.WithName("audit")})
	if err := mgr.Add(writer); err != nil {
		return nil, fmt.Errorf("add audit writer: %w", err)
	}
	sessions := &auth.PGSessions{Pool: db.Pool, TTL: o.SessionTTL}
	if err := mgr.Add(&store.Janitor{
		Interval: time.Hour,
		Jobs: map[string]func(context.Context) (int64, error){
			"audit-retention":  audit.PruneJob(db.Pool, o.AuditRetention, time.Now),
			"expired-sessions": sessions.DeleteExpired,
		},
		Log: log.WithName("janitor"),
	}); err != nil {
		return nil, fmt.Errorf("add janitor: %w", err)
	}

	// Local accounts.
	created, err := auth.EnsureInitialAdmin(ctx, setupClient, &auth.Credentials{Client: setupClient, Namespace: o.Namespace}, o.Namespace)
	if err != nil {
		return nil, fmt.Errorf("initial admin: %w", err)
	}
	if created {
		log.Info("Created initial admin; its password is in a Secret", "user", auth.InitialAdminName, "secret", o.Namespace+"/"+auth.InitialAdminSecret)
	}

	var oidcClient *auth.OIDC
	if o.OIDC != nil {
		cfg := *o.OIDC
		cfg.RedirectURL = o.ExternalURL.JoinPath("auth/oidc/callback").String()
		if oidcClient, err = auth.NewOIDC(ctx, cfg); err != nil {
			return nil, fmt.Errorf("OIDC provider: %w", err)
		}
	}

	// HTTPS: login pages, API and kube proxy.
	serverCA := ca.CertPEM
	serverCert := o.TLSCert
	if serverCert == nil {
		issued, err := ca.IssueServerCert(o.ServerHostnames, 365*24*time.Hour, now)
		if err != nil {
			return nil, fmt.Errorf("issue server certificate: %w", err)
		}
		serverCert = &issued
	} else {
		serverCA = nil
	}
	var auditHealthy func() bool
	if o.AuditFailClosed {
		auditHealthy = writer.Healthy
	}
	kubeProxy := &proxy.Handler{
		Auth:         &auth.Authenticator{Reader: mgr.GetClient(), Sessions: sessions},
		Tunnels:      registry,
		Audit:        writer,
		AuditHealthy: auditHealthy,
		Log:          log.WithName("proxy"),
	}
	handler, err := api.New(api.Config{
		Client:      mgr.GetClient(),
		Credentials: &auth.Credentials{Client: mgr.GetClient(), Namespace: o.Namespace},
		Sessions:    sessions,
		CA:          ca,
		ServerCA:    serverCA,
		ExternalURL: o.ExternalURL,
		CertTTL:     o.CertTTL,
		OIDC:        oidcClient,
		Audit:       writer,
		Proxy:       kubeProxy,
		Log:         log.WithName("api"),
	})
	if err != nil {
		return nil, err
	}
	if err := mgr.Add(&api.HTTPServer{
		Addr:     o.ListenAddr,
		Listener: o.Listener,
		Handler:  handler,
		TLS: &tls.Config{
			Certificates: []tls.Certificate{*serverCert},
			ClientCAs:    ca.CertPool(),
			ClientAuth:   tls.VerifyClientCertIfGiven,
			MinVersion:   tls.VersionTLS12,
			NextProtos:   []string{"h2", "http/1.1"},
		},
		Log: log.WithName("https"),
	}); err != nil {
		return nil, fmt.Errorf("add HTTPS server: %w", err)
	}
	return &Components{CA: ca, Registry: registry, Audit: writer}, nil
}
```

Notas:
- `PGSessions.Now` nil usa `time.Now` (Task 4). `TTL` zero usa `DefaultSessionTTL`.
- `kubectl exec` usa WebSocket (HTTP/1.1 Upgrade) em clientes recentes; com ALPN `h2` o Go só negocia HTTP/2 se o cliente pedir, e os clientes do Kubernetes pedem HTTP/1.1 para upgrades. Nada a fazer aqui.

- [ ] **Step 4: `cmd/k12r/manager.go`**

Substitua `managerOptions`, as flags e `runManager`:

```go
type managerOptions struct {
	metricsAddr          string
	probeAddr            string
	secureMetrics        bool
	enableLeaderElection bool
	namespace            string
	databaseURL          string
	tunnelAddr           string
	tunnelHostnames      []string
	listenAddr           string
	externalURL          string
	serverHostnames      []string
	tlsCertFile          string
	tlsKeyFile           string
	certTTL              time.Duration
	sessionTTL           time.Duration
	auditRetention       time.Duration
	auditFailClosed      bool
	oidcIssuerURL        string
	oidcClientID         string
	oidcGroupsClaim      string
	oidcAutoProvision    bool
	oidcScopes           []string
	zap                  zap.Options
}
```

Depois das flags existentes:

```go
	f.StringVar(&o.listenAddr, "listen-address", ":8443", "HTTPS address for the web UI, API and kube proxy")
	f.StringVar(&o.externalURL, "external-url", envOr("K12R_EXTERNAL_URL", "https://localhost:8443"), "URL users reach k12r at (env K12R_EXTERNAL_URL)")
	f.StringSliceVar(&o.serverHostnames, "server-hostnames", []string{"localhost", "127.0.0.1"}, "DNS names / IPs placed in the CA-issued HTTPS certificate")
	f.StringVar(&o.tlsCertFile, "tls-cert-file", "", "HTTPS certificate (PEM); default: issued by the k12r CA")
	f.StringVar(&o.tlsKeyFile, "tls-key-file", "", "Private key for --tls-cert-file")
	f.DurationVar(&o.certTTL, "cert-ttl", 8*time.Hour, "Lifetime of user client certificates")
	f.DurationVar(&o.sessionTTL, "session-ttl", 12*time.Hour, "Lifetime of browser sessions")
	f.DurationVar(&o.auditRetention, "audit-retention", 90*24*time.Hour, "How long audit events are kept")
	f.BoolVar(&o.auditFailClosed, "audit-fail-closed", false, "Refuse kube requests while audit events cannot be written")
	f.StringVar(&o.oidcIssuerURL, "oidc-issuer-url", os.Getenv("K12R_OIDC_ISSUER_URL"), "OpenID Connect issuer; empty disables SSO (env K12R_OIDC_ISSUER_URL)")
	f.StringVar(&o.oidcClientID, "oidc-client-id", os.Getenv("K12R_OIDC_CLIENT_ID"), "OIDC client ID (env K12R_OIDC_CLIENT_ID); the secret comes from K12R_OIDC_CLIENT_SECRET")
	f.StringVar(&o.oidcGroupsClaim, "oidc-groups-claim", "groups", "ID token claim holding the user's groups")
	f.BoolVar(&o.oidcAutoProvision, "oidc-auto-provision", true, "Create a User on the first SSO login")
	f.StringSliceVar(&o.oidcScopes, "oidc-scopes", []string{"openid", "email", "profile"}, "OIDC scopes")
```

E `runManager`, a partir de `setupClient` (o trecho de CA, túnel, fleet e controllers sai daqui e passa a viver em `app.Setup`):

```go
	setupClient, err := client.New(mgr.GetConfig(), client.Options{Scheme: scheme})
	if err != nil {
		return fmt.Errorf("create setup client: %w", err)
	}
	ext, err := url.Parse(o.externalURL)
	if err != nil || ext.Scheme != "https" || ext.Host == "" {
		return fmt.Errorf("--external-url must be an https URL, got %q", o.externalURL)
	}
	appOpts := app.Options{
		Namespace:       o.namespace,
		TunnelAddr:      o.tunnelAddr,
		TunnelHostnames: o.tunnelHostnames,
		ListenAddr:      o.listenAddr,
		ExternalURL:     ext,
		ServerHostnames: o.serverHostnames,
		CertTTL:         o.certTTL,
		SessionTTL:      o.sessionTTL,
		AuditRetention:  o.auditRetention,
		AuditFailClosed: o.auditFailClosed,
		Log:             ctrl.Log,
	}
	if o.tlsCertFile != "" || o.tlsKeyFile != "" {
		cert, err := tls.LoadX509KeyPair(o.tlsCertFile, o.tlsKeyFile)
		if err != nil {
			return fmt.Errorf("load --tls-cert-file/--tls-key-file: %w", err)
		}
		appOpts.TLSCert = &cert
	}
	if o.oidcIssuerURL != "" {
		if o.oidcClientID == "" {
			return errors.New("--oidc-client-id is required with --oidc-issuer-url")
		}
		appOpts.OIDC = &auth.OIDCConfig{
			IssuerURL:     o.oidcIssuerURL,
			ClientID:      o.oidcClientID,
			ClientSecret:  os.Getenv("K12R_OIDC_CLIENT_SECRET"),
			Scopes:        o.oidcScopes,
			GroupsClaim:   o.oidcGroupsClaim,
			AutoProvision: o.oidcAutoProvision,
		}
	}
	if _, err := app.Setup(ctx, mgr, setupClient, db, appOpts); err != nil {
		return err
	}
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return fmt.Errorf("add healthz check: %w", err)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		return fmt.Errorf("add readyz check: %w", err)
	}

	setupLog.Info("Starting manager", "namespace", o.namespace, "externalURL", ext.String())
	return mgr.Start(ctx)
}
```

Imports: acrescente `net/url`, `internal/app`, `internal/auth`; remova `internal/controller` **só se** `controller.CacheOptions` não for mais usado (ele continua sendo usado em `ctrl.Options`), e remova `internal/fleet`, `internal/pki`, `internal/tunnel`.

- [ ] **Step 5: Agente com o proxy kube**

Em `cmd/k12r/agent.go`, troque a linha do `handler`:

```go
	kubeProxy, err := agent.NewKubeProxy(cfg)
	if err != nil {
		return fmt.Errorf("create kube proxy: %w", err)
	}
	handler := agent.NewHandler(&agent.Applier{Client: c, FieldOwner: "k12r-agent"}, info, agent.WithKubeProxy(kubeProxy))
```

Em `config/agent/rbac.yaml`, acrescente à `ClusterRole` `k12r-agent`:

```yaml
# The manager sends user requests with Impersonate-User: k12r:<user> and
# Impersonate-Group: k12r:<group>; the API server then applies the RoleBindings
# the agent created for those subjects.
- apiGroups: [""]
  resources: [users, groups]
  verbs: [impersonate]
```

(Kubernetes não permite restringir `impersonate` por prefixo. O agente só recebe requisições do manager pelo túnel autenticado e o manager reescreve todos os cabeçalhos `Impersonate-*`; o risco fica concentrado no manager, que é quem decide a identidade.)

- [ ] **Step 6: Manifests do manager**

1. Métricas saem da 8443, que agora é a porta dos usuários: em `config/default/manager_metrics_patch.yaml` troque `--metrics-bind-address=:8443` por `--metrics-bind-address=:8444`; em `config/default/metrics_service.yaml` `port`/`targetPort` 8443 → 8444; em `config/network-policy/allow-metrics-traffic.yaml` `port: 8443` → `8444`.
2. Em `config/manager/manager.yaml`, nas `ports` do container:

```yaml
        - containerPort: 8443
          name: https
          protocol: TCP
        - containerPort: 7443
          name: tunnel
          protocol: TCP
```

e acrescente ao `env` (a flag `--external-url` lê essa variável por padrão):

```yaml
        - name: K12R_EXTERNAL_URL
          value: https://localhost:8443
```

3. Crie `config/manager/service.yaml` (com o `namePrefix: k12r-` do kustomize vira `k12r-server`) e liste-o em `config/manager/kustomization.yaml` (`resources: [manager.yaml, service.yaml]`):

```yaml
apiVersion: v1
kind: Service
metadata:
  name: server
  namespace: system
  labels:
    app.kubernetes.io/name: k12r
    app.kubernetes.io/managed-by: kustomize
spec:
  selector:
    control-plane: controller-manager
    app.kubernetes.io/name: k12r
  ports:
  - name: https
    port: 443
    targetPort: https
  - name: tunnel
    port: 7443
    targetPort: tunnel
```

- [ ] **Step 7: Regenerar e validar**

```bash
make manifests generate
make lint-fix
make test
go build -o bin/k12r ./cmd/k12r && bin/k12r manager --help | grep -E "listen-address|oidc-issuer-url|audit-fail-closed"
bin/kustomize build config/default | grep -E "8443|8444|7443"
```

Expected: testes PASS; `config/rbac/role.yaml` agora inclui `secrets` com `create;update;patch` e `users` com `create` (marcadores da Task 4); o build do kustomize mostra 8444 para métricas e 8443/7443 no Deployment e no Service `k12r-server`.

- [ ] **Step 8: Commit**

```bash
git add internal/api/httpserver.go internal/api/httpserver_test.go internal/app cmd/k12r config
git commit -m "feat: wire auth, API, kube proxy and audit into the manager

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 13: Teste de integração ponta a ponta

**Files:**
- Modify: `internal/integration/agent_tunnel_test.go` (TestMain: CRDs + Postgres)
- Create: `internal/integration/access_test.go`

**Interfaces:**
- Consumes: `app.Setup`, `app.Options`, `app.Components` (Task 12); `cli.Login`, `cli.NewAPI`, `cli.UseCluster`, `cli.Paths` (Task 11); `agent.NewHandler`, `agent.WithKubeProxy`, `agent.NewKubeProxy` (Task 10); `storetest.Start` (Task 2); `auth.InitialAdminSecret`, `auth.Credentials` (Tasks 4–5); `controller.CacheOptions`, `controller.AgentTokenSecretName` (Fases 1–2).
- Produces: nada além do teste. Ele prova o fluxo completo: manager real (controllers, API, proxy, audit em Postgres) + agente real pelo túnel + login da CLI + `client-go` com o kubeconfig gerado, contra um apiserver real (envtest, com autorização RBAC) que faz o papel tanto do cluster do manager quanto do cluster de destino `dev`.

O mesmo envtest serve de cluster do manager e de cluster de destino: o agente aplica os RoleBindings nele e o apiserver avalia a impersonation `k12r:<user>`. Um segundo cluster, `echo`, tem um agente cujo proxy aponta para um servidor que só aceita upgrades, para provar exec/attach sem depender de kubelet.

- [ ] **Step 1: TestMain com CRDs e Postgres**

Em `internal/integration/agent_tunnel_test.go`, troque as variáveis e o `TestMain`:

```go
var (
	target  client.Client
	restCfg *rest.Config
	db      *store.Store
)

func TestMain(m *testing.M) {
	ctx := context.Background()
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := env.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, "start envtest:", err)
		os.Exit(1)
	}
	restCfg = cfg
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	target, err = client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		fmt.Fprintln(os.Stderr, "create client:", err)
		os.Exit(1)
	}
	var stopDB func()
	db, stopDB, err = storetest.Start(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "start postgres:", err)
		_ = env.Stop()
		os.Exit(1)
	}
	code := m.Run()
	stopDB()
	_ = env.Stop()
	os.Exit(code)
}
```

Imports novos: `path/filepath`, `k8s.io/client-go/rest`, `github.com/lbernardo/k12r/internal/store`, `github.com/lbernardo/k12r/internal/store/storetest`. `TestAgentSyncsRBACThroughTunnel` não muda.

Run: `go test ./internal/integration/...` → PASS (o teste da Fase 2 continua verde com os CRDs instalados).

- [ ] **Step 2: Escrever `internal/integration/access_test.go`**

```go
package integration

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlconfig "sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/agent"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/app"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/cli"
	"github.com/lbernardo/k12r/internal/controller"
	"github.com/lbernardo/k12r/internal/tunnel"
)

const ns = "k12r-system"

func waitUntil(t *testing.T, timeout time.Duration, what string, check func() error) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var err error
	for time.Now().Before(deadline) {
		if err = check(); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s: %v", what, err)
}

// upsert creates obj, or replaces the spec of an existing one, so the test can
// run repeatedly (-count=N) against the same API server.
func upsert(ctx context.Context, t *testing.T, c client.Client, obj client.Object) {
	t.Helper()
	err := c.Create(ctx, obj)
	if !apierrors.IsAlreadyExists(err) {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	existing := obj.DeepCopyObject().(client.Object)
	if err := c.Get(ctx, client.ObjectKeyFromObject(obj), existing); err != nil {
		t.Fatal(err)
	}
	obj.SetResourceVersion(existing.GetResourceVersion())
	if err := c.Update(ctx, obj); err != nil {
		t.Fatal(err)
	}
}

type stack struct {
	k8s     client.Client
	url     *url.URL
	caFile  string
	tunnel  string
	comps   *app.Components
}

// startManager runs the whole manager in-process on random ports.
func startManager(ctx context.Context, t *testing.T) *stack {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	k8s, err := client.New(restCfg, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	if err := k8s.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil && !apierrors.IsAlreadyExists(err) {
		t.Fatal(err)
	}
	mgr, err := ctrl.NewManager(restCfg, ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
		Cache:                  controller.CacheOptions(ns),
		Controller:             ctrlconfig.Controller{SkipNameValidation: ptr.To(true)},
	})
	if err != nil {
		t.Fatal(err)
	}
	httpLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tunnelLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ext, _ := url.Parse("https://" + httpLis.Addr().String())
	comps, err := app.Setup(ctx, mgr, k8s, db, app.Options{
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
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = mgr.Start(ctx) }()

	caFile := filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(caFile, comps.CA.CertPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return &stack{k8s: k8s, url: ext, caFile: caFile, tunnel: tunnelLis.Addr().String(), comps: comps}
}

// startAgent connects an agent for cluster whose kube proxy targets kubeCfg.
func (s *stack) startAgent(ctx context.Context, t *testing.T, cluster string, kubeCfg *rest.Config) {
	t.Helper()
	upsert(ctx, t, s.k8s, &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: cluster}})
	var token corev1.Secret
	waitUntil(t, 15*time.Second, "agent token for "+cluster, func() error {
		c := &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: cluster}}
		return s.k8s.Get(ctx, types.NamespacedName{Namespace: ns, Name: controller.AgentTokenSecretName(c)}, &token)
	})
	kubeProxy, err := agent.NewKubeProxy(kubeCfg)
	if err != nil {
		t.Fatal(err)
	}
	handler := agent.NewHandler(&agent.Applier{Client: target, FieldOwner: "k12r-agent"},
		func(context.Context) (agentapi.Info, error) {
			return agentapi.Info{KubernetesVersion: "v-envtest", AgentVersion: "test"}, nil
		}, agent.WithKubeProxy(kubeProxy))
	go func() {
		_ = tunnel.Serve(ctx, tunnel.ClientConfig{
			Address: s.tunnel, Cluster: cluster, Token: string(token.Data["token"]),
			TLS:        &tls.Config{RootCAs: s.comps.CA.CertPool(), MinVersion: tls.VersionTLS13},
			MinBackoff: 100 * time.Millisecond,
		}, handler, logr.Discard())
	}()
	waitUntil(t, 15*time.Second, cluster+" connected", func() error {
		var c v1alpha1.Cluster
		if err := s.k8s.Get(ctx, types.NamespacedName{Name: cluster}, &c); err != nil {
			return err
		}
		if c.Status.Phase != v1alpha1.ClusterPhaseConnected {
			return fmt.Errorf("phase %q", c.Status.Phase)
		}
		return nil
	})
}

// login signs in through the real login page, like a browser would, and
// runs the CLI flow.
func (s *stack) login(ctx context.Context, t *testing.T, username, password string) cli.Paths {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{
		Jar: jar,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: s.comps.CA.CertPool(), MinVersion: tls.VersionTLS12}},
	}
	open := func(loginURL string) error {
		go func() {
			// /cli/login → 303 /login?next=… (no session yet).
			resp, err := browser.Get(loginURL)
			if err != nil {
				t.Errorf("open login page: %v", err)
				return
			}
			resp.Body.Close()
			next := resp.Request.URL.Query().Get("next")
			// POST /login → 303 next → 303 http://127.0.0.1:<port>/callback.
			resp, err = browser.PostForm(s.url.JoinPath("login").String(), url.Values{
				"username": {username}, "password": {password}, "next": {next},
			})
			if err != nil {
				t.Errorf("submit login form: %v", err)
				return
			}
			resp.Body.Close()
		}()
		return nil
	}
	paths := cli.Paths{Dir: t.TempDir()}
	if _, err := cli.Login(ctx, cli.LoginOptions{
		Server: s.url.String(), CAFile: s.caFile, Paths: paths, OpenBrowser: open,
		Out: &strings.Builder{}, Timeout: 20 * time.Second,
	}); err != nil {
		t.Fatalf("login as %s: %v", username, err)
	}
	return paths
}

func kubeClient(t *testing.T, kubeconfig string) *kubernetes.Clientset {
	t.Helper()
	cfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// echoUpgrades accepts any upgrade and echoes bytes back, standing in for a
// kubelet exec stream.
func echoUpgrades(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !agentapi.IsUpgrade(r.Header) {
			http.Error(w, "upgrade required", http.StatusUpgradeRequired)
			return
		}
		conn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: k12r-echo\r\n\r\n")
		_ = brw.Flush()
		line, err := brw.ReadString('\n')
		if err == nil {
			_, _ = conn.Write([]byte(line))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func countAudit(ctx context.Context, t *testing.T, where string, args ...any) int {
	t.Helper()
	var n int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE "+where, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestUserAccessThroughProxy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := startManager(ctx, t)
	s.startAgent(ctx, t, "dev", restCfg)
	s.startAgent(ctx, t, "echo", &rest.Config{Host: echoUpgrades(t).URL})
	upsert(ctx, t, s.k8s, &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "prod"}})

	for _, n := range []string{"team-a", "team-b"} {
		if err := target.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: n}}); err != nil && !apierrors.IsAlreadyExists(err) {
			t.Fatal(err)
		}
	}
	upsert(ctx, t, s.k8s, &v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: "pods-read"},
		Spec: v1alpha1.RolePermissionSpec{
			Clusters:   v1alpha1.ClusterSelection{Names: []string{"dev", "echo"}},
			Namespaces: []string{"team-a"},
			Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods", "pods/exec"}, Verbs: []string{"get", "list", "watch", "create"}}},
		},
	})
	upsert(ctx, t, s.k8s, &v1alpha1.Group{
		ObjectMeta: metav1.ObjectMeta{Name: "devs"},
		Spec:       v1alpha1.GroupSpec{Members: []string{"alice"}, RolePermissions: []string{"pods-read"}},
	})
	alice := &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: "alice"},
		Spec:       v1alpha1.UserSpec{Email: "alice@example.com", AuthProvider: v1alpha1.AuthProviderLocal},
	}
	upsert(ctx, t, s.k8s, alice)

	// The admin bootstrapped by the manager sets alice's password via the CLI API.
	var initial corev1.Secret
	if err := s.k8s.Get(ctx, types.NamespacedName{Namespace: ns, Name: auth.InitialAdminSecret}, &initial); err != nil {
		t.Fatal(err)
	}
	adminPaths := s.login(ctx, t, string(initial.Data["username"]), string(initial.Data["password"]))
	adminAPI, _, err := cli.NewAPI(adminPaths)
	if err != nil {
		t.Fatal(err)
	}
	if err := adminAPI.SetPassword(ctx, "alice", apitypes.PasswordChange{Password: "alice-passw0rd!"}); err != nil {
		t.Fatal(err)
	}

	alicePaths := s.login(ctx, t, "alice", "alice-passw0rd!")
	aliceAPI, aliceCfg, err := cli.NewAPI(alicePaths)
	if err != nil {
		t.Fatal(err)
	}
	var dev apitypes.Cluster
	waitUntil(t, 15*time.Second, "alice sees dev and echo, not prod", func() error {
		items, err := aliceAPI.Clusters(ctx)
		if err != nil {
			return err
		}
		var names []string
		for _, c := range items {
			names = append(names, c.Name)
			if c.Name == "dev" {
				dev = c
			}
		}
		if strings.Join(names, ",") != "dev,echo" {
			return fmt.Errorf("clusters = %v", names)
		}
		return nil
	})
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	if _, err := cli.UseCluster(kubeconfig, alicePaths, aliceCfg, dev); err != nil {
		t.Fatal(err)
	}
	cs := kubeClient(t, kubeconfig)

	// Allowed: list pods in team-a (after the agent applied the RoleBinding).
	waitUntil(t, 90*time.Second, "alice can list pods in team-a", func() error {
		_, err := cs.CoreV1().Pods("team-a").List(ctx, metav1.ListOptions{})
		return err
	})
	// Denied by the target API server: a namespace without a binding.
	if _, err := cs.CoreV1().Pods("team-b").List(ctx, metav1.ListOptions{}); !apierrors.IsForbidden(err) {
		t.Fatalf("team-b: want Forbidden, got %v", err)
	}

	// Watch streams through the proxy and the tunnel.
	w, err := cs.CoreV1().Pods("team-a").Watch(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	podName := fmt.Sprintf("p-%d", time.Now().UnixNano())
	if err := target.Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: podName, Namespace: "team-a"},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "busybox"}}},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-w.ResultChan():
		if ev.Type != watch.Added {
			t.Fatalf("watch event %v", ev.Type)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no watch event")
	}
	w.Stop()

	// Denied by k12r itself: a cluster alice has no permission on.
	prodCfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	prodCfg.Host = s.url.JoinPath("k8s", "prod").String()
	prod, err := kubernetes.NewForConfig(prodCfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prod.CoreV1().Pods("team-a").List(ctx, metav1.ListOptions{}); !apierrors.IsForbidden(err) {
		t.Fatalf("prod: want Forbidden from k12r, got %v", err)
	}

	// exec-style upgrade through the echo cluster.
	cert, err := tls.LoadX509KeyPair(alicePaths.Cert(), alicePaths.Key())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := tls.Dial("tcp", s.url.Host, &tls.Config{
		RootCAs: s.comps.CA.CertPool(), Certificates: []tls.Certificate{cert},
		NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12,
	})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(conn, "GET /k8s/echo/api/v1/namespaces/team-a/pods/p/exec?container=c&command=sh HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: k12r-echo\r\n\r\n", s.url.Host)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade: %v %v", resp, err)
	}
	fmt.Fprint(conn, "hello\n")
	if line, err := br.ReadString('\n'); err != nil || line != "hello\n" {
		t.Fatalf("echo = %q, %v", line, err)
	}
	conn.Close()

	// Audit trail.
	waitUntil(t, 15*time.Second, "audit events", func() error {
		checks := []struct {
			where string
			args  []any
		}{
			{"type = 'auth.login' AND username = $1", []any{"alice"}},
			{"type = 'auth.certificate_issued' AND username = $1", []any{"alice"}},
			{"type = 'auth.password_changed' AND username = $1", []any{"admin"}},
			{"type = 'kube.request' AND username = $1 AND cluster = 'dev' AND verb = 'list' AND namespace = 'team-a' AND status_code = 200", []any{"alice"}},
			{"type = 'kube.request' AND username = $1 AND cluster = 'dev' AND namespace = 'team-b' AND status_code = 403", []any{"alice"}},
			{"type = 'kube.request' AND username = $1 AND cluster = 'prod' AND status_code = 403", []any{"alice"}},
			{"type = 'kube.watch.close' AND username = $1 AND cluster = 'dev'", []any{"alice"}},
			{"type = 'kube.session.start' AND username = $1 AND cluster = 'echo' AND details->'command' ? 'sh'", []any{"alice"}},
			{"type = 'kube.session.end' AND username = $1 AND cluster = 'echo'", []any{"alice"}},
		}
		for _, c := range checks {
			if countAudit(ctx, t, c.where, c.args...) == 0 {
				return fmt.Errorf("no audit event where %s", c.where)
			}
		}
		return nil
	})

	// Disabling alice cuts her off at k12r, without waiting for RBAC cleanup.
	var current v1alpha1.User
	if err := s.k8s.Get(ctx, types.NamespacedName{Name: "alice"}, &current); err != nil {
		t.Fatal(err)
	}
	current.Spec.Disabled = true
	if err := s.k8s.Update(ctx, &current); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 15*time.Second, "disabled alice is refused", func() error {
		_, err := cs.CoreV1().Pods("team-a").List(ctx, metav1.ListOptions{})
		var status apierrors.APIStatus
		if errors.As(err, &status) && status.Status().Code == http.StatusForbidden && strings.Contains(status.Status().Message, "disabled") {
			return nil
		}
		return fmt.Errorf("got %v", err)
	})
}
```

O `upsert` do User no começo do teste volta `Disabled` para `false`, então o teste pode rodar várias vezes no mesmo processo.

- [ ] **Step 3: Rodar**

Run: `KUBEBUILDER_ASSETS=$(pwd)/bin/k8s/1.36.2-darwin-arm64 go test ./internal/integration/... -run TestUserAccessThroughProxy -count=1 -v`
Expected: PASS (precisa de Docker para o Postgres). Depois, rode com `-count=2` para provar que o teste é repetível, e `make test` inteiro.

Se o passo "alice can list pods in team-a" estourar o tempo, olhe se o Cluster `dev` estava `Connected` antes de o Group ser criado: o publish do controller só alcança o agente conectado, e o ressync seguinte é em até 1 min (o timeout de 90s cobre esse caso).

- [ ] **Step 4: Commit**

```bash
git add internal/integration
git commit -m "test: cover login, kube proxy, impersonation and audit end to end

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---
### Task 14: Verificação manual no kind e README

**Files:**
- Modify: `README.md` (nova seção "Acesso de usuários")

**Interfaces:**
- Consumes: o binário `k12r` completo (Tasks 1–13).
- Produces: documentação; nenhuma API nova.

> **Antes de começar:** pergunte ao usuário se pode criar os dois clusters kind e o container do Postgres. Não crie nada sem o "sim".

- [ ] **Step 1: Ambiente**

```bash
kind create cluster --name k12r-dev
kind create cluster --name k12r-target
kind get kubeconfig --name k12r-target > /tmp/target.kubeconfig
kubectl config use-context kind-k12r-dev
make install
eval "$(./hack/dev-postgres.sh)"
kubectl create namespace k12r-system
go build -o bin/k12r ./cmd/k12r
bin/k12r manager --namespace k12r-system &> /tmp/k12r-manager.log &
```

Expected em `/tmp/k12r-manager.log`: "Created initial admin", "Serving HTTPS" com `[::]:8443`.

- [ ] **Step 2: Agente e permissões**

```bash
kubectl apply -f - <<'YAML'
apiVersion: k12r.io/v1alpha1
kind: Cluster
metadata: {name: dev-br}
---
apiVersion: k12r.io/v1alpha1
kind: RolePermission
metadata: {name: team-a-edit}
spec:
  clusters: {names: [dev-br]}
  namespaces: [team-a]
  clusterRoleRef: edit
---
apiVersion: k12r.io/v1alpha1
kind: Group
metadata: {name: devs}
spec: {members: [alice], rolePermissions: [team-a-edit]}
---
apiVersion: k12r.io/v1alpha1
kind: User
metadata: {name: alice}
spec: {email: alice@example.com}
YAML
KUBECONFIG=/tmp/target.kubeconfig kubectl create namespace team-a
KUBECONFIG=/tmp/target.kubeconfig kubectl create namespace team-b
KUBECONFIG=/tmp/target.kubeconfig kubectl -n team-a run web --image=nginx:alpine
kubectl -n k12r-system get secret k12r-ca -o jsonpath='{.data.tls\.crt}' | base64 -d > /tmp/k12r-ca.crt
export K12R_AGENT_TOKEN=$(kubectl -n k12r-system get secret dev-br-agent-token -o jsonpath='{.data.token}' | base64 -d)
KUBECONFIG=/tmp/target.kubeconfig bin/k12r agent --manager-address localhost:7443 --cluster dev-br --ca-file /tmp/k12r-ca.crt &> /tmp/k12r-agent.log &
kubectl get clusters.k12r.io dev-br
```

Expected: `dev-br` com fase `Connected`.

- [ ] **Step 3: Admin inicial define a senha de alice**

```bash
ADMIN_PASSWORD=$(kubectl -n k12r-system get secret k12r-initial-admin -o jsonpath='{.data.password}' | base64 -d)
export K12R_HOME=/tmp/k12r-admin
bin/k12r login --server https://localhost:8443 --ca-file /tmp/k12r-ca.crt
```

O browser abre em `https://localhost:8443/login`; entre com `admin` e `$ADMIN_PASSWORD` (o browser vai reclamar da CA do k12r: aceite, ou importe `/tmp/k12r-ca.crt`). Sem browser: use `--no-browser` e abra a URL impressa manualmente.

```bash
printf 'alice-passw0rd!\nalice-passw0rd!\n' | bin/k12r admin set-password alice
```

Expected: "Password set for alice".

- [ ] **Step 4: alice usa kubectl**

```bash
export K12R_HOME=/tmp/k12r-alice KUBECONFIG=/tmp/alice.kubeconfig
bin/k12r login --server https://localhost:8443 --ca-file /tmp/k12r-ca.crt   # entre como alice
bin/k12r clusters
bin/k12r use dev-br
kubectl get pods -n team-a
kubectl get pods -n team-b
kubectl auth whoami
kubectl -n team-a logs web
kubectl -n team-a exec web -- cat /etc/hostname
kubectl -n team-a get pods -w   # interrompa com Ctrl-C após alguns segundos
```

Expected:
- `clusters` lista `dev-br Connected`;
- `get pods -n team-a` mostra `web` (pode levar até ~1 min, até o agente aplicar o RoleBinding);
- `team-b` responde Forbidden para `k12r:alice`;
- `whoami` mostra `k12r:alice` e o grupo `k12r:devs`;
- `logs`, `exec` e `-w` funcionam.

Em outro terminal, desative alice:

```bash
kubectl patch users.k12r.io alice --type=merge -p '{"spec":{"disabled":true}}'
```

Expected: o próximo `kubectl get pods -n team-a` de alice dá `Forbidden: user is disabled` em até 1s. Reative com `"disabled":false`.

- [ ] **Step 5: Audit**

```bash
psql "$K12R_DATABASE_URL" -c "SELECT time, type, username, cluster, verb, resource, namespace, status_code FROM audit_events ORDER BY time DESC LIMIT 20"
psql "$K12R_DATABASE_URL" -c "SELECT details FROM audit_events WHERE type = 'kube.session.start' ORDER BY time DESC LIMIT 1"
```

Expected: logins, certificado emitido, `password_changed` do admin, `kube.request` com 200 e 403, `kube.watch.open`/`close` e `kube.session.start`/`end` com `command: ["cat", "/etc/hostname"]`.

Teste fail-closed: reinicie o manager com `--audit-fail-closed`, depois pare o Postgres (`docker stop k12r-postgres`) e rode `kubectl get pods -n team-a` duas vezes: a primeira gera eventos que não conseguem ser gravados, e em seguida as requisições recebem 503. Religue o Postgres (`docker start k12r-postgres`) e confira que o acesso volta sozinho; depois reinicie o manager sem a flag.

- [ ] **Step 6: Limpeza**

```bash
pkill -f "bin/k12r agent"; pkill -f "bin/k12r manager"
kind delete cluster --name k12r-target
kind delete cluster --name k12r-dev
docker rm -f k12r-postgres
rm -rf /tmp/k12r-admin /tmp/k12r-alice /tmp/alice.kubeconfig /tmp/target.kubeconfig /tmp/k12r-ca.crt
```

- [ ] **Step 7: README**

Em `README.md`, depois da seção "Conectar um cluster de destino (agente)", acrescente:

````markdown
### Acesso de usuários (login, kubectl e audit)

No primeiro boot o manager cria o usuário `admin` e guarda a senha em `k12r-system/k12r-initial-admin`:

```bash
kubectl -n k12r-system get secret k12r-initial-admin -o jsonpath='{.data.password}' | base64 -d
```

O manager serve HTTPS em `:8443` (`--listen-address`) com um certificado da CA do k12r para
`--server-hostnames`; em produção use `--tls-cert-file`/`--tls-key-file` e `--external-url`.

```bash
k12r login --server https://localhost:8443 --ca-file /tmp/k12r-ca.crt   # abre o browser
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
````

- [ ] **Step 8: Commit**

```bash
git add README.md
git commit -m "docs: document user login, kubectl access and audit

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

## Cobertura do escopo da Fase 3

| Requisito | Task |
|---|---|
| Classificação de requisições kube (verbo, recurso, namespace) | 1 |
| Audit assíncrono em Postgres, retenção, limpeza de sessões | 2 |
| Certificados client curtos assinados pela CA do k12r | 3 |
| Senhas locais (bcrypt em Secret) e sessões no Postgres + CSRF | 4 |
| Identidade (certificado ou cookie), usuário desativado, admin inicial | 5 |
| API REST `/api/v1` (me, clusters, logout, senha) | 6 |
| Login local por página | 7 |
| SSO OIDC com PKCE e auto-provisionamento | 8 |
| Login da CLI e emissão de certificado | 9 |
| Proxy kube com impersonation, watch, exec/attach/port-forward, audit | 10 |
| CLI: login, clusters, use, logout, passwd, admin set-password | 11 |
| Montagem no manager, flags, impersonate no agente, manifests | 12 |
| Fluxo completo automatizado | 13 |
| Verificação manual em kind e documentação | 14 |

## Fica para as fases seguintes

- **Fase 4:** UI web (React + Vite + TS, com `yarn`), TOTP para contas locais, gestão de usuários/grupos/permissões pela API, download de kubeconfig pela UI (o endpoint `POST /api/v1/certificates` já existe).
- **Fase 5:** fluxo de AccessRequest pela API/UI (pedir, aprovar, expirar) e notificações.
- **Fase 6:** terminal e logs no browser (reaproveitando o proxy e os eventos `kube.session.*`).
- **Fase 7:** Helm chart, E2E automatizado em kind, imagem publicada.
- **Pós-MVP:** troca do token do agente por certificado (mTLS no túnel), revogação de certificados antes do vencimento (hoje: certificado curto + bloqueio por `disabled`), múltiplas réplicas do manager (o código de login da CLI e o registro de túneis ficam em memória).
