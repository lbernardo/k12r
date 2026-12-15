package helm_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

const (
	kindDeployment = "Deployment"
	kindSecret     = "Secret"
	kindService    = "Service"
	kindClusterRol = "ClusterRole"
	managerChart   = "k12r-manager"
	dbURL          = "database.url=postgres://u:p@db/k12r"
)

func render(t *testing.T, chart string, sets ...string) []map[string]any {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	args := []string{"template", "rel", "./" + chart, "-n", "k12r-system"}
	for _, s := range sets {
		args = append(args, "--set", s)
	}
	cmd := exec.Command("helm", args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm %v: %v\n%s", args, err, errb.String())
	}
	var docs []map[string]any
	for part := range strings.SplitSeq(out.String(), "\n---") {
		var m map[string]any
		if err := yaml.Unmarshal([]byte(part), &m); err != nil || len(m) == 0 {
			continue
		}
		docs = append(docs, m)
	}
	return docs
}

func find(docs []map[string]any, kind, name string) map[string]any {
	for _, d := range docs {
		meta, _ := d["metadata"].(map[string]any)
		if d["kind"] == kind && (name == "" || meta["name"] == name) {
			return d
		}
	}
	return nil
}

// get walks a path of map keys and slice indexes such as "spec.template.spec.containers.0.args".
func get(t *testing.T, doc map[string]any, path string) any {
	t.Helper()
	var cur any = doc
	for p := range strings.SplitSeq(path, ".") {
		switch v := cur.(type) {
		case map[string]any:
			cur = v[p]
		case []any:
			i := 0
			for _, c := range p {
				i = i*10 + int(c-'0')
			}
			if i >= len(v) {
				return nil
			}
			cur = v[i]
		default:
			return nil
		}
	}
	return cur
}

func args(t *testing.T, dep map[string]any) []string {
	t.Helper()
	raw, _ := get(t, dep, "spec.template.spec.containers.0.args").([]any)
	var out []string
	for _, a := range raw {
		out = append(out, a.(string))
	}
	return out
}

func hasArg(list []string, want string) bool {
	return slices.Contains(list, want)
}

func hasPrefix(list []string, prefix string) bool {
	for _, a := range list {
		if strings.HasPrefix(a, prefix) {
			return true
		}
	}
	return false
}

func envVar(t *testing.T, dep map[string]any, name string) map[string]any {
	t.Helper()
	env, _ := get(t, dep, "spec.template.spec.containers.0.env").([]any)
	for _, e := range env {
		m := e.(map[string]any)
		if m["name"] == name {
			return m
		}
	}
	return nil
}

func secretRef(t *testing.T, dep map[string]any, name string) (string, string) {
	t.Helper()
	e := envVar(t, dep, name)
	if e == nil {
		t.Fatalf("env %s not found", name)
	}
	ref := get(t, e, "valueFrom.secretKeyRef").(map[string]any)
	return ref["name"].(string), ref["key"].(string)
}

func rulesOf(t *testing.T, doc map[string]any) []rbacv1.PolicyRule {
	t.Helper()
	b, err := yaml.Marshal(doc["rules"])
	if err != nil {
		t.Fatal(err)
	}
	var rules []rbacv1.PolicyRule
	if err := yaml.Unmarshal(b, &rules); err != nil {
		t.Fatal(err)
	}
	return rules
}

func rulesFromFile(t *testing.T, path string) []rbacv1.PolicyRule {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Rules []rbacv1.PolicyRule `json:"rules"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Rules
}

func TestManagerDefaults(t *testing.T) {
	docs := render(t, managerChart, dbURL)
	dep := find(docs, kindDeployment, "")
	if dep == nil {
		t.Fatal("no Deployment rendered")
	}
	a := args(t, dep)
	if !hasArg(a, "--external-url=https://k12r.example.com") {
		t.Errorf("args = %v", a)
	}
	if !hasArg(a, "--health-probe-bind-address=:8081") {
		t.Errorf("args = %v", a)
	}
	if hasPrefix(a, "--namespace") {
		t.Errorf("--namespace must not be passed: %v", a)
	}
	if e := envVar(t, dep, "POD_NAMESPACE"); get(t, e, "valueFrom.fieldRef.fieldPath") != "metadata.namespace" {
		t.Errorf("POD_NAMESPACE env = %v", e)
	}
	name, key := secretRef(t, dep, "K12R_DATABASE_URL")
	sec := find(docs, kindSecret, name)
	if sec == nil || key != "url" {
		t.Fatalf("database secret %q key %q not rendered", name, key)
	}
	if get(t, sec, "stringData.url") != "postgres://u:p@db/k12r" {
		t.Errorf("secret = %v", sec)
	}
	if get(t, dep, "spec.template.spec.securityContext.runAsNonRoot") != true {
		t.Error("pod is not runAsNonRoot")
	}
	if get(t, dep, "spec.template.spec.containers.0.securityContext.readOnlyRootFilesystem") != true {
		t.Error("root filesystem is writable")
	}
	if get(t, dep, "spec.strategy.type") != "Recreate" {
		t.Errorf("strategy = %v", get(t, dep, "spec.strategy.type"))
	}
	svc := find(docs, kindService, "")
	ports, _ := get(t, svc, "spec.ports").([]any)
	got := map[string]float64{}
	for _, p := range ports {
		m := p.(map[string]any)
		got[m["name"].(string)] = m["port"].(float64)
	}
	if got["https"] != 8443 || got["tunnel"] != 7443 {
		t.Errorf("service ports = %v", got)
	}
	if find(docs, "CustomResourceDefinition", "") != nil {
		t.Error("CRDs must come from crds/, not templates/")
	}
}

func TestManagerRequiresADatabase(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	out, err := exec.Command("helm", "template", "rel", "./"+managerChart, "-n", "k12r-system").CombinedOutput()
	if err == nil {
		t.Fatal("expected failure without a database")
	}
	s := string(out)
	if !strings.Contains(s, "database.url") || !strings.Contains(s, "database.existingSecret") ||
		!strings.Contains(s, "postgresql.enabled") {
		t.Errorf("message = %s", s)
	}
}

func TestManagerExistingSecretWins(t *testing.T) {
	docs := render(t, managerChart, "database.existingSecret=my-db", dbURL)
	dep := find(docs, kindDeployment, "")
	name, key := secretRef(t, dep, "K12R_DATABASE_URL")
	if name != "my-db" || key != "url" {
		t.Errorf("ref = %s/%s", name, key)
	}
	for _, d := range docs {
		if d["kind"] == kindSecret {
			t.Errorf("unexpected Secret %v", d["metadata"])
		}
	}
}

func TestManagerPostgresql(t *testing.T) {
	docs := render(t, managerChart, "postgresql.enabled=true")
	sts := find(docs, "StatefulSet", "")
	if sts == nil {
		t.Fatal("no StatefulSet")
	}
	if get(t, sts, "spec.template.spec.containers.0.image") != "postgres:17-alpine" {
		t.Errorf("image = %v", get(t, sts, "spec.template.spec.containers.0.image"))
	}
	var pgSvc string
	for _, d := range docs {
		if d["kind"] == kindService && strings.HasSuffix(get(t, d, "metadata.name").(string), "-postgresql") {
			pgSvc = get(t, d, "metadata.name").(string)
		}
	}
	if pgSvc == "" {
		t.Fatal("no PostgreSQL Service")
	}
	pg := find(docs, kindSecret, pgSvc)
	if pg == nil {
		t.Fatal("no PostgreSQL Secret")
	}
	pw, _ := get(t, pg, "stringData.password").(string)
	if pw == "" {
		t.Fatal("empty password")
	}
	dep := find(docs, kindDeployment, "")
	name, _ := secretRef(t, dep, "K12R_DATABASE_URL")
	sec := find(docs, kindSecret, name)
	if sec == nil {
		t.Fatal("no DSN secret")
	}
	url, _ := get(t, sec, "stringData.url").(string)
	if !strings.HasPrefix(url, "postgres://k12r:") ||
		!strings.HasSuffix(url, "@"+pgSvc+":5432/k12r?sslmode=disable") {
		t.Errorf("url = %s", url)
	}
	if !strings.Contains(url, ":"+pw+"@") {
		t.Error("DSN password differs from the PostgreSQL password")
	}
}

func TestManagerConfigFlows(t *testing.T) {
	docs := render(t, managerChart, dbURL,
		"externalUrl=https://k.example.com", "tunnelExternalAddress=k.example.com:30743",
		"config.auditFailClosed=true", "config.leaderElect=true", "config.requireMfaForAdmins=false",
		"tunnelHostnames={a.example.com,10.0.0.1}")
	dep := find(docs, kindDeployment, "")
	a := args(t, dep)
	for _, want := range []string{
		"--external-url=https://k.example.com",
		"--tunnel-external-address=k.example.com:30743",
		"--audit-fail-closed=true",
		"--leader-elect=true",
		"--require-mfa-for-admins=false",
		"--tunnel-hostnames=a.example.com,10.0.0.1",
	} {
		if !hasArg(a, want) {
			t.Errorf("missing %s in %v", want, a)
		}
	}
	if get(t, dep, "spec.strategy.type") != "RollingUpdate" {
		t.Errorf("strategy = %v", get(t, dep, "spec.strategy.type"))
	}
}

func TestManagerTLSSecret(t *testing.T) {
	docs := render(t, managerChart, dbURL, "tls.existingSecret=my-tls")
	dep := find(docs, kindDeployment, "")
	a := args(t, dep)
	if !hasArg(a, "--tls-cert-file=/etc/k12r/tls/tls.crt") || !hasArg(a, "--tls-key-file=/etc/k12r/tls/tls.key") {
		t.Errorf("args = %v", a)
	}
	mounts, _ := get(t, dep, "spec.template.spec.containers.0.volumeMounts").([]any)
	ok := false
	for _, m := range mounts {
		mm := m.(map[string]any)
		if mm["mountPath"] == "/etc/k12r/tls" && mm["readOnly"] == true {
			ok = true
		}
	}
	if !ok {
		t.Errorf("mounts = %v", mounts)
	}
	vols, _ := get(t, dep, "spec.template.spec.volumes").([]any)
	found := false
	for _, v := range vols {
		if get(t, v.(map[string]any), "secret.secretName") == "my-tls" {
			found = true
		}
	}
	if !found {
		t.Errorf("volumes = %v", vols)
	}
}

func TestManagerOIDC(t *testing.T) {
	docs := render(t, managerChart, dbURL, "oidc.issuerUrl=https://idp.example.com", "oidc.clientId=k12r",
		"oidc.clientSecretExistingSecret=idp")
	dep := find(docs, kindDeployment, "")
	a := args(t, dep)
	if !hasArg(a, "--oidc-issuer-url=https://idp.example.com") || !hasArg(a, "--oidc-client-id=k12r") {
		t.Errorf("args = %v", a)
	}
	name, key := secretRef(t, dep, "K12R_OIDC_CLIENT_SECRET")
	if name != "idp" || key != "client-secret" {
		t.Errorf("ref = %s/%s", name, key)
	}

	docs = render(t, managerChart, dbURL)
	dep = find(docs, kindDeployment, "")
	if hasPrefix(args(t, dep), "--oidc-") || envVar(t, dep, "K12R_OIDC_CLIENT_SECRET") != nil {
		t.Error("OIDC settings rendered without an issuer")
	}
}

func TestManagerRBAC(t *testing.T) {
	docs := render(t, managerChart, dbURL)
	cr := find(docs, kindClusterRol, "")
	if cr == nil {
		t.Fatal("no ClusterRole")
	}
	want := rulesFromFile(t, "../../config/rbac/role.yaml")
	if got := rulesOf(t, cr); !reflect.DeepEqual(got, want) {
		t.Errorf("ClusterRole rules differ:\n got %v\nwant %v", got, want)
	}
	if find(docs, "Role", "") != nil {
		t.Error("leader election Role rendered by default")
	}
	if find(docs, kindClusterRol, "rel-k12r-metrics-auth") != nil {
		t.Error("metrics auth role rendered by default")
	}
	if !hasArg(args(t, find(docs, kindDeployment, "")), "--metrics-bind-address=0") {
		t.Error("metrics should be disabled by default")
	}

	docs = render(t, managerChart, dbURL, "config.leaderElect=true", "metrics.address=:8443", "metrics.secure=true")
	role := find(docs, "Role", "")
	if role == nil {
		t.Fatal("no leader election Role")
	}
	if got, want := rulesOf(t, role), rulesFromFile(t, "../../config/rbac/leader_election_role.yaml"); !reflect.DeepEqual(got, want) {
		t.Errorf("leader election rules differ:\n got %v\nwant %v", got, want)
	}
	if find(docs, "RoleBinding", "") == nil {
		t.Error("no leader election RoleBinding")
	}
	var metrics map[string]any
	for _, d := range docs {
		if d["kind"] == kindClusterRol && strings.HasSuffix(get(t, d, "metadata.name").(string), "metrics-auth") {
			metrics = d
		}
	}
	if metrics == nil {
		t.Fatal("no metrics auth ClusterRole")
	}
	if got, want := rulesOf(t, metrics), rulesFromFile(t, "../../config/rbac/metrics_auth_role.yaml"); !reflect.DeepEqual(got, want) {
		t.Errorf("metrics auth rules differ:\n got %v\nwant %v", got, want)
	}
	a := args(t, find(docs, kindDeployment, ""))
	if !hasArg(a, "--metrics-bind-address=:8443") || !hasArg(a, "--metrics-secure=true") {
		t.Errorf("args = %v", a)
	}
}

func TestManagerCRDsMatchTheGeneratedOnes(t *testing.T) {
	files, err := filepath.Glob("../../config/crd/bases/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no generated CRDs: %v", err)
	}
	for _, f := range files {
		want, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(managerChart, "crds", filepath.Base(f)))
		if err != nil {
			t.Errorf("%s: %v (run make helm-sync)", filepath.Base(f), err)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s drifted (run make helm-sync)", filepath.Base(f))
		}
	}
}

const (
	agentChart = "k12r-agent"
	agentName  = "rel-k12r-agent"
)

var agentSets = []string{"cluster=dev", "managerAddress=k12r.example.com:7443", "token=tkn", "caCert=PEM"}

func TestAgentDefaults(t *testing.T) {
	docs := render(t, agentChart, agentSets...)
	sec := find(docs, kindSecret, agentName)
	if sec == nil {
		t.Fatal("agent Secret not rendered")
	}
	for k, v := range map[string]string{
		"cluster": "dev", "manager-address": "k12r.example.com:7443", "token": "tkn", "ca.crt": "PEM",
	} {
		sd := get(t, sec, "stringData").(map[string]any)
		if got, _ := sd[k].(string); strings.TrimSpace(got) != v {
			t.Errorf("stringData.%s = %v, want %s", k, got, v)
		}
	}
	dep := find(docs, kindDeployment, agentName)
	if dep == nil {
		t.Fatal("no Deployment rendered")
	}
	for env, key := range map[string]string{
		"K12R_CLUSTER": "cluster", "K12R_MANAGER_ADDRESS": "manager-address", "K12R_AGENT_TOKEN": "token",
	} {
		n, k := secretRef(t, dep, env)
		if n != agentName || k != key {
			t.Errorf("%s -> %s/%s", env, n, k)
		}
	}
	if !reflect.DeepEqual(get(t, dep, "spec.template.spec.containers.0.command"), []any{"/k12r-agent"}) {
		t.Errorf("command = %v", get(t, dep, "spec.template.spec.containers.0.command"))
	}
	if len(args(t, dep)) != 0 {
		t.Errorf("args = %v, want none", args(t, dep))
	}
	if get(t, dep, "spec.template.spec.volumes.0.secret.secretName") != agentName {
		t.Errorf("volumes = %v", get(t, dep, "spec.template.spec.volumes"))
	}
	if get(t, dep, "spec.template.spec.containers.0.volumeMounts.0.mountPath") != "/etc/k12r" {
		t.Errorf("mounts = %v", get(t, dep, "spec.template.spec.containers.0.volumeMounts"))
	}
	if get(t, dep, "spec.template.spec.volumes.0.secret.items.0.path") != "ca.crt" {
		t.Error("ca.crt is not projected as ca.crt")
	}
	if get(t, dep, "spec.template.spec.securityContext.runAsNonRoot") != true {
		t.Error("pod is not runAsNonRoot")
	}
	if get(t, dep, "spec.template.spec.containers.0.securityContext.readOnlyRootFilesystem") != true {
		t.Error("root filesystem is writable")
	}
	if get(t, dep, "spec.template.spec.serviceAccountName") != agentName || find(docs, "ServiceAccount", agentName) == nil {
		t.Error("ServiceAccount missing or not used")
	}
	cr := find(docs, kindClusterRol, agentName)
	if cr == nil {
		t.Fatal("no ClusterRole")
	}
	if want := rulesFromFile(t, "../../config/agent/rbac.yaml"); !reflect.DeepEqual(rulesOf(t, cr), want) {
		t.Errorf("rules = %v, want %v", rulesOf(t, cr), want)
	}
	crb := find(docs, "ClusterRoleBinding", agentName)
	if crb == nil {
		t.Fatal("no ClusterRoleBinding")
	}
	if get(t, crb, "roleRef.name") != agentName || get(t, crb, "subjects.0.name") != agentName ||
		get(t, crb, "subjects.0.namespace") != "k12r-system" {
		t.Errorf("binding = %v", crb)
	}
}

func TestAgentExistingSecret(t *testing.T) {
	docs := render(t, agentChart, "existingSecret=mine")
	if find(docs, kindSecret, "") != nil {
		t.Error("no Secret should be rendered")
	}
	dep := find(docs, kindDeployment, "")
	if n, _ := secretRef(t, dep, "K12R_CLUSTER"); n != "mine" {
		t.Errorf("env secret = %s", n)
	}
	if get(t, dep, "spec.template.spec.volumes.0.secret.secretName") != "mine" {
		t.Error("CA volume does not use the existing Secret")
	}
}

func TestAgentRequiresItsSettings(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	cases := []struct {
		want string
		sets []string
	}{
		{"cluster", nil},
		{"managerAddress", []string{"cluster=dev"}},
		{"token", []string{"cluster=dev", "managerAddress=h:7443", "caCert=PEM"}},
		{"caCert", []string{"cluster=dev", "managerAddress=h:7443", "token=t"}},
	}
	for _, c := range cases {
		args := []string{"template", "rel", "./" + agentChart, "-n", "k12r-system"}
		for _, s := range c.sets {
			args = append(args, "--set", s)
		}
		out, err := exec.Command("helm", args...).CombinedOutput()
		if err == nil || !strings.Contains(string(out), c.want) {
			t.Errorf("%s: err=%v out=%s", c.want, err, out)
		}
	}
}

func TestAgentServerName(t *testing.T) {
	docs := render(t, agentChart, append([]string{"serverName=k12r.internal"}, agentSets...)...)
	if a := args(t, find(docs, kindDeployment, "")); !hasArg(a, "--server-name=k12r.internal") {
		t.Errorf("args = %v", a)
	}
}

func TestManagerNoIngressByDefault(t *testing.T) {
	docs := render(t, managerChart, dbURL)
	if find(docs, "Ingress", "") != nil {
		t.Error("an Ingress is rendered by default")
	}
	svc := find(docs, "Service", "rel-k12r-manager")
	if svc == nil {
		svc = find(docs, "Service", "")
	}
	if got := get(t, svc, "spec.type"); got != "ClusterIP" {
		t.Errorf("service type = %v", got)
	}
}

func TestManagerLoadBalancer(t *testing.T) {
	docs := render(t, managerChart, dbURL,
		"service.type=LoadBalancer", "service.loadBalancerClass=example.com/lb",
		"service.loadBalancerSourceRanges={10.0.0.0/8}", "service.externalTrafficPolicy=Local")
	svc := find(docs, "Service", "")
	if get(t, svc, "spec.type") != "LoadBalancer" || get(t, svc, "spec.loadBalancerClass") != "example.com/lb" ||
		get(t, svc, "spec.externalTrafficPolicy") != "Local" || get(t, svc, "spec.loadBalancerSourceRanges.0") != "10.0.0.0/8" {
		t.Errorf("service spec = %v", svc["spec"])
	}
}

func TestManagerIngress(t *testing.T) {
	docs := render(t, managerChart, dbURL,
		"ingress.enabled=true", "ingress.className=nginx", "ingress.tls.secretName=k12r-tls",
		`ingress.annotations.nginx\.ingress\.kubernetes\.io/backend-protocol=HTTPS`)
	ing := find(docs, "Ingress", "")
	if ing == nil {
		t.Fatal("no Ingress rendered")
	}
	if get(t, ing, "spec.ingressClassName") != "nginx" ||
		get(t, ing, "spec.rules.0.host") != "k12r.example.com" ||
		get(t, ing, "spec.tls.0.hosts.0") != "k12r.example.com" ||
		get(t, ing, "spec.tls.0.secretName") != "k12r-tls" ||
		get(t, ing, "spec.rules.0.http.paths.0.backend.service.port.name") != "https" {
		t.Errorf("ingress = %v", ing)
	}
	if ann, _ := get(t, ing, "metadata.annotations").(map[string]any); ann["nginx.ingress.kubernetes.io/backend-protocol"] != "HTTPS" {
		t.Errorf("annotations = %v", ann)
	}
	docs = render(t, managerChart, dbURL, "ingress.enabled=true", "ingress.host=console.example.org")
	if got := get(t, find(docs, "Ingress", ""), "spec.rules.0.host"); got != "console.example.org" {
		t.Errorf("host = %v", got)
	}
	if get(t, find(docs, "Ingress", ""), "spec.tls") != nil {
		t.Error("a tls block is rendered without a secret")
	}
}

func TestManagerBackupOffByDefault(t *testing.T) {
	docs := render(t, managerChart, dbURL)
	dep := find(docs, kindDeployment, "")
	if hasPrefix(args(t, dep), "--backup") {
		t.Fatalf("backup flags rendered by default: %v", args(t, dep))
	}
	for _, e := range get(t, dep, "spec.template.spec.containers.0.env").([]any) {
		if strings.HasPrefix(e.(map[string]any)["name"].(string), "K12R_BACKUP") {
			t.Fatalf("backup env rendered by default: %v", e)
		}
	}
}

func TestManagerBackupEnabled(t *testing.T) {
	docs := render(t, managerChart, dbURL, "backup.enabled=true", "backup.s3.bucket=bk", "backup.s3.existingSecret=s3creds",
		"backup.s3.endpoint=https://minio:9000", "backup.s3.usePathStyle=true", "backup.retention=14", "backup.schedule=30 2 * * *")
	dep := find(docs, kindDeployment, "")
	list := args(t, dep)
	for _, want := range []string{"--backup-enabled=true", "--backup-retention=14", "--backup-schedule=30 2 * * *",
		"--backup-s3-bucket=bk", "--backup-s3-endpoint=https://minio:9000", "--backup-s3-path-style=true", "--backup-s3-prefix=k12r"} {
		if !hasArg(list, want) {
			t.Errorf("missing %s in %v", want, list)
		}
	}
	for env, key := range map[string]string{"K12R_BACKUP_ACCESS_KEY_ID": "access-key-id",
		"K12R_BACKUP_SECRET_ACCESS_KEY": "secret-access-key", "K12R_BACKUP_PASSPHRASE": "passphrase"} {
		if name, k := secretRef(t, dep, env); name != "s3creds" || k != key {
			t.Errorf("%s reads %s/%s", env, name, k)
		}
	}
	// Credentials never appear as plain values.
	for _, e := range get(t, dep, "spec.template.spec.containers.0.env").([]any) {
		m := e.(map[string]any)
		if strings.HasPrefix(m["name"].(string), "K12R_BACKUP") && m["value"] != nil {
			t.Errorf("%s is a plain value", m["name"])
		}
	}
}

func TestManagerBackupRequiresItsSettings(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	for _, sets := range [][]string{
		{"backup.enabled=true", "backup.s3.existingSecret=s"},
		{"backup.enabled=true", "backup.s3.bucket=b"},
	} {
		args := []string{"template", "rel", "./" + managerChart, "-n", "k12r-system", "--set", dbURL}
		for _, s := range sets {
			args = append(args, "--set", s)
		}
		if out, err := exec.Command("helm", args...).CombinedOutput(); err == nil || !strings.Contains(string(out), "backup.s3") {
			t.Errorf("%v: expected a backup.s3 error, got %v\n%s", sets, err, out)
		}
	}
}

func TestManagerNoTCPPassthroughByDefault(t *testing.T) {
	if find(render(t, managerChart, dbURL), "IngressRouteTCP", "") != nil {
		t.Error("an IngressRouteTCP is rendered by default")
	}
}

func TestManagerTCPPassthrough(t *testing.T) {
	docs := render(t, managerChart, dbURL, "tcpPassthrough.enabled=true",
		"tcpPassthrough.apiHost=api.example.com", "tcpPassthrough.tunnelHost=tunnel.example.com",
		"serverHostnames={localhost}", "tunnelHostnames={localhost}")
	api := find(docs, "IngressRouteTCP", "rel-k12r-api")
	tun := find(docs, "IngressRouteTCP", "rel-k12r-tunnel")
	if api == nil || tun == nil {
		t.Fatalf("expected an api and a tunnel IngressRouteTCP, got %v / %v", api, tun)
	}
	if get(t, api, "apiVersion") != "traefik.io/v1alpha1" ||
		get(t, api, "spec.routes.0.match") != "HostSNI(`api.example.com`)" ||
		get(t, api, "spec.routes.0.services.0.port") != "https" ||
		get(t, api, "spec.tls.passthrough") != true || get(t, api, "spec.entryPoints.0") != "websecure" {
		t.Errorf("api route = %v", api["spec"])
	}
	if get(t, tun, "spec.routes.0.match") != "HostSNI(`tunnel.example.com`)" || get(t, tun, "spec.routes.0.services.0.port") != "tunnel" {
		t.Errorf("tunnel route = %v", tun["spec"])
	}
	args := strings.Join(args(t, find(docs, kindDeployment, "")), " ")
	for _, want := range []string{"--server-hostnames=localhost,api.example.com", "--tunnel-hostnames=localhost,tunnel.example.com",
		"--tunnel-external-address=tunnel.example.com:443"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
}

func TestManagerTCPPassthroughNeedsAHost(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	out, err := exec.Command("helm", "template", "rel", "./"+managerChart, "--set", dbURL, "--set", "tcpPassthrough.enabled=true").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "tcpPassthrough.apiHost") {
		t.Errorf("enabling the passthrough without a host must fail: %v\n%s", err, out)
	}
}

func TestManagerGatewayAPIPassthrough(t *testing.T) {
	docs := render(t, managerChart, dbURL, "tcpPassthrough.enabled=true", "tcpPassthrough.provider=gatewayApi",
		"tcpPassthrough.apiHost=api.example.com", "tcpPassthrough.tunnelHost=tunnel.example.com",
		"tcpPassthrough.gatewayApi.parentRefs[0].name=public", "tcpPassthrough.gatewayApi.parentRefs[0].sectionName=tls")
	if find(docs, "IngressRouteTCP", "") != nil {
		t.Error("the Traefik routes must not render with provider gatewayApi")
	}
	api := find(docs, "TLSRoute", "rel-k12r-api")
	tun := find(docs, "TLSRoute", "rel-k12r-tunnel")
	if api == nil || tun == nil {
		t.Fatalf("expected two TLSRoutes, got %v / %v", api, tun)
	}
	if get(t, api, "apiVersion") != "gateway.networking.k8s.io/v1alpha2" ||
		get(t, api, "spec.parentRefs.0.name") != "public" || get(t, api, "spec.parentRefs.0.sectionName") != "tls" ||
		get(t, api, "spec.hostnames.0") != "api.example.com" ||
		get(t, api, "spec.rules.0.backendRefs.0.name") != "rel-k12r" ||
		fmt.Sprint(get(t, api, "spec.rules.0.backendRefs.0.port")) != "8443" {
		t.Errorf("api route = %v", api["spec"])
	}
	if fmt.Sprint(get(t, tun, "spec.rules.0.backendRefs.0.port")) != "7443" || get(t, tun, "spec.hostnames.0") != "tunnel.example.com" {
		t.Errorf("tunnel route = %v", tun["spec"])
	}
	a := strings.Join(args(t, find(docs, kindDeployment, "")), " ")
	if !strings.Contains(a, "--server-hostnames=localhost,127.0.0.1,api.example.com") {
		t.Errorf("args %q lack the API host", a)
	}
}

func TestManagerPassthroughValidation(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	cases := map[string][]string{
		"parentRefs is required":  {"tcpPassthrough.provider=gatewayApi", "tcpPassthrough.apiHost=a.example.com"},
		"must be traefik or gate": {"tcpPassthrough.provider=nginx", "tcpPassthrough.apiHost=a.example.com"},
	}
	for want, sets := range cases {
		args := []string{"template", "rel", "./" + managerChart, "--set", dbURL, "--set", "tcpPassthrough.enabled=true"}
		for _, s := range sets {
			args = append(args, "--set", s)
		}
		out, err := exec.Command("helm", args...).CombinedOutput()
		if err == nil || !strings.Contains(string(out), want) {
			t.Errorf("%v: want an error containing %q, got %v\n%s", sets, want, err, out)
		}
	}
}

func TestManagerNoCertificateByDefault(t *testing.T) {
	docs := render(t, managerChart, dbURL)
	if find(docs, "Certificate", "") != nil {
		t.Error("no cert-manager Certificate by default")
	}
}

func TestManagerCertManagerCertificate(t *testing.T) {
	docs := render(t, managerChart, dbURL, "tls.certManager.enabled=true", "tls.certManager.issuerRef.name=letsencrypt-prod",
		"tcpPassthrough.enabled=true", "tcpPassthrough.apiHost=api.example.com", "tcpPassthrough.tunnelHost=tunnel.example.com")
	cert := find(docs, "Certificate", "rel-k12r")
	if cert == nil {
		t.Fatal("expected a Certificate")
	}
	if get(t, cert, "spec.secretName") != "rel-k12r-api-tls" || get(t, cert, "spec.dnsNames.0") != "api.example.com" ||
		get(t, cert, "spec.issuerRef.name") != "letsencrypt-prod" || get(t, cert, "spec.issuerRef.kind") != "ClusterIssuer" {
		t.Errorf("unexpected Certificate: %v", cert["spec"])
	}
	dep := find(docs, "Deployment", "rel-k12r")
	if !hasArg(args(t, dep), "--tls-cert-file=/etc/k12r/tls/tls.crt") {
		t.Error("the manager must serve the cert-manager Secret")
	}
	if get(t, dep, "spec.template.spec.volumes.1.secret.secretName") != "rel-k12r-api-tls" {
		t.Errorf("the TLS volume must mount the Certificate's Secret: %v", get(t, dep, "spec.template.spec.volumes"))
	}
}

func TestManagerCertManagerExplicitNames(t *testing.T) {
	docs := render(t, managerChart, dbURL, "tls.certManager.enabled=true", "tls.certManager.issuerRef.name=ca",
		"tls.certManager.issuerRef.kind=Issuer", "tls.certManager.secretName=my-tls",
		"tls.certManager.dnsNames[0]=k12r.example.com", "tls.certManager.dnsNames[1]=k12r-api.example.com")
	cert := find(docs, "Certificate", "rel-k12r")
	if cert == nil || get(t, cert, "spec.secretName") != "my-tls" || get(t, cert, "spec.dnsNames.1") != "k12r-api.example.com" ||
		get(t, cert, "spec.issuerRef.kind") != "Issuer" {
		t.Fatalf("unexpected Certificate: %v", cert)
	}
}

func TestManagerCertManagerValidation(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	cases := map[string]struct {
		sets []string
		want string
	}{
		"no issuer":   {[]string{"tls.certManager.enabled=true", "tls.certManager.dnsNames[0]=a.example.com"}, "issuerRef.name"},
		"no host":     {[]string{"tls.certManager.enabled=true", "tls.certManager.issuerRef.name=x"}, "dnsNames"},
		"two secrets": {[]string{"tls.certManager.enabled=true", "tls.certManager.issuerRef.name=x", "tls.certManager.dnsNames[0]=a.example.com", "tls.existingSecret=mine"}, "choose one"},
	}
	for name, c := range cases {
		cmd := []string{"template", "rel", "./" + managerChart, "--set", dbURL}
		for _, s := range c.sets {
			cmd = append(cmd, "--set", s)
		}
		out, err := exec.Command("helm", cmd...).CombinedOutput()
		if err == nil || !strings.Contains(string(out), c.want) {
			t.Errorf("%s: want a failure mentioning %q, got %v\n%s", name, c.want, err, out)
		}
	}
}
