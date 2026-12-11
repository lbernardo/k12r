package notify

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestForbiddenAddresses(t *testing.T) {
	cases := []struct {
		ip           string
		allowPrivate bool
		blocked      bool
	}{
		{"169.254.169.254", true, true}, // cloud metadata, even when private is allowed
		{"169.254.10.1", true, true},
		{"fe80::1", true, true},
		{"fd00:ec2::254", true, true},
		{"100.100.100.200", true, true},
		{"127.0.0.1", true, true},
		{"::1", true, true},
		{"::ffff:169.254.169.254", true, true}, // IPv4-mapped
		{"0.0.0.0", true, true},
		{"224.0.0.1", true, true},
		{"10.1.2.3", false, true},
		{"172.16.0.9", false, true},
		{"192.168.1.1", false, true},
		{"100.64.0.1", false, true},
		{"fc00::1", false, true},
		{"10.1.2.3", true, false}, // clearly intended
		{"192.168.1.1", true, false},
		{"8.8.8.8", false, false},
		{"2606:4700:4700::1111", false, false},
	}
	for _, c := range cases {
		if got := forbidden(net.ParseIP(c.ip), c.allowPrivate) != ""; got != c.blocked {
			t.Errorf("%s allowPrivate=%v: blocked=%v, want %v", c.ip, c.allowPrivate, got, c.blocked)
		}
	}
}

func TestCheckURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://hooks.slack.com/services/x": true,
		"http://example.com/hook":            true,
		"ftp://example.com":                  false,
		"https://user:pw@example.com":        false,
		"https://localhost/x":                false,
		"https://foo.localhost/x":            false,
		"https://169.254.169.254/latest":     false,
		"https://[fd00:ec2::254]/":           false,
		"https://metadata.google.internal/x": false,
		"https://127.0.0.1:8080":             false,
		"not a url":                          false,
		"":                                   false,
	} {
		if err := checkURL("url", raw, false, false); (err == nil) != ok {
			t.Errorf("%q: err=%v, want ok=%v", raw, err, ok)
		}
	}
	if checkURL("url", "http://example.com", true, false) == nil {
		t.Error("chat channels require https")
	}
}

func TestDialerBlocksAtConnectTime(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	// Without AllowLoopback the guard stops a literal loopback target, as it
	// would a hostname that resolves to one.
	f := newFixture(t, func(o *Options) { o.AllowLoopback = false })
	err := f.n.post(context.Background(), Channel{}, srv.URL, []byte("{}"), nil)
	if err == nil || !errors.Is(err, errBlocked) && !isPermanent(err) {
		t.Fatalf("err = %v, want a permanent block", err)
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("redirect target was reached") }))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, http.StatusFound) }))
	defer srv.Close()
	f := newFixture(t)
	if err := f.n.post(context.Background(), Channel{}, srv.URL, []byte("{}"), nil); err == nil {
		t.Fatal("a redirect must count as a failure")
	}
}
