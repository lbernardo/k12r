package notify

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net"
	"net/http/httptest"
	"net/mail"
	"strings"
	"sync"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

// fakeSMTP is just enough of a server to receive one message.
type fakeSMTP struct {
	ln       net.Listener
	tlsCfg   *tls.Config // set: offers STARTTLS (or serves TLS from the start when implicit)
	implicit bool

	mu    sync.Mutex
	auth  string
	from  string
	rcpts []string
	data  string
}

func startSMTP(t *testing.T, tlsCfg *tls.Config, implicit bool) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSMTP{ln: ln, tlsCfg: tlsCfg, implicit: implicit}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s
}

func (s *fakeSMTP) port() int { return s.ln.Addr().(*net.TCPAddr).Port }

func (s *fakeSMTP) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	if s.implicit {
		c = tls.Server(c, s.tlsCfg)
	}
	r, w := bufio.NewReader(c), c
	say := func(f string, a ...any) { _, _ = fmt.Fprintf(w, f+"\r\n", a...) }
	say("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		cmd := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(cmd, "EHLO"):
			say("250-fake")
			if s.tlsCfg != nil && !s.implicit {
				if _, isTLS := c.(*tls.Conn); !isTLS {
					say("250-STARTTLS")
				}
			}
			say("250 AUTH PLAIN")
		case cmd == "STARTTLS":
			say("220 go ahead")
			c = tls.Server(c, s.tlsCfg)
			r, w = bufio.NewReader(c), c
		case strings.HasPrefix(cmd, "AUTH PLAIN"):
			raw, _ := base64.StdEncoding.DecodeString(strings.Fields(line)[2])
			s.mu.Lock()
			s.auth = strings.ReplaceAll(string(raw), "\x00", "|")
			s.mu.Unlock()
			say("235 ok")
		case strings.HasPrefix(cmd, "MAIL FROM:"):
			s.mu.Lock()
			s.from = line[len("MAIL FROM:"):]
			s.mu.Unlock()
			say("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO:"):
			s.mu.Lock()
			s.rcpts = append(s.rcpts, line[len("RCPT TO:"):])
			s.mu.Unlock()
			say("250 ok")
		case cmd == "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil || l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			s.mu.Lock()
			s.data = b.String()
			s.mu.Unlock()
			say("250 queued")
		case cmd == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (s *fakeSMTP) received() (auth, from string, rcpts []string, data string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.auth, s.from, append([]string(nil), s.rcpts...), s.data
}

func decodeBody(t *testing.T, raw string) (mail.Header, string) {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	b := new(strings.Builder)
	buf := make([]byte, 4096)
	for {
		n, err := m.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	dec, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\r\n", "", "\n", "").Replace(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	return m.Header, string(dec)
}

// serverTLS returns a server config with a self-signed certificate for
// localhost and a pool that trusts it.
func serverTLS(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	srv.StartTLS()
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return &tls.Config{Certificates: srv.TLS.Certificates}, pool
}

func TestEmailPlainWithAuthGoesToApprovers(t *testing.T) {
	smtpSrv := startSMTP(t, nil, false)
	f := newFixture(t, func(o *Options) { o.Resolver = staticResolver{"bob@acme.com", "carol@acme.com"} })
	ch := f.add(t, Input{
		Name: "mail", Kind: KindEmail, Enabled: true, Events: allEvents(),
		Config:  Config{Host: "127.0.0.1", Port: smtpSrv.port(), TLS: TLSNone, Username: "k12r", From: "k12r@acme.com", To: []string{"audit@acme.com"}},
		Secrets: Secrets{Password: "pw"},
	})
	f.run(t)
	f.n.AccessRequest(EventCreated, request(""), "")
	eventually(t, func() bool { _, _, r, _ := smtpSrv.received(); return len(r) == 3 })

	auth, from, rcpts, data := smtpSrv.received()
	if auth != "|k12r|pw" || !strings.Contains(from, "k12r@acme.com") {
		t.Fatalf("auth=%q from=%q", auth, from)
	}
	if got := strings.Join(rcpts, ","); !strings.Contains(got, "bob@acme.com") || !strings.Contains(got, "carol@acme.com") || !strings.Contains(got, "audit@acme.com") {
		t.Fatalf("rcpts = %v", rcpts)
	}
	h, body := decodeBody(t, data)
	if !strings.Contains(h.Get("Subject"), "Access request: alice asks for prod-admin") {
		t.Fatalf("subject = %q", h.Get("Subject"))
	}
	if !strings.Contains(body, "https://k12r.example.com/access/alice-admin-x1") || !strings.Contains(body, "Reason: deploy <fix> & rollback") {
		t.Fatalf("body = %q", body)
	}
	c, _ := f.store.Get(context.Background(), ch.ID)
	if c.Status.LastOK == nil || !*c.Status.LastOK {
		t.Fatalf("status = %+v", c.Status)
	}
}

func TestEmailStartTLSAndImplicitTLS(t *testing.T) {
	cfg, pool := serverTLS(t)
	for _, implicit := range []bool{false, true} {
		smtpSrv := startSMTP(t, cfg, implicit)
		mode := TLSStartTLS
		if implicit {
			mode = TLSImplicit
		}
		f := newFixture(t, func(o *Options) { o.RootCAs = pool })
		f.add(t, Input{Name: "mail", Kind: KindEmail, Enabled: true, Events: allEvents(),
			Config:  Config{Host: "127.0.0.1", Port: smtpSrv.port(), TLS: mode, Username: "u", From: "k12r@acme.com", To: []string{"ops@acme.com"}},
			Secrets: Secrets{Password: "pw"}})
		ch, _ := f.store.List(context.Background())
		if err := f.n.Test(context.Background(), ch[0].ID, ""); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		auth, _, rcpts, _ := smtpSrv.received()
		if auth != "|u|pw" || len(rcpts) != 1 {
			t.Fatalf("%s: auth=%q rcpts=%v", mode, auth, rcpts)
		}
	}
}

func TestEmailRefusesPasswordOverPlaintextToRemoteHost(t *testing.T) {
	smtpSrv := startSMTP(t, nil, false)
	f := newFixture(t)
	// "localhost" is trusted by net/smtp, a real name is not; the address is still loopback.
	f.add(t, Input{Name: "mail", Kind: KindEmail, Enabled: true, Events: allEvents(),
		Config:  Config{Host: "smtp.invalid", Port: smtpSrv.port(), TLS: TLSNone, Username: "u", From: "k12r@acme.com", To: []string{"ops@acme.com"}},
		Secrets: Secrets{Password: "pw"}})
	ch, _ := f.store.List(context.Background())
	if err := f.n.Test(context.Background(), ch[0].ID, ""); err == nil {
		t.Fatal("expected an error")
	}
}

func TestEmailHeadersCannotBeInjected(t *testing.T) {
	ar := request("")
	ar.Spec.User = "alice\r\nBcc: evil@x.io"
	ev := newEvent(EventCreated, ar, "", t0)
	raw := string(buildMessage("k12r@acme.com\r\nBcc: evil@x.io", []string{"bob@acme.com"}, ev, t0))
	head, _, _ := strings.Cut(raw, "\r\n\r\n")
	if strings.Contains(strings.ToLower(head), "\r\nbcc:") {
		t.Fatalf("header injection: %q", head)
	}
}

func TestEmailRecipientsComeFromApproversGroupsThenAdmins(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	u := func(name string, mut func(*v1alpha1.User)) *v1alpha1.User {
		x := &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: v1alpha1.UserSpec{Email: name + "@acme.com"}}
		if mut != nil {
			mut(x)
		}
		return x
	}
	rp := &v1alpha1.RolePermission{ObjectMeta: metav1.ObjectMeta{Name: "prod-admin"}, Spec: v1alpha1.RolePermissionSpec{Approvers: v1alpha1.Approvers{Users: []string{"bob"}, Groups: []string{"sre"}}}}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(rp,
		u("alice", nil), u("bob", nil),
		u("dave", func(x *v1alpha1.User) { x.Status.Groups = []string{"sre"} }),
		u("erin", func(x *v1alpha1.User) { x.Status.Groups = []string{"sre"}; x.Spec.Disabled = true }),
		u("root", func(x *v1alpha1.User) { x.Spec.Roles = []v1alpha1.PlatformRole{v1alpha1.RoleAdmin} }),
	).Build()
	r := K8sResolver{Reader: cl}
	ctx := context.Background()

	created := newEvent(EventCreated, request(""), "", t0)
	got, _ := r.Recipients(ctx, created)
	if strings.Join(got, ",") != "bob@acme.com,dave@acme.com" {
		t.Fatalf("approvers = %v", got)
	}
	decided := newEvent(EventApproved, request(v1alpha1.AccessRequestApproved), "bob", t0)
	if got, _ := r.Recipients(ctx, decided); strings.Join(got, ",") != "alice@acme.com" {
		t.Fatalf("requester = %v", got)
	}
	cancelled := newEvent(EventRevoked, request(v1alpha1.AccessRequestRevoked), "alice", t0)
	if got, _ := r.Recipients(ctx, cancelled); len(got) != 0 {
		t.Fatalf("a requester is not told about their own cancellation: %v", got)
	}
	// No approver configured: admins can decide.
	rp2 := request("")
	rp2.Spec.RolePermission = "unknown"
	if got, _ := r.Recipients(ctx, newEvent(EventCreated, rp2, "", t0)); strings.Join(got, ",") != "root@acme.com" {
		t.Fatalf("fallback = %v", got)
	}
}

type staticResolver []string

func (s staticResolver) Recipients(context.Context, Event) ([]string, error) { return s, nil }
