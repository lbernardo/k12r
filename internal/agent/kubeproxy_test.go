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
		defer func() { _ = resp.Body.Close() }()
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
		defer func() { _ = conn.Close() }()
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
	defer func() { _ = conn.Close() }()
	_, _ = fmt.Fprint(conn, "GET /kube/api/v1/namespaces/a/pods/p/exec?command=sh HTTP/1.1\r\nHost: agent\r\nConnection: Upgrade\r\nUpgrade: k12r-echo\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade response: %v %v", resp, err)
	}
	_, _ = fmt.Fprint(conn, "ping\n")
	if line, err := br.ReadString('\n'); err != nil || line != "ping\n" {
		t.Fatalf("echo = %q, %v", line, err)
	}
}
