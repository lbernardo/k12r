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

	"github.com/k12r/k12r/internal/pki"
	"github.com/k12r/k12r/internal/tunnel"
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
