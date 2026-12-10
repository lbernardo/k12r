# k12r Fase 2 — Agente, túnel reverso e sincronização de RBAC: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Um agente (`k12r agent`) roda em cada cluster de destino, abre um túnel reverso gRPC até o manager, e o manager passa a aplicar de verdade o RBAC calculado na Fase 1 — com status `Connected`/`Disconnected`, heartbeats e sincronização periódica refletidos no CRD `Cluster`.

**Architecture:** O agente abre um stream gRPC bidirecional (TLS, autenticado pelo token do Cluster) e roda **yamux** sobre ele. O manager é o cliente yamux: cada requisição dele ao agente é um stream lógico carregando HTTP comum. O agente expõe uma pequena API HTTP nesse túnel (`GET /k12r/v1/info`, `PUT /k12r/v1/rbac`) — a Fase 3 reaproveita o mesmo túnel para o proxy kube. No manager, `internal/fleet` implementa o `RBACPublisher` da Fase 1: guarda o estado desejado por cluster, envia ao agente quando conectado, faz heartbeat a cada 15s, marca `Disconnected` após 45s sem resposta e ressincroniza a cada 1 min (corrige drift). O agente aplica com server-side apply e remove apenas objetos com label `k12r.io/managed=true` que saíram do estado desejado. Uma CA interna (`internal/pki`, Secret `k12r-ca`) emite o certificado do servidor de túnel.

**Tech Stack:** Go 1.26, gRPC (`google.golang.org/grpc`, sem protoc — `ServiceDesc` escrito à mão com `wrapperspb.BytesValue`), `github.com/hashicorp/yamux`, controller-runtime v0.24 (SSA via `client.Client.Apply`), envtest, fake client do controller-runtime, kind para verificação manual.

**Spec:** `docs/superpowers/specs/2026-12-08-k12r-design.md` (seção 4, "Túnel reverso"; seção 2, "Fluxo de RBAC").

## Global Constraints

- Go: diretiva `go 1.26` no `go.mod` (o `go mod tidy` grava `go 1.26.0`; nenhuma dependência pode elevar para 1.27+).
- Módulo `github.com/lbernardo/k12r`; API group `k12r.io/v1alpha1`.
- Namespace da plataforma: `k12r-system`.
- Objetos RBAC gerenciados: label `k12r.io/managed=true` (constante `rbac.ManagedLabel`); o agente **nunca** cria, altera ou apaga objetos sem essa label.
- Field manager do SSA no agente: `k12r-agent`.
- TLS mínimo 1.3 no túnel.
- Heartbeat 15s, timeout 45s (spec); ressincronização 1 min.
- **Nenhum marcador `+kubebuilder:rbac` em `internal/agent`, `internal/tunnel` ou `internal/agentapi`** — eles alimentariam a ClusterRole do *manager*. O RBAC do agente fica em `config/agent/`.
- Commits em inglês terminando com `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Decisões desta fase (complementam a spec)

1. **Protocolo do túnel:** HTTP sobre streams yamux, com o manager como cliente. O agente é um `http.Server` cujo listener é a sessão yamux. Isso mantém o contrato do agente testável com `httptest` e permite que a Fase 3 encaminhe requisições kube com `httputil.ReverseProxy`.
2. **Autenticação do agente:** nesta fase, o agente se autentica a cada conexão com o token do Secret `<cluster>-agent-token` (comparação em tempo constante), sobre TLS validado pela CA do k12r. A troca do token por certificado de agente com rotação (spec, seção 4) **fica para a Fase 3**, junto com a emissão de certificados de usuário.
3. **CA antecipada:** a CA (`k12r-ca`), prevista na spec para a Fase 3, é criada aqui porque o servidor de túnel precisa de um certificado. A Fase 3 reutiliza `internal/pki`.
4. **Ressincronização periódica (1 min):** além de reenviar o estado a cada mudança, o manager reenvia periodicamente para desfazer alterações manuais nos objetos gerenciados e para tentar de novo objetos que falharam (ex.: namespace inexistente).
5. **Erros por objeto não bloqueiam o resto:** o agente aplica o que conseguir e devolve a lista de erros, que vai para `Cluster.status.rbacSync.error`.
6. **HA fora do escopo:** sessões ficam em memória na réplica que as recebeu; o servidor de túnel e o heartbeat rodam sem leader election. Com 1 réplica (MVP) isso é correto.

## Mapa de arquivos

| Arquivo | Responsabilidade |
|---|---|
| `internal/agentapi/types.go` | contrato manager⇄agente: `Info`, `DesiredState`, `SyncResult`, caminhos, conversão de objetos |
| `internal/agentapi/client.go` | `GetInfo`, `PutRBAC` (lado manager) |
| `internal/pki/ca.go` | CA ECDSA P-256, emissão de cert de servidor |
| `internal/pki/secret.go` | `EnsureCA` (Secret `k12r-ca`) |
| `internal/tunnel/conn.go` | adaptador `io.ReadWriteCloser` sobre stream gRPC |
| `internal/tunnel/grpc.go` | `ServiceDesc` manual, headers, config yamux |
| `internal/tunnel/registry.go` | sessões por cluster, hooks, `HTTPClient` |
| `internal/tunnel/server.go` | servidor gRPC do túnel (Runnable do manager) |
| `internal/tunnel/client.go` | `Dial` e `Serve` (lado agente, com reconexão) |
| `internal/agent/applier.go` | SSA + poda dos objetos gerenciados |
| `internal/agent/handler.go` | API HTTP do agente |
| `internal/fleet/fleet.go` | `Fleet`: publisher, heartbeat, ressincronização, status do Cluster |
| `internal/fleet/auth.go` | `SecretAuthenticator` |
| `internal/integration/agent_tunnel_test.go` | teste ponta a ponta em processo (fleet + túnel + agente + envtest) |
| `cmd/k12r/agent.go` | subcomando `agent` |
| `cmd/k12r/manager.go` | liga CA, túnel e fleet |
| `config/agent/*` | manifests do agente (SA, RBAC, Deployment) |

---

### Task 1: `internal/agentapi` — contrato manager⇄agente

**Files:**
- Create: `internal/agentapi/types.go`, `internal/agentapi/client.go`
- Test: `internal/agentapi/agentapi_test.go`

**Interfaces:**
- Consumes: `rbac.ManagedLabel` (Fase 1) apenas nos testes.
- Produces:
  - consts `InfoPath = "/k12r/v1/info"`, `RBACPath = "/k12r/v1/rbac"`, `BaseURL = "http://agent"`.
  - `type Info struct { KubernetesVersion string; AgentVersion string }` (JSON `kubernetesVersion`, `agentVersion`).
  - `type DesiredState struct { ClusterRoles []rbacv1.ClusterRole; ClusterRoleBindings []rbacv1.ClusterRoleBinding; RoleBindings []rbacv1.RoleBinding }` (JSON `clusterRoles`, `clusterRoleBindings`, `roleBindings`).
  - `type SyncResult struct { Applied int; Deleted int; Errors []string }` (JSON `applied`, `deleted`, `errors`).
  - `func FromObjects(objs []client.Object) (DesiredState, error)` — aceita só `*rbacv1.ClusterRole`, `*rbacv1.ClusterRoleBinding`, `*rbacv1.RoleBinding`.
  - `func (s DesiredState) Objects() []client.Object` — cópias com `TypeMeta` preenchido, na ordem ClusterRoles, ClusterRoleBindings, RoleBindings.
  - `func (s DesiredState) Len() int`.
  - `func GetInfo(ctx context.Context, hc *http.Client) (Info, error)`, `func PutRBAC(ctx context.Context, hc *http.Client, state DesiredState) (SyncResult, error)` — status ≠ 200 vira erro com o corpo da resposta.

- [ ] **Step 1: Escrever o teste (falha)**

`internal/agentapi/agentapi_test.go`:

```go
package agentapi_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lbernardo/k12r/internal/agentapi"
)

func clientFor(srv *httptest.Server) *http.Client {
	addr := srv.Listener.Addr().String()
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	}}
}

func sampleObjects() []client.Object {
	return []client.Object{
		&rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "k12r:a", Namespace: "team-a"}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "edit"}},
		&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "k12r:b"}},
		&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "k12r:b"}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "k12r:b"}},
	}
}

func TestFromObjectsAndBack(t *testing.T) {
	state, err := agentapi.FromObjects(sampleObjects())
	if err != nil {
		t.Fatal(err)
	}
	if state.Len() != 3 {
		t.Fatalf("Len = %d, want 3", state.Len())
	}

	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var decoded agentapi.DesiredState
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}

	var kinds []string
	for _, o := range decoded.Objects() {
		kinds = append(kinds, o.GetObjectKind().GroupVersionKind().Kind+"/"+o.GetName())
	}
	want := []string{"ClusterRole/k12r:b", "ClusterRoleBinding/k12r:b", "RoleBinding/k12r:a"}
	if diff := cmp.Diff(want, kinds); diff != "" {
		t.Fatalf("Objects mismatch (-want +got):\n%s", diff)
	}
}

func TestFromObjectsRejectsUnsupportedTypes(t *testing.T) {
	_, err := agentapi.FromObjects([]client.Object{&rbacv1.Role{}})
	if err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("expected unsupported type error, got %v", err)
	}
}

func TestClientHelpers(t *testing.T) {
	var got agentapi.DesiredState
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+agentapi.InfoPath, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(agentapi.Info{KubernetesVersion: "v1.36.0", AgentVersion: "test"})
	})
	mux.HandleFunc("PUT "+agentapi.RBACPath, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(agentapi.SyncResult{Applied: got.Len(), Errors: []string{"x"}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	hc := clientFor(srv)
	ctx := context.Background()

	info, err := agentapi.GetInfo(ctx, hc)
	if err != nil || info.KubernetesVersion != "v1.36.0" {
		t.Fatalf("GetInfo = %+v, %v", info, err)
	}

	state, _ := agentapi.FromObjects(sampleObjects())
	res, err := agentapi.PutRBAC(ctx, hc, state)
	if err != nil {
		t.Fatal(err)
	}
	if res.Applied != 3 || got.Len() != 3 || len(res.Errors) != 1 {
		t.Fatalf("unexpected result %+v (server got %d objects)", res, got.Len())
	}
}

func TestClientReportsHTTPErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	_, err := agentapi.GetInfo(context.Background(), clientFor(srv))
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected error containing body, got %v", err)
	}
}
```

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/agentapi/...`
Expected: FAIL — pacote inexistente.

- [ ] **Step 3: Implementar `internal/agentapi/types.go`**

```go
// Package agentapi is the contract between the k12r manager and its agents. The
// manager talks to an agent with plain HTTP carried over the reverse tunnel.
package agentapi

import (
	"fmt"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	InfoPath = "/k12r/v1/info"
	RBACPath = "/k12r/v1/rbac"
	// BaseURL is a placeholder host: requests are dialed over the tunnel session.
	BaseURL = "http://agent"
)

// Info describes the agent and its cluster.
type Info struct {
	KubernetesVersion string `json:"kubernetesVersion"`
	AgentVersion      string `json:"agentVersion"`
}

// DesiredState is the complete set of managed RBAC objects a cluster must hold.
type DesiredState struct {
	ClusterRoles        []rbacv1.ClusterRole        `json:"clusterRoles,omitempty"`
	ClusterRoleBindings []rbacv1.ClusterRoleBinding `json:"clusterRoleBindings,omitempty"`
	RoleBindings        []rbacv1.RoleBinding        `json:"roleBindings,omitempty"`
}

// SyncResult reports what the agent did with a DesiredState.
type SyncResult struct {
	Applied int      `json:"applied"`
	Deleted int      `json:"deleted"`
	Errors  []string `json:"errors,omitempty"`
}

// FromObjects converts the output of rbac.DesiredRBAC into a DesiredState.
func FromObjects(objs []client.Object) (DesiredState, error) {
	var s DesiredState
	for _, o := range objs {
		switch v := o.(type) {
		case *rbacv1.ClusterRole:
			s.ClusterRoles = append(s.ClusterRoles, *v.DeepCopy())
		case *rbacv1.ClusterRoleBinding:
			s.ClusterRoleBindings = append(s.ClusterRoleBindings, *v.DeepCopy())
		case *rbacv1.RoleBinding:
			s.RoleBindings = append(s.RoleBindings, *v.DeepCopy())
		default:
			return DesiredState{}, fmt.Errorf("unsupported object type %T", o)
		}
	}
	return s, nil
}

func typeMeta(kind string) metav1.TypeMeta {
	return metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: kind}
}

// Objects returns copies of every object with TypeMeta set.
func (s DesiredState) Objects() []client.Object {
	out := make([]client.Object, 0, s.Len())
	for i := range s.ClusterRoles {
		o := s.ClusterRoles[i].DeepCopy()
		o.TypeMeta = typeMeta("ClusterRole")
		out = append(out, o)
	}
	for i := range s.ClusterRoleBindings {
		o := s.ClusterRoleBindings[i].DeepCopy()
		o.TypeMeta = typeMeta("ClusterRoleBinding")
		out = append(out, o)
	}
	for i := range s.RoleBindings {
		o := s.RoleBindings[i].DeepCopy()
		o.TypeMeta = typeMeta("RoleBinding")
		out = append(out, o)
	}
	return out
}

// Len is the number of objects in the state.
func (s DesiredState) Len() int {
	return len(s.ClusterRoles) + len(s.ClusterRoleBindings) + len(s.RoleBindings)
}
```

- [ ] **Step 4: Implementar `internal/agentapi/client.go`**

```go
package agentapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// GetInfo asks the agent for its version and its cluster's version.
func GetInfo(ctx context.Context, hc *http.Client) (Info, error) {
	var info Info
	err := do(ctx, hc, http.MethodGet, InfoPath, nil, &info)
	return info, err
}

// PutRBAC sends the complete desired RBAC state to the agent.
func PutRBAC(ctx context.Context, hc *http.Client, state DesiredState) (SyncResult, error) {
	var res SyncResult
	err := do(ctx, hc, http.MethodPut, RBACPath, state, &res)
	return res, err
}

func do(ctx context.Context, hc *http.Client, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, BaseURL+path, reader)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("agent %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("agent %s %s: %s: %s", method, path, resp.Status, bytes.TrimSpace(msg))
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode agent response: %w", err)
	}
	return nil
}
```

- [ ] **Step 5: Rodar e ver passar**

Run: `go test ./internal/agentapi/...`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/agentapi
git commit -m "feat(agentapi): define manager-agent contract over the tunnel

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 2: `internal/pki` — CA interna

**Files:**
- Create: `internal/pki/ca.go`, `internal/pki/secret.go`
- Test: `internal/pki/pki_test.go`

**Interfaces:**
- Produces:
  - `const CASecretName = "k12r-ca"`.
  - `type CA struct { Cert *x509.Certificate; Key *ecdsa.PrivateKey; CertPEM, KeyPEM []byte }`.
  - `func NewCA(now time.Time) (*CA, error)` — validade 10 anos.
  - `func ParseCA(certPEM, keyPEM []byte) (*CA, error)`.
  - `func (ca *CA) IssueServerCert(hosts []string, ttl time.Duration, now time.Time) (tls.Certificate, error)` — hosts viram IP SANs ou DNS SANs; cadeia inclui a CA.
  - `func (ca *CA) CertPool() *x509.CertPool`.
  - `func EnsureCA(ctx context.Context, c client.Client, namespace string, now time.Time) (*CA, error)` — lê o Secret `k12r-ca` (tipo `kubernetes.io/tls`, chaves `tls.crt`/`tls.key`) ou cria; em corrida (`AlreadyExists`) relê.

- [ ] **Step 1: Escrever o teste (falha)**

`internal/pki/pki_test.go`:

```go
package pki_test

import (
	"context"
	"crypto/x509"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/lbernardo/k12r/internal/pki"
)

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func TestIssueServerCertChainsToCA(t *testing.T) {
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := ca.IssueServerCert([]string{"tunnel.example.com", "127.0.0.1"}, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	leaf := cert.Leaf
	for _, host := range []string{"tunnel.example.com", "127.0.0.1"} {
		_, err := leaf.Verify(x509.VerifyOptions{
			DNSName:     host,
			Roots:       ca.CertPool(),
			CurrentTime: now.Add(time.Minute),
			KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		})
		if err != nil {
			t.Fatalf("verify for %s: %v", host, err)
		}
	}
	if !leaf.NotAfter.Equal(now.Add(time.Hour).Truncate(time.Second)) {
		t.Fatalf("NotAfter = %v", leaf.NotAfter)
	}
	if len(cert.Certificate) != 2 {
		t.Fatalf("expected leaf + CA in chain, got %d", len(cert.Certificate))
	}
}

func TestParseCARoundTrip(t *testing.T) {
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := pki.ParseCA(ca.CertPEM, ca.KeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	if !parsed.Cert.Equal(ca.Cert) {
		t.Fatal("parsed certificate differs")
	}
	if _, err := pki.ParseCA([]byte("junk"), ca.KeyPEM); err == nil {
		t.Fatal("expected error for invalid PEM")
	}
}

func TestEnsureCACreatesOnceAndReuses(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	ctx := context.Background()

	first, err := pki.EnsureCA(ctx, c, "k12r-system", now)
	if err != nil {
		t.Fatal(err)
	}
	var s corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: "k12r-system", Name: pki.CASecretName}, &s); err != nil {
		t.Fatalf("secret not created: %v", err)
	}
	if s.Type != corev1.SecretTypeTLS {
		t.Fatalf("secret type = %s", s.Type)
	}

	second, err := pki.EnsureCA(ctx, c, "k12r-system", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !second.Cert.Equal(first.Cert) {
		t.Fatal("EnsureCA generated a new CA instead of reusing the stored one")
	}
}
```

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/pki/...` → FAIL (pacote inexistente).

- [ ] **Step 3: Implementar `internal/pki/ca.go`**

```go
// Package pki manages the k12r certificate authority.
package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"time"
)

const caValidity = 10 * 365 * 24 * time.Hour

// CA is the k12r certificate authority.
type CA struct {
	Cert    *x509.Certificate
	Key     *ecdsa.PrivateKey
	CertPEM []byte
	KeyPEM  []byte
}

func randSerial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
}

func pemEncode(blockType string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der})
}

// NewCA generates a self-signed ECDSA P-256 CA.
func NewCA(now time.Time) (*CA, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate CA key: %w", err)
	}
	serial, err := randSerial()
	if err != nil {
		return nil, fmt.Errorf("generate serial: %w", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "k12r CA", Organization: []string{"k12r"}},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(caValidity),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("create CA certificate: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("encode CA key: %w", err)
	}
	return ParseCA(pemEncode("CERTIFICATE", der), pemEncode("EC PRIVATE KEY", keyDER))
}

// ParseCA loads a CA from PEM-encoded certificate and EC private key.
func ParseCA(certPEM, keyPEM []byte) (*CA, error) {
	certBlock, _ := pem.Decode(certPEM)
	if certBlock == nil {
		return nil, errors.New("invalid CA certificate PEM")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse CA certificate: %w", err)
	}
	if !cert.IsCA {
		return nil, errors.New("certificate is not a CA")
	}
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return nil, errors.New("invalid CA key PEM")
	}
	key, err := x509.ParseECPrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse CA key: %w", err)
	}
	return &CA{Cert: cert, Key: key, CertPEM: certPEM, KeyPEM: keyPEM}, nil
}

// CertPool returns a pool trusting only this CA.
func (ca *CA) CertPool() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	return pool
}

// IssueServerCert issues a TLS server certificate for the given DNS names / IPs.
func (ca *CA) IssueServerCert(hosts []string, ttl time.Duration, now time.Time) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generate server key: %w", err)
	}
	serial, err := randSerial()
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generate serial: %w", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.Add(ttl),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if len(hosts) > 0 {
		tmpl.Subject = pkix.Name{CommonName: hosts[0]}
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, &key.PublicKey, ca.Key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("create server certificate: %w", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("parse server certificate: %w", err)
	}
	return tls.Certificate{Certificate: [][]byte{der, ca.Cert.Raw}, PrivateKey: key, Leaf: leaf}, nil
}
```

- [ ] **Step 4: Implementar `internal/pki/secret.go`**

```go
package pki

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// CASecretName is the Secret (type kubernetes.io/tls) holding the k12r CA.
const CASecretName = "k12r-ca"

// EnsureCA loads the CA from its Secret, creating it on first boot.
func EnsureCA(ctx context.Context, c client.Client, namespace string, now time.Time) (*CA, error) {
	var s corev1.Secret
	err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: CASecretName}, &s)
	switch {
	case err == nil:
		return ParseCA(s.Data[corev1.TLSCertKey], s.Data[corev1.TLSPrivateKeyKey])
	case !apierrors.IsNotFound(err):
		return nil, fmt.Errorf("get CA secret: %w", err)
	}

	ca, err := NewCA(now)
	if err != nil {
		return nil, err
	}
	s = corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: CASecretName, Namespace: namespace},
		Type:       corev1.SecretTypeTLS,
		Data:       map[string][]byte{corev1.TLSCertKey: ca.CertPEM, corev1.TLSPrivateKeyKey: ca.KeyPEM},
	}
	if err := c.Create(ctx, &s); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return EnsureCA(ctx, c, namespace, now) // another replica created it first
		}
		return nil, fmt.Errorf("create CA secret: %w", err)
	}
	return ca, nil
}
```

- [ ] **Step 5: Rodar e ver passar**

Run: `go test ./internal/pki/...` → PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/pki
git commit -m "feat(pki): add k12r certificate authority stored in a secret

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 3: `internal/tunnel` — túnel gRPC + yamux

**Files:**
- Create: `internal/tunnel/conn.go`, `internal/tunnel/grpc.go`, `internal/tunnel/registry.go`, `internal/tunnel/server.go`, `internal/tunnel/client.go`
- Test: `internal/tunnel/tunnel_test.go`

**Interfaces:**
- Consumes: `pki.NewCA`, `(*CA).IssueServerCert`, `(*CA).CertPool` (Task 2) nos testes.
- Produces:
  - `type Authenticator interface { Authenticate(ctx context.Context, cluster, token string) error }`.
  - `const ClusterHeader = "x-k12r-cluster"`.
  - `type Registry struct{...}`, `func NewRegistry() *Registry`, `func (r *Registry) SetHooks(onConnect, onDisconnect func(cluster string))`, `func (r *Registry) HTTPClient(cluster string) (*http.Client, bool)`, `func (r *Registry) Close(cluster string)`, `func (r *Registry) Clusters() []string`. Hooks rodam em goroutine própria. Uma nova sessão para o mesmo cluster substitui (e fecha) a anterior sem disparar `onDisconnect`.
  - `type Server struct { Addr string; Listener net.Listener; TLS *tls.Config; Auth Authenticator; Registry *Registry; Log logr.Logger }` com `Start(ctx) error` e `NeedLeaderElection() bool` (false) — é um `manager.Runnable`.
  - `type ClientConfig struct { Address, Cluster, Token string; TLS *tls.Config; MinBackoff, MaxBackoff time.Duration }` (defaults 1s e 30s).
  - `func Dial(ctx context.Context, cfg ClientConfig) (*yamux.Session, error)` — falha com `codes.Unauthenticated` se o token for inválido.
  - `func Serve(ctx context.Context, cfg ClientConfig, handler http.Handler, log logr.Logger) error` — mantém o túnel com reconexão e backoff exponencial; retorna `nil` quando `ctx` termina.

- [ ] **Step 1: Dependências**

```bash
go get github.com/hashicorp/yamux@latest google.golang.org/grpc google.golang.org/protobuf github.com/go-logr/logr
grep '^go ' go.mod
```

Expected: `go 1.26.0`.

- [ ] **Step 2: Escrever o teste (falha)**

`internal/tunnel/tunnel_test.go`:

```go
package tunnel_test

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lbernardo/k12r/internal/pki"
	"github.com/lbernardo/k12r/internal/tunnel"
)

type staticAuth map[string]string

func (a staticAuth) Authenticate(_ context.Context, cluster, token string) error {
	if a[cluster] == "" || a[cluster] != token {
		return errors.New("bad credentials")
	}
	return nil
}

type env struct {
	registry *tunnel.Registry
	client   tunnel.ClientConfig
}

func startServer(t *testing.T, ctx context.Context) env {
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
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	registry := tunnel.NewRegistry()
	srv := &tunnel.Server{
		Listener: lis,
		TLS:      &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13},
		Auth:     staticAuth{"dev": "s3cret"},
		Registry: registry,
		Log:      logr.Discard(),
	}
	go func() { _ = srv.Start(ctx) }()
	return env{
		registry: registry,
		client: tunnel.ClientConfig{
			Address:    lis.Addr().String(),
			Cluster:    "dev",
			Token:      "s3cret",
			TLS:        &tls.Config{RootCAs: ca.CertPool(), MinVersion: tls.VersionTLS13},
			MinBackoff: 50 * time.Millisecond,
			MaxBackoff: 200 * time.Millisecond,
		},
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func pong() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "pong "+r.URL.Path)
	})
}

func TestAgentHandlerIsReachableThroughTunnel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := startServer(t, ctx)
	go func() { _ = tunnel.Serve(ctx, e.client, pong(), logr.Discard()) }()

	var hc *http.Client
	waitFor(t, "session", func() bool {
		var ok bool
		hc, ok = e.registry.HTTPClient("dev")
		return ok
	})
	resp, err := hc.Get("http://agent/ping")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "pong /ping" {
		t.Fatalf("body = %q", body)
	}
	if got := e.registry.Clusters(); len(got) != 1 || got[0] != "dev" {
		t.Fatalf("Clusters() = %v", got)
	}
}

func TestDialRejectsInvalidToken(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := startServer(t, ctx)
	cfg := e.client
	cfg.Token = "wrong"
	_, err := tunnel.Dial(ctx, cfg)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated, got %v", err)
	}
	if _, ok := e.registry.HTTPClient("dev"); ok {
		t.Fatal("unauthenticated agent must not be registered")
	}
}

func TestHooksAndReconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := startServer(t, ctx)
	connected := make(chan string, 4)
	disconnected := make(chan string, 4)
	e.registry.SetHooks(
		func(c string) { connected <- c },
		func(c string) { disconnected <- c },
	)
	go func() { _ = tunnel.Serve(ctx, e.client, pong(), logr.Discard()) }()

	expect := func(ch chan string, what string) {
		t.Helper()
		select {
		case c := <-ch:
			if c != "dev" {
				t.Fatalf("%s hook for %q", what, c)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("timed out waiting for %s hook", what)
		}
	}
	expect(connected, "connect")
	e.registry.Close("dev")
	expect(disconnected, "disconnect")
	expect(connected, "reconnect")
}
```

- [ ] **Step 3: Rodar e ver falhar**

Run: `go test ./internal/tunnel/...` → FAIL (pacote inexistente).

- [ ] **Step 4: Implementar `internal/tunnel/conn.go`**

```go
package tunnel

import (
	"sync"

	"google.golang.org/protobuf/types/known/wrapperspb"
)

// grpcStream is the subset shared by grpc.ServerStream and grpc.ClientStream.
type grpcStream interface {
	SendMsg(m any) error
	RecvMsg(m any) error
}

// streamConn adapts a bidirectional gRPC stream of BytesValue frames into the
// io.ReadWriteCloser that yamux multiplexes over.
type streamConn struct {
	stream    grpcStream
	onClose   func()
	closeOnce sync.Once
	writeMu   sync.Mutex
	buf       []byte
}

func newStreamConn(s grpcStream, onClose func()) *streamConn {
	return &streamConn{stream: s, onClose: onClose}
}

// Read is only called from yamux's single receive loop.
func (c *streamConn) Read(p []byte) (int, error) {
	if len(c.buf) == 0 {
		var m wrapperspb.BytesValue
		if err := c.stream.RecvMsg(&m); err != nil {
			return 0, err
		}
		c.buf = m.GetValue()
	}
	n := copy(p, c.buf)
	c.buf = c.buf[n:]
	return n, nil
}

func (c *streamConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.stream.SendMsg(&wrapperspb.BytesValue{Value: p}); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *streamConn) Close() error {
	c.closeOnce.Do(c.onClose)
	return nil
}
```

- [ ] **Step 5: Implementar `internal/tunnel/grpc.go`**

```go
// Package tunnel carries manager-to-agent traffic over a reverse tunnel: the agent
// dials the manager with a bidirectional gRPC stream, and yamux multiplexes
// independent streams on top of it. The manager is the yamux client.
package tunnel

import (
	"io"

	"github.com/hashicorp/yamux"
	"google.golang.org/grpc"
)

const (
	// ClusterHeader carries the Cluster name in the gRPC metadata.
	ClusterHeader = "x-k12r-cluster"
	// readyHeader is sent by the server once the agent is authenticated.
	readyHeader   = "x-k12r-tunnel"
	connectMethod = "/k12r.tunnel.v1.Tunnel/Connect"
)

// tunnelService is implemented by Server.
type tunnelService interface {
	Connect(stream grpc.ServerStream) error
}

// serviceDesc is written by hand so no protoc step is needed: frames are
// google.protobuf.BytesValue messages.
var serviceDesc = grpc.ServiceDesc{
	ServiceName: "k12r.tunnel.v1.Tunnel",
	HandlerType: (*tunnelService)(nil),
	Streams: []grpc.StreamDesc{{
		StreamName:    "Connect",
		Handler:       func(srv any, stream grpc.ServerStream) error { return srv.(tunnelService).Connect(stream) },
		ServerStreams: true,
		ClientStreams: true,
	}},
	Metadata: "k12r/tunnel/v1",
}

func yamuxConfig() *yamux.Config {
	c := yamux.DefaultConfig()
	c.LogOutput = io.Discard
	return c
}
```

- [ ] **Step 6: Implementar `internal/tunnel/registry.go`**

```go
package tunnel

import (
	"context"
	"net"
	"net/http"
	"slices"
	"sync"

	"github.com/hashicorp/yamux"
)

// Registry tracks the live tunnel session of each cluster.
type Registry struct {
	mu           sync.RWMutex
	sessions     map[string]*yamux.Session
	onConnect    func(cluster string)
	onDisconnect func(cluster string)
}

func NewRegistry() *Registry {
	return &Registry{sessions: map[string]*yamux.Session{}}
}

// SetHooks registers callbacks fired (in their own goroutine) when a cluster's
// tunnel comes up or goes down.
func (r *Registry) SetHooks(onConnect, onDisconnect func(cluster string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onConnect, r.onDisconnect = onConnect, onDisconnect
}

func (r *Registry) add(cluster string, s *yamux.Session) {
	r.mu.Lock()
	old := r.sessions[cluster]
	r.sessions[cluster] = s
	hook := r.onConnect
	r.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	if hook != nil {
		go hook(cluster)
	}
}

func (r *Registry) remove(cluster string, s *yamux.Session) {
	r.mu.Lock()
	current := r.sessions[cluster] == s
	if current {
		delete(r.sessions, cluster)
	}
	hook := r.onDisconnect
	r.mu.Unlock()
	if current && hook != nil {
		go hook(cluster)
	}
}

// Clusters returns the sorted names of connected clusters.
func (r *Registry) Clusters() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.sessions))
	for c := range r.sessions {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

// Close terminates a cluster's tunnel; the agent will reconnect.
func (r *Registry) Close(cluster string) {
	r.mu.RLock()
	s := r.sessions[cluster]
	r.mu.RUnlock()
	if s != nil {
		_ = s.Close()
	}
}

// HTTPClient returns a client whose connections are streams on the cluster's
// tunnel. The request host is ignored.
func (r *Registry) HTTPClient(cluster string) (*http.Client, bool) {
	r.mu.RLock()
	s, ok := r.sessions[cluster]
	r.mu.RUnlock()
	if !ok || s.IsClosed() {
		return nil, false
	}
	return &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return s.Open()
		},
		DisableKeepAlives: true,
	}}, true
}
```

- [ ] **Step 7: Implementar `internal/tunnel/server.go`**

```go
package tunnel

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/go-logr/logr"
	"github.com/hashicorp/yamux"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Authenticator validates an agent's credentials for a cluster.
type Authenticator interface {
	Authenticate(ctx context.Context, cluster, token string) error
}

// Server accepts agent tunnels. It implements manager.Runnable.
type Server struct {
	Addr     string
	Listener net.Listener // optional, overrides Addr
	TLS      *tls.Config
	Auth     Authenticator
	Registry *Registry
	Log      logr.Logger
}

// NeedLeaderElection is false: every replica must accept tunnels.
func (s *Server) NeedLeaderElection() bool { return false }

func (s *Server) Start(ctx context.Context) error {
	lis := s.Listener
	if lis == nil {
		var err error
		if lis, err = net.Listen("tcp", s.Addr); err != nil {
			return fmt.Errorf("listen on %s: %w", s.Addr, err)
		}
	}
	gs := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(s.TLS)),
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: 30 * time.Second, Timeout: 10 * time.Second}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 10 * time.Second, PermitWithoutStream: true}),
	)
	gs.RegisterService(&serviceDesc, s)
	go func() {
		<-ctx.Done()
		gs.Stop() // tunnels are long-lived: no graceful drain
	}()
	s.Log.Info("tunnel server listening", "address", lis.Addr().String())
	if err := gs.Serve(lis); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		return fmt.Errorf("serve tunnel: %w", err)
	}
	return nil
}

func firstValue(md metadata.MD, key string) string {
	if v := md.Get(key); len(v) > 0 {
		return v[0]
	}
	return ""
}

// Connect authenticates the agent and keeps its yamux session registered until
// either side disconnects.
func (s *Server) Connect(stream grpc.ServerStream) error {
	ctx := stream.Context()
	md, _ := metadata.FromIncomingContext(ctx)
	cluster := firstValue(md, ClusterHeader)
	token := strings.TrimPrefix(firstValue(md, "authorization"), "Bearer ")
	if cluster == "" || token == "" {
		return status.Error(codes.Unauthenticated, "missing cluster or token")
	}
	if err := s.Auth.Authenticate(ctx, cluster, token); err != nil {
		s.Log.Info("rejected agent", "cluster", cluster, "reason", err.Error())
		return status.Error(codes.Unauthenticated, "invalid cluster credentials")
	}
	if err := stream.SendHeader(metadata.Pairs(readyHeader, "ok")); err != nil {
		return err
	}

	done := make(chan struct{})
	conn := newStreamConn(stream, func() { close(done) })
	sess, err := yamux.Client(conn, yamuxConfig())
	if err != nil {
		return status.Errorf(codes.Internal, "start session: %v", err)
	}
	s.Registry.add(cluster, sess)
	defer s.Registry.remove(cluster, sess)
	s.Log.Info("agent connected", "cluster", cluster)

	select {
	case <-sess.CloseChan():
	case <-ctx.Done():
	case <-done:
	}
	// Close asynchronously: yamux's Close waits for its receive loop, which
	// only ends once this handler returns and the gRPC stream is torn down.
	go func() { _ = sess.Close() }()
	s.Log.Info("agent disconnected", "cluster", cluster)
	return nil
}
```

- [ ] **Step 8: Implementar `internal/tunnel/client.go`**

```go
package tunnel

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-logr/logr"
	"github.com/hashicorp/yamux"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// ClientConfig configures the agent side of the tunnel.
type ClientConfig struct {
	Address    string // manager tunnel endpoint, host:port
	Cluster    string
	Token      string
	TLS        *tls.Config
	MinBackoff time.Duration // default 1s
	MaxBackoff time.Duration // default 30s
}

func (c ClientConfig) backoffBounds() (time.Duration, time.Duration) {
	lo, hi := c.MinBackoff, c.MaxBackoff
	if lo <= 0 {
		lo = time.Second
	}
	if hi < lo {
		hi = 30 * time.Second
	}
	return lo, hi
}

// Dial opens one authenticated tunnel and returns the agent's yamux session,
// on which the manager opens streams.
func Dial(ctx context.Context, cfg ClientConfig) (*yamux.Session, error) {
	conn, err := grpc.NewClient(cfg.Address,
		grpc.WithTransportCredentials(credentials.NewTLS(cfg.TLS)),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: 30 * time.Second, Timeout: 10 * time.Second, PermitWithoutStream: true}),
	)
	if err != nil {
		return nil, fmt.Errorf("create grpc client: %w", err)
	}
	streamCtx, cancel := context.WithCancel(ctx)
	streamCtx = metadata.AppendToOutgoingContext(streamCtx, ClusterHeader, cfg.Cluster, "authorization", "Bearer "+cfg.Token)
	cleanup := func() {
		cancel()
		_ = conn.Close()
	}

	stream, err := conn.NewStream(streamCtx, &serviceDesc.Streams[0], connectMethod)
	if err != nil {
		cleanup()
		return nil, err
	}
	header, err := stream.Header()
	if err != nil {
		cleanup()
		return nil, err
	}
	if len(header.Get(readyHeader)) == 0 {
		// Header() returns empty metadata when the server ends the stream with
		// an error (trailers-only response); RecvMsg surfaces that status.
		err := stream.RecvMsg(&wrapperspb.BytesValue{})
		cleanup()
		if err == nil {
			err = errors.New("tunnel rejected without status")
		}
		return nil, err
	}

	// Cancelling the stream context ends the stream; CloseSend is not safe to
	// call concurrently with SendMsg.
	sc := newStreamConn(stream, cleanup)
	sess, err := yamux.Server(sc, yamuxConfig())
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("start session: %w", err)
	}
	return sess, nil
}

// Serve keeps a tunnel to the manager open, serving handler on it, and reconnects
// with exponential backoff until ctx is done.
func Serve(ctx context.Context, cfg ClientConfig, handler http.Handler, log logr.Logger) error {
	minBackoff, maxBackoff := cfg.backoffBounds()
	backoff := minBackoff
	wait := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}

	for {
		sess, err := Dial(ctx, cfg)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			log.Error(err, "tunnel connection failed", "retryIn", backoff.String())
			if !wait(backoff) {
				return nil
			}
			backoff = min(backoff*2, maxBackoff)
			continue
		}
		backoff = minBackoff
		log.Info("tunnel connected", "manager", cfg.Address)

		stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
		srv := &http.Server{Handler: handler, ReadHeaderTimeout: 30 * time.Second}
		_ = srv.Serve(sess) // returns when the session closes
		stop()
		_ = sess.Close()

		if ctx.Err() != nil {
			return nil
		}
		log.Info("tunnel disconnected, reconnecting")
		if !wait(minBackoff) {
			return nil
		}
	}
}
```

Nota: se o servidor rejeitar o agente, a resposta é "trailers-only": `Header()` volta sem o `x-k12r-tunnel` e `RecvMsg` devolve o status (`codes.Unauthenticated`), que é o que `TestDialRejectsInvalidToken` verifica.

- [ ] **Step 9: Rodar e ver passar**

Run: `go test -race ./internal/tunnel/...`
Expected: PASS nos 3 testes, sem data races.

- [ ] **Step 10: Commit**

```bash
git add internal/tunnel go.mod go.sum
git commit -m "feat(tunnel): add reverse gRPC tunnel multiplexed with yamux

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 4: `internal/agent` — aplicação de RBAC e API HTTP do agente

**Files:**
- Create: `internal/agent/applier.go`, `internal/agent/handler.go`
- Test: `internal/agent/applier_test.go`, `internal/agent/handler_test.go`

**Interfaces:**
- Consumes: `agentapi.DesiredState`, `agentapi.SyncResult`, `agentapi.Info`, caminhos (Task 1); `rbac.ManagedLabel` (Fase 1).
- Produces:
  - `type Applier struct { Client client.Client; FieldOwner string }`, `func (a *Applier) Apply(ctx context.Context, state agentapi.DesiredState) agentapi.SyncResult` — SSA com `ForceOwnership`; recusa objetos sem `k12r.io/managed=true`; apaga ClusterRoles, ClusterRoleBindings e RoleBindings gerenciados que não estão no estado; se a listagem de um tipo falhar, não poda esse tipo.
  - `type RBACApplier interface { Apply(ctx context.Context, state agentapi.DesiredState) agentapi.SyncResult }`.
  - `type InfoFunc func(ctx context.Context) (agentapi.Info, error)`.
  - `func NewHandler(applier RBACApplier, info InfoFunc) http.Handler` — `GET /k12r/v1/info`, `PUT /k12r/v1/rbac` (corpo até 16 MiB; JSON inválido → 400).

- [ ] **Step 1: Teste do handler (falha)**

`internal/agent/handler_test.go`:

```go
package agent_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lbernardo/k12r/internal/agent"
	"github.com/lbernardo/k12r/internal/agentapi"
)

type fakeApplier struct{ got agentapi.DesiredState }

func (f *fakeApplier) Apply(_ context.Context, s agentapi.DesiredState) agentapi.SyncResult {
	f.got = s
	return agentapi.SyncResult{Applied: s.Len()}
}

func TestHandler(t *testing.T) {
	fa := &fakeApplier{}
	infoErr := error(nil)
	h := agent.NewHandler(fa, func(context.Context) (agentapi.Info, error) {
		return agentapi.Info{KubernetesVersion: "v1.36.0", AgentVersion: "test"}, infoErr
	})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, agentapi.InfoPath, nil))
	var info agentapi.Info
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.AgentVersion != "test" {
		t.Fatalf("GET info: %d %s", rec.Code, rec.Body)
	}

	state := agentapi.DesiredState{ClusterRoles: []rbacv1.ClusterRole{{ObjectMeta: metav1.ObjectMeta{Name: "k12r:x"}}}}
	raw, _ := json.Marshal(state)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, agentapi.RBACPath, bytes.NewReader(raw)))
	var res agentapi.SyncResult
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil || res.Applied != 1 || fa.got.Len() != 1 {
		t.Fatalf("PUT rbac: %d %s", rec.Code, rec.Body)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, agentapi.RBACPath, bytes.NewReader([]byte("{"))))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid JSON: got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, agentapi.RBACPath, nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE: got %d", rec.Code)
	}

	infoErr = errors.New("apiserver down")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, agentapi.InfoPath, nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("info error: got %d", rec.Code)
	}
}
```

- [ ] **Step 2: Teste do applier com envtest (falha)**

`internal/agent/applier_test.go`:

```go
package agent_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/lbernardo/k12r/internal/agent"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/rbac"
)

var target client.Client

func TestMain(m *testing.M) {
	env := &envtest.Environment{}
	cfg, err := env.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, "start envtest:", err)
		os.Exit(1)
	}
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	target, err = client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		fmt.Fprintln(os.Stderr, "create client:", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = env.Stop()
	os.Exit(code)
}

var managed = map[string]string{rbac.ManagedLabel: "true", rbac.RolePermissionLabel: "rp"}

func managedRole(name string) rbacv1.ClusterRole {
	return rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: managed},
		Rules:      []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}}},
	}
}

func managedBinding(name, ns string) rbacv1.RoleBinding {
	return rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: managed},
		Subjects:   []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "k12r:alice"}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "edit"},
	}
}

func exists(t *testing.T, obj client.Object, ns, name string) bool {
	t.Helper()
	err := target.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: name}, obj)
	if apierrors.IsNotFound(err) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return true
}

func TestApplierAppliesAndPrunes(t *testing.T) {
	ctx := context.Background()
	if err := target.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "team-a"}}); err != nil {
		t.Fatal(err)
	}
	unmanaged := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "keep-me"}}
	if err := target.Create(ctx, unmanaged); err != nil {
		t.Fatal(err)
	}
	a := &agent.Applier{Client: target, FieldOwner: "k12r-agent"}

	first := agentapi.DesiredState{
		ClusterRoles: []rbacv1.ClusterRole{managedRole("k12r:reader")},
		RoleBindings: []rbacv1.RoleBinding{managedBinding("k12r:dev-edit", "team-a")},
	}
	res := a.Apply(ctx, first)
	if res.Applied != 2 || res.Deleted != 0 || len(res.Errors) != 0 {
		t.Fatalf("first apply: %+v", res)
	}
	var rb rbacv1.RoleBinding
	if !exists(t, &rb, "team-a", "k12r:dev-edit") || rb.Subjects[0].Name != "k12r:alice" {
		t.Fatalf("role binding not applied: %+v", rb)
	}

	second := agentapi.DesiredState{ClusterRoles: []rbacv1.ClusterRole{managedRole("k12r:reader")}}
	res = a.Apply(ctx, second)
	if res.Applied != 1 || res.Deleted != 1 || len(res.Errors) != 0 {
		t.Fatalf("second apply: %+v", res)
	}
	if exists(t, &rbacv1.RoleBinding{}, "team-a", "k12r:dev-edit") {
		t.Fatal("stale managed role binding was not pruned")
	}
	if !exists(t, &rbacv1.ClusterRole{}, "", "keep-me") {
		t.Fatal("unmanaged cluster role must never be deleted")
	}

	res = a.Apply(ctx, agentapi.DesiredState{})
	if res.Deleted != 1 || exists(t, &rbacv1.ClusterRole{}, "", "k12r:reader") {
		t.Fatalf("empty state must prune everything managed: %+v", res)
	}
}

func TestApplierReportsPerObjectErrors(t *testing.T) {
	ctx := context.Background()
	a := &agent.Applier{Client: target, FieldOwner: "k12r-agent"}
	unlabeled := managedRole("k12r:unlabeled")
	unlabeled.Labels = nil

	res := a.Apply(ctx, agentapi.DesiredState{
		ClusterRoles: []rbacv1.ClusterRole{unlabeled, managedRole("k12r:ok")},
		RoleBindings: []rbacv1.RoleBinding{managedBinding("k12r:x", "does-not-exist")},
	})
	if res.Applied != 1 || len(res.Errors) != 2 {
		t.Fatalf("unexpected result: %+v", res)
	}
	joined := strings.Join(res.Errors, "\n")
	if !strings.Contains(joined, "missing k12r.io/managed") || !strings.Contains(joined, "does-not-exist") {
		t.Fatalf("errors = %s", joined)
	}
	if exists(t, &rbacv1.ClusterRole{}, "", "k12r:unlabeled") {
		t.Fatal("unlabeled object must not be created")
	}
	_ = a.Apply(ctx, agentapi.DesiredState{}) // cleanup
}
```

- [ ] **Step 3: Rodar e ver falhar**

Run: `make test` (precisa do envtest) → FAIL na compilação (`agent.Applier`, `agent.NewHandler` indefinidos).

- [ ] **Step 4: Implementar `internal/agent/handler.go`**

```go
// Package agent implements the k12r agent that runs inside target clusters.
package agent

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/lbernardo/k12r/internal/agentapi"
)

const maxBodyBytes = 16 << 20

// RBACApplier applies a desired RBAC state to the local cluster.
type RBACApplier interface {
	Apply(ctx context.Context, state agentapi.DesiredState) agentapi.SyncResult
}

// InfoFunc reports the agent and cluster versions.
type InfoFunc func(ctx context.Context) (agentapi.Info, error)

// NewHandler returns the HTTP API the manager calls over the tunnel.
func NewHandler(applier RBACApplier, info InfoFunc) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+agentapi.InfoPath, func(w http.ResponseWriter, r *http.Request) {
		i, err := info(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, i)
	})
	mux.HandleFunc("PUT "+agentapi.RBACPath, func(w http.ResponseWriter, r *http.Request) {
		var state agentapi.DesiredState
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&state); err != nil {
			http.Error(w, "invalid desired state: "+err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, applier.Apply(r.Context(), state))
	})
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
```

- [ ] **Step 5: Implementar `internal/agent/applier.go`**

```go
package agent

import (
	"context"
	"fmt"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/rbac"
)

// Applier makes the cluster's managed RBAC objects match a DesiredState.
type Applier struct {
	Client     client.Client
	FieldOwner string
}

func objectKey(kind, namespace, name string) string {
	return kind + "/" + namespace + "/" + name
}

// Apply server-side-applies every desired object and deletes managed objects
// that are no longer desired. Objects without the managed label are refused.
func (a *Applier) Apply(ctx context.Context, state agentapi.DesiredState) agentapi.SyncResult {
	var res agentapi.SyncResult
	desired := map[string]bool{}
	for _, obj := range state.Objects() {
		key := objectKey(obj.GetObjectKind().GroupVersionKind().Kind, obj.GetNamespace(), obj.GetName())
		if obj.GetLabels()[rbac.ManagedLabel] != "true" {
			res.Errors = append(res.Errors, fmt.Sprintf("refusing %s: missing %s label", key, rbac.ManagedLabel))
			continue
		}
		desired[key] = true
		if err := a.apply(ctx, obj); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("apply %s: %v", key, err))
			continue
		}
		res.Applied++
	}
	a.prune(ctx, desired, &res)
	return res
}

func (a *Applier) apply(ctx context.Context, obj client.Object) error {
	raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		return fmt.Errorf("convert: %w", err)
	}
	u := &unstructured.Unstructured{Object: raw}
	unstructured.RemoveNestedField(u.Object, "metadata", "creationTimestamp")
	return a.Client.Apply(ctx, client.ApplyConfigurationFromUnstructured(u),
		client.FieldOwner(a.FieldOwner), client.ForceOwnership)
}

func (a *Applier) prune(ctx context.Context, desired map[string]bool, res *agentapi.SyncResult) {
	managed := client.MatchingLabels{rbac.ManagedLabel: "true"}
	var stale []client.Object

	var crs rbacv1.ClusterRoleList
	if err := a.Client.List(ctx, &crs, managed); err != nil {
		res.Errors = append(res.Errors, "list clusterroles: "+err.Error())
	} else {
		for i := range crs.Items {
			if !desired[objectKey("ClusterRole", "", crs.Items[i].Name)] {
				stale = append(stale, &crs.Items[i])
			}
		}
	}

	var crbs rbacv1.ClusterRoleBindingList
	if err := a.Client.List(ctx, &crbs, managed); err != nil {
		res.Errors = append(res.Errors, "list clusterrolebindings: "+err.Error())
	} else {
		for i := range crbs.Items {
			if !desired[objectKey("ClusterRoleBinding", "", crbs.Items[i].Name)] {
				stale = append(stale, &crbs.Items[i])
			}
		}
	}

	var rbs rbacv1.RoleBindingList
	if err := a.Client.List(ctx, &rbs, managed); err != nil {
		res.Errors = append(res.Errors, "list rolebindings: "+err.Error())
	} else {
		for i := range rbs.Items {
			if !desired[objectKey("RoleBinding", rbs.Items[i].Namespace, rbs.Items[i].Name)] {
				stale = append(stale, &rbs.Items[i])
			}
		}
	}

	for _, obj := range stale {
		if err := a.Client.Delete(ctx, obj); client.IgnoreNotFound(err) != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("delete %s/%s: %v", obj.GetNamespace(), obj.GetName(), err))
			continue
		}
		res.Deleted++
	}
}
```

- [ ] **Step 6: Rodar e ver passar**

Run: `make test`
Expected: PASS em `internal/agent` (e nos pacotes anteriores).

- [ ] **Step 7: Commit**

```bash
git add internal/agent
git commit -m "feat(agent): apply desired RBAC with server-side apply and prune

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 5: `internal/fleet` — publisher, heartbeat e status dos clusters

**Files:**
- Create: `internal/fleet/fleet.go`, `internal/fleet/auth.go`
- Test: `internal/fleet/fleet_test.go`, `internal/fleet/auth_test.go`

**Interfaces:**
- Consumes: `agentapi.FromObjects`, `GetInfo`, `PutRBAC` (Task 1); `agent.NewHandler` (Task 4, só nos testes); `controller.AgentTokenSecretName` (Fase 1); `tunnel.Authenticator` (Task 3, satisfeita implicitamente).
- Produces:
  - `type Sessions interface { HTTPClient(cluster string) (*http.Client, bool); Close(cluster string); Clusters() []string }` — `*tunnel.Registry` satisfaz.
  - `type Options struct { HeartbeatInterval, HeartbeatTimeout, ResyncInterval, RequestTimeout time.Duration; Now func() time.Time; Log logr.Logger }` (defaults 15s, 45s, 1min, 10s, `time.Now`, descarte).
  - `func New(c client.Client, s Sessions, o Options) *Fleet`.
  - `(*Fleet).Publish(ctx, cluster string, objs []client.Object) error` — implementa `controller.RBACPublisher`; guarda o estado e sincroniza se conectado.
  - `(*Fleet).OnConnect(cluster string)`, `(*Fleet).OnDisconnect(cluster string)` — hooks do `Registry`.
  - `(*Fleet).Start(ctx) error`, `(*Fleet).NeedLeaderElection() bool` (false) — `manager.Runnable`.
  - `type SecretAuthenticator struct { Reader client.Reader; Namespace string }` com `Authenticate(ctx, cluster, token) error`.
  - Efeitos no `Cluster.status`: `phase` (`Connected`/`Disconnected`), `lastHeartbeat`, `kubernetesVersion`, `agentVersion`, `rbacSync{lastSyncTime, appliedObjects, error}`.

- [ ] **Step 1: Teste do autenticador (falha)**

`internal/fleet/auth_test.go`:

```go
package fleet

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func TestSecretAuthenticator(t *testing.T) {
	c := newFakeClient(t,
		&v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "dev"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "dev-agent-token", Namespace: "k12r-system"}, Data: map[string][]byte{"token": []byte("s3cret")}},
	)
	auth := SecretAuthenticator{Reader: c, Namespace: "k12r-system"}
	ctx := context.Background()

	if err := auth.Authenticate(ctx, "dev", "s3cret"); err != nil {
		t.Fatalf("valid token rejected: %v", err)
	}
	if err := auth.Authenticate(ctx, "dev", "nope"); err == nil {
		t.Fatal("invalid token accepted")
	}
	if err := auth.Authenticate(ctx, "ghost", "s3cret"); err == nil {
		t.Fatal("unknown cluster accepted")
	}
}
```

- [ ] **Step 2: Teste do Fleet (falha)**

`internal/fleet/fleet_test.go`:

```go
package fleet

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/agent"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/rbac"
)

func newFakeClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).WithStatusSubresource(&v1alpha1.Cluster{}).Build()
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Advance(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }

type recordingApplier struct {
	mu    sync.Mutex
	calls int
	last  agentapi.DesiredState
}

func (a *recordingApplier) Apply(_ context.Context, s agentapi.DesiredState) agentapi.SyncResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	a.last = s
	return agentapi.SyncResult{Applied: s.Len()}
}

func (a *recordingApplier) Calls() int { a.mu.Lock(); defer a.mu.Unlock(); return a.calls }

// fakeSessions serves one fake agent per connected cluster.
type fakeSessions struct {
	mu      sync.Mutex
	clients map[string]*http.Client
	closed  []string
}

func (s *fakeSessions) connect(cluster string, srv *httptest.Server) {
	addr := srv.Listener.Addr().String()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clients[cluster] = &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	}}
}

func (s *fakeSessions) HTTPClient(cluster string) (*http.Client, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.clients[cluster]
	return c, ok
}

func (s *fakeSessions) Close(cluster string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.clients, cluster)
	s.closed = append(s.closed, cluster)
}

func (s *fakeSessions) Clusters() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for c := range s.clients {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

type harness struct {
	fleet    *Fleet
	client   client.Client
	sessions *fakeSessions
	applier  *recordingApplier
	infoFail *atomic.Bool
	clock    *clock
	agent    *httptest.Server
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		client:   newFakeClient(t, &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "dev"}}),
		sessions: &fakeSessions{clients: map[string]*http.Client{}},
		applier:  &recordingApplier{},
		infoFail: &atomic.Bool{},
		clock:    &clock{t: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)},
	}
	h.agent = httptest.NewServer(agent.NewHandler(h.applier, func(context.Context) (agentapi.Info, error) {
		if h.infoFail.Load() {
			return agentapi.Info{}, errors.New("unreachable")
		}
		return agentapi.Info{KubernetesVersion: "v1.36.0", AgentVersion: "test"}, nil
	}))
	t.Cleanup(h.agent.Close)
	h.fleet = New(h.client, h.sessions, Options{Now: h.clock.Now})
	return h
}

func (h *harness) status(t *testing.T) v1alpha1.ClusterStatus {
	t.Helper()
	var c v1alpha1.Cluster
	if err := h.client.Get(context.Background(), types.NamespacedName{Name: "dev"}, &c); err != nil {
		t.Fatal(err)
	}
	return c.Status
}

func desiredObjects() []client.Object {
	return []client.Object{&rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "k12r:dev-edit", Namespace: "team-a", Labels: map[string]string{rbac.ManagedLabel: "true"}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "edit"},
	}}
}

func TestPublishWhileConnectedSyncsAndRecordsStatus(t *testing.T) {
	h := newHarness(t)
	h.sessions.connect("dev", h.agent)

	if err := h.fleet.Publish(context.Background(), "dev", desiredObjects()); err != nil {
		t.Fatal(err)
	}
	if h.applier.Calls() != 1 || h.applier.last.Len() != 1 {
		t.Fatalf("agent received %d calls, last len %d", h.applier.Calls(), h.applier.last.Len())
	}
	st := h.status(t)
	if st.RBACSync.AppliedObjects != 1 || st.RBACSync.Error != "" || st.RBACSync.LastSyncTime == nil {
		t.Fatalf("rbacSync = %+v", st.RBACSync)
	}
}

func TestPublishWhileDisconnectedIsDeliveredOnConnect(t *testing.T) {
	h := newHarness(t)
	if err := h.fleet.Publish(context.Background(), "dev", desiredObjects()); err != nil {
		t.Fatal(err)
	}
	if h.applier.Calls() != 0 {
		t.Fatal("nothing should be sent without a tunnel")
	}

	h.sessions.connect("dev", h.agent)
	h.fleet.OnConnect("dev")

	st := h.status(t)
	if st.Phase != v1alpha1.ClusterPhaseConnected || st.KubernetesVersion != "v1.36.0" || st.AgentVersion != "test" || st.LastHeartbeat == nil {
		t.Fatalf("status after connect = %+v", st)
	}
	if h.applier.Calls() != 1 {
		t.Fatalf("stored state not delivered on connect (calls=%d)", h.applier.Calls())
	}
}

func TestOnDisconnectMarksClusterDisconnected(t *testing.T) {
	h := newHarness(t)
	h.sessions.connect("dev", h.agent)
	h.fleet.OnConnect("dev")
	h.sessions.Close("dev")
	h.fleet.OnDisconnect("dev")
	if st := h.status(t); st.Phase != v1alpha1.ClusterPhaseDisconnected {
		t.Fatalf("phase = %s", st.Phase)
	}
}

func TestOnDisconnectIgnoredWhenAlreadyReconnected(t *testing.T) {
	h := newHarness(t)
	h.sessions.connect("dev", h.agent)
	h.fleet.OnConnect("dev")
	h.fleet.OnDisconnect("dev") // stale event: a session is still registered
	if st := h.status(t); st.Phase != v1alpha1.ClusterPhaseConnected {
		t.Fatalf("phase = %s", st.Phase)
	}
}

func TestTickClosesSessionsWithStaleHeartbeat(t *testing.T) {
	h := newHarness(t)
	h.sessions.connect("dev", h.agent)
	h.fleet.OnConnect("dev")

	h.infoFail.Store(true)
	h.clock.Advance(30 * time.Second)
	h.fleet.tick(context.Background())
	if len(h.sessions.closed) != 0 {
		t.Fatal("closed before the heartbeat timeout")
	}

	h.clock.Advance(20 * time.Second)
	h.fleet.tick(context.Background())
	if !slices.Equal(h.sessions.closed, []string{"dev"}) {
		t.Fatalf("closed = %v", h.sessions.closed)
	}
}

func TestTickResyncsPeriodically(t *testing.T) {
	h := newHarness(t)
	h.sessions.connect("dev", h.agent)
	if err := h.fleet.Publish(context.Background(), "dev", desiredObjects()); err != nil {
		t.Fatal(err)
	}
	h.fleet.OnConnect("dev")
	calls := h.applier.Calls()

	h.clock.Advance(15 * time.Second)
	h.fleet.tick(context.Background())
	if h.applier.Calls() != calls {
		t.Fatal("resynced before ResyncInterval")
	}

	h.clock.Advance(time.Minute)
	h.fleet.tick(context.Background())
	if h.applier.Calls() != calls+1 {
		t.Fatalf("expected a periodic resync (calls %d -> %d)", calls, h.applier.Calls())
	}
	if st := h.status(t); !st.LastHeartbeat.Time.Equal(h.clock.Now()) {
		t.Fatalf("lastHeartbeat = %v, want %v", st.LastHeartbeat, h.clock.Now())
	}
}

func TestTickClosesTunnelOfDeletedCluster(t *testing.T) {
	h := newHarness(t)
	h.sessions.connect("dev", h.agent)
	h.fleet.OnConnect("dev")
	if err := h.client.Delete(context.Background(), &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "dev"}}); err != nil {
		t.Fatal(err)
	}
	h.fleet.tick(context.Background())
	if !slices.Equal(h.sessions.closed, []string{"dev"}) {
		t.Fatalf("closed = %v", h.sessions.closed)
	}
}
```

Nota: o fake client trunca `metav1.Time` para segundos; o relógio do teste começa em segundo exato e só avança em segundos inteiros, então a comparação de `lastHeartbeat` é exata.

- [ ] **Step 3: Rodar e ver falhar**

Run: `go test ./internal/fleet/...` → FAIL (pacote inexistente).

- [ ] **Step 4: Implementar `internal/fleet/auth.go`**

```go
package fleet

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/controller"
)

// SecretAuthenticator checks an agent token against its Cluster's token Secret.
type SecretAuthenticator struct {
	Reader    client.Reader
	Namespace string
}

func (a SecretAuthenticator) Authenticate(ctx context.Context, cluster, token string) error {
	var c v1alpha1.Cluster
	if err := a.Reader.Get(ctx, types.NamespacedName{Name: cluster}, &c); err != nil {
		return fmt.Errorf("get cluster %q: %w", cluster, err)
	}
	var s corev1.Secret
	key := types.NamespacedName{Namespace: a.Namespace, Name: controller.AgentTokenSecretName(&c)}
	if err := a.Reader.Get(ctx, key, &s); err != nil {
		return fmt.Errorf("get agent token secret: %w", err)
	}
	want := s.Data["token"]
	if len(want) == 0 || subtle.ConstantTimeCompare(want, []byte(token)) != 1 {
		return errors.New("invalid agent token")
	}
	return nil
}
```

- [ ] **Step 5: Implementar `internal/fleet/fleet.go`**

```go
// Package fleet keeps every connected cluster in sync: it delivers the desired
// RBAC state to agents, tracks heartbeats and reflects both in Cluster status.
package fleet

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/agentapi"
)

const (
	DefaultHeartbeatInterval = 15 * time.Second
	DefaultHeartbeatTimeout  = 45 * time.Second
	DefaultResyncInterval    = time.Minute
	DefaultRequestTimeout    = 10 * time.Second
)

// Sessions is the view of live tunnels the Fleet needs (*tunnel.Registry).
type Sessions interface {
	HTTPClient(cluster string) (*http.Client, bool)
	Close(cluster string)
	Clusters() []string
}

// Options tunes the Fleet; zero values take the defaults.
type Options struct {
	HeartbeatInterval time.Duration
	HeartbeatTimeout  time.Duration
	ResyncInterval    time.Duration
	RequestTimeout    time.Duration
	Now               func() time.Time
	Log               logr.Logger
}

// Fleet implements controller.RBACPublisher on top of agent tunnels.
type Fleet struct {
	client   client.Client
	sessions Sessions
	opts     Options
	locks    sync.Map // cluster -> *sync.Mutex, serializes syncs per cluster

	mu       sync.Mutex
	desired  map[string]agentapi.DesiredState
	lastSeen map[string]time.Time
	lastSync map[string]time.Time
}

func New(c client.Client, s Sessions, o Options) *Fleet {
	if o.HeartbeatInterval <= 0 {
		o.HeartbeatInterval = DefaultHeartbeatInterval
	}
	if o.HeartbeatTimeout <= 0 {
		o.HeartbeatTimeout = DefaultHeartbeatTimeout
	}
	if o.ResyncInterval <= 0 {
		o.ResyncInterval = DefaultResyncInterval
	}
	if o.RequestTimeout <= 0 {
		o.RequestTimeout = DefaultRequestTimeout
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log.GetSink() == nil {
		o.Log = logr.Discard()
	}
	return &Fleet{
		client:   c,
		sessions: s,
		opts:     o,
		desired:  map[string]agentapi.DesiredState{},
		lastSeen: map[string]time.Time{},
		lastSync: map[string]time.Time{},
	}
}

// +kubebuilder:rbac:groups=k12r.io,resources=clusters,verbs=get;list;watch
// +kubebuilder:rbac:groups=k12r.io,resources=clusters/status,verbs=get;update;patch

// Publish records the desired state of a cluster and delivers it if connected.
func (f *Fleet) Publish(ctx context.Context, cluster string, objs []client.Object) error {
	state, err := agentapi.FromObjects(objs)
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.desired[cluster] = state
	f.mu.Unlock()
	return f.sync(ctx, cluster)
}

// OnConnect marks the cluster Connected and delivers its desired state.
func (f *Fleet) OnConnect(cluster string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*f.opts.RequestTimeout)
	defer cancel()
	now := f.opts.Now()
	f.mu.Lock()
	f.lastSeen[cluster] = now
	f.mu.Unlock()

	var info agentapi.Info
	var infoErr error
	if hc, ok := f.sessions.HTTPClient(cluster); ok {
		info, infoErr = agentapi.GetInfo(ctx, hc)
	}
	if infoErr != nil {
		f.opts.Log.Error(infoErr, "read agent info", "cluster", cluster)
	}
	err := f.patchStatus(ctx, cluster, func(st *v1alpha1.ClusterStatus) {
		st.Phase = v1alpha1.ClusterPhaseConnected
		st.LastHeartbeat = metaTime(now)
		if infoErr == nil {
			st.KubernetesVersion, st.AgentVersion = info.KubernetesVersion, info.AgentVersion
		}
	})
	if err != nil {
		f.opts.Log.Error(err, "mark cluster connected", "cluster", cluster)
	}
	if err := f.sync(ctx, cluster); err != nil {
		f.opts.Log.Error(err, "initial rbac sync", "cluster", cluster)
	}
}

// OnDisconnect marks the cluster Disconnected unless it already reconnected.
func (f *Fleet) OnDisconnect(cluster string) {
	if _, ok := f.sessions.HTTPClient(cluster); ok {
		return
	}
	f.mu.Lock()
	delete(f.lastSeen, cluster)
	delete(f.lastSync, cluster)
	f.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), f.opts.RequestTimeout)
	defer cancel()
	err := f.patchStatus(ctx, cluster, func(st *v1alpha1.ClusterStatus) {
		st.Phase = v1alpha1.ClusterPhaseDisconnected
	})
	if err != nil && !apierrors.IsNotFound(err) {
		f.opts.Log.Error(err, "mark cluster disconnected", "cluster", cluster)
	}
}

// NeedLeaderElection is false: heartbeats run where the tunnels live.
func (f *Fleet) NeedLeaderElection() bool { return false }

// Start runs the heartbeat / resync loop.
func (f *Fleet) Start(ctx context.Context) error {
	t := time.NewTicker(f.opts.HeartbeatInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			f.tick(ctx)
		}
	}
}

func (f *Fleet) tick(ctx context.Context) {
	now := f.opts.Now()
	for _, cluster := range f.sessions.Clusters() {
		hc, ok := f.sessions.HTTPClient(cluster)
		if !ok {
			continue
		}
		reqCtx, cancel := context.WithTimeout(ctx, f.opts.RequestTimeout)
		info, err := agentapi.GetInfo(reqCtx, hc)
		cancel()

		f.mu.Lock()
		if err == nil {
			f.lastSeen[cluster] = now
		}
		lastSeen, lastSync := f.lastSeen[cluster], f.lastSync[cluster]
		f.mu.Unlock()

		if err != nil {
			if now.Sub(lastSeen) > f.opts.HeartbeatTimeout {
				f.opts.Log.Info("heartbeat timeout, closing tunnel", "cluster", cluster, "error", err.Error())
				f.sessions.Close(cluster)
			}
			continue
		}
		perr := f.patchStatus(ctx, cluster, func(st *v1alpha1.ClusterStatus) {
			st.Phase = v1alpha1.ClusterPhaseConnected
			st.LastHeartbeat = metaTime(now)
			st.KubernetesVersion, st.AgentVersion = info.KubernetesVersion, info.AgentVersion
		})
		if apierrors.IsNotFound(perr) {
			f.opts.Log.Info("cluster deleted, closing tunnel", "cluster", cluster)
			f.sessions.Close(cluster)
			continue
		}
		if perr != nil {
			f.opts.Log.Error(perr, "record heartbeat", "cluster", cluster)
		}
		if now.Sub(lastSync) >= f.opts.ResyncInterval {
			if err := f.sync(ctx, cluster); err != nil {
				f.opts.Log.Error(err, "periodic rbac resync", "cluster", cluster)
			}
		}
	}
}

// sync delivers the latest desired state; one sync per cluster at a time so a
// stale state can never overwrite a newer one.
func (f *Fleet) sync(ctx context.Context, cluster string) error {
	l, _ := f.locks.LoadOrStore(cluster, &sync.Mutex{})
	lock := l.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	f.mu.Lock()
	state, ok := f.desired[cluster]
	f.mu.Unlock()
	if !ok {
		return nil
	}
	hc, ok := f.sessions.HTTPClient(cluster)
	if !ok {
		return nil // delivered by OnConnect
	}

	reqCtx, cancel := context.WithTimeout(ctx, f.opts.RequestTimeout)
	defer cancel()
	res, err := agentapi.PutRBAC(reqCtx, hc, state)
	now := f.opts.Now()
	f.mu.Lock()
	f.lastSync[cluster] = now
	f.mu.Unlock()

	result := v1alpha1.RBACSyncStatus{LastSyncTime: metaTime(now)}
	if err != nil {
		result.Error = err.Error()
	} else {
		result.AppliedObjects = int32(res.Applied) //nolint:gosec // bounded by the desired state size
		result.Error = strings.Join(res.Errors, "; ")
	}
	if perr := f.patchStatus(ctx, cluster, func(st *v1alpha1.ClusterStatus) { st.RBACSync = result }); perr != nil {
		f.opts.Log.Error(perr, "record rbac sync", "cluster", cluster)
	}
	if err != nil {
		return fmt.Errorf("sync rbac to cluster %s: %w", cluster, err)
	}
	return nil
}

func (f *Fleet) patchStatus(ctx context.Context, cluster string, mutate func(*v1alpha1.ClusterStatus)) error {
	var c v1alpha1.Cluster
	if err := f.client.Get(ctx, types.NamespacedName{Name: cluster}, &c); err != nil {
		return err
	}
	orig := c.DeepCopy()
	mutate(&c.Status)
	if equality.Semantic.DeepEqual(orig.Status, c.Status) {
		return nil
	}
	return f.client.Status().Patch(ctx, &c, client.MergeFrom(orig))
}

func metaTime(t time.Time) *metav1.Time {
	mt := metav1.NewTime(t)
	return &mt
}
```

- [ ] **Step 6: Rodar e ver passar**

Run: `go test -race ./internal/fleet/...`
Expected: PASS em todos os testes do pacote.

- [ ] **Step 7: Commit**

```bash
git add internal/fleet
git commit -m "feat(fleet): deliver desired RBAC to agents and track cluster health

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 6: Teste de integração em processo (fleet + túnel + agente + apiserver real)

**Files:**
- Test: `internal/integration/agent_tunnel_test.go`

**Interfaces:**
- Consumes: `pki`, `tunnel.Server`, `tunnel.NewRegistry`, `tunnel.Serve`, `fleet.New`, `fleet.SecretAuthenticator`, `agent.Applier`, `agent.NewHandler` (Tasks 2–5).
- Produces: nenhum código de produção; protege o caminho completo `Publish → túnel → agente → apiserver`.

- [ ] **Step 1: Escrever o teste**

`internal/integration/agent_tunnel_test.go`:

```go
// Package integration exercises the manager, tunnel and agent together.
package integration

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/agent"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/fleet"
	"github.com/lbernardo/k12r/internal/pki"
	"github.com/lbernardo/k12r/internal/rbac"
	"github.com/lbernardo/k12r/internal/tunnel"
)

var target client.Client

func TestMain(m *testing.M) {
	env := &envtest.Environment{}
	cfg, err := env.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, "start envtest:", err)
		os.Exit(1)
	}
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	target, err = client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		fmt.Fprintln(os.Stderr, "create client:", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = env.Stop()
	os.Exit(code)
}

func eventually(t *testing.T, what string, check func() error) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	var err error
	for time.Now().Before(deadline) {
		if err = check(); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s: %v", what, err)
}

func TestAgentSyncsRBACThroughTunnel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	mgrClient := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(
			&v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "dev"}},
			&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "dev-agent-token", Namespace: "k12r-system"}, Data: map[string][]byte{"token": []byte("s3cret")}},
		).
		WithStatusSubresource(&v1alpha1.Cluster{}).
		Build()

	// Manager side.
	ca, err := pki.NewCA(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cert, err := ca.IssueServerCert([]string{"127.0.0.1"}, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	registry := tunnel.NewRegistry()
	fl := fleet.New(mgrClient, registry, fleet.Options{HeartbeatInterval: 200 * time.Millisecond, HeartbeatTimeout: 2 * time.Second})
	registry.SetHooks(fl.OnConnect, fl.OnDisconnect)
	go func() { _ = fl.Start(ctx) }()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &tunnel.Server{
		Listener: lis,
		TLS:      &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13},
		Auth:     fleet.SecretAuthenticator{Reader: mgrClient, Namespace: "k12r-system"},
		Registry: registry,
		Log:      logr.Discard(),
	}
	go func() { _ = srv.Start(ctx) }()

	// Agent side, against a real API server.
	err = target.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "team-a"}})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		t.Fatal(err)
	}
	handler := agent.NewHandler(&agent.Applier{Client: target, FieldOwner: "k12r-agent"}, func(context.Context) (agentapi.Info, error) {
		return agentapi.Info{KubernetesVersion: "v-envtest", AgentVersion: "test"}, nil
	})
	agentCtx, stopAgent := context.WithCancel(ctx)
	go func() {
		_ = tunnel.Serve(agentCtx, tunnel.ClientConfig{
			Address:    lis.Addr().String(),
			Cluster:    "dev",
			Token:      "s3cret",
			TLS:        &tls.Config{RootCAs: ca.CertPool(), MinVersion: tls.VersionTLS13},
			MinBackoff: 100 * time.Millisecond,
		}, handler, logr.Discard())
	}()

	clusterStatus := func() (v1alpha1.ClusterStatus, error) {
		var c v1alpha1.Cluster
		err := mgrClient.Get(ctx, types.NamespacedName{Name: "dev"}, &c)
		return c.Status, err
	}

	eventually(t, "cluster connected", func() error {
		st, err := clusterStatus()
		if err != nil {
			return err
		}
		if st.Phase != v1alpha1.ClusterPhaseConnected || st.AgentVersion != "test" {
			return fmt.Errorf("status %+v", st)
		}
		return nil
	})

	rb := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "k12r:dev-edit", Namespace: "team-a", Labels: map[string]string{rbac.ManagedLabel: "true"}},
		Subjects:   []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "k12r:alice"}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "edit"},
	}
	if err := fl.Publish(ctx, "dev", []client.Object{rb}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "role binding in target cluster", func() error {
		var got rbacv1.RoleBinding
		if err := target.Get(ctx, types.NamespacedName{Namespace: "team-a", Name: "k12r:dev-edit"}, &got); err != nil {
			return err
		}
		if len(got.Subjects) != 1 || got.Subjects[0].Name != "k12r:alice" {
			return fmt.Errorf("subjects %+v", got.Subjects)
		}
		return nil
	})
	eventually(t, "rbacSync status", func() error {
		st, err := clusterStatus()
		if err != nil {
			return err
		}
		if st.RBACSync.AppliedObjects != 1 || st.RBACSync.Error != "" {
			return fmt.Errorf("rbacSync %+v", st.RBACSync)
		}
		return nil
	})

	if err := fl.Publish(ctx, "dev", nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "role binding pruned", func() error {
		err := target.Get(ctx, types.NamespacedName{Namespace: "team-a", Name: "k12r:dev-edit"}, &rbacv1.RoleBinding{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("still present (err=%v)", err)
	})

	stopAgent()
	eventually(t, "cluster disconnected", func() error {
		st, err := clusterStatus()
		if err != nil {
			return err
		}
		if st.Phase != v1alpha1.ClusterPhaseDisconnected {
			return fmt.Errorf("phase %s", st.Phase)
		}
		return nil
	})
}
```

- [ ] **Step 2: Rodar**

Run: `make test`
Expected: PASS em `internal/integration`. (Se falhar, o defeito está em uma das Tasks 1–5: corrija lá e adicione um teste unitário que reproduza o problema antes de seguir.)

- [ ] **Step 3: Commit**

```bash
git add internal/integration
git commit -m "test: cover manager-to-agent RBAC sync through the tunnel end to end

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 7: Subcomando `agent` e ligação no manager

**Files:**
- Create: `cmd/k12r/agent.go`
- Modify: `cmd/k12r/main.go`, `cmd/k12r/manager.go`, `internal/controller/cluster_controller.go`

**Interfaces:**
- Consumes: tudo das Tasks 1–5.
- Produces:
  - `k12r agent` com flags `--manager-address` (env `K12R_MANAGER_ADDRESS`), `--cluster` (env `K12R_CLUSTER`), `--token-file` (padrão: env `K12R_AGENT_TOKEN`), `--ca-file` (padrão `/etc/k12r/ca.crt`), `--server-name`.
  - `k12r manager` com novas flags `--tunnel-bind-address` (padrão `:7443`) e `--tunnel-hostnames` (padrão `localhost,127.0.0.1`).
  - `var version = "dev"` em `cmd/k12r/main.go` (sobrescrito via `-ldflags "-X main.version=..."` na Fase 7).

- [ ] **Step 1: `cmd/k12r/main.go`**

Substituir o conteúdo por:

```go
package main

import (
	"os"

	"github.com/spf13/cobra"
)

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	root := &cobra.Command{
		Use:          "k12r",
		Short:        "k12r — Kubernetes access management platform",
		SilenceUsage: true,
		Version:      version,
	}
	root.AddCommand(newManagerCommand(), newAgentCommand())
	if err := root.Execute(); err != nil {
		os.Exit(1)
	}
}
```

- [ ] **Step 2: `cmd/k12r/agent.go`**

```go
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/discovery"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	"github.com/lbernardo/k12r/internal/agent"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/tunnel"
)

type agentOptions struct {
	managerAddress string
	cluster        string
	tokenFile      string
	caFile         string
	serverName     string
	zap            zap.Options
}

func newAgentCommand() *cobra.Command {
	var o agentOptions
	cmd := &cobra.Command{
		Use:   "agent",
		Short: "Run the k12r agent inside a target cluster",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runAgent(o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.managerAddress, "manager-address", os.Getenv("K12R_MANAGER_ADDRESS"), "Tunnel endpoint of the k12r manager, host:port (env K12R_MANAGER_ADDRESS)")
	f.StringVar(&o.cluster, "cluster", os.Getenv("K12R_CLUSTER"), "Name of this cluster's Cluster object (env K12R_CLUSTER)")
	f.StringVar(&o.tokenFile, "token-file", "", "File holding the agent token (default: env K12R_AGENT_TOKEN)")
	f.StringVar(&o.caFile, "ca-file", "/etc/k12r/ca.crt", "PEM file with the k12r CA certificate")
	f.StringVar(&o.serverName, "server-name", "", "Override the TLS server name of the manager")
	gfs := flag.NewFlagSet("zap", flag.ExitOnError)
	o.zap.BindFlags(gfs)
	f.AddGoFlagSet(gfs)
	return cmd
}

func readToken(file string) (string, error) {
	if file == "" {
		if t := os.Getenv("K12R_AGENT_TOKEN"); t != "" {
			return t, nil
		}
		return "", errors.New("agent token missing: set --token-file or K12R_AGENT_TOKEN")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("read token file: %w", err)
	}
	return strings.TrimSpace(string(raw)), nil
}

func runAgent(o agentOptions) error {
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&o.zap)))
	log := ctrl.Log.WithName("agent")
	ctx := ctrl.SetupSignalHandler()

	if o.managerAddress == "" || o.cluster == "" {
		return errors.New("--manager-address and --cluster are required")
	}
	token, err := readToken(o.tokenFile)
	if err != nil {
		return err
	}
	caPEM, err := os.ReadFile(o.caFile)
	if err != nil {
		return fmt.Errorf("read CA file: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return fmt.Errorf("no certificates found in %s", o.caFile)
	}

	cfg := ctrl.GetConfigOrDie()
	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return fmt.Errorf("create kubernetes client: %w", err)
	}
	dc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return fmt.Errorf("create discovery client: %w", err)
	}
	info := func(context.Context) (agentapi.Info, error) {
		v, err := dc.ServerVersion()
		if err != nil {
			return agentapi.Info{}, fmt.Errorf("read server version: %w", err)
		}
		return agentapi.Info{KubernetesVersion: v.GitVersion, AgentVersion: version}, nil
	}
	handler := agent.NewHandler(&agent.Applier{Client: c, FieldOwner: "k12r-agent"}, info)

	log.Info("starting agent", "cluster", o.cluster, "manager", o.managerAddress, "version", version)
	return tunnel.Serve(ctx, tunnel.ClientConfig{
		Address: o.managerAddress,
		Cluster: o.cluster,
		Token:   token,
		TLS:     &tls.Config{RootCAs: roots, ServerName: o.serverName, MinVersion: tls.VersionTLS13},
	}, handler, log)
}
```

- [ ] **Step 3: Ligar CA, túnel e fleet em `cmd/k12r/manager.go`**

- imports novos: `"crypto/tls"`, `"time"`, `"sigs.k8s.io/controller-runtime/pkg/client"`, `"github.com/lbernardo/k12r/internal/fleet"`, `"github.com/lbernardo/k12r/internal/pki"`, `"github.com/lbernardo/k12r/internal/tunnel"`.
- campos novos em `managerOptions`:

```go
	tunnelAddr      string
	tunnelHostnames []string
```

- flags novas em `newManagerCommand`, após `--database-url`:

```go
	f.StringVar(&o.tunnelAddr, "tunnel-bind-address", ":7443", "Address where agents open their tunnels")
	f.StringSliceVar(&o.tunnelHostnames, "tunnel-hostnames", []string{"localhost", "127.0.0.1"}, "DNS names / IPs placed in the tunnel server certificate")
```

- em `runManager`, substituir o bloco atual de `controller.Setup(...)` (o que usa `controller.NewMemoryPublisher()`) por:

```go
	setupClient, err := client.New(mgr.GetConfig(), client.Options{Scheme: scheme})
	if err != nil {
		return fmt.Errorf("create setup client: %w", err)
	}
	ca, err := pki.EnsureCA(ctx, setupClient, o.namespace, time.Now())
	if err != nil {
		return fmt.Errorf("ensure CA: %w", err)
	}
	tunnelCert, err := ca.IssueServerCert(o.tunnelHostnames, 365*24*time.Hour, time.Now())
	if err != nil {
		return fmt.Errorf("issue tunnel certificate: %w", err)
	}

	registry := tunnel.NewRegistry()
	fl := fleet.New(mgr.GetClient(), registry, fleet.Options{Log: ctrl.Log.WithName("fleet")})
	registry.SetHooks(fl.OnConnect, fl.OnDisconnect)
	if err := mgr.Add(fl); err != nil {
		return fmt.Errorf("add fleet: %w", err)
	}
	if err := mgr.Add(&tunnel.Server{
		Addr:     o.tunnelAddr,
		TLS:      &tls.Config{Certificates: []tls.Certificate{tunnelCert}, MinVersion: tls.VersionTLS13},
		Auth:     fleet.SecretAuthenticator{Reader: mgr.GetClient(), Namespace: o.namespace},
		Registry: registry,
		Log:      ctrl.Log.WithName("tunnel"),
	}); err != nil {
		return fmt.Errorf("add tunnel server: %w", err)
	}

	if err := controller.Setup(mgr, controller.Options{Namespace: o.namespace, Publisher: fl}); err != nil {
		return err
	}
```

- [ ] **Step 4: Ignorar heartbeats no `ClusterReconciler`**

Os heartbeats atualizam o status a cada 15s; o `ClusterReconciler` só precisa reagir a mudanças de spec e do Secret. Em `internal/controller/cluster_controller.go`, importar `"sigs.k8s.io/controller-runtime/pkg/builder"` e `"sigs.k8s.io/controller-runtime/pkg/predicate"` e trocar `For(&v1alpha1.Cluster{}).` por:

```go
		For(&v1alpha1.Cluster{}, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
```

(Eventos de criação passam pelo predicado, então o token continua sendo gerado.)

- [ ] **Step 5: Verificar**

```bash
go mod tidy && make test && make build && ./bin/k12r agent --help && ./bin/k12r manager --help | grep tunnel && ./bin/k12r --version
```

Expected: testes passam; o help do agente lista `--manager-address`, `--cluster`, `--token-file`, `--ca-file`; o do manager lista `--tunnel-bind-address` e `--tunnel-hostnames`; `k12r version dev`. `grep '^go ' go.mod` → `go 1.26.0`.

- [ ] **Step 6: Commit**

```bash
git add -A
git commit -m "feat: add agent command and wire tunnel and fleet into the manager

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 8: Manifests do agente, documentação e verificação em dois clusters kind

**Files:**
- Create: `config/agent/kustomization.yaml`, `config/agent/namespace.yaml`, `config/agent/service_account.yaml`, `config/agent/rbac.yaml`, `config/agent/deployment.yaml`
- Modify: `README.md`

**Interfaces:**
- Consumes: imagem do `Dockerfile` (ENTRYPOINT `/k12r manager`, sobrescrito por `command`/`args`); Secret `k12r-agent` criado pelo operador com as chaves `cluster`, `manager-address`, `token`, `ca.crt`.

- [ ] **Step 1: Manifests**

`config/agent/kustomization.yaml`:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
namespace: k12r-system
resources:
- namespace.yaml
- service_account.yaml
- rbac.yaml
- deployment.yaml
```

`config/agent/namespace.yaml`:

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: k12r-system
```

`config/agent/service_account.yaml`:

```yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: k12r-agent
```

`config/agent/rbac.yaml`:

```yaml
# The agent materializes arbitrary RolePermission rules, so it needs escalate/bind
# on RBAC objects. It only ever touches objects labeled k12r.io/managed=true.
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: k12r-agent
rules:
- apiGroups: [rbac.authorization.k8s.io]
  resources: [clusterroles, clusterrolebindings, rolebindings]
  verbs: [get, list, watch, create, update, patch, delete, escalate, bind]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: k12r-agent
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: k12r-agent
subjects:
- kind: ServiceAccount
  name: k12r-agent
  namespace: k12r-system
```

`config/agent/deployment.yaml`:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: k12r-agent
  labels:
    app.kubernetes.io/name: k12r-agent
spec:
  replicas: 1
  selector:
    matchLabels:
      app.kubernetes.io/name: k12r-agent
  template:
    metadata:
      labels:
        app.kubernetes.io/name: k12r-agent
    spec:
      serviceAccountName: k12r-agent
      securityContext:
        runAsNonRoot: true
        seccompProfile:
          type: RuntimeDefault
      containers:
      - name: agent
        image: k12r:dev
        command: ["/k12r"]
        args: ["agent"]
        env:
        - name: K12R_CLUSTER
          valueFrom:
            secretKeyRef: {name: k12r-agent, key: cluster}
        - name: K12R_MANAGER_ADDRESS
          valueFrom:
            secretKeyRef: {name: k12r-agent, key: manager-address}
        - name: K12R_AGENT_TOKEN
          valueFrom:
            secretKeyRef: {name: k12r-agent, key: token}
        volumeMounts:
        - name: ca
          mountPath: /etc/k12r
          readOnly: true
        securityContext:
          allowPrivilegeEscalation: false
          readOnlyRootFilesystem: true
          capabilities:
            drop: [ALL]
        resources:
          requests: {cpu: 10m, memory: 32Mi}
          limits: {memory: 128Mi}
      volumes:
      - name: ca
        secret:
          secretName: k12r-agent
          items:
          - key: ca.crt
            path: ca.crt
```

Validar: `kubectl kustomize config/agent >/dev/null && echo ok`.

- [ ] **Step 2: README — seção do agente**

Acrescentar a `README.md`, depois da seção "Aprovar uma AccessRequest":

````markdown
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
````

- [ ] **Step 3: Verificação manual em dois clusters kind**

Pré-requisitos: Docker rodando e `kind` instalado. Use **somente** os contextos `kind-k12r-mgr` e `kind-k12r-target`.

```bash
kind create cluster --name k12r-mgr
kind create cluster --name k12r-target
kind get kubeconfig --name k12r-mgr > /tmp/mgr.kubeconfig
kind get kubeconfig --name k12r-target > /tmp/target.kubeconfig
```

Manager (terminal 1):

```bash
export KUBECONFIG=/tmp/mgr.kubeconfig
make install && kubectl create namespace k12r-system
eval "$(./hack/dev-postgres.sh)"
go run ./cmd/k12r manager --metrics-secure=false --health-probe-bind-address=:18081
```

Terminal 2 (samples + agente para `dev-br`):

```bash
export KUBECONFIG=/tmp/mgr.kubeconfig
kubectl apply -k config/samples
kubectl -n k12r-system get secret k12r-ca -o jsonpath='{.data.tls\.crt}' | base64 -d > /tmp/k12r-ca.crt
export K12R_AGENT_TOKEN=$(kubectl -n k12r-system get secret dev-br-agent-token -o jsonpath='{.data.token}' | base64 -d)
KUBECONFIG=/tmp/target.kubeconfig go run ./cmd/k12r agent --manager-address localhost:7443 --cluster dev-br --ca-file /tmp/k12r-ca.crt
```

Checagens (terminal 3) e resultados esperados:

1. `KUBECONFIG=/tmp/mgr.kubeconfig kubectl get clusters.k12r.io` → `dev-br` `Connected` com versão Kubernetes preenchida; `prod-us` `Pending`.
2. `KUBECONFIG=/tmp/mgr.kubeconfig kubectl get clusters.k12r.io dev-br -o jsonpath='{.status.rbacSync.error}'` → erro mencionando os namespaces `team-a`/`team-b` inexistentes (o agente aplica o resto e reporta).
3. `KUBECONFIG=/tmp/target.kubeconfig kubectl create namespace team-a && KUBECONFIG=/tmp/target.kubeconfig kubectl create namespace team-b` → em até 1 min (ressincronização) `kubectl get rolebindings -A -l k12r.io/managed=true` no target mostra `k12r:dev-edit` nos dois namespaces e `rbacSync.error` fica vazio.
4. `KUBECONFIG=/tmp/target.kubeconfig kubectl auth can-i create deployments -n team-a --as k12r:alice` → `yes`; `--as k12r:bob` → `no`.
5. Apagar manualmente `KUBECONFIG=/tmp/target.kubeconfig kubectl -n team-a delete rolebinding k12r:dev-edit` → recriado em até 1 min (correção de drift).
6. `KUBECONFIG=/tmp/mgr.kubeconfig kubectl patch users.k12r.io alice --type=merge -p '{"spec":{"disabled":true}}'` → os RoleBindings somem do target em segundos.
7. Parar o agente (Ctrl+C) → `dev-br` fica `Disconnected`. Subir de novo → volta a `Connected`.
8. `KUBECONFIG=/tmp/target.kubeconfig kubectl apply --dry-run=server -k config/agent` → aceito pelo apiserver.

Limpeza:

```bash
kind delete cluster --name k12r-mgr && kind delete cluster --name k12r-target && docker rm -f k12r-postgres
```

- [ ] **Step 4: Commit**

```bash
git add -A
git commit -m "feat(agent): add agent deployment manifests and connection docs

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

## Cobertura da spec (Fase 2)

| Requisito da spec | Task |
|---|---|
| Agente em cada cluster abre conexão de saída (gRPC bidi + TLS) | 3, 7 |
| Multiplexação yamux sobre o stream | 3 |
| Autenticação do agente pelo token do Cluster | 3, 5 |
| Heartbeat 15s; `Disconnected` após 45s | 5 |
| `Cluster.status`: phase, lastHeartbeat, kubernetesVersion, agentVersion, rbacSync | 5 |
| Reconexão com backoff exponencial | 3 |
| Agente aplica RBAC (server-side apply) e remove órfãos com `k12r.io/managed` | 4 |
| Manager calcula o RBAC desejado e envia ao agente | 5, 7 |
| CA interna em `k12r-ca` | 2, 7 |
| Comando/manifest de instalação do agente | 7, 8 |

**Fica para fases seguintes:** troca do token por certificado de agente com rotação e `Impersonate-*` + proxy (Fase 3, que usa `Registry.HTTPClient` sobre o mesmo túnel); comando de instalação gerado na web (Fase 4); Helm chart do agente e build de imagem versionada (Fase 7); roteamento entre réplicas via `tunnel_routes` (HA, pós-MVP).
