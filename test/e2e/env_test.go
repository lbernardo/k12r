//go:build e2e

// Package e2e runs k12r end to end in two throwaway kind clusters.
package e2e

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	hubName     = "k12r-e2e-hub"
	edgeName    = "k12r-e2e-edge"
	imageRef    = "k12r:e2e"
	busyboxRef  = "busybox:1.37"
	namespace   = "k12r-system"
	httpsPort   = "30443"
	tunnelPort  = "30743"
	managerSvc  = "k12r.k12r-system.svc" // Service DNS name rendered by the chart for release "k12r"
	clusterKind = "clusters.k12r.io"
)

type cluster struct {
	name       string // kind cluster name
	kubeconfig string // file in a temp dir
}

type env struct {
	t       *testing.T
	hub     cluster
	edge    cluster
	baseURL string // https://localhost:30443, how the host reaches the manager
	caFile  string // the k12r CA PEM
	home    string // temp HOME for k12r/kubectl state
	root    string // repository root
}

// run executes a command and returns its combined output.
func run(dir string, extraEnv []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), extraEnv...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func mustRun(t *testing.T, dir string, extraEnv []string, name string, args ...string) string {
	t.Helper()
	out, err := run(dir, extraEnv, name, args...)
	if err != nil {
		t.Fatalf("%s %s failed: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return out
}

func (e *env) kubectl(c cluster, args ...string) (string, error) {
	args = append([]string{"--kubeconfig", c.kubeconfig}, args...)
	return run(e.root, []string{"KUBECONFIG=" + c.kubeconfig, "HOME=" + e.home}, "kubectl", args...)
}

func (e *env) mustKubectl(c cluster, args ...string) string {
	e.t.Helper()
	out, err := e.kubectl(c, args...)
	if err != nil {
		e.t.Fatalf("kubectl %s (%s) failed: %v\n%s", strings.Join(args, " "), c.name, err, out)
	}
	return out
}

// waitFor polls f every 2s until it reports true, failing with the last message on timeout.
func waitFor(t *testing.T, what string, timeout time.Duration, f func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	last := ""
	for {
		ok, msg := f()
		if ok {
			return
		}
		last = msg
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s: %s", timeout, what, last)
		}
		time.Sleep(2 * time.Second)
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

func deleteClusters(root string) {
	for _, n := range []string{hubName, edgeName} {
		// A missing cluster is fine.
		_, _ = run(root, nil, "kind", "delete", "cluster", "--name", n)
	}
}

func setup(t *testing.T) *env {
	t.Helper()
	for _, tool := range []string{"docker", "kind", "helm", "kubectl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("e2e needs %s on the PATH", tool)
		}
	}
	root := repoRoot(t)
	tmp := t.TempDir()
	e := &env{
		t:       t,
		hub:     cluster{name: hubName, kubeconfig: filepath.Join(tmp, "hub.kubeconfig")},
		edge:    cluster{name: edgeName, kubeconfig: filepath.Join(tmp, "edge.kubeconfig")},
		baseURL: "https://localhost:" + httpsPort,
		caFile:  filepath.Join(tmp, "k12r-ca.crt"),
		home:    filepath.Join(tmp, "home"),
		root:    root,
	}
	if err := os.MkdirAll(e.home, 0o700); err != nil {
		t.Fatal(err)
	}

	deleteClusters(root)
	t.Cleanup(func() {
		if os.Getenv("K12R_E2E_KEEP") == "1" {
			t.Log("K12R_E2E_KEEP=1: leaving the kind clusters in place")
			return
		}
		deleteClusters(root)
	})

	mustRun(t, root, nil, "docker", "build", "--provenance=false", "--sbom=false", "-t", imageRef, ".")
	mustRun(t, root, nil, "docker", "pull", "--platform", "linux/"+runtime.GOARCH, busyboxRef)

	// Save the images to an archive: `kind load docker-image` fails with "content digest not found"
	// on Docker's containerd image store when the images are multi-platform indexes.
	archive := filepath.Join(tmp, "images.tar")
	mustRun(t, root, nil, "docker", "save", "--platform", "linux/"+runtime.GOARCH, "-o", archive, imageRef, busyboxRef)

	// Create both clusters concurrently.
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	create := func(c cluster, args ...string) {
		defer wg.Done()
		a := append([]string{"create", "cluster", "--name", c.name, "--kubeconfig", c.kubeconfig}, args...)
		if out, err := run(root, nil, "kind", a...); err != nil {
			errs <- fmt.Errorf("kind %s: %w\n%s", strings.Join(a, " "), err, out)
		}
	}
	wg.Add(2)
	go create(e.hub, "--config", filepath.Join(root, "test/e2e/testdata/kind-hub.yaml"))
	go create(e.edge)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("creating kind clusters: %v", err)
	}

	for _, c := range []cluster{e.hub, e.edge} {
		mustRun(t, root, nil, "kind", "load", "image-archive", archive, "--name", c.name)
	}

	hubIP := strings.TrimSpace(mustRun(t, root, nil, "docker", "inspect", hubName+"-control-plane",
		"--format", `{{(index .NetworkSettings.Networks "kind").IPAddress}}`))
	if hubIP == "" {
		t.Fatal("could not find the hub node IP on the kind docker network")
	}

	imgSets := []string{"--set", "image.repository=k12r", "--set", "image.tag=e2e", "--set", "image.pullPolicy=Never"}
	hubArgs := append([]string{
		"upgrade", "--install", "k12r", "./deploy/helm/k12r-manager",
		"-n", namespace, "--create-namespace", "--kubeconfig", e.hub.kubeconfig, "--wait", "--timeout", "5m",
		"--set", "postgresql.enabled=true",
		"--set", "externalUrl=" + e.baseURL,
		"--set", "service.type=NodePort",
		"--set", "service.httpsNodePort=" + httpsPort,
		"--set", "service.tunnelNodePort=" + tunnelPort,
		"--set", "tunnelExternalAddress=" + hubIP + ":" + tunnelPort,
		"--set", "config.requireMfaForAdmins=false",
		"--set-json", `serverHostnames=["localhost","127.0.0.1"]`,
		"--set-json", fmt.Sprintf(`tunnelHostnames=["%s","%s","localhost","127.0.0.1"]`, hubIP, managerSvc),
	}, imgSets...)
	mustRun(t, root, []string{"KUBECONFIG=" + e.hub.kubeconfig}, "helm", hubArgs...)

	// The first fetch of the CA cannot be verified yet.
	e.fetchCA()

	for _, c := range []cluster{e.hub, e.edge} {
		e.mustKubectl(c, "apply", "-f", filepath.Join(root, "test/e2e/testdata/workloads.yaml"))
		e.mustKubectl(c, "wait", "--for=condition=Ready", "pod/sleeper", "-n", "apps", "--timeout=3m")
	}

	for _, name := range []string{"hub", "edge"} {
		manifest := fmt.Sprintf("apiVersion: k12r.io/v1alpha1\nkind: Cluster\nmetadata:\n  name: %s\nspec:\n  displayName: %s\n", name, name)
		cmd := exec.Command("kubectl", "--kubeconfig", e.hub.kubeconfig, "apply", "-f", "-")
		cmd.Stdin = strings.NewReader(manifest)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("creating Cluster %s: %v\n%s", name, err, out)
		}
	}

	targets := []struct {
		name string
		c    cluster
		addr string
	}{
		{"hub", e.hub, managerSvc + ":7443"},
		{"edge", e.edge, hubIP + ":" + tunnelPort},
	}
	for _, tg := range targets {
		token := e.agentToken(tg.name)
		args := append([]string{
			"upgrade", "--install", "k12r-agent", "./deploy/helm/k12r-agent",
			"-n", namespace, "--create-namespace", "--kubeconfig", tg.c.kubeconfig, "--wait", "--timeout", "5m",
			"--set", "cluster=" + tg.name,
			"--set", "managerAddress=" + tg.addr,
			"--set", "token=" + token,
			"--set-file", "caCert=" + e.caFile,
		}, imgSets...)
		mustRun(t, root, []string{"KUBECONFIG=" + tg.c.kubeconfig}, "helm", args...)
	}

	for _, name := range []string{"hub", "edge"} {
		waitFor(t, "Cluster "+name+" to be Connected", 3*time.Minute, func() (bool, string) {
			out, err := e.kubectl(e.hub, "get", clusterKind, name, "-o", "jsonpath={.status.phase}")
			if err != nil {
				return false, out
			}
			return strings.TrimSpace(out) == "Connected", "phase=" + strings.TrimSpace(out)
		})
	}
	return e
}

// fetchCA downloads the k12r CA once without verification, then saves it.
func (e *env) fetchCA() {
	e.t.Helper()
	client := &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, //nolint:gosec // bootstrap fetch of the CA itself
	}
	var pem []byte
	waitFor(e.t, "GET /ca.crt", time.Minute, func() (bool, string) {
		resp, err := client.Get(e.baseURL + "/ca.crt")
		if err != nil {
			return false, err.Error()
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || !bytes.Contains(b, []byte("BEGIN CERTIFICATE")) {
			return false, fmt.Sprintf("status %d", resp.StatusCode)
		}
		pem = b
		return true, ""
	})
	if err := os.WriteFile(e.caFile, pem, 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// agentToken reads the bootstrap token the controller generates for a Cluster.
func (e *env) agentToken(name string) string {
	e.t.Helper()
	var token string
	waitFor(e.t, "agent token Secret for "+name, time.Minute, func() (bool, string) {
		out, err := e.kubectl(e.hub, "get", "secret", name+"-agent-token", "-n", namespace, "-o", "jsonpath={.data.token}")
		if err != nil || strings.TrimSpace(out) == "" {
			return false, "not ready"
		}
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(out))
		if err != nil {
			return false, "bad base64"
		}
		token = string(b)
		return true, ""
	})
	return token
}

func TestSetupOnly(t *testing.T) {
	e := setup(t)

	for _, c := range []cluster{e.hub, e.edge} {
		e.mustKubectl(c, "get", "nodes")
	}
	e.mustKubectl(e.hub, "wait", "--for=condition=Available", "deployment/k12r", "-n", namespace, "--timeout=2m")

	// CA over verified TLS.
	pem, err := os.ReadFile(e.caFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(pem, []byte("BEGIN CERTIFICATE")) {
		t.Fatal("saved CA is not a PEM certificate")
	}
	var phases []string
	for _, n := range []string{"hub", "edge"} {
		out := e.mustKubectl(e.hub, "get", clusterKind, n, "-o", "json")
		var obj struct {
			Status struct {
				Phase string `json:"phase"`
			} `json:"status"`
		}
		if err := json.Unmarshal([]byte(out), &obj); err != nil {
			t.Fatal(err)
		}
		phases = append(phases, n+"="+obj.Status.Phase)
		if obj.Status.Phase != "Connected" {
			t.Errorf("cluster %s phase = %q", n, obj.Status.Phase)
		}
	}
	t.Logf("clusters: %s", strings.Join(phases, " "))
}
