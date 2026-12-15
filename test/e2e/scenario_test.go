//go:build e2e

package e2e

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
)

const (
	alicePassword = "Zebra-Quartz-Lantern-4821"
	bobPassword   = "Maple-Orbit-Harbor-7305"
)

func TestEndToEnd(t *testing.T) {
	e := setup(t)
	bin := e.buildCLI(t.TempDir())
	workloads := filepath.Join(e.root, "test/e2e/testdata/workloads.yaml")

	admin := e.newClient()
	admin.signIn("admin", e.initialAdminPassword())

	// effective lists the clusters on which the user has a RolePermission (optionally from a source prefix).
	effective := func(user, rolePermission string) map[string]string {
		var u v1alpha1.User
		if st := admin.call("GET", "/api/v1/users/"+user, nil, &u); st != http.StatusOK {
			return nil
		}
		got := map[string]string{}
		for _, p := range u.Status.EffectivePermissions {
			if p.RolePermission == rolePermission {
				got[p.Cluster] = p.Source
			}
		}
		return got
	}

	if !t.Run("platform objects", func(t *testing.T) {
		podRule := func(verbs []string, resources ...string) []rbacv1.PolicyRule {
			return []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: resources, Verbs: verbs}}
		}
		maxDur := metav1.Duration{Duration: 5 * time.Minute}
		for _, c := range []struct {
			path string
			obj  any
		}{
			{"/api/v1/users", v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "alice"}, Spec: v1alpha1.UserSpec{Email: "alice@e2e.test"}}},
			{"/api/v1/users", v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "bob"}, Spec: v1alpha1.UserSpec{Email: "bob@e2e.test"}}},
			{"/api/v1/rolepermissions", v1alpha1.RolePermission{
				ObjectMeta: metav1.ObjectMeta{Name: "devs-view"},
				Spec: v1alpha1.RolePermissionSpec{
					Clusters:   v1alpha1.ClusterSelection{Names: []string{"hub", "edge"}},
					Namespaces: []string{"apps"},
					Rules:      podRule([]string{"get", "list"}, "pods"),
				},
			}},
			{"/api/v1/rolepermissions", v1alpha1.RolePermission{
				ObjectMeta: metav1.ObjectMeta{Name: "pod-delete"},
				Spec: v1alpha1.RolePermissionSpec{
					Clusters:           v1alpha1.ClusterSelection{Names: []string{"hub"}},
					Namespaces:         []string{"apps"},
					Rules:              podRule([]string{"delete"}, "pods"),
					Requestable:        true,
					MaxRequestDuration: &maxDur,
					Approvers:          v1alpha1.Approvers{Users: []string{"bob"}},
				},
			}},
			{"/api/v1/groups", v1alpha1.Group{
				ObjectMeta: metav1.ObjectMeta{Name: "devs"},
				Spec:       v1alpha1.GroupSpec{Members: []string{"alice"}, RolePermissions: []string{"devs-view"}},
			}},
		} {
			if st := admin.call("POST", c.path, c.obj, nil); st != http.StatusCreated {
				t.Fatalf("POST %s: status %d", c.path, st)
			}
		}
		for user, pw := range map[string]string{"alice": alicePassword, "bob": bobPassword} {
			if st := admin.call("PUT", "/api/v1/users/"+user+"/password", apitypes.PasswordChange{Password: pw}, nil); st != http.StatusNoContent {
				t.Fatalf("set password of %s: status %d", user, st)
			}
		}
		waitFor(t, "alice's effective permissions on both clusters", 2*time.Minute, func() (bool, string) {
			got := effective("alice", "devs-view")
			return got["hub"] != "" && got["edge"] != "", fmt.Sprintf("%v", got)
		})
	}) {
		return
	}

	var alice *cliUser
	if !t.Run("allowed and denied through the proxy", func(t *testing.T) {
		alice = e.login(bin, "alice", alicePassword)
		for _, cl := range []string{"hub", "edge"} {
			alice.use(cl)
			target := e.hub
			if cl == "edge" {
				target = e.edge
			}
			waitFor(t, "alice to list pods on "+cl, 2*time.Minute, func() (bool, string) {
				out, err := alice.kubectl(cl, "get", "pods", "-n", "apps")
				return err == nil && strings.Contains(out, "sleeper"), describe(out, err)
			})
			out, err := alice.kubectl(cl, "delete", "pod", "sleeper", "-n", "apps")
			if err == nil || !strings.Contains(out, "forbidden") {
				t.Fatalf("delete on %s should be forbidden: %s", cl, describe(out, err))
			}
			if got := e.mustKubectl(target, "get", "pod", "sleeper", "-n", "apps", "-o", "jsonpath={.metadata.name}"); got != "sleeper" {
				t.Fatalf("pod sleeper on %s is gone after a denied delete", cl)
			}
		}
	}) {
		return
	}

	var requestName string
	if !t.Run("just-in-time access", func(t *testing.T) {
		aliceWeb := e.newClient()
		aliceWeb.signIn("alice", alicePassword)
		bobWeb := e.newClient()
		bobWeb.signIn("bob", bobPassword)

		var req apitypes.AccessRequest
		create := apitypes.AccessRequestCreate{RolePermission: "pod-delete", Duration: "1m", Reason: "e2e: delete the sleeper"}
		if st := aliceWeb.call("POST", "/api/v1/accessrequests", create, &req); st != http.StatusCreated && st != http.StatusOK {
			t.Fatalf("create access request: status %d", st)
		}
		requestName = req.Name
		if requestName == "" {
			t.Fatal("the access request has no name")
		}
		// The controller validates the request before it can be approved.
		waitFor(t, "the access request to be reviewable", time.Minute, func() (bool, string) {
			var got apitypes.AccessRequest
			if st := bobWeb.call("GET", "/api/v1/accessrequests/"+requestName, nil, &got); st != http.StatusOK {
				return false, fmt.Sprintf("status %d", st)
			}
			return got.CanReview, "state=" + got.State
		})
		if st := bobWeb.call("POST", "/api/v1/accessrequests/"+requestName+"/approve", apitypes.AccessRequestDecision{Comment: "ok"}, nil); st != http.StatusOK && st != http.StatusNoContent {
			t.Fatalf("approve: status %d", st)
		}

		waitFor(t, "the approved delete to be authorized", 90*time.Second, func() (bool, string) {
			out, err := alice.kubectl("hub", "delete", "pod", "sleeper", "-n", "apps", "--wait=false")
			return err == nil, describe(out, err)
		})
		// The API call was authorized: the pod is deleted or terminating.
		out, err := e.kubectl(e.hub, "get", "pod", "sleeper", "-n", "apps", "-o", "jsonpath={.metadata.deletionTimestamp}")
		if err == nil && strings.TrimSpace(out) == "" {
			t.Fatal("pod sleeper is neither gone nor terminating after the authorized delete")
		}

		waitFor(t, "the access request to expire", 4*time.Minute, func() (bool, string) {
			var got apitypes.AccessRequest
			if st := aliceWeb.call("GET", "/api/v1/accessrequests/"+requestName, nil, &got); st != http.StatusOK {
				return false, fmt.Sprintf("status %d", st)
			}
			return got.State == "Expired", "state=" + got.State
		})

		// Put the pod back, then the revoked permission must deny the delete again.
		_, _ = e.kubectl(e.hub, "delete", "pod", "sleeper", "-n", "apps", "--ignore-not-found", "--force", "--grace-period=0")
		e.mustKubectl(e.hub, "apply", "-f", workloads)
		e.mustKubectl(e.hub, "wait", "--for=condition=Ready", "pod/sleeper", "-n", "apps", "--timeout=3m")
		waitFor(t, "the expired grant to leave alice's effective permissions", time.Minute, func() (bool, string) {
			got := effective("alice", "pod-delete")
			return len(got) == 0, fmt.Sprintf("%v", got)
		})
		out, err = alice.kubectl("hub", "delete", "pod", "sleeper", "-n", "apps", "--wait=false")
		if err == nil || !strings.Contains(out, "forbidden") {
			t.Fatalf("delete after expiry should be forbidden: %s", describe(out, err))
		}
	}) {
		return
	}

	// auditEvents polls the audit log for an event that matches.
	auditEvents := func(t *testing.T, what, query string, match func(apitypes.AuditEvent) bool) apitypes.AuditEvent {
		t.Helper()
		var found apitypes.AuditEvent
		waitFor(t, "audit: "+what, 20*time.Second, func() (bool, string) {
			var page apitypes.AuditPage
			if st := admin.call("GET", "/api/v1/audit?"+query+"&limit=200", nil, &page); st != http.StatusOK {
				return false, fmt.Sprintf("status %d", st)
			}
			for _, ev := range page.Items {
				if match == nil || match(ev) {
					found = ev
					return true, ""
				}
			}
			return false, fmt.Sprintf("%d events, none matching", len(page.Items))
		})
		return found
	}

	t.Run("audit", func(t *testing.T) {
		auditEvents(t, "list allowed on hub", "user=alice&type=kube.request&verb=list&status=200&cluster=hub", nil)
		auditEvents(t, "delete denied on hub", "user=alice&type=kube.request&verb=delete&status=403&cluster=hub", nil)
		auditEvents(t, "accessrequest.create by alice", "user=alice&type=accessrequest.create", nil)
		auditEvents(t, "accessrequest.approve by bob", "user=bob&type=accessrequest.approve", nil)
	})

	t.Run("console route and terminal", func(t *testing.T) {
		aliceWeb := e.newClient()
		aliceWeb.signIn("alice", alicePassword)

		var pods struct {
			Items []struct {
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
			} `json:"items"`
		}
		waitFor(t, "the console to list pods", time.Minute, func() (bool, string) {
			aliceWeb.quiet = true
			st, raw := aliceWeb.callRaw("GET", "/api/v1/clusters/hub/kube/api/v1/namespaces/apps/pods", nil, nil)
			aliceWeb.quiet = false
			if st != http.StatusOK || json.Unmarshal(raw, &pods) != nil {
				return false, fmt.Sprintf("status %d %s", st, raw)
			}
			return true, ""
		})
		found := false
		for _, p := range pods.Items {
			found = found || p.Metadata.Name == "sleeper"
		}
		if !found {
			t.Fatalf("the console did not list pod sleeper: %+v", pods)
		}
		aliceWeb.quiet = true
		st, raw := aliceWeb.callRaw("GET", "/api/v1/clusters/hub/kube/api/v1/namespaces/apps/secrets", nil, nil)
		aliceWeb.quiet = false
		if st != http.StatusForbidden || !strings.Contains(string(raw), "the console does not show Secrets") {
			t.Fatalf("secrets through the console: status %d %s", st, raw)
		}

		// Temporarily give the devs group exec on the hub.
		exec := v1alpha1.RolePermission{
			ObjectMeta: metav1.ObjectMeta{Name: "pod-exec"},
			Spec: v1alpha1.RolePermissionSpec{
				Clusters:   v1alpha1.ClusterSelection{Names: []string{"hub"}},
				Namespaces: []string{"apps"},
				Rules: []rbacv1.PolicyRule{
					{APIGroups: []string{""}, Resources: []string{"pods/exec"}, Verbs: []string{"get", "create"}},
					{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}},
				},
			},
		}
		if st := admin.call("POST", "/api/v1/rolepermissions", exec, nil); st != http.StatusCreated {
			t.Fatalf("create pod-exec: status %d", st)
		}
		var devs v1alpha1.Group
		if st := admin.call("GET", "/api/v1/groups/devs", nil, &devs); st != http.StatusOK {
			t.Fatalf("get group devs: status %d", st)
		}
		devs.Spec.RolePermissions = append(devs.Spec.RolePermissions, "pod-exec")
		if st := admin.call("PUT", "/api/v1/groups/devs", devs, nil); st != http.StatusOK {
			t.Fatalf("update group devs: status %d", st)
		}
		waitFor(t, "alice's pod-exec permission", time.Minute, func() (bool, string) {
			got := effective("alice", "pod-exec")
			return got["hub"] != "", fmt.Sprintf("%v", got)
		})

		execPath := "/api/v1/clusters/hub/kube/api/v1/namespaces/apps/pods/sleeper/exec?command=echo&command=k12r-e2e&stdout=true&tty=true"
		waitFor(t, "the exec session to print and succeed", 90*time.Second, func() (bool, string) {
			return e.execOnce(aliceWeb, execPath)
		})

		// A page we did not serve must not open a terminal with alice's cookie.
		status, body := e.upgradeProbe(aliceWeb, execPath, "https://evil.example.com")
		if status != http.StatusForbidden || !strings.Contains(body, "bad_origin") {
			t.Fatalf("foreign origin: status %d %s", status, body)
		}

		auditEvents(t, "kube.session.start via console", "user=alice&type=kube.session.start", func(ev apitypes.AuditEvent) bool {
			return ev.Details["via"] == "console"
		})
	})
}

// upgradeProbe sends a WebSocket handshake with the given Origin and returns the answer's status and body.
func (e *env) upgradeProbe(a *apiClient, path, origin string) (int, string) {
	req, _ := http.NewRequest("GET", e.baseURL+path, nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	req.Header.Set("Sec-WebSocket-Protocol", "v4.channel.k8s.io")
	req.Header.Set("Origin", origin)
	req.Header.Set("Cookie", a.cookieHeader())
	resp, err := (&http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: a.pool, MinVersion: tls.VersionTLS12}}}).Do(req)
	if err != nil {
		return 0, err.Error()
	}
	return resp.StatusCode, readAll(resp)
}

func readAll(resp *http.Response) string {
	defer resp.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			return sb.String()
		}
	}
}

// execOnce opens the exec WebSocket like the console does and reports whether the command's
// output arrived on channel 1 followed by a Success status on channel 3.
func (e *env) execOnce(a *apiClient, path string) (bool, string) {
	u, _ := url.Parse(e.baseURL)
	cfg, err := websocket.NewConfig("wss://"+u.Host+path, e.baseURL)
	if err != nil {
		return false, err.Error()
	}
	cfg.Protocol = []string{"v4.channel.k8s.io"}
	cfg.TlsConfig = &tls.Config{RootCAs: a.pool, MinVersion: tls.VersionTLS12}
	cfg.Header = http.Header{"Cookie": []string{a.cookieHeader()}}
	ws, err := websocket.DialConfig(cfg)
	if err != nil {
		st, body := e.upgradeProbe(a, path, e.baseURL)
		return false, fmt.Sprintf("dial: %v (same handshake as plain HTTP: status %d %s)", err, st, body)
	}
	defer ws.Close()

	var stdout strings.Builder
	sawOutput := false
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		_ = ws.SetReadDeadline(deadline)
		var frame []byte
		if err := websocket.Message.Receive(ws, &frame); err != nil {
			return false, fmt.Sprintf("read: %v (stdout so far %q)", err, stdout.String())
		}
		if len(frame) == 0 {
			continue
		}
		switch frame[0] {
		case 1:
			stdout.Write(frame[1:])
			sawOutput = strings.Contains(stdout.String(), "k12r-e2e")
		case 3:
			var status struct {
				Status  string `json:"status"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(frame[1:], &status); err != nil {
				return false, "bad status frame: " + string(frame[1:])
			}
			if status.Status != "Success" {
				return false, fmt.Sprintf("exec status %s: %s", status.Status, status.Message)
			}
			if !sawOutput {
				return false, fmt.Sprintf("Success without the output; stdout %q", stdout.String())
			}
			return true, ""
		}
	}
	return false, "timed out reading the exec stream"
}
