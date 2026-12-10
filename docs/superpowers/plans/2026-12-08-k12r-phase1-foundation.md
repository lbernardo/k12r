# k12r Fase 1 — Fundação: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Projeto Go/kubebuilder com os 5 CRDs (`k12r.io/v1alpha1`), cálculo puro de permissões/RBAC, controllers que preenchem status e publicam o RBAC desejado por cluster, e PostgreSQL com migrações — tudo verificável aplicando CRDs via kubectl.

**Architecture:** Um binário `k12r` (cobra) com subcomando `manager` que roda controller-runtime. A lógica de segurança fica em `internal/rbac` (funções puras, sem I/O). Três reconcilers: `ClusterReconciler` (token do agente), `AccessRequestReconciler` (validação/expiração) e `AccessReconciler` (recalcula tudo de forma global e publica o RBAC desejado num `RBACPublisher` — na Fase 1 um publisher em memória; na Fase 2 o túnel). `internal/store` abre o Postgres e roda migrações goose embutidas.

**Tech Stack:** Go 1.26, kubebuilder v4 (go/v4), controller-runtime, envtest + Ginkgo/Gomega, cobra, pgx v5, goose v3, testcontainers-go, go-cmp.

**Spec:** `docs/superpowers/specs/2026-12-08-k12r-design.md`

## Global Constraints

- Go: diretiva `go 1.26` no `go.mod` (sem linha `toolchain` acima de 1.26); imagem Docker `golang:1.26`.
- Módulo Go: `github.com/lbernardo/k12r`.
- API group/versão: `k12r.io/v1alpha1`; todos os CRDs **cluster-scoped**.
- Namespace da plataforma (Secrets): `k12r-system` (flag `--namespace`, env `POD_NAMESPACE`).
- Subjects/objetos RBAC gerados usam prefixo `k12r:`; todo objeto gerado tem label `k12r.io/managed=true` e `k12r.io/role-permission=<nome>`.
- Banco: PostgreSQL, DSN via `--database-url` ou env `K12R_DATABASE_URL`.
- Commits em inglês, terminando com `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- Node/front não fazem parte desta fase.

## Notas de design específicas desta fase

- **Reconciliação global de acesso:** em vez de um controller por User e outro por RolePermission, um único `AccessReconciler` observa User, Group, RolePermission, Cluster e AccessRequest, sempre enfileira a chave fixa `global`, lista tudo e recalcula. Simples, determinístico e suficiente para milhares de objetos.
- **Subjects sempre por usuário:** o RBAC gerado usa apenas subjects `User k12r:<user>` (grupos são expandidos pelo `internal/rbac`). Assim, usuário desativado perde o binding mesmo que algum grupo ainda o liste.
- **Papel gerado:** RolePermission com `rules` vira `ClusterRole k12r:<rp>`; com `clusterRoleRef` reaproveita a ClusterRole existente. Namespaces → um `RoleBinding k12r:<rp>` por namespace; `["*"]` → `ClusterRoleBinding k12r:<rp>`.
- **Campo extra:** `User.status.idpGroups` (grupos do IdP gravados no login OIDC, Fase 3) — necessário para resolver `Group.spec.oidcGroups`.
- **Aprovação na Fase 1:** sem API ainda; aprova-se com `kubectl patch accessrequest <n> --subresource=status --type=merge -p '{"status":{"state":"Approved","reviewedBy":"bob"}}'`.

## Mapa de arquivos

| Arquivo | Responsabilidade |
|---|---|
| `cmd/k12r/main.go` | root cobra |
| `cmd/k12r/manager.go` | subcomando `manager` (flags, manager controller-runtime, store) |
| `api/v1alpha1/*_types.go` | tipos dos 5 CRDs + validação CEL |
| `api/v1alpha1/validation_test.go` | testes de validação dos CRDs (envtest) |
| `internal/rbac/rbac.go` | constantes, `Inputs`, `Grant` |
| `internal/rbac/groups.go` | `UserGroups` |
| `internal/rbac/clusters.go` | `MatchClusters` |
| `internal/rbac/grants.go` | `ComputeGrants`, `RequestActive` |
| `internal/rbac/desired.go` | `DesiredRBAC` |
| `internal/store/store.go` + `migrations/00001_init.sql` | conexão Postgres + migrações |
| `internal/controller/setup.go` | `Options`, `CacheOptions`, `Setup` (registra todos os reconcilers) |
| `internal/controller/cluster_controller.go` | token do agente + status do Cluster |
| `internal/controller/accessrequest_controller.go` | validação e expiração de AccessRequest |
| `internal/controller/publisher.go` | interface `RBACPublisher` + `MemoryPublisher` |
| `internal/controller/access_controller.go` | `AccessReconciler` global |
| `internal/controller/suite_test.go` | envtest + manager para testes de controller |
| `hack/dev-postgres.sh` | Postgres local via Docker |
| `config/samples/*.yaml` | exemplos de todos os CRDs |

---

### Task 1: Scaffold do projeto e binário `k12r manager`

**Files:**
- Create (via kubebuilder): `go.mod`, `Makefile`, `Dockerfile`, `PROJECT`, `config/**`, `api/v1alpha1/groupversion_info.go`, `api/v1alpha1/*_types.go` (stubs)
- Create: `cmd/k12r/main.go`, `cmd/k12r/manager.go`
- Delete: `cmd/main.go`, `test/` (e2e gerado), `.github/workflows/test-e2e.yml`
- Modify: `Makefile`, `Dockerfile`, `config/manager/manager.yaml`

**Interfaces:**
- Produces: `cmd/k12r` com `newManagerCommand() *cobra.Command`, `managerOptions{metricsAddr, probeAddr string; secureMetrics, enableLeaderElection bool; namespace string; zap zap.Options}` e `runManager(o managerOptions) error`. Tarefas seguintes adicionam campos/linhas aqui.

- [ ] **Step 1: Scaffold com kubebuilder**

Na raiz `/Users/lbernardo/development/k12r` (já tem `docs/` e `.git`):

```bash
kubebuilder init --plugins go/v4 --domain io --repo github.com/lbernardo/k12r --project-name k12r --owner "The k12r Authors"
for kind in Cluster User Group RolePermission AccessRequest; do
  kubebuilder create api --group k12r --version v1alpha1 --kind "$kind" --resource --controller=false
done
```

Expected: `api/v1alpha1/` com 5 arquivos `*_types.go` e `groupversion_info.go` contendo `Group: "k12r.io"`. Nenhum `internal/controller` gerado.

- [ ] **Step 2: Fixar Go 1.26**

```bash
go mod edit -go=1.26 -toolchain=none
sed -i '' -E 's/^FROM golang:[0-9.]+/FROM golang:1.26/' Dockerfile
grep -n '^go \|^toolchain' go.mod; grep -n '^FROM golang' Dockerfile
```

Expected: `go 1.26`, nenhuma linha `toolchain`, `FROM golang:1.26 AS builder`.

- [ ] **Step 3: Remover e2e gerado**

```bash
rm -rf test .github/workflows/test-e2e.yml
```

No `Makefile`, apague a variável `KIND_CLUSTER ?= ...` e os targets `setup-test-e2e`, `test-e2e` e `cleanup-test-e2e` (o bloco inteiro de cada um). Mantenha o target `test`.

- [ ] **Step 4: Adicionar cobra e criar `cmd/k12r/main.go`**

```bash
go get github.com/spf13/cobra@latest
rm cmd/main.go
```

`cmd/k12r/main.go`:

```go
package main

import (
	"os"

	"github.com/spf13/cobra"
)

func main() {
	root := &cobra.Command{
		Use:           "k12r",
		Short:         "k12r — Kubernetes access management platform",
		SilenceUsage:  true,
		SilenceErrors: false,
	}
	root.AddCommand(newManagerCommand())
	if err := root.Execute(); err != nil {
		os.Exit(1)
	}
}
```

- [ ] **Step 5: Criar `cmd/k12r/manager.go`**

```go
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	k12rv1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

type managerOptions struct {
	metricsAddr          string
	probeAddr            string
	secureMetrics        bool
	enableLeaderElection bool
	namespace            string
	zap                  zap.Options
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func newManagerCommand() *cobra.Command {
	var o managerOptions
	cmd := &cobra.Command{
		Use:   "manager",
		Short: "Run the k12r cluster manager (controllers, API, proxy)",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runManager(o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.metricsAddr, "metrics-bind-address", "0", "Metrics endpoint address (:8443 for HTTPS, :8080 for HTTP, 0 disables)")
	f.StringVar(&o.probeAddr, "health-probe-bind-address", ":8081", "Health probe endpoint address")
	f.BoolVar(&o.secureMetrics, "metrics-secure", true, "Serve metrics over HTTPS with authn/authz")
	f.BoolVar(&o.enableLeaderElection, "leader-elect", false, "Enable leader election for controllers")
	f.StringVar(&o.namespace, "namespace", envOr("POD_NAMESPACE", "k12r-system"), "Namespace holding k12r secrets")
	gfs := flag.NewFlagSet("zap", flag.ExitOnError)
	o.zap.BindFlags(gfs)
	f.AddGoFlagSet(gfs)
	return cmd
}

func runManager(o managerOptions) error {
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&o.zap)))
	setupLog := ctrl.Log.WithName("setup")
	ctx := ctrl.SetupSignalHandler()

	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(k12rv1alpha1.AddToScheme(scheme))

	metricsOpts := metricsserver.Options{BindAddress: o.metricsAddr, SecureServing: o.secureMetrics}
	if o.secureMetrics {
		metricsOpts.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsOpts,
		HealthProbeBindAddress: o.probeAddr,
		LeaderElection:         o.enableLeaderElection,
		LeaderElectionID:       "k12r-manager.k12r.io",
	})
	if err != nil {
		return fmt.Errorf("create manager: %w", err)
	}
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return fmt.Errorf("add healthz check: %w", err)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		return fmt.Errorf("add readyz check: %w", err)
	}

	setupLog.Info("starting manager", "namespace", o.namespace)
	return mgr.Start(ctx)
}
```

- [ ] **Step 6: Ajustar Makefile, Dockerfile e manifest do manager**

- `Makefile` target `build`: trocar a linha `go build -o bin/manager cmd/main.go` por `go build -o bin/k12r ./cmd/k12r`.
- `Makefile` target `run`: trocar `go run ./cmd/main.go` por `go run ./cmd/k12r manager --metrics-secure=false`.
- `Dockerfile`: o `COPY cmd/main.go cmd/main.go` (se existir) vira `COPY cmd/ cmd/`; o `go build ... -o manager cmd/main.go` vira `go build -a -o k12r ./cmd/k12r`; `COPY --from=builder /workspace/manager .` vira `COPY --from=builder /workspace/k12r .`; `ENTRYPOINT ["/manager"]` vira `ENTRYPOINT ["/k12r", "manager"]`.
- `config/manager/manager.yaml`: no container, remover `command: [/manager]` (o ENTRYPOINT já cobre) e manter `args`.

Confirme: `grep -rn "cmd/main.go\|/manager\"" Makefile Dockerfile config/manager` → nenhuma ocorrência.

- [ ] **Step 7: Verificar build e CLI**

```bash
go mod tidy && make build && ./bin/k12r manager --help
```

Expected: build ok; help lista `--namespace`, `--leader-elect`, `--zap-log-level`. Confirme `grep '^go ' go.mod` → `go 1.26`.

- [ ] **Step 8: Commit**

```bash
git add -A
git commit -m "chore: scaffold k12r operator project with cobra manager command

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 2: Tipos dos CRDs e validação

**Files:**
- Modify (substituir conteúdo): `api/v1alpha1/cluster_types.go`, `user_types.go`, `group_types.go`, `rolepermission_types.go`, `accessrequest_types.go`
- Generated: `api/v1alpha1/zz_generated.deepcopy.go`, `config/crd/bases/*.yaml`
- Test: `api/v1alpha1/validation_test.go`

**Interfaces:**
- Produces (pacote `github.com/lbernardo/k12r/api/v1alpha1`, importado como `v1alpha1`):
  - `Cluster{Spec ClusterSpec; Status ClusterStatus}`, `ClusterSpec{DisplayName, Description string; AgentTokenSecretRef *corev1.LocalObjectReference}`, `ClusterStatus{Phase ClusterPhase; AgentTokenSecretRef *corev1.LocalObjectReference; LastHeartbeat *metav1.Time; KubernetesVersion, AgentVersion string; RBACSync RBACSyncStatus; Conditions []metav1.Condition}`, consts `ClusterPhasePending|Connected|Disconnected`.
  - `User{Spec UserSpec; Status UserStatus}`, `UserSpec{Email, DisplayName string; AuthProvider AuthProvider; Disabled bool; Roles []PlatformRole; RolePermissions []string}`, `UserStatus{Groups, IdPGroups []string; EffectivePermissions []EffectivePermission; LastLogin *metav1.Time; MFAEnabled bool}`, `EffectivePermission{Cluster, RolePermission, Source string; ExpiresAt *metav1.Time}`.
  - `Group{Spec GroupSpec}`, `GroupSpec{DisplayName string; Members, OIDCGroups, RolePermissions []string}`.
  - `RolePermission{Spec RolePermissionSpec; Status RolePermissionStatus}`, `RolePermissionSpec{Description string; Clusters ClusterSelection; Namespaces []string; ClusterRoleRef string; Rules []rbacv1.PolicyRule; Requestable bool; MaxRequestDuration *metav1.Duration; Approvers Approvers}`, `ClusterSelection{Names []string; Selector *metav1.LabelSelector}`, `RolePermissionStatus{MatchedClusters []string; Conditions []metav1.Condition}`.
  - `AccessRequest{Spec AccessRequestSpec; Status AccessRequestStatus}`, `AccessRequestSpec{User, RolePermission string; Duration metav1.Duration; Reason string}`, `AccessRequestStatus{State AccessRequestState; Message, ReviewedBy, ReviewComment string; ReviewedAt, ExpiresAt *metav1.Time}`, consts `AccessRequestPending|Approved|Denied|Expired|Revoked`.
  - Listas `ClusterList`, `UserList`, `GroupList`, `RolePermissionList`, `AccessRequestList`.

- [ ] **Step 1: Escrever o teste de validação (falha: tipos ainda são stubs)**

`api/v1alpha1/validation_test.go`:

```go
package v1alpha1_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

var k8sClient client.Client

func TestMain(m *testing.M) {
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := env.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, "start envtest:", err)
		os.Exit(1)
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		fmt.Fprintln(os.Stderr, "add scheme:", err)
		os.Exit(1)
	}
	k8sClient, err = client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		fmt.Fprintln(os.Stderr, "create client:", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = env.Stop()
	os.Exit(code)
}

func expectCreate(t *testing.T, obj client.Object, wantErr string) {
	t.Helper()
	err := k8sClient.Create(context.Background(), obj)
	if wantErr == "" {
		if err != nil {
			t.Fatalf("expected success, got %v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("expected error containing %q, got %v", wantErr, err)
	}
}

func TestRolePermissionValidation(t *testing.T) {
	podRule := []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}}}
	byName := v1alpha1.ClusterSelection{Names: []string{"dev"}}
	cases := []struct {
		name    string
		spec    v1alpha1.RolePermissionSpec
		wantErr string
	}{
		{"clusterRoleRef only", v1alpha1.RolePermissionSpec{Clusters: byName, Namespaces: []string{"*"}, ClusterRoleRef: "view"}, ""},
		{"rules only", v1alpha1.RolePermissionSpec{Clusters: byName, Namespaces: []string{"a"}, Rules: podRule}, ""},
		{"both", v1alpha1.RolePermissionSpec{Clusters: byName, Namespaces: []string{"a"}, ClusterRoleRef: "view", Rules: podRule}, "exactly one of clusterRoleRef or rules"},
		{"neither", v1alpha1.RolePermissionSpec{Clusters: byName, Namespaces: []string{"a"}}, "exactly one of clusterRoleRef or rules"},
		{"no namespaces", v1alpha1.RolePermissionSpec{Clusters: byName, ClusterRoleRef: "view"}, "namespaces"},
		{"no cluster selection", v1alpha1.RolePermissionSpec{Namespaces: []string{"a"}, ClusterRoleRef: "view"}, "clusters must set names or selector"},
		{"requestable without max", v1alpha1.RolePermissionSpec{Clusters: byName, Namespaces: []string{"a"}, ClusterRoleRef: "view", Requestable: true}, "maxRequestDuration is required"},
		{"requestable with max", v1alpha1.RolePermissionSpec{Clusters: byName, Namespaces: []string{"a"}, ClusterRoleRef: "view", Requestable: true, MaxRequestDuration: &metav1.Duration{Duration: time.Hour}}, ""},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rp := &v1alpha1.RolePermission{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("rp-%d", i)}, Spec: tc.spec}
			expectCreate(t, rp, tc.wantErr)
		})
	}
}

func TestUserValidation(t *testing.T) {
	expectCreate(t, &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "u-ok"}, Spec: v1alpha1.UserSpec{Email: "a@b.c", Roles: []v1alpha1.PlatformRole{v1alpha1.RoleAdmin}}}, "")
	expectCreate(t, &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "u-bad-role"}, Spec: v1alpha1.UserSpec{Email: "a@b.c", Roles: []v1alpha1.PlatformRole{"root"}}}, "Unsupported value")
	expectCreate(t, &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "u-bad-provider"}, Spec: v1alpha1.UserSpec{Email: "a@b.c", AuthProvider: "ldap"}}, "Unsupported value")
	expectCreate(t, &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "u-no-email"}}, "email")
}

func TestAccessRequestSpecIsImmutable(t *testing.T) {
	ctx := context.Background()
	ar := &v1alpha1.AccessRequest{
		ObjectMeta: metav1.ObjectMeta{Name: "ar-immutable"},
		Spec:       v1alpha1.AccessRequestSpec{User: "alice", RolePermission: "prod-view", Duration: metav1.Duration{Duration: time.Hour}, Reason: "INC-1"},
	}
	expectCreate(t, ar, "")
	ar.Spec.Reason = "changed"
	err := k8sClient.Update(ctx, ar)
	if err == nil || !strings.Contains(err.Error(), "spec is immutable") {
		t.Fatalf("expected immutability error, got %v", err)
	}
}
```

- [ ] **Step 2: Rodar e ver falhar**

Run: `make test` (o target roda `manifests generate fmt vet`, baixa o envtest e exporta `KUBEBUILDER_ASSETS`).
Expected: FAIL na compilação (`v1alpha1.ClusterSelection`, `RoleAdmin` etc. indefinidos).

- [ ] **Step 3: Implementar `api/v1alpha1/cluster_types.go`**

```go
package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ClusterSpec describes a target cluster managed through a k12r agent.
type ClusterSpec struct {
	// +optional
	DisplayName string `json:"displayName,omitempty"`
	// +optional
	Description string `json:"description,omitempty"`
	// AgentTokenSecretRef points to a Secret (in the k12r namespace) holding the agent
	// bootstrap token under key "token". When empty, the controller generates
	// "<cluster>-agent-token".
	// +optional
	AgentTokenSecretRef *corev1.LocalObjectReference `json:"agentTokenSecretRef,omitempty"`
}

// ClusterPhase is the connection state of a cluster's agent.
// +kubebuilder:validation:Enum=Pending;Connected;Disconnected
type ClusterPhase string

const (
	ClusterPhasePending      ClusterPhase = "Pending"
	ClusterPhaseConnected    ClusterPhase = "Connected"
	ClusterPhaseDisconnected ClusterPhase = "Disconnected"
)

// RBACSyncStatus reports the last RBAC synchronization performed by the agent.
type RBACSyncStatus struct {
	// +optional
	LastSyncTime *metav1.Time `json:"lastSyncTime,omitempty"`
	// +optional
	AppliedObjects int32 `json:"appliedObjects,omitempty"`
	// +optional
	Error string `json:"error,omitempty"`
}

// ClusterStatus is the observed state of a Cluster.
type ClusterStatus struct {
	// +optional
	Phase ClusterPhase `json:"phase,omitempty"`
	// +optional
	AgentTokenSecretRef *corev1.LocalObjectReference `json:"agentTokenSecretRef,omitempty"`
	// +optional
	LastHeartbeat *metav1.Time `json:"lastHeartbeat,omitempty"`
	// +optional
	KubernetesVersion string `json:"kubernetesVersion,omitempty"`
	// +optional
	AgentVersion string `json:"agentVersion,omitempty"`
	// +optional
	RBACSync RBACSyncStatus `json:"rbacSync,omitempty"`
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Kubernetes",type=string,JSONPath=`.status.kubernetesVersion`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Cluster is a target Kubernetes cluster reachable through a k12r agent.
type Cluster struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ClusterSpec   `json:"spec,omitempty"`
	Status ClusterStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// ClusterList contains a list of Cluster.
type ClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Cluster `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Cluster{}, &ClusterList{})
}
```

- [ ] **Step 4: Implementar `api/v1alpha1/user_types.go`**

```go
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// PlatformRole is a role inside the k12r platform itself (not in target clusters).
// +kubebuilder:validation:Enum=admin;viewer
type PlatformRole string

const (
	RoleAdmin  PlatformRole = "admin"
	RoleViewer PlatformRole = "viewer"
)

// AuthProvider identifies how a user authenticates.
// +kubebuilder:validation:Enum=local;oidc
type AuthProvider string

const (
	AuthProviderLocal AuthProvider = "local"
	AuthProviderOIDC  AuthProvider = "oidc"
)

// UserSpec is the desired state of a User.
type UserSpec struct {
	// +kubebuilder:validation:MinLength=3
	Email string `json:"email"`
	// +optional
	DisplayName string `json:"displayName,omitempty"`
	// +kubebuilder:default=local
	// +optional
	AuthProvider AuthProvider `json:"authProvider,omitempty"`
	// Disabled blocks login and revokes all cluster access.
	// +optional
	Disabled bool `json:"disabled,omitempty"`
	// Roles inside the k12r platform.
	// +optional
	Roles []PlatformRole `json:"roles,omitempty"`
	// RolePermissions granted directly to this user.
	// +optional
	RolePermissions []string `json:"rolePermissions,omitempty"`
}

// EffectivePermission is one resolved (cluster, RolePermission) grant.
type EffectivePermission struct {
	Cluster        string `json:"cluster"`
	RolePermission string `json:"rolePermission"`
	// Source is "direct", "group:<name>" or "request:<name>".
	Source string `json:"source"`
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`
}

// UserStatus is the observed state of a User.
type UserStatus struct {
	// Groups the user belongs to (members + OIDC mapping).
	// +optional
	Groups []string `json:"groups,omitempty"`
	// IdPGroups are the groups claimed by the identity provider at last OIDC login.
	// +optional
	IdPGroups []string `json:"idpGroups,omitempty"`
	// +optional
	EffectivePermissions []EffectivePermission `json:"effectivePermissions,omitempty"`
	// +optional
	LastLogin *metav1.Time `json:"lastLogin,omitempty"`
	// +optional
	MFAEnabled bool `json:"mfaEnabled,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Email",type=string,JSONPath=`.spec.email`
// +kubebuilder:printcolumn:name="Disabled",type=boolean,JSONPath=`.spec.disabled`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// User is a person allowed to use k12r.
type User struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   UserSpec   `json:"spec"`
	Status UserStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// UserList contains a list of User.
type UserList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []User `json:"items"`
}

func init() {
	SchemeBuilder.Register(&User{}, &UserList{})
}
```

- [ ] **Step 5: Implementar `api/v1alpha1/group_types.go`**

```go
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// GroupSpec is the desired state of a Group.
type GroupSpec struct {
	// +optional
	DisplayName string `json:"displayName,omitempty"`
	// Members are User names.
	// +optional
	Members []string `json:"members,omitempty"`
	// OIDCGroups maps identity-provider groups into this group.
	// +optional
	OIDCGroups []string `json:"oidcGroups,omitempty"`
	// RolePermissions granted to every member.
	// +optional
	RolePermissions []string `json:"rolePermissions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Display Name",type=string,JSONPath=`.spec.displayName`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Group is a set of users sharing RolePermissions.
type Group struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec GroupSpec `json:"spec,omitempty"`
}

// +kubebuilder:object:root=true

// GroupList contains a list of Group.
type GroupList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Group `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Group{}, &GroupList{})
}
```

- [ ] **Step 6: Implementar `api/v1alpha1/rolepermission_types.go`**

```go
package v1alpha1

import (
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ClusterSelection selects target clusters by name and/or labels (union).
// +kubebuilder:validation:XValidation:rule="has(self.names) || has(self.selector)",message="clusters must set names or selector"
type ClusterSelection struct {
	// +optional
	Names []string `json:"names,omitempty"`
	// +optional
	Selector *metav1.LabelSelector `json:"selector,omitempty"`
}

// Approvers may approve AccessRequests for a RolePermission.
type Approvers struct {
	// +optional
	Users []string `json:"users,omitempty"`
	// +optional
	Groups []string `json:"groups,omitempty"`
}

// RolePermissionSpec is the desired state of a RolePermission.
// +kubebuilder:validation:XValidation:rule="has(self.clusterRoleRef) != has(self.rules)",message="exactly one of clusterRoleRef or rules must be set"
// +kubebuilder:validation:XValidation:rule="!has(self.requestable) || !self.requestable || has(self.maxRequestDuration)",message="maxRequestDuration is required when requestable is true"
type RolePermissionSpec struct {
	// +optional
	Description string `json:"description,omitempty"`
	Clusters ClusterSelection `json:"clusters"`
	// Namespaces in the target clusters; ["*"] means cluster-wide.
	// +kubebuilder:validation:MinItems=1
	Namespaces []string `json:"namespaces"`
	// ClusterRoleRef reuses an existing ClusterRole in the target cluster.
	// +kubebuilder:validation:MinLength=1
	// +optional
	ClusterRoleRef string `json:"clusterRoleRef,omitempty"`
	// Rules define an inline role, materialized as ClusterRole "k12r:<name>".
	// +kubebuilder:validation:MinItems=1
	// +optional
	Rules []rbacv1.PolicyRule `json:"rules,omitempty"`
	// Requestable allows users to request this permission temporarily.
	// +optional
	Requestable bool `json:"requestable,omitempty"`
	// +optional
	MaxRequestDuration *metav1.Duration `json:"maxRequestDuration,omitempty"`
	// +optional
	Approvers Approvers `json:"approvers,omitempty"`
}

// RolePermissionStatus is the observed state of a RolePermission.
type RolePermissionStatus struct {
	// +optional
	MatchedClusters []string `json:"matchedClusters,omitempty"`
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Requestable",type=boolean,JSONPath=`.spec.requestable`
// +kubebuilder:printcolumn:name="Clusters",type=string,JSONPath=`.status.matchedClusters`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// RolePermission is a reusable permission on a set of target clusters.
type RolePermission struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   RolePermissionSpec   `json:"spec"`
	Status RolePermissionStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// RolePermissionList contains a list of RolePermission.
type RolePermissionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []RolePermission `json:"items"`
}

func init() {
	SchemeBuilder.Register(&RolePermission{}, &RolePermissionList{})
}
```

- [ ] **Step 7: Implementar `api/v1alpha1/accessrequest_types.go`**

```go
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// AccessRequestSpec is an immutable request for temporary access.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
type AccessRequestSpec struct {
	// +kubebuilder:validation:MinLength=1
	User string `json:"user"`
	// +kubebuilder:validation:MinLength=1
	RolePermission string `json:"rolePermission"`
	Duration metav1.Duration `json:"duration"`
	// +kubebuilder:validation:MinLength=1
	Reason string `json:"reason"`
}

// AccessRequestState is the lifecycle state of an AccessRequest.
// +kubebuilder:validation:Enum=Pending;Approved;Denied;Expired;Revoked
type AccessRequestState string

const (
	AccessRequestPending  AccessRequestState = "Pending"
	AccessRequestApproved AccessRequestState = "Approved"
	AccessRequestDenied   AccessRequestState = "Denied"
	AccessRequestExpired  AccessRequestState = "Expired"
	AccessRequestRevoked  AccessRequestState = "Revoked"
)

// AccessRequestStatus is the observed state of an AccessRequest.
type AccessRequestStatus struct {
	// +optional
	State AccessRequestState `json:"state,omitempty"`
	// Message explains automatic decisions (validation failures, expiration).
	// +optional
	Message string `json:"message,omitempty"`
	// +optional
	ReviewedBy string `json:"reviewedBy,omitempty"`
	// +optional
	ReviewComment string `json:"reviewComment,omitempty"`
	// +optional
	ReviewedAt *metav1.Time `json:"reviewedAt,omitempty"`
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="User",type=string,JSONPath=`.spec.user`
// +kubebuilder:printcolumn:name="Permission",type=string,JSONPath=`.spec.rolePermission`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Expires",type=date,JSONPath=`.status.expiresAt`

// AccessRequest asks for temporary (just-in-time) access to a RolePermission.
type AccessRequest struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   AccessRequestSpec   `json:"spec"`
	Status AccessRequestStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// AccessRequestList contains a list of AccessRequest.
type AccessRequestList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AccessRequest `json:"items"`
}

func init() {
	SchemeBuilder.Register(&AccessRequest{}, &AccessRequestList{})
}
```

- [ ] **Step 8: Gerar e rodar os testes**

Run: `make manifests generate && make test`
Expected: PASS em `TestRolePermissionValidation`, `TestUserValidation`, `TestAccessRequestSpecIsImmutable`. Confirme `grep -l "scope: Cluster" config/crd/bases/*.yaml | wc -l` → `5`.

Se o apiserver reclamar de custo de CEL, mova a regra afetada para o nível do campo (não deve ocorrer: as regras só usam `has()`/igualdade).

- [ ] **Step 9: Commit**

```bash
git add -A
git commit -m "feat(api): define k12r v1alpha1 CRDs with CEL validation

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 3: `internal/rbac` — grupos e seleção de clusters

**Files:**
- Create: `internal/rbac/rbac.go`, `internal/rbac/groups.go`, `internal/rbac/clusters.go`
- Test: `internal/rbac/helpers_test.go`, `internal/rbac/groups_test.go`, `internal/rbac/clusters_test.go`

**Interfaces:**
- Consumes: tipos de `api/v1alpha1` (Task 2).
- Produces:
  - consts `ManagedLabel = "k12r.io/managed"`, `RolePermissionLabel = "k12r.io/role-permission"`, `SubjectPrefix = "k12r:"`, `SourceDirect = "direct"`, `SourceGroupPrefix = "group:"`, `SourceRequestPrefix = "request:"`.
  - `type Inputs struct { Clusters []v1alpha1.Cluster; Users []v1alpha1.User; Groups []v1alpha1.Group; RolePermissions []v1alpha1.RolePermission; AccessRequests []v1alpha1.AccessRequest; Now time.Time }`
  - `type Grant struct { User, Cluster, RolePermission, Source string; ExpiresAt *time.Time }`
  - `func UserGroups(user *v1alpha1.User, groups []v1alpha1.Group) []string` — ordenado, sem duplicatas.
  - `func MatchClusters(rp *v1alpha1.RolePermission, clusters []v1alpha1.Cluster) ([]string, error)` — união de nomes existentes + selector; ordenado.

- [ ] **Step 1: Adicionar go-cmp**

```bash
go get github.com/google/go-cmp@latest && grep '^go ' go.mod
```

Expected: `go 1.26` (se mudar, use uma versão anterior do go-cmp e restaure com `go mod edit -go=1.26`).

- [ ] **Step 2: Escrever helpers e testes que falham**

`internal/rbac/helpers_test.go`:

```go
package rbac

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func cluster(name string, labels map[string]string) v1alpha1.Cluster {
	return v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}
}

func user(name string, rps ...string) v1alpha1.User {
	return v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: v1alpha1.UserSpec{Email: name + "@example.com", RolePermissions: rps}}
}

func group(name string, members []string, rps ...string) v1alpha1.Group {
	return v1alpha1.Group{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: v1alpha1.GroupSpec{Members: members, RolePermissions: rps}}
}

// rolePerm builds a RolePermission bound to ClusterRole "view".
func rolePerm(name string, sel v1alpha1.ClusterSelection, namespaces ...string) v1alpha1.RolePermission {
	return v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       v1alpha1.RolePermissionSpec{Clusters: sel, Namespaces: namespaces, ClusterRoleRef: "view"},
	}
}

func names(n ...string) v1alpha1.ClusterSelection { return v1alpha1.ClusterSelection{Names: n} }

func labelSel(kv map[string]string) v1alpha1.ClusterSelection {
	return v1alpha1.ClusterSelection{Selector: &metav1.LabelSelector{MatchLabels: kv}}
}
```

`internal/rbac/groups_test.go`:

```go
package rbac

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func TestUserGroups(t *testing.T) {
	sre := group("sre", []string{"bob"})
	devs := group("devs", []string{"alice"})
	eng := group("eng", nil)
	eng.Spec.OIDCGroups = []string{"acme:engineering"}
	both := group("both", []string{"alice"})
	both.Spec.OIDCGroups = []string{"acme:engineering"}
	all := []v1alpha1.Group{sre, devs, eng, both}

	alice := user("alice")
	alice.Status.IdPGroups = []string{"acme:engineering", "acme:other"}
	carol := user("carol")

	cases := []struct {
		name string
		user v1alpha1.User
		want []string
	}{
		{"members and oidc mapping, sorted and deduplicated", alice, []string{"both", "devs", "eng"}},
		{"no groups", carol, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := UserGroups(&tc.user, all)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("UserGroups mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
```

`internal/rbac/clusters_test.go`:

```go
package rbac

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func TestMatchClusters(t *testing.T) {
	clusters := []v1alpha1.Cluster{
		cluster("dev-br", map[string]string{"env": "dev"}),
		cluster("dev-us", map[string]string{"env": "dev"}),
		cluster("prod-us", map[string]string{"env": "prod"}),
	}
	cases := []struct {
		name string
		sel  v1alpha1.ClusterSelection
		want []string
	}{
		{"by names, unknown names ignored", names("prod-us", "ghost"), []string{"prod-us"}},
		{"by selector", labelSel(map[string]string{"env": "dev"}), []string{"dev-br", "dev-us"}},
		{"union of names and selector", v1alpha1.ClusterSelection{Names: []string{"prod-us"}, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "dev"}}}, []string{"dev-br", "dev-us", "prod-us"}},
		{"empty selector matches all", v1alpha1.ClusterSelection{Selector: &metav1.LabelSelector{}}, []string{"dev-br", "dev-us", "prod-us"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rp := rolePerm("rp", tc.sel, "*")
			got, err := MatchClusters(&rp, clusters)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("MatchClusters mismatch (-want +got):\n%s", diff)
			}
		})
	}

	t.Run("invalid selector returns error", func(t *testing.T) {
		rp := rolePerm("rp", v1alpha1.ClusterSelection{Selector: &metav1.LabelSelector{
			MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "env", Operator: "Bogus"}},
		}}, "*")
		if _, err := MatchClusters(&rp, clusters); err == nil {
			t.Fatal("expected error for invalid selector")
		}
	})
}
```

- [ ] **Step 3: Rodar e ver falhar**

Run: `go test ./internal/rbac/...`
Expected: FAIL — `undefined: UserGroups`, `undefined: MatchClusters`.

- [ ] **Step 4: Implementar**

`internal/rbac/rbac.go`:

```go
// Package rbac computes, without I/O, which users get which RolePermissions on
// which clusters, and the Kubernetes RBAC objects that implement those grants.
package rbac

import (
	"time"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

const (
	ManagedLabel        = "k12r.io/managed"
	RolePermissionLabel = "k12r.io/role-permission"
	SubjectPrefix       = "k12r:"

	SourceDirect        = "direct"
	SourceGroupPrefix   = "group:"
	SourceRequestPrefix = "request:"
)

// Inputs is a snapshot of every k12r object relevant to access decisions.
type Inputs struct {
	Clusters        []v1alpha1.Cluster
	Users           []v1alpha1.User
	Groups          []v1alpha1.Group
	RolePermissions []v1alpha1.RolePermission
	AccessRequests  []v1alpha1.AccessRequest
	Now             time.Time
}

// Grant gives User the RolePermission on Cluster, for the given Source.
type Grant struct {
	User           string
	Cluster        string
	RolePermission string
	Source         string
	ExpiresAt      *time.Time
}
```

`internal/rbac/groups.go`:

```go
package rbac

import (
	"slices"

	"k8s.io/apimachinery/pkg/util/sets"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

// UserGroups returns the sorted names of groups the user belongs to, either as an
// explicit member or through an identity-provider group mapping.
func UserGroups(user *v1alpha1.User, groups []v1alpha1.Group) []string {
	idp := sets.New(user.Status.IdPGroups...)
	out := sets.New[string]()
	for i := range groups {
		g := &groups[i]
		if slices.Contains(g.Spec.Members, user.Name) {
			out.Insert(g.Name)
			continue
		}
		for _, og := range g.Spec.OIDCGroups {
			if idp.Has(og) {
				out.Insert(g.Name)
				break
			}
		}
	}
	return sets.List(out)
}
```

`internal/rbac/clusters.go`:

```go
package rbac

import (
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/sets"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

// MatchClusters returns the sorted names of existing clusters selected by the
// RolePermission: the union of spec.clusters.names and spec.clusters.selector.
func MatchClusters(rp *v1alpha1.RolePermission, clusters []v1alpha1.Cluster) ([]string, error) {
	wanted := sets.New(rp.Spec.Clusters.Names...)
	var sel labels.Selector
	if rp.Spec.Clusters.Selector != nil {
		s, err := metav1.LabelSelectorAsSelector(rp.Spec.Clusters.Selector)
		if err != nil {
			return nil, fmt.Errorf("invalid cluster selector: %w", err)
		}
		sel = s
	}
	out := sets.New[string]()
	for i := range clusters {
		c := &clusters[i]
		if wanted.Has(c.Name) || (sel != nil && sel.Matches(labels.Set(c.Labels))) {
			out.Insert(c.Name)
		}
	}
	return sets.List(out), nil
}
```

- [ ] **Step 5: Rodar e ver passar**

Run: `go test ./internal/rbac/...`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/rbac go.mod go.sum
git commit -m "feat(rbac): resolve user groups and cluster selection

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 4: `internal/rbac` — cálculo de grants

**Files:**
- Create: `internal/rbac/grants.go`
- Test: `internal/rbac/grants_test.go`

**Interfaces:**
- Consumes: `Inputs`, `Grant`, `UserGroups`, `MatchClusters` (Task 3).
- Produces:
  - `func RequestActive(ar *v1alpha1.AccessRequest, now time.Time) bool` — `State == Approved && ExpiresAt != nil && now < ExpiresAt`.
  - `func ComputeGrants(in Inputs) []Grant` — usuários desativados não recebem nada; RolePermissions inexistentes ou com selector inválido são ignoradas; resultado ordenado por (User, Cluster, RolePermission, Source).

- [ ] **Step 1: Escrever teste que falha**

`internal/rbac/grants_test.go`:

```go
package rbac

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func request(name, userName, rp string, state v1alpha1.AccessRequestState, expiresAt *time.Time) v1alpha1.AccessRequest {
	ar := v1alpha1.AccessRequest{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       v1alpha1.AccessRequestSpec{User: userName, RolePermission: rp, Duration: metav1.Duration{Duration: time.Hour}, Reason: "test"},
		Status:     v1alpha1.AccessRequestStatus{State: state},
	}
	if expiresAt != nil {
		t := metav1.NewTime(*expiresAt)
		ar.Status.ExpiresAt = &t
	}
	return ar
}

func TestComputeGrants(t *testing.T) {
	clusters := []v1alpha1.Cluster{
		cluster("dev-br", map[string]string{"env": "dev"}),
		cluster("dev-us", map[string]string{"env": "dev"}),
		cluster("prod-us", map[string]string{"env": "prod"}),
	}
	rps := []v1alpha1.RolePermission{
		rolePerm("dev-edit", labelSel(map[string]string{"env": "dev"}), "team-a"),
		rolePerm("prod-view", names("prod-us"), "*"),
	}
	inHour := now.Add(time.Hour)
	hourAgo := now.Add(-time.Hour)

	disabled := user("dave", "prod-view")
	disabled.Spec.Disabled = true

	cases := []struct {
		name string
		in   Inputs
		want []Grant
	}{
		{
			name: "direct grant on one cluster",
			in:   Inputs{Clusters: clusters, RolePermissions: rps, Users: []v1alpha1.User{user("alice", "prod-view")}},
			want: []Grant{{User: "alice", Cluster: "prod-us", RolePermission: "prod-view", Source: "direct"}},
		},
		{
			name: "group grant expands to every matched cluster",
			in: Inputs{Clusters: clusters, RolePermissions: rps, Users: []v1alpha1.User{user("alice")},
				Groups: []v1alpha1.Group{group("devs", []string{"alice"}, "dev-edit")}},
			want: []Grant{
				{User: "alice", Cluster: "dev-br", RolePermission: "dev-edit", Source: "group:devs"},
				{User: "alice", Cluster: "dev-us", RolePermission: "dev-edit", Source: "group:devs"},
			},
		},
		{
			name: "disabled user gets nothing",
			in:   Inputs{Clusters: clusters, RolePermissions: rps, Users: []v1alpha1.User{disabled}},
			want: nil,
		},
		{
			name: "unknown role permission is ignored",
			in:   Inputs{Clusters: clusters, RolePermissions: rps, Users: []v1alpha1.User{user("alice", "ghost")}},
			want: nil,
		},
		{
			name: "only approved, unexpired requests count",
			in: Inputs{Now: now, Clusters: clusters, RolePermissions: rps, Users: []v1alpha1.User{user("alice")},
				AccessRequests: []v1alpha1.AccessRequest{
					request("r-active", "alice", "prod-view", v1alpha1.AccessRequestApproved, &inHour),
					request("r-expired", "alice", "prod-view", v1alpha1.AccessRequestApproved, &hourAgo),
					request("r-pending", "alice", "prod-view", v1alpha1.AccessRequestPending, nil),
					request("r-other-user", "bob", "prod-view", v1alpha1.AccessRequestApproved, &inHour),
				}},
			want: []Grant{{User: "alice", Cluster: "prod-us", RolePermission: "prod-view", Source: "request:r-active", ExpiresAt: &inHour}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeGrants(tc.in)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("ComputeGrants mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRequestActive(t *testing.T) {
	inHour := now.Add(time.Hour)
	ar := request("r", "alice", "rp", v1alpha1.AccessRequestApproved, &inHour)
	if !RequestActive(&ar, now) {
		t.Fatal("expected active before expiry")
	}
	if RequestActive(&ar, inHour) {
		t.Fatal("expected inactive at expiry")
	}
	ar.Status.State = v1alpha1.AccessRequestRevoked
	if RequestActive(&ar, now) {
		t.Fatal("expected revoked request inactive")
	}
}
```

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/rbac/ -run 'TestComputeGrants|TestRequestActive'`
Expected: FAIL — `undefined: ComputeGrants`.

- [ ] **Step 3: Implementar `internal/rbac/grants.go`**

```go
package rbac

import (
	"cmp"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/util/sets"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

// RequestActive reports whether an AccessRequest currently grants access.
func RequestActive(ar *v1alpha1.AccessRequest, now time.Time) bool {
	return ar.Status.State == v1alpha1.AccessRequestApproved &&
		ar.Status.ExpiresAt != nil &&
		now.Before(ar.Status.ExpiresAt.Time)
}

// ComputeGrants resolves every (user, cluster, RolePermission) grant from direct
// assignments, group membership and active access requests.
func ComputeGrants(in Inputs) []Grant {
	rpClusters := make(map[string][]string, len(in.RolePermissions))
	for i := range in.RolePermissions {
		rp := &in.RolePermissions[i]
		matched, err := MatchClusters(rp, in.Clusters)
		if err != nil {
			continue // invalid selector matches nothing; surfaced in RolePermission status
		}
		rpClusters[rp.Name] = matched
	}

	var grants []Grant
	add := func(userName, rp, source string, expiresAt *time.Time) {
		for _, c := range rpClusters[rp] {
			grants = append(grants, Grant{User: userName, Cluster: c, RolePermission: rp, Source: source, ExpiresAt: expiresAt})
		}
	}

	for i := range in.Users {
		u := &in.Users[i]
		if u.Spec.Disabled {
			continue
		}
		for _, rp := range u.Spec.RolePermissions {
			add(u.Name, rp, SourceDirect, nil)
		}
		member := sets.New(UserGroups(u, in.Groups)...)
		for j := range in.Groups {
			g := &in.Groups[j]
			if !member.Has(g.Name) {
				continue
			}
			for _, rp := range g.Spec.RolePermissions {
				add(u.Name, rp, SourceGroupPrefix+g.Name, nil)
			}
		}
		for j := range in.AccessRequests {
			ar := &in.AccessRequests[j]
			if ar.Spec.User != u.Name || !RequestActive(ar, in.Now) {
				continue
			}
			exp := ar.Status.ExpiresAt.Time
			add(u.Name, ar.Spec.RolePermission, SourceRequestPrefix+ar.Name, &exp)
		}
	}

	slices.SortFunc(grants, func(a, b Grant) int {
		return cmp.Or(
			cmp.Compare(a.User, b.User),
			cmp.Compare(a.Cluster, b.Cluster),
			cmp.Compare(a.RolePermission, b.RolePermission),
			cmp.Compare(a.Source, b.Source),
		)
	})
	return grants
}
```

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/rbac/...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/rbac
git commit -m "feat(rbac): compute grants from users, groups and access requests

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 5: `internal/rbac` — RBAC desejado por cluster

**Files:**
- Create: `internal/rbac/desired.go`
- Test: `internal/rbac/desired_test.go`

**Interfaces:**
- Consumes: `Grant`, constantes (Task 3/4).
- Produces: `func DesiredRBAC(cluster string, rolePermissions []v1alpha1.RolePermission, grants []Grant) []client.Object` — retorna `*rbacv1.ClusterRole`, `*rbacv1.RoleBinding`, `*rbacv1.ClusterRoleBinding` com `TypeMeta` preenchido, ordem determinística (RolePermissions por nome; ClusterRole antes dos bindings; namespaces ordenados).

- [ ] **Step 1: Escrever teste que falha**

`internal/rbac/desired_test.go`:

```go
package rbac

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func managedLabels(rp string) map[string]string {
	return map[string]string{ManagedLabel: "true", RolePermissionLabel: rp}
}

func userSubjects(users ...string) []rbacv1.Subject {
	out := make([]rbacv1.Subject, 0, len(users))
	for _, u := range users {
		out = append(out, rbacv1.Subject{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "k12r:" + u})
	}
	return out
}

func roleBinding(rp, ns, role string, users ...string) *rbacv1.RoleBinding {
	return &rbacv1.RoleBinding{
		TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "RoleBinding"},
		ObjectMeta: metav1.ObjectMeta{Name: "k12r:" + rp, Namespace: ns, Labels: managedLabels(rp)},
		Subjects:   userSubjects(users...),
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role},
	}
}

func TestDesiredRBAC(t *testing.T) {
	podRead := []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list"}}}

	refRP := rolePerm("dev-edit", names("dev"), "team-b", "team-a")
	refRP.Spec.ClusterRoleRef = "edit"

	inlineRP := v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: "pod-reader"},
		Spec:       v1alpha1.RolePermissionSpec{Clusters: names("dev"), Namespaces: []string{"*"}, Rules: podRead},
	}
	unusedRP := rolePerm("unused", names("dev"), "*")
	rps := []v1alpha1.RolePermission{refRP, inlineRP, unusedRP}

	grants := []Grant{
		{User: "bob", Cluster: "dev", RolePermission: "dev-edit", Source: "direct"},
		{User: "alice", Cluster: "dev", RolePermission: "dev-edit", Source: "group:devs"},
		{User: "alice", Cluster: "dev", RolePermission: "dev-edit", Source: "direct"},
		{User: "alice", Cluster: "dev", RolePermission: "pod-reader", Source: "direct"},
		{User: "carol", Cluster: "prod", RolePermission: "dev-edit", Source: "direct"},
	}

	want := []client.Object{
		roleBinding("dev-edit", "team-a", "edit", "alice", "bob"),
		roleBinding("dev-edit", "team-b", "edit", "alice", "bob"),
		&rbacv1.ClusterRole{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole"},
			ObjectMeta: metav1.ObjectMeta{Name: "k12r:pod-reader", Labels: managedLabels("pod-reader")},
			Rules:      podRead,
		},
		&rbacv1.ClusterRoleBinding{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRoleBinding"},
			ObjectMeta: metav1.ObjectMeta{Name: "k12r:pod-reader", Labels: managedLabels("pod-reader")},
			Subjects:   userSubjects("alice"),
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "k12r:pod-reader"},
		},
	}

	got := DesiredRBAC("dev", rps, grants)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("DesiredRBAC mismatch (-want +got):\n%s", diff)
	}

	if got := DesiredRBAC("staging", rps, grants); len(got) != 0 {
		t.Fatalf("expected no objects for cluster without grants, got %d", len(got))
	}
}
```

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/rbac/ -run TestDesiredRBAC`
Expected: FAIL — `undefined: DesiredRBAC`.

- [ ] **Step 3: Implementar `internal/rbac/desired.go`**

```go
package rbac

import (
	"cmp"
	"maps"
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func rbacTypeMeta(kind string) metav1.TypeMeta {
	return metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: kind}
}

// DesiredRBAC returns the RBAC objects that must exist in the given cluster so
// that each granted user (impersonated as "k12r:<user>") holds its RolePermissions.
func DesiredRBAC(cluster string, rolePermissions []v1alpha1.RolePermission, grants []Grant) []client.Object {
	usersByRP := map[string]sets.Set[string]{}
	for _, g := range grants {
		if g.Cluster != cluster {
			continue
		}
		if usersByRP[g.RolePermission] == nil {
			usersByRP[g.RolePermission] = sets.New[string]()
		}
		usersByRP[g.RolePermission].Insert(g.User)
	}

	rps := slices.Clone(rolePermissions)
	slices.SortFunc(rps, func(a, b v1alpha1.RolePermission) int { return cmp.Compare(a.Name, b.Name) })

	var objs []client.Object
	for i := range rps {
		rp := &rps[i]
		users := usersByRP[rp.Name]
		if users.Len() == 0 {
			continue
		}
		labels := map[string]string{ManagedLabel: "true", RolePermissionLabel: rp.Name}
		name := SubjectPrefix + rp.Name

		roleName := rp.Spec.ClusterRoleRef
		if roleName == "" {
			roleName = name
			objs = append(objs, &rbacv1.ClusterRole{
				TypeMeta:   rbacTypeMeta("ClusterRole"),
				ObjectMeta: metav1.ObjectMeta{Name: roleName, Labels: maps.Clone(labels)},
				Rules:      slices.Clone(rp.Spec.Rules),
			})
		}
		roleRef := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: roleName}

		subjects := func() []rbacv1.Subject {
			out := make([]rbacv1.Subject, 0, users.Len())
			for _, u := range sets.List(users) {
				out = append(out, rbacv1.Subject{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: SubjectPrefix + u})
			}
			return out
		}

		if slices.Contains(rp.Spec.Namespaces, "*") {
			objs = append(objs, &rbacv1.ClusterRoleBinding{
				TypeMeta:   rbacTypeMeta("ClusterRoleBinding"),
				ObjectMeta: metav1.ObjectMeta{Name: name, Labels: maps.Clone(labels)},
				Subjects:   subjects(),
				RoleRef:    roleRef,
			})
			continue
		}
		for _, ns := range sets.List(sets.New(rp.Spec.Namespaces...)) {
			objs = append(objs, &rbacv1.RoleBinding{
				TypeMeta:   rbacTypeMeta("RoleBinding"),
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: maps.Clone(labels)},
				Subjects:   subjects(),
				RoleRef:    roleRef,
			})
		}
	}
	return objs
}
```

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/rbac/...`
Expected: PASS (todos os testes do pacote).

- [ ] **Step 5: Commit**

```bash
git add internal/rbac
git commit -m "feat(rbac): build desired RBAC objects per target cluster

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 6: `internal/store` — PostgreSQL + migrações, ligado ao manager

**Files:**
- Create: `internal/store/store.go`, `internal/store/migrations/00001_init.sql`
- Test: `internal/store/store_test.go`
- Modify: `cmd/k12r/manager.go`, `config/manager/manager.yaml`

**Interfaces:**
- Produces: `type Store struct { Pool *pgxpool.Pool }`, `func Open(ctx context.Context, dsn string) (*Store, error)` (conecta, pinga e aplica migrações), `func (s *Store) Close()`. Tabelas: `audit_events`, `sessions`, `tunnel_routes`.

- [ ] **Step 1: Dependências**

```bash
go get github.com/jackc/pgx/v5@latest github.com/pressly/goose/v3@latest github.com/testcontainers/testcontainers-go@latest github.com/testcontainers/testcontainers-go/modules/postgres@latest
grep '^go ' go.mod
```

Expected: `go 1.26`. Se alguma dependência elevar a diretiva, faça downgrade dela (`go get pkg@<versão anterior>`) até manter `go 1.26`.

- [ ] **Step 2: Escrever teste que falha**

`internal/store/store_test.go`:

```go
package store_test

import (
	"context"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/lbernardo/k12r/internal/store"
)

func TestOpenRunsMigrations(t *testing.T) {
	if testing.Short() {
		t.Skip("requires Docker")
	}
	ctx := context.Background()
	pg, err := postgres.Run(ctx, "postgres:17-alpine",
		postgres.WithDatabase("k12r"),
		postgres.WithUsername("k12r"),
		postgres.WithPassword("k12r"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	t.Cleanup(func() { _ = testcontainers.TerminateContainer(pg) })

	dsn, err := pg.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("connection string: %v", err)
	}

	s, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	for _, table := range []string{"audit_events", "sessions", "tunnel_routes"} {
		var exists bool
		err := s.Pool.QueryRow(ctx,
			"SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema = 'public' AND table_name = $1)",
			table).Scan(&exists)
		if err != nil {
			t.Fatalf("query %s: %v", table, err)
		}
		if !exists {
			t.Errorf("table %s was not created", table)
		}
	}

	again, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("second open (migrations must be idempotent): %v", err)
	}
	again.Close()
}

func TestOpenFailsOnUnreachableDatabase(t *testing.T) {
	_, err := store.Open(context.Background(), "postgres://k12r:k12r@127.0.0.1:1/k12r?sslmode=disable&connect_timeout=1")
	if err == nil {
		t.Fatal("expected error for unreachable database")
	}
}
```

- [ ] **Step 3: Rodar e ver falhar**

Run: `go test ./internal/store/...`
Expected: FAIL — pacote `store` inexistente.

- [ ] **Step 4: Criar migração `internal/store/migrations/00001_init.sql`**

```sql
-- +goose Up
CREATE TABLE audit_events (
    id          BIGSERIAL PRIMARY KEY,
    time        TIMESTAMPTZ NOT NULL DEFAULT now(),
    type        TEXT        NOT NULL,
    username    TEXT        NOT NULL DEFAULT '',
    groups      TEXT[]      NOT NULL DEFAULT '{}',
    cluster     TEXT        NOT NULL DEFAULT '',
    verb        TEXT        NOT NULL DEFAULT '',
    resource    TEXT        NOT NULL DEFAULT '',
    subresource TEXT        NOT NULL DEFAULT '',
    namespace   TEXT        NOT NULL DEFAULT '',
    name        TEXT        NOT NULL DEFAULT '',
    status_code INT         NOT NULL DEFAULT 0,
    latency_ms  INT         NOT NULL DEFAULT 0,
    source_ip   TEXT        NOT NULL DEFAULT '',
    user_agent  TEXT        NOT NULL DEFAULT '',
    request_id  TEXT        NOT NULL DEFAULT '',
    details     JSONB       NOT NULL DEFAULT '{}'
);
CREATE INDEX audit_events_time_idx ON audit_events (time DESC);
CREATE INDEX audit_events_user_time_idx ON audit_events (username, time DESC);
CREATE INDEX audit_events_cluster_time_idx ON audit_events (cluster, time DESC);

CREATE TABLE sessions (
    id           TEXT        PRIMARY KEY, -- sha256 of the session token
    username     TEXT        NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL,
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    source_ip    TEXT        NOT NULL DEFAULT '',
    user_agent   TEXT        NOT NULL DEFAULT ''
);
CREATE INDEX sessions_username_idx ON sessions (username);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);

CREATE TABLE tunnel_routes (
    cluster      TEXT        PRIMARY KEY,
    replica      TEXT        NOT NULL,
    connected_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE tunnel_routes;
DROP TABLE sessions;
DROP TABLE audit_events;
```

- [ ] **Step 5: Implementar `internal/store/store.go`**

```go
// Package store owns the PostgreSQL connection and schema migrations.
package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver for goose
	"github.com/pressly/goose/v3"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Store wraps the PostgreSQL connection pool.
type Store struct {
	Pool *pgxpool.Pool
}

// Open connects to PostgreSQL, verifies the connection and applies pending migrations.
func Open(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("create connection pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	if err := migrate(ctx, dsn); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{Pool: pool}, nil
}

func migrate(ctx context.Context, dsn string) error {
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("load migrations: %w", err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("open migration connection: %w", err)
	}
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, sub)
	if err != nil {
		return fmt.Errorf("create migration provider: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// Close releases all connections.
func (s *Store) Close() {
	s.Pool.Close()
}
```

- [ ] **Step 6: Rodar e ver passar**

Run: `go test ./internal/store/...` (Docker rodando)
Expected: PASS.

- [ ] **Step 7: Ligar o store no manager**

Em `cmd/k12r/manager.go`:
- adicionar import `"errors"` e `"github.com/lbernardo/k12r/internal/store"`;
- adicionar campo `databaseURL string` em `managerOptions`;
- em `newManagerCommand`, após a flag `--namespace`:

```go
	f.StringVar(&o.databaseURL, "database-url", os.Getenv("K12R_DATABASE_URL"), "PostgreSQL DSN (env K12R_DATABASE_URL)")
```

- em `runManager`, logo após `ctx := ctrl.SetupSignalHandler()`:

```go
	if o.databaseURL == "" {
		return errors.New("--database-url (or K12R_DATABASE_URL) is required")
	}
	db, err := store.Open(ctx, o.databaseURL)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()
	setupLog.Info("database ready")
```

Em `config/manager/manager.yaml`, no container `manager`, adicionar:

```yaml
        env:
        - name: K12R_DATABASE_URL
          valueFrom:
            secretKeyRef:
              name: k12r-database
              key: url
        - name: POD_NAMESPACE
          valueFrom:
            fieldRef:
              fieldPath: metadata.namespace
```

- [ ] **Step 8: Verificar**

Run: `make build && ./bin/k12r manager 2>&1 | head -3`
Expected: erro `--database-url (or K12R_DATABASE_URL) is required`.

- [ ] **Step 9: Commit**

```bash
git add -A
git commit -m "feat(store): add PostgreSQL store with goose migrations

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 7: `ClusterReconciler` + suíte envtest de controllers

**Files:**
- Create: `internal/controller/setup.go`, `internal/controller/cluster_controller.go`, `internal/controller/suite_test.go`
- Test: `internal/controller/cluster_controller_test.go`
- Modify: `cmd/k12r/manager.go`

**Interfaces:**
- Consumes: tipos `v1alpha1` (Task 2).
- Produces:
  - `type Options struct { Namespace string }` (cresce nas Tasks 8–9), `func CacheOptions(namespace string) cache.Options`, `func Setup(mgr ctrl.Manager, o Options) error`.
  - `type ClusterReconciler struct { client.Client; Scheme *runtime.Scheme; Namespace string }`.
  - `func AgentTokenSecretName(c *v1alpha1.Cluster) string` — `spec.agentTokenSecretRef.name` ou `<cluster>-agent-token`.
  - Secret gerado: chave `token` (64 hex), label `k12r.io/cluster=<cluster>`, ownerReference para o Cluster (apenas quando gerado).
  - Suíte de teste: variáveis de pacote `ctx`, `k8sClient`, const `testNamespace = "k12r-system"`, função `setupTestManager` usando `Setup`.

- [ ] **Step 1: Escrever suíte e teste que falham**

`internal/controller/suite_test.go`:

```go
package controller

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

const testNamespace = "k12r-system"

var (
	ctx       context.Context
	cancel    context.CancelFunc
	testEnv   *envtest.Environment
	k8sClient client.Client
)

func TestControllers(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Controller Suite")
}

var _ = BeforeSuite(func() {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))
	SetDefaultEventuallyTimeout(15 * time.Second)
	SetDefaultEventuallyPollingInterval(100 * time.Millisecond)
	ctx, cancel = context.WithCancel(context.Background())

	scheme := runtime.NewScheme()
	Expect(clientgoscheme.AddToScheme(scheme)).To(Succeed())
	Expect(v1alpha1.AddToScheme(scheme)).To(Succeed())

	testEnv = &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := testEnv.Start()
	Expect(err).NotTo(HaveOccurred())

	k8sClient, err = client.New(cfg, client.Options{Scheme: scheme})
	Expect(err).NotTo(HaveOccurred())
	Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNamespace}})).To(Succeed())

	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:  scheme,
		Metrics: metricsserver.Options{BindAddress: "0"},
		Cache:   CacheOptions(testNamespace),
	})
	Expect(err).NotTo(HaveOccurred())
	Expect(Setup(mgr, testOptions())).To(Succeed())

	go func() {
		defer GinkgoRecover()
		Expect(mgr.Start(ctx)).To(Succeed())
	}()
})

var _ = AfterSuite(func() {
	cancel()
	Expect(testEnv.Stop()).To(Succeed())
})

// testOptions is extended as reconcilers gain dependencies.
func testOptions() Options {
	return Options{Namespace: testNamespace}
}

// createIgnoreExists creates obj, tolerating objects shared between specs.
func createIgnoreExists(obj client.Object) {
	err := k8sClient.Create(ctx, obj)
	if err != nil {
		Expect(client.IgnoreAlreadyExists(err)).To(Succeed())
	}
}
```

`internal/controller/cluster_controller_test.go`:

```go
package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

var _ = Describe("ClusterReconciler", func() {
	It("generates an agent token secret and marks the cluster Pending", func() {
		c := &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "token-test"}}
		Expect(k8sClient.Create(ctx, c)).To(Succeed())

		var s corev1.Secret
		Eventually(func() error {
			return k8sClient.Get(ctx, types.NamespacedName{Namespace: testNamespace, Name: "token-test-agent-token"}, &s)
		}).Should(Succeed())
		Expect(s.Data["token"]).To(HaveLen(64))
		Expect(s.Labels).To(HaveKeyWithValue("k12r.io/cluster", "token-test"))
		Expect(s.OwnerReferences).To(ConsistOf(HaveField("Name", "token-test")))

		Eventually(func(g Gomega) {
			var got v1alpha1.Cluster
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "token-test"}, &got)).To(Succeed())
			g.Expect(got.Status.Phase).To(Equal(v1alpha1.ClusterPhasePending))
			g.Expect(got.Status.AgentTokenSecretRef).NotTo(BeNil())
			g.Expect(got.Status.AgentTokenSecretRef.Name).To(Equal("token-test-agent-token"))
		}).Should(Succeed())
	})

	It("uses a provided secret without overwriting or owning it", func() {
		byo := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "byo-token", Namespace: testNamespace},
			Data:       map[string][]byte{"token": []byte("preexisting")},
		}
		Expect(k8sClient.Create(ctx, byo)).To(Succeed())
		c := &v1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "byo-test"},
			Spec:       v1alpha1.ClusterSpec{AgentTokenSecretRef: &corev1.LocalObjectReference{Name: "byo-token"}},
		}
		Expect(k8sClient.Create(ctx, c)).To(Succeed())

		Eventually(func(g Gomega) {
			var got v1alpha1.Cluster
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "byo-test"}, &got)).To(Succeed())
			g.Expect(got.Status.AgentTokenSecretRef).NotTo(BeNil())
			g.Expect(got.Status.AgentTokenSecretRef.Name).To(Equal("byo-token"))
		}).Should(Succeed())

		var s corev1.Secret
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: testNamespace, Name: "byo-token"}, &s)).To(Succeed())
		Expect(string(s.Data["token"])).To(Equal("preexisting"))
		Expect(s.OwnerReferences).To(BeEmpty())
	})
})
```

- [ ] **Step 2: Rodar e ver falhar**

Run: `make test`
Expected: FAIL na compilação — `undefined: CacheOptions`, `Setup`, `Options`.

- [ ] **Step 3: Implementar `internal/controller/setup.go`**

```go
// Package controller contains the k12r reconcilers.
package controller

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Options configures the reconcilers.
type Options struct {
	// Namespace holds the platform's Secrets (agent tokens, credentials, CA).
	Namespace string
}

// CacheOptions restricts the Secret informer to the platform namespace.
func CacheOptions(namespace string) cache.Options {
	return cache.Options{ByObject: map[client.Object]cache.ByObject{
		&corev1.Secret{}: {Namespaces: map[string]cache.Config{namespace: {}}},
	}}
}

// Setup registers every k12r reconciler with the manager.
func Setup(mgr ctrl.Manager, o Options) error {
	if err := (&ClusterReconciler{Client: mgr.GetClient(), Scheme: mgr.GetScheme(), Namespace: o.Namespace}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup cluster controller: %w", err)
	}
	return nil
}
```

- [ ] **Step 4: Implementar `internal/controller/cluster_controller.go`**

```go
package controller

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

const clusterLabel = "k12r.io/cluster"

// ClusterReconciler provisions the agent bootstrap token and initial status of a Cluster.
type ClusterReconciler struct {
	client.Client
	Scheme    *runtime.Scheme
	Namespace string
}

// AgentTokenSecretName returns the Secret holding the cluster's agent token.
func AgentTokenSecretName(c *v1alpha1.Cluster) string {
	if c.Spec.AgentTokenSecretRef != nil && c.Spec.AgentTokenSecretRef.Name != "" {
		return c.Spec.AgentTokenSecretRef.Name
	}
	return c.Name + "-agent-token"
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// +kubebuilder:rbac:groups=k12r.io,resources=clusters,verbs=get;list;watch
// +kubebuilder:rbac:groups=k12r.io,resources=clusters/status,verbs=get;update;patch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create

func (r *ClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var c v1alpha1.Cluster
	if err := r.Get(ctx, req.NamespacedName, &c); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	secretName := AgentTokenSecretName(&c)
	var s corev1.Secret
	err := r.Get(ctx, types.NamespacedName{Namespace: r.Namespace, Name: secretName}, &s)
	switch {
	case apierrors.IsNotFound(err):
		token, err := newToken()
		if err != nil {
			return ctrl.Result{}, err
		}
		s = corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: r.Namespace, Labels: map[string]string{clusterLabel: c.Name}},
			Type:       corev1.SecretTypeOpaque,
			Data:       map[string][]byte{"token": []byte(token)},
		}
		if c.Spec.AgentTokenSecretRef == nil {
			if err := controllerutil.SetControllerReference(&c, &s, r.Scheme); err != nil {
				return ctrl.Result{}, fmt.Errorf("set owner reference: %w", err)
			}
		}
		if err := r.Create(ctx, &s); err != nil {
			return ctrl.Result{}, fmt.Errorf("create agent token secret: %w", err)
		}
	case err != nil:
		return ctrl.Result{}, fmt.Errorf("get agent token secret: %w", err)
	}

	orig := c.DeepCopy()
	if c.Status.Phase == "" {
		c.Status.Phase = v1alpha1.ClusterPhasePending
	}
	c.Status.AgentTokenSecretRef = &corev1.LocalObjectReference{Name: secretName}
	if !equality.Semantic.DeepEqual(orig.Status, c.Status) {
		if err := r.Status().Patch(ctx, &c, client.MergeFrom(orig)); err != nil {
			return ctrl.Result{}, fmt.Errorf("patch cluster status: %w", err)
		}
	}
	return ctrl.Result{}, nil
}

func (r *ClusterReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("cluster").
		For(&v1alpha1.Cluster{}).
		Owns(&corev1.Secret{}).
		Complete(r)
}
```

- [ ] **Step 5: Ligar no manager**

Em `cmd/k12r/manager.go`: importar `"github.com/lbernardo/k12r/internal/controller"`; em `ctrl.Options{...}` adicionar `Cache: controller.CacheOptions(o.namespace),`; após criar o manager:

```go
	if err := controller.Setup(mgr, controller.Options{Namespace: o.namespace}); err != nil {
		return err
	}
```

- [ ] **Step 6: Rodar e ver passar**

Run: `make manifests generate && make test`
Expected: PASS (`Controller Suite` com 2 specs, além dos testes anteriores). `config/rbac/role.yaml` agora inclui `secrets` e `clusters/status`.

- [ ] **Step 7: Commit**

```bash
git add -A
git commit -m "feat(controller): provision agent tokens for clusters

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 8: `AccessRequestReconciler`

**Files:**
- Create: `internal/controller/accessrequest_controller.go`
- Test: `internal/controller/accessrequest_controller_test.go`
- Modify: `internal/controller/setup.go`, `internal/controller/suite_test.go`, `cmd/k12r/manager.go`

**Interfaces:**
- Consumes: `Options`, `Setup`, suíte (Task 7).
- Produces:
  - `Options.Now func() time.Time` (nil → `time.Now`).
  - `type AccessRequestReconciler struct { client.Client; Now func() time.Time }`.
  - Comportamento: estado vazio → valida (RolePermission existe e é `requestable`, duração > 0 e ≤ `maxRequestDuration`, User existe e não está desativado) → `Pending` ou `Denied` com `status.message`; `Approved` sem `expiresAt` → `expiresAt = (reviewedAt ou agora) + duration`; `Approved` vencido → `Expired` com mensagem `access expired`. Patches de status usam optimistic lock.

- [ ] **Step 1: Escrever teste que falha**

`internal/controller/accessrequest_controller_test.go`:

```go
package controller

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func getAR(name string) func(Gomega) v1alpha1.AccessRequestStatus {
	return func(g Gomega) v1alpha1.AccessRequestStatus {
		var ar v1alpha1.AccessRequest
		g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, &ar)).To(Succeed())
		return ar.Status
	}
}

func newAR(name, userName, rp string, d time.Duration) *v1alpha1.AccessRequest {
	return &v1alpha1.AccessRequest{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       v1alpha1.AccessRequestSpec{User: userName, RolePermission: rp, Duration: metav1.Duration{Duration: d}, Reason: "INC-1"},
	}
}

var _ = Describe("AccessRequestReconciler", func() {
	BeforeEach(func() {
		createIgnoreExists(&v1alpha1.RolePermission{
			ObjectMeta: metav1.ObjectMeta{Name: "ar-prod-view"},
			Spec: v1alpha1.RolePermissionSpec{
				Clusters: v1alpha1.ClusterSelection{Names: []string{"ar-prod"}}, Namespaces: []string{"*"}, ClusterRoleRef: "view",
				Requestable: true, MaxRequestDuration: &metav1.Duration{Duration: time.Hour},
			},
		})
		createIgnoreExists(&v1alpha1.RolePermission{
			ObjectMeta: metav1.ObjectMeta{Name: "ar-not-requestable"},
			Spec:       v1alpha1.RolePermissionSpec{Clusters: v1alpha1.ClusterSelection{Names: []string{"ar-prod"}}, Namespaces: []string{"*"}, ClusterRoleRef: "admin"},
		})
		createIgnoreExists(&v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "ar-alice"}, Spec: v1alpha1.UserSpec{Email: "alice@example.com"}})
	})

	It("marks a valid request Pending", func() {
		Expect(k8sClient.Create(ctx, newAR("ar-valid", "ar-alice", "ar-prod-view", 30*time.Minute))).To(Succeed())
		Eventually(getAR("ar-valid")).Should(HaveField("State", v1alpha1.AccessRequestPending))
	})

	It("denies a request longer than maxRequestDuration", func() {
		Expect(k8sClient.Create(ctx, newAR("ar-too-long", "ar-alice", "ar-prod-view", 2*time.Hour))).To(Succeed())
		Eventually(getAR("ar-too-long")).Should(And(
			HaveField("State", v1alpha1.AccessRequestDenied),
			HaveField("Message", ContainSubstring("exceeds maximum")),
		))
	})

	It("denies a request for a non-requestable permission", func() {
		Expect(k8sClient.Create(ctx, newAR("ar-not-req", "ar-alice", "ar-not-requestable", time.Minute))).To(Succeed())
		Eventually(getAR("ar-not-req")).Should(HaveField("Message", ContainSubstring("not requestable")))
	})

	It("denies a request for an unknown user", func() {
		Expect(k8sClient.Create(ctx, newAR("ar-ghost", "ghost", "ar-prod-view", time.Minute))).To(Succeed())
		Eventually(getAR("ar-ghost")).Should(HaveField("Message", ContainSubstring(`user "ghost" not found`)))
	})

	It("sets expiresAt on approval and expires the request", func() {
		Expect(k8sClient.Create(ctx, newAR("ar-short", "ar-alice", "ar-prod-view", 2*time.Second))).To(Succeed())
		Eventually(getAR("ar-short")).Should(HaveField("State", v1alpha1.AccessRequestPending))

		Eventually(func() error {
			var ar v1alpha1.AccessRequest
			if err := k8sClient.Get(ctx, types.NamespacedName{Name: "ar-short"}, &ar); err != nil {
				return err
			}
			ar.Status.State = v1alpha1.AccessRequestApproved
			ar.Status.ReviewedBy = "bob"
			return k8sClient.Status().Update(ctx, &ar)
		}).Should(Succeed())

		Eventually(getAR("ar-short")).Should(HaveField("ExpiresAt", Not(BeNil())))
		Eventually(getAR("ar-short")).Should(And(
			HaveField("State", v1alpha1.AccessRequestExpired),
			HaveField("Message", "access expired"),
		))
	})
})
```

- [ ] **Step 2: Rodar e ver falhar**

Run: `make test`
Expected: FAIL — specs de AccessRequest ficam sem estado (timeout no `Eventually`).

- [ ] **Step 3: Implementar `internal/controller/accessrequest_controller.go`**

```go
package controller

import (
	"context"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

// AccessRequestReconciler validates new requests and expires approved ones.
type AccessRequestReconciler struct {
	client.Client
	Now func() time.Time
}

// +kubebuilder:rbac:groups=k12r.io,resources=accessrequests,verbs=get;list;watch
// +kubebuilder:rbac:groups=k12r.io,resources=accessrequests/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=k12r.io,resources=rolepermissions;users,verbs=get;list;watch

func (r *AccessRequestReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var ar v1alpha1.AccessRequest
	if err := r.Get(ctx, req.NamespacedName, &ar); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	orig := ar.DeepCopy()
	now := r.Now()
	var result ctrl.Result

	switch ar.Status.State {
	case "":
		msg, err := r.validate(ctx, &ar)
		if err != nil {
			return ctrl.Result{}, err
		}
		if msg != "" {
			ar.Status.State = v1alpha1.AccessRequestDenied
			ar.Status.Message = msg
		} else {
			ar.Status.State = v1alpha1.AccessRequestPending
		}
	case v1alpha1.AccessRequestApproved:
		if ar.Status.ExpiresAt == nil {
			start := now
			if ar.Status.ReviewedAt != nil {
				start = ar.Status.ReviewedAt.Time
			}
			exp := metav1.NewTime(start.Add(ar.Spec.Duration.Duration))
			ar.Status.ExpiresAt = &exp
		}
		if !now.Before(ar.Status.ExpiresAt.Time) {
			ar.Status.State = v1alpha1.AccessRequestExpired
			ar.Status.Message = "access expired"
		} else {
			result.RequeueAfter = ar.Status.ExpiresAt.Sub(now)
		}
	}

	if !equality.Semantic.DeepEqual(orig.Status, ar.Status) {
		patch := client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{})
		if err := r.Status().Patch(ctx, &ar, patch); err != nil {
			return ctrl.Result{}, fmt.Errorf("patch access request status: %w", err)
		}
	}
	return result, nil
}

// validate returns a human-readable denial reason, or "" when the request is valid.
func (r *AccessRequestReconciler) validate(ctx context.Context, ar *v1alpha1.AccessRequest) (string, error) {
	if ar.Spec.Duration.Duration <= 0 {
		return "duration must be positive", nil
	}
	var rp v1alpha1.RolePermission
	if err := r.Get(ctx, types.NamespacedName{Name: ar.Spec.RolePermission}, &rp); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Sprintf("rolePermission %q not found", ar.Spec.RolePermission), nil
		}
		return "", fmt.Errorf("get rolePermission: %w", err)
	}
	if !rp.Spec.Requestable {
		return fmt.Sprintf("rolePermission %q is not requestable", rp.Name), nil
	}
	if rp.Spec.MaxRequestDuration != nil && ar.Spec.Duration.Duration > rp.Spec.MaxRequestDuration.Duration {
		return fmt.Sprintf("requested duration %s exceeds maximum %s", ar.Spec.Duration.Duration, rp.Spec.MaxRequestDuration.Duration), nil
	}
	var u v1alpha1.User
	if err := r.Get(ctx, types.NamespacedName{Name: ar.Spec.User}, &u); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Sprintf("user %q not found", ar.Spec.User), nil
		}
		return "", fmt.Errorf("get user: %w", err)
	}
	if u.Spec.Disabled {
		return fmt.Sprintf("user %q is disabled", u.Name), nil
	}
	return "", nil
}

func (r *AccessRequestReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("accessrequest").
		For(&v1alpha1.AccessRequest{}).
		Complete(r)
}
```

- [ ] **Step 4: Registrar em `setup.go`**

Em `Options` adicionar:

```go
	// Now returns the current time; defaults to time.Now.
	Now func() time.Time
```

(import `"time"`) e em `Setup`, antes do `return nil`:

```go
	now := o.Now
	if now == nil {
		now = time.Now
	}
	if err := (&AccessRequestReconciler{Client: mgr.GetClient(), Now: now}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup accessrequest controller: %w", err)
	}
```

`suite_test.go` e `manager.go` não precisam mudar (Now nil → `time.Now`).

- [ ] **Step 5: Rodar e ver passar**

Run: `make manifests generate && make test`
Expected: PASS (7 specs no Controller Suite).

- [ ] **Step 6: Commit**

```bash
git add -A
git commit -m "feat(controller): validate and expire access requests

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 9: `RBACPublisher` + `AccessReconciler` global

**Files:**
- Create: `internal/controller/publisher.go`, `internal/controller/access_controller.go`
- Test: `internal/controller/publisher_test.go`, `internal/controller/access_controller_test.go`
- Modify: `internal/controller/setup.go`, `internal/controller/suite_test.go`, `cmd/k12r/manager.go`

**Interfaces:**
- Consumes: `rbac.Inputs`, `rbac.ComputeGrants`, `rbac.UserGroups`, `rbac.MatchClusters`, `rbac.DesiredRBAC`, `rbac.Grant` (Tasks 3–5); `Options`/`Setup` (Tasks 7–8).
- Produces:
  - `type RBACPublisher interface { Publish(ctx context.Context, cluster string, objs []client.Object) error }` — a Fase 2 implementa via túnel.
  - `type MemoryPublisher struct{...}`, `func NewMemoryPublisher() *MemoryPublisher`, `Publish`, `func (p *MemoryPublisher) Get(cluster string) []client.Object` (cópia).
  - `Options.Publisher RBACPublisher` (obrigatório).
  - `type AccessReconciler struct { client.Client; Publisher RBACPublisher; Now func() time.Time }` — escreve `User.status.groups`, `User.status.effectivePermissions`, `RolePermission.status.matchedClusters` e condição `Ready` (`Resolved` | `InvalidSelector`), publica RBAC para cada Cluster e reenfileira na próxima expiração.

- [ ] **Step 1: Teste do publisher (falha)**

`internal/controller/publisher_test.go`:

```go
package controller

import (
	"context"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestMemoryPublisher(t *testing.T) {
	p := NewMemoryPublisher()
	if got := p.Get("dev"); len(got) != 0 {
		t.Fatalf("expected empty state, got %d objects", len(got))
	}
	objs := []client.Object{&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "k12r:x"}}}
	if err := p.Publish(context.Background(), "dev", objs); err != nil {
		t.Fatal(err)
	}
	objs[0] = nil // caller mutations must not leak into stored state
	got := p.Get("dev")
	if len(got) != 1 || got[0].GetName() != "k12r:x" {
		t.Fatalf("unexpected state: %+v", got)
	}
	if err := p.Publish(context.Background(), "dev", nil); err != nil {
		t.Fatal(err)
	}
	if got := p.Get("dev"); len(got) != 0 {
		t.Fatalf("expected state cleared, got %d", len(got))
	}
}
```

Run: `go test ./internal/controller/ -run TestMemoryPublisher` → FAIL (`undefined: NewMemoryPublisher`). O `-run` filtra `TestControllers`, então a suíte envtest não sobe aqui.

- [ ] **Step 2: Implementar `internal/controller/publisher.go`**

```go
package controller

import (
	"context"
	"slices"
	"sync"

	"sigs.k8s.io/controller-runtime/pkg/client"
)

// RBACPublisher delivers the complete desired set of managed RBAC objects for a
// cluster. Publishing an empty set means every managed object must be removed.
type RBACPublisher interface {
	Publish(ctx context.Context, cluster string, objs []client.Object) error
}

// MemoryPublisher keeps the last published state per cluster in memory.
type MemoryPublisher struct {
	mu    sync.RWMutex
	state map[string][]client.Object
}

func NewMemoryPublisher() *MemoryPublisher {
	return &MemoryPublisher{state: map[string][]client.Object{}}
}

func (p *MemoryPublisher) Publish(_ context.Context, cluster string, objs []client.Object) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state[cluster] = slices.Clone(objs)
	return nil
}

// Get returns a copy of the last state published for cluster.
func (p *MemoryPublisher) Get(cluster string) []client.Object {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return slices.Clone(p.state[cluster])
}
```

Run: `go test ./internal/controller/ -run TestMemoryPublisher` → PASS.

- [ ] **Step 3: Teste do AccessReconciler (falha)**

Em `suite_test.go`, adicionar variável de pacote `publisher *MemoryPublisher` e trocar `testOptions` por:

```go
func testOptions() Options {
	publisher = NewMemoryPublisher()
	return Options{Namespace: testNamespace, Publisher: publisher}
}
```

`internal/controller/access_controller_test.go`:

```go
package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

var _ = Describe("AccessReconciler", func() {
	It("resolves effective permissions and publishes RBAC, revoking on disable", func() {
		Expect(k8sClient.Create(ctx, &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "acc-dev", Labels: map[string]string{"env": "acc-dev"}}})).To(Succeed())
		Expect(k8sClient.Create(ctx, &v1alpha1.RolePermission{
			ObjectMeta: metav1.ObjectMeta{Name: "acc-dev-edit"},
			Spec: v1alpha1.RolePermissionSpec{
				Clusters:       v1alpha1.ClusterSelection{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "acc-dev"}}},
				Namespaces:     []string{"team-a"},
				ClusterRoleRef: "edit",
			},
		})).To(Succeed())
		Expect(k8sClient.Create(ctx, &v1alpha1.Group{
			ObjectMeta: metav1.ObjectMeta{Name: "acc-devs"},
			Spec:       v1alpha1.GroupSpec{Members: []string{"acc-alice"}, RolePermissions: []string{"acc-dev-edit"}},
		})).To(Succeed())
		Expect(k8sClient.Create(ctx, &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "acc-alice"}, Spec: v1alpha1.UserSpec{Email: "alice@example.com"}})).To(Succeed())

		Eventually(func(g Gomega) {
			var u v1alpha1.User
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "acc-alice"}, &u)).To(Succeed())
			g.Expect(u.Status.Groups).To(Equal([]string{"acc-devs"}))
			g.Expect(u.Status.EffectivePermissions).To(Equal([]v1alpha1.EffectivePermission{
				{Cluster: "acc-dev", RolePermission: "acc-dev-edit", Source: "group:acc-devs"},
			}))
		}).Should(Succeed())

		Eventually(func(g Gomega) {
			var rp v1alpha1.RolePermission
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "acc-dev-edit"}, &rp)).To(Succeed())
			g.Expect(rp.Status.MatchedClusters).To(Equal([]string{"acc-dev"}))
			g.Expect(rp.Status.Conditions).To(ContainElement(And(
				HaveField("Type", "Ready"), HaveField("Status", metav1.ConditionTrue),
			)))
		}).Should(Succeed())

		Eventually(func(g Gomega) {
			objs := publisher.Get("acc-dev")
			g.Expect(objs).To(HaveLen(1))
			rb, ok := objs[0].(*rbacv1.RoleBinding)
			g.Expect(ok).To(BeTrue())
			g.Expect(rb.Namespace).To(Equal("team-a"))
			g.Expect(rb.RoleRef.Name).To(Equal("edit"))
			g.Expect(rb.Subjects).To(ConsistOf(HaveField("Name", "k12r:acc-alice")))
		}).Should(Succeed())

		Eventually(func() error {
			var u v1alpha1.User
			if err := k8sClient.Get(ctx, types.NamespacedName{Name: "acc-alice"}, &u); err != nil {
				return err
			}
			u.Spec.Disabled = true
			return k8sClient.Update(ctx, &u)
		}).Should(Succeed())

		Eventually(func() int { return len(publisher.Get("acc-dev")) }).Should(BeZero())
	})

	It("flags RolePermissions with an invalid selector", func() {
		Expect(k8sClient.Create(ctx, &v1alpha1.RolePermission{
			ObjectMeta: metav1.ObjectMeta{Name: "acc-bad-selector"},
			Spec: v1alpha1.RolePermissionSpec{
				Clusters: v1alpha1.ClusterSelection{Selector: &metav1.LabelSelector{
					MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "env", Operator: "Bogus"}},
				}},
				Namespaces:     []string{"*"},
				ClusterRoleRef: "view",
			},
		})).To(Succeed())

		Eventually(func(g Gomega) {
			var rp v1alpha1.RolePermission
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "acc-bad-selector"}, &rp)).To(Succeed())
			g.Expect(rp.Status.Conditions).To(ContainElement(And(
				HaveField("Type", "Ready"), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", "InvalidSelector"),
			)))
		}).Should(Succeed())
	})
})
```

Se o apiserver rejeitar o operador `Bogus` na criação (validação de LabelSelector no schema), troque o teste por `MatchLabels: {"bad key!": "x"}` — o objetivo é um selector que `metav1.LabelSelectorAsSelector` rejeita mas o CRD aceita.

Run: `make test` → FAIL (compilação: `Options.Publisher` indefinido).

- [ ] **Step 4: Implementar `internal/controller/access_controller.go`**

```go
package controller

import (
	"context"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/rbac"
)

// accessKey is the single work-queue key: every change triggers a full recompute.
const accessKey = "global"

// AccessReconciler recomputes who can access which cluster, writes the result to
// User and RolePermission status and publishes the desired RBAC per cluster.
type AccessReconciler struct {
	client.Client
	Publisher RBACPublisher
	Now       func() time.Time
}

// +kubebuilder:rbac:groups=k12r.io,resources=clusters;users;groups;rolepermissions;accessrequests,verbs=get;list;watch
// +kubebuilder:rbac:groups=k12r.io,resources=users/status;rolepermissions/status,verbs=get;update;patch

func (r *AccessReconciler) Reconcile(ctx context.Context, _ ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	in, err := r.loadInputs(ctx)
	if err != nil {
		return ctrl.Result{}, err
	}
	grants := rbac.ComputeGrants(in)

	if err := r.updateUserStatuses(ctx, in, grants); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.updateRolePermissionStatuses(ctx, in); err != nil {
		return ctrl.Result{}, err
	}
	for i := range in.Clusters {
		name := in.Clusters[i].Name
		objs := rbac.DesiredRBAC(name, in.RolePermissions, grants)
		if err := r.Publisher.Publish(ctx, name, objs); err != nil {
			return ctrl.Result{}, fmt.Errorf("publish rbac for cluster %s: %w", name, err)
		}
		log.V(1).Info("published desired rbac", "cluster", name, "objects", len(objs))
	}
	return ctrl.Result{RequeueAfter: nextExpiry(grants, in.Now)}, nil
}

func (r *AccessReconciler) loadInputs(ctx context.Context) (rbac.Inputs, error) {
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
		Now:             r.Now(),
	}, nil
}

func (r *AccessReconciler) updateUserStatuses(ctx context.Context, in rbac.Inputs, grants []rbac.Grant) error {
	byUser := map[string][]v1alpha1.EffectivePermission{}
	for _, g := range grants {
		ep := v1alpha1.EffectivePermission{Cluster: g.Cluster, RolePermission: g.RolePermission, Source: g.Source}
		if g.ExpiresAt != nil {
			t := metav1.NewTime(*g.ExpiresAt)
			ep.ExpiresAt = &t
		}
		byUser[g.User] = append(byUser[g.User], ep)
	}
	for i := range in.Users {
		u := &in.Users[i]
		groups := rbac.UserGroups(u, in.Groups)
		eff := byUser[u.Name]
		if equality.Semantic.DeepEqual(u.Status.Groups, groups) &&
			equality.Semantic.DeepEqual(u.Status.EffectivePermissions, eff) {
			continue
		}
		patch := client.MergeFrom(u.DeepCopy())
		u.Status.Groups = groups
		u.Status.EffectivePermissions = eff
		if err := r.Status().Patch(ctx, u, patch); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("patch user %s status: %w", u.Name, err)
		}
	}
	return nil
}

func (r *AccessReconciler) updateRolePermissionStatuses(ctx context.Context, in rbac.Inputs) error {
	for i := range in.RolePermissions {
		rp := &in.RolePermissions[i]
		orig := rp.DeepCopy()
		cond := metav1.Condition{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Resolved", ObservedGeneration: rp.Generation}
		matched, err := rbac.MatchClusters(rp, in.Clusters)
		if err != nil {
			matched = nil
			cond.Status = metav1.ConditionFalse
			cond.Reason = "InvalidSelector"
			cond.Message = err.Error()
		}
		rp.Status.MatchedClusters = matched
		meta.SetStatusCondition(&rp.Status.Conditions, cond)
		if equality.Semantic.DeepEqual(orig.Status, rp.Status) {
			continue
		}
		if err := r.Status().Patch(ctx, rp, client.MergeFrom(orig)); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("patch rolepermission %s status: %w", rp.Name, err)
		}
	}
	return nil
}

// nextExpiry returns how long until the earliest temporary grant expires (0 if none).
func nextExpiry(grants []rbac.Grant, now time.Time) time.Duration {
	var next time.Duration
	for _, g := range grants {
		if g.ExpiresAt == nil {
			continue
		}
		until := g.ExpiresAt.Sub(now) + time.Second
		if until > 0 && (next == 0 || until < next) {
			next = until
		}
	}
	return next
}

func (r *AccessReconciler) SetupWithManager(mgr ctrl.Manager) error {
	enqueue := handler.EnqueueRequestsFromMapFunc(func(context.Context, client.Object) []reconcile.Request {
		return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: accessKey}}}
	})
	// Cluster status changes (heartbeats) must not trigger recomputes; labels must.
	clusterChanges := builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))
	return ctrl.NewControllerManagedBy(mgr).
		Named("access").
		Watches(&v1alpha1.Cluster{}, enqueue, clusterChanges).
		Watches(&v1alpha1.User{}, enqueue).
		Watches(&v1alpha1.Group{}, enqueue).
		Watches(&v1alpha1.RolePermission{}, enqueue).
		Watches(&v1alpha1.AccessRequest{}, enqueue).
		Complete(r)
}
```

- [ ] **Step 5: Registrar em `setup.go` e no manager**

Em `Options` adicionar:

```go
	// Publisher receives the desired RBAC state of each target cluster.
	Publisher RBACPublisher
```

Em `Setup`, no início da função:

```go
	if o.Publisher == nil {
		return fmt.Errorf("controller options: Publisher is required")
	}
```

e antes do `return nil` (depois do AccessRequestReconciler, reutilizando `now`):

```go
	if err := (&AccessReconciler{Client: mgr.GetClient(), Publisher: o.Publisher, Now: now}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup access controller: %w", err)
	}
```

Em `cmd/k12r/manager.go`, trocar a chamada de `Setup` por:

```go
	// Phase 1: desired RBAC is kept in memory; Phase 2 replaces this with the agent tunnel.
	if err := controller.Setup(mgr, controller.Options{Namespace: o.namespace, Publisher: controller.NewMemoryPublisher()}); err != nil {
		return err
	}
```

- [ ] **Step 6: Rodar e ver passar**

Run: `make manifests generate && make test`
Expected: PASS (todos os pacotes; Controller Suite com 9 specs).

- [ ] **Step 7: Commit**

```bash
git add -A
git commit -m "feat(controller): resolve effective permissions and publish desired RBAC

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 10: Samples, ambiente local e verificação ponta a ponta

**Files:**
- Modify (substituir): `config/samples/k12r_v1alpha1_cluster.yaml`, `..._user.yaml`, `..._group.yaml`, `..._rolepermission.yaml`, `..._accessrequest.yaml`
- Create: `hack/dev-postgres.sh`, `README.md`

**Interfaces:**
- Consumes: binário `k12r manager` completo (Tasks 1–9).

- [ ] **Step 1: Samples**

`config/samples/k12r_v1alpha1_cluster.yaml`:

```yaml
apiVersion: k12r.io/v1alpha1
kind: Cluster
metadata:
  name: dev-br
  labels:
    env: dev
spec:
  displayName: Desenvolvimento BR
---
apiVersion: k12r.io/v1alpha1
kind: Cluster
metadata:
  name: prod-us
  labels:
    env: prod
spec:
  displayName: Produção US
```

`config/samples/k12r_v1alpha1_user.yaml`:

```yaml
apiVersion: k12r.io/v1alpha1
kind: User
metadata:
  name: alice
spec:
  email: alice@example.com
  displayName: Alice
  roles: [admin]
---
apiVersion: k12r.io/v1alpha1
kind: User
metadata:
  name: bob
spec:
  email: bob@example.com
  displayName: Bob
```

`config/samples/k12r_v1alpha1_group.yaml`:

```yaml
apiVersion: k12r.io/v1alpha1
kind: Group
metadata:
  name: devs
spec:
  displayName: Developers
  members: [alice]
  rolePermissions: [dev-edit]
---
apiVersion: k12r.io/v1alpha1
kind: Group
metadata:
  name: sre
spec:
  displayName: SRE
  members: [bob]
  rolePermissions: [prod-view]
```

`config/samples/k12r_v1alpha1_rolepermission.yaml`:

```yaml
apiVersion: k12r.io/v1alpha1
kind: RolePermission
metadata:
  name: dev-edit
spec:
  description: Edit nos namespaces dos times em clusters de dev
  clusters:
    selector:
      matchLabels:
        env: dev
  namespaces: [team-a, team-b]
  clusterRoleRef: edit
---
apiVersion: k12r.io/v1alpha1
kind: RolePermission
metadata:
  name: prod-view
spec:
  description: Leitura de pods e logs em produção
  clusters:
    names: [prod-us]
  namespaces: ["*"]
  rules:
  - apiGroups: [""]
    resources: [pods, pods/log, events]
    verbs: [get, list, watch]
  requestable: true
  maxRequestDuration: 8h
  approvers:
    groups: [sre]
```

`config/samples/k12r_v1alpha1_accessrequest.yaml`:

```yaml
apiVersion: k12r.io/v1alpha1
kind: AccessRequest
metadata:
  name: alice-prod-view
spec:
  user: alice
  rolePermission: prod-view
  duration: 2h
  reason: "INC-1234 investigação"
```

Confirme que `config/samples/kustomization.yaml` lista os 5 arquivos.

- [ ] **Step 2: Script do Postgres local**

`hack/dev-postgres.sh` (e `chmod +x hack/dev-postgres.sh`):

```bash
#!/usr/bin/env bash
# Starts (or reuses) a local PostgreSQL for k12r development.
set -euo pipefail

NAME=k12r-postgres
if docker ps -a --format '{{.Names}}' | grep -qx "$NAME"; then
  docker start "$NAME" >/dev/null
else
  docker run -d --name "$NAME" \
    -e POSTGRES_USER=k12r -e POSTGRES_PASSWORD=k12r -e POSTGRES_DB=k12r \
    -p 5432:5432 postgres:17-alpine >/dev/null
fi
echo "export K12R_DATABASE_URL='postgres://k12r:k12r@localhost:5432/k12r?sslmode=disable'"
```

- [ ] **Step 3: README de desenvolvimento**

`README.md`:

````markdown
# k12r

Plataforma open source para gerenciar o acesso de usuários a clusters Kubernetes.
Design: [docs/superpowers/specs/2026-12-08-k12r-design.md](docs/superpowers/specs/2026-12-08-k12r-design.md).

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

Testes: `make test` (envtest + Docker para Postgres).
````

- [ ] **Step 4: Verificação manual ponta a ponta**

Pré-requisito: `kind` instalado (`brew install kind`) — **pedir confirmação ao usuário antes de instalar** e **não** aplicar CRDs em um contexto kube que não seja o `kind-k12r-dev`. Confirme com `kubectl config current-context` → `kind-k12r-dev`.

Execute os comandos do README. Expected:
- `kubectl get clusters.k12r.io` → `dev-br` e `prod-us` com `PHASE=Pending`; `kubectl -n k12r-system get secrets` → `dev-br-agent-token`, `prod-us-agent-token`.
- `kubectl get users.k12r.io alice -o yaml` → `status.groups: [devs]`, `effectivePermissions` com `{cluster: dev-br, rolePermission: dev-edit, source: group:devs}`.
- `kubectl get rolepermissions.k12r.io` → coluna `CLUSTERS` com `["dev-br"]` e `["prod-us"]`.
- `kubectl get accessrequests.k12r.io` → `alice-prod-view` `Pending`; após o patch de aprovação → `Approved` com `EXPIRES` ~2h; `alice` ganha `effectivePermissions` com `source: request:alice-prod-view`.
- Log do manager com `--zap-log-level=debug` mostra `published desired rbac` para `dev-br` e `prod-us`.
- `kubectl delete rolepermissions.k12r.io dev-edit` → `alice` perde a permissão `dev-edit` no status.

- [ ] **Step 5: Rodar a suíte completa**

Run: `make test`
Expected: PASS em `api/v1alpha1`, `internal/rbac`, `internal/store`, `internal/controller`.

- [ ] **Step 6: Commit**

```bash
git add -A
git commit -m "docs: add samples, local dev setup and README

Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

## Cobertura da spec (Fase 1)

| Requisito da spec | Task |
|---|---|
| Binário único `k12r` com subcomando `manager` | 1 |
| Go 1.26, módulo, API group `k12r.io/v1alpha1` | 1, 2 |
| 5 CRDs cluster-scoped com campos da seção 3 | 2 |
| Validação: exatamente um de `clusterRoleRef`/`rules`; `namespaces` não vazio; `maxRequestDuration` se `requestable`; spec de AccessRequest imutável | 2 |
| Grupos por membros + `oidcGroups` | 3 |
| Seleção de clusters por nomes ∪ selector | 3 |
| Grants: direto, grupo, AccessRequest ativa; usuário desativado sem acesso | 4 |
| RBAC desejado com prefixo `k12r:` e label `k12r.io/managed` | 5 |
| Postgres + migrações goose (audit, sessões, rotas de túnel) | 6 |
| ClusterController: token do agente + status | 7 |
| AccessRequestController: validação, expiração | 8 |
| `User.status.groups/effectivePermissions`, `RolePermission.status.matchedClusters` | 9 |
| Publicação do RBAC por cluster (interface para a Fase 2) | 9 |
| Entrega da fase: CRDs via kubectl com status de permissões efetivas | 10 |

Fora desta fase (planos próprios): agente/túnel/aplicação real do RBAC (Fase 2); auth, CA, proxy, CLI, audit writer (Fase 3); web (Fase 4); aprovação via API com regra de não-autoaprovação e `approvers` (Fase 5); browser/terminal (Fase 6); Helm/E2E (Fase 7).
