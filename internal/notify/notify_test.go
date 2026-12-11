package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/audit"
)

var t0 = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

type auditLog struct {
	mu sync.Mutex
	ev []audit.Event
}

func (a *auditLog) Record(e audit.Event) { a.mu.Lock(); a.ev = append(a.ev, e); a.mu.Unlock() }
func (a *auditLog) all() []audit.Event {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]audit.Event(nil), a.ev...)
}

type fixture struct {
	n     *Notifier
	store *MemStore
	audit *auditLog
}

func newFixture(t *testing.T, mutate ...func(*Options)) *fixture {
	t.Helper()
	c, err := NewCipher([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{store: NewMemStore(), audit: &auditLog{}}
	ext, _ := url.Parse("https://k12r.example.com")
	o := Options{
		Store: f.store, Cipher: c, Audit: f.audit, ExternalURL: ext, AllowLoopback: true,
		Now: func() time.Time { return t0 }, Backoff: func(int) time.Duration { return time.Millisecond },
	}
	for _, m := range mutate {
		m(&o)
	}
	if f.n, err = New(o); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) run(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = f.n.Start(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

func (f *fixture) add(t *testing.T, in Input) Channel {
	t.Helper()
	s, err := f.n.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("create %s: %v", in.Name, err)
	}
	return s.Channel
}

func request(state v1alpha1.AccessRequestState) *v1alpha1.AccessRequest {
	exp := metav1.NewTime(t0.Add(time.Hour))
	return &v1alpha1.AccessRequest{
		ObjectMeta: metav1.ObjectMeta{Name: "alice-admin-x1"},
		Spec:       v1alpha1.AccessRequestSpec{User: "alice", RolePermission: "prod-admin", Duration: metav1.Duration{Duration: time.Hour}, Reason: "deploy <fix> & rollback"},
		Status:     v1alpha1.AccessRequestStatus{State: state, ExpiresAt: &exp, ReviewComment: "ok"},
	}
}

func eventually(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}

func allEvents() []EventType { return AllEvents }

func TestSignMatchesHMACSHA256(t *testing.T) {
	// echo -n '1700000000.{"a":1}' | openssl dgst -sha256 -hmac key
	got := Sign("key", 1700000000, []byte(`{"a":1}`))
	if !strings.HasPrefix(got, "sha256=") || len(got) != len("sha256=")+64 {
		t.Fatalf("unexpected signature %q", got)
	}
	if got != Sign("key", 1700000000, []byte(`{"a":1}`)) || got == Sign("other", 1700000000, []byte(`{"a":1}`)) || got == Sign("key", 1700000001, []byte(`{"a":1}`)) {
		t.Fatal("signature must depend on key, timestamp and body, and be stable")
	}
}

func TestWebhookIsSignedAndCarriesTheEvent(t *testing.T) {
	var mu sync.Mutex
	var gotBody []byte
	var hdr http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotBody, hdr = b, r.Header.Clone()
		mu.Unlock()
	}))
	defer srv.Close()
	f := newFixture(t)
	f.run(t)
	f.add(t, Input{Name: "hook", Kind: KindWebhook, Enabled: true, Events: allEvents(), Config: Config{URL: srv.URL}, Secrets: Secrets{Secret: "s3cret"}})

	f.n.AccessRequest(EventApproved, request(v1alpha1.AccessRequestApproved), "bob")
	eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return gotBody != nil })
	mu.Lock()
	defer mu.Unlock()

	ts, _ := time.ParseDuration(hdr.Get(HeaderTimestamp) + "s")
	if want := Sign("s3cret", int64(ts/time.Second), gotBody); hdr.Get(HeaderSignature) != want {
		t.Fatalf("signature %q, want %q", hdr.Get(HeaderSignature), want)
	}
	var ev Event
	if err := json.Unmarshal(gotBody, &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Type != "request.approved" || ev.Actor != "bob" || ev.Request.User != "alice" || ev.URL != "https://k12r.example.com/access/alice-admin-x1" {
		t.Fatalf("unexpected event %+v", ev)
	}
	if hdr.Get(HeaderEvent) != "request.approved" || hdr.Get(HeaderDelivery) != ev.ID {
		t.Fatalf("headers %v", hdr)
	}
}

func TestOnlySubscribedEnabledChannelsReceive(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	f := newFixture(t)
	f.run(t)
	cfg := Config{URL: srv.URL}
	f.add(t, Input{Name: "created-only", Kind: KindWebhook, Enabled: true, Events: []EventType{EventCreated}, Config: cfg})
	f.add(t, Input{Name: "off", Kind: KindWebhook, Enabled: false, Events: allEvents(), Config: cfg})
	f.add(t, Input{Name: "all", Kind: KindWebhook, Enabled: true, Events: allEvents(), Config: cfg})

	f.n.AccessRequest(EventDenied, request(v1alpha1.AccessRequestDenied), "bob")
	eventually(t, func() bool { return hits.Load() == 1 })
	time.Sleep(50 * time.Millisecond)
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want only the enabled channel subscribed to denied", hits.Load())
	}
}

func TestRetriesTransientFailuresThenSucceeds(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	f := newFixture(t)
	f.run(t)
	ch := f.add(t, Input{Name: "hook", Kind: KindWebhook, Enabled: true, Events: allEvents(), Config: Config{URL: srv.URL}})
	f.n.AccessRequest(EventCreated, request(""), "")
	eventually(t, func() bool {
		c, _ := f.store.Get(context.Background(), ch.ID)
		return c.Status.LastOK != nil && *c.Status.LastOK
	})
	if calls.Load() != 3 || len(f.audit.all()) != 0 {
		t.Fatalf("calls=%d audit=%v", calls.Load(), f.audit.all())
	}
}

func TestFailureIsRecordedAuditedAndLeaksNoSecret(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	f := newFixture(t)
	f.run(t)
	ch := f.add(t, Input{Name: "hook", Kind: KindWebhook, Enabled: true, Events: allEvents(), Config: Config{URL: srv.URL + "/token-abc123"}, Secrets: Secrets{Secret: "topsecret"}})
	f.n.AccessRequest(EventExpired, request(v1alpha1.AccessRequestExpired), "")
	eventually(t, func() bool { return len(f.audit.all()) == 1 })

	if calls.Load() != 3 {
		t.Fatalf("calls = %d, want 3 attempts", calls.Load())
	}
	c, _ := f.store.Get(context.Background(), ch.ID)
	if c.Status.LastOK == nil || *c.Status.LastOK || !strings.Contains(c.Status.LastError, "503") || c.Status.LastEvent != "request.expired" {
		t.Fatalf("status = %+v", c.Status)
	}
	ev := f.audit.all()[0]
	if ev.Type != audit.TypeNotifyFailed || ev.Name != "hook" {
		t.Fatalf("audit event %+v", ev)
	}
	dump, _ := json.Marshal(ev)
	for _, leak := range []string{"topsecret", "token-abc123", srv.URL} {
		if strings.Contains(string(dump), leak) || strings.Contains(c.Status.LastError, leak) {
			t.Fatalf("%q leaked in %s / %s", leak, dump, c.Status.LastError)
		}
	}
}

func TestClientErrorsAreNotRetried(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	f := newFixture(t)
	f.run(t)
	f.add(t, Input{Name: "hook", Kind: KindWebhook, Enabled: true, Events: allEvents(), Config: Config{URL: srv.URL}})
	f.n.AccessRequest(EventCreated, request(""), "")
	eventually(t, func() bool { return len(f.audit.all()) == 1 })
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
}

func TestEmitNeverBlocksAndCountsDrops(t *testing.T) {
	f := newFixture(t, func(o *Options) { o.QueueSize = 2 })
	for range 5 { // no workers running
		f.n.AccessRequest(EventCreated, request(""), "")
	}
	if f.n.Dropped() != 3 {
		t.Fatalf("dropped = %d, want 3", f.n.Dropped())
	}
	var nilN *Notifier
	nilN.AccessRequest(EventCreated, request(""), "") // must not panic
}

func TestChatPayloads(t *testing.T) {
	var bodies sync.Map
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies.Store(r.URL.Path, string(b))
	}))
	defer srv.Close()
	f := newFixture(t)
	f.run(t)
	// httptest is plain http, which chat channels refuse when saved; store them directly.
	for _, k := range []Kind{KindSlack, KindTeams, KindDiscord} {
		sealed, _ := f.n.opts.Cipher.Seal("id-"+string(k), Secrets{URL: srv.URL + "/" + string(k)})
		if err := f.store.Create(context.Background(), Channel{ID: "id-" + string(k), Name: string(k), Kind: k, Enabled: true, Events: allEvents(), Sealed: sealed}); err != nil {
			t.Fatal(err)
		}
	}
	f.n.AccessRequest(EventCreated, request(""), "")
	for _, k := range []string{"slack", "teams", "discord"} {
		eventually(t, func() bool { _, ok := bodies.Load("/" + k); return ok })
	}
	slack, _ := bodies.Load("/slack")
	if s := slack.(string); !strings.Contains(s, "https://k12r.example.com/access/alice-admin-x1") || !strings.Contains(s, `\u0026lt;fix\u0026gt; \u0026amp; rollback`) || strings.Contains(s, "<fix>") {
		t.Fatalf("slack payload: %s", s)
	}
	teams, _ := bodies.Load("/teams")
	if s := teams.(string); !strings.Contains(s, "AdaptiveCard") || !strings.Contains(s, "Action.OpenUrl") {
		t.Fatalf("teams payload: %s", s)
	}
	discord, _ := bodies.Load("/discord")
	if s := discord.(string); !strings.Contains(s, `"embeds"`) || !strings.Contains(s, `"parse":[]`) {
		t.Fatalf("discord payload: %s", s)
	}
}

func TestEventMapping(t *testing.T) {
	cases := []struct {
		typ     EventType
		actor   string
		title   string
		cancels bool
	}{
		{EventCreated, "", "Access request: alice asks for prod-admin", false},
		{EventApproved, "bob", "Access approved: prod-admin for alice", false},
		{EventDenied, "bob", "Access denied: prod-admin for alice", false},
		{EventRevoked, "bob", "Access revoked: prod-admin for alice", false},
		{EventRevoked, "alice", "Access request cancelled: prod-admin by alice", true},
		{EventExpired, "", "Access expired: prod-admin for alice", false},
	}
	for _, c := range cases {
		ev := newEvent(c.typ, request(v1alpha1.AccessRequestApproved), c.actor, t0)
		if ev.Title() != c.title || ev.Cancelled != c.cancels || ev.Type != string(c.typ) {
			t.Errorf("%s/%s: %q cancelled=%v", c.typ, c.actor, ev.Title(), ev.Cancelled)
		}
	}
}

func TestSecretsAreSealedAndWriteOnly(t *testing.T) {
	f := newFixture(t)
	saved, err := f.n.Create(context.Background(), Input{Name: "hook", Kind: KindWebhook, Enabled: true, Events: allEvents(), Config: Config{URL: "https://example.com/h"}, Secrets: Secrets{Secret: "plain-secret"}})
	if err != nil {
		t.Fatal(err)
	}
	if saved.GeneratedSecret != "" || saved.Channel.Secrets != (Secrets{}) {
		t.Fatalf("saved leaks secrets: %+v", saved)
	}
	stored, _ := f.store.Get(context.Background(), saved.Channel.ID)
	if strings.Contains(string(stored.Sealed), "plain-secret") || len(stored.Sealed) == 0 {
		t.Fatal("secret must be stored encrypted")
	}
	if !f.n.SecretsSet(stored)["secret"] {
		t.Fatal("secret should be reported as set")
	}
	// A blank secret on update keeps the stored one.
	if _, err := f.n.Update(context.Background(), stored.ID, Input{Name: "hook2", Kind: KindWebhook, Enabled: false, Events: []EventType{EventDenied}, Config: Config{URL: "https://example.com/h2"}}); err != nil {
		t.Fatal(err)
	}
	after, _ := f.store.Get(context.Background(), stored.ID)
	opened, err := f.n.open(after)
	if err != nil || opened.Secrets.Secret != "plain-secret" || after.Name != "hook2" || after.Enabled {
		t.Fatalf("after update: %+v err=%v", opened.Secrets, err)
	}
	// Sealed values are bound to their channel.
	if _, err := f.n.opts.Cipher.Open("another-id", after.Sealed); err == nil {
		t.Fatal("a sealed value must not open under another channel id")
	}
}

func TestWebhookWithoutSecretGetsAGeneratedOne(t *testing.T) {
	f := newFixture(t)
	saved, err := f.n.Create(context.Background(), Input{Name: "hook", Kind: KindWebhook, Enabled: true, Events: allEvents(), Config: Config{URL: "https://example.com/h"}})
	if err != nil || !strings.HasPrefix(saved.GeneratedSecret, "whsec_") {
		t.Fatalf("saved=%+v err=%v", saved, err)
	}
	stored, _ := f.store.Get(context.Background(), saved.Channel.ID)
	opened, _ := f.n.open(stored)
	if opened.Secrets.Secret != saved.GeneratedSecret {
		t.Fatal("the generated secret must be the stored one")
	}
}

func TestValidation(t *testing.T) {
	f := newFixture(t)
	bad := map[string]Input{
		"name":   {Kind: KindWebhook, Events: allEvents(), Config: Config{URL: "https://x.io"}},
		"events": {Name: "a", Kind: KindWebhook, Config: Config{URL: "https://x.io"}},
		"url":    {Name: "a", Kind: KindSlack, Events: allEvents(), Secrets: Secrets{URL: "http://hooks.slack.com/x"}},
		"kind":   {Name: "a", Kind: "sms", Events: allEvents()},
		"from":   {Name: "a", Kind: KindEmail, Events: allEvents(), Config: Config{Host: "smtp.x.io", From: "not an address"}},
		"tls":    {Name: "a", Kind: KindEmail, Events: allEvents(), Config: Config{Host: "smtp.x.io", From: "k12r@x.io", TLS: "weird"}},
	}
	for field, in := range bad {
		_, err := f.n.Create(context.Background(), in)
		var ve *ValidationError
		if !asValidation(err, &ve) || ve.Field != field {
			t.Errorf("%s: err = %v", field, err)
		}
	}
	f.add(t, Input{Name: "dup", Kind: KindSlack, Enabled: true, Events: allEvents(), Secrets: Secrets{URL: "https://hooks.slack.com/services/T/B/x"}})
	if _, err := f.n.Create(context.Background(), Input{Name: "dup", Kind: KindSlack, Events: allEvents(), Secrets: Secrets{URL: "https://hooks.slack.com/services/T/B/y"}}); err == nil {
		t.Fatal("duplicate names must be refused")
	}
}

func asValidation(err error, out **ValidationError) bool {
	ve, ok := err.(*ValidationError)
	*out = ve
	return ok
}

func TestSendTestRecordsStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer srv.Close()
	f := newFixture(t)
	ch := f.add(t, Input{Name: "hook", Kind: KindWebhook, Enabled: true, Events: allEvents(), Config: Config{URL: srv.URL}})
	err := f.n.Test(context.Background(), ch.ID, "")
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v", err)
	}
	c, _ := f.store.Get(context.Background(), ch.ID)
	if c.Status.LastOK == nil || *c.Status.LastOK || c.Status.LastEvent != "test" {
		t.Fatalf("status = %+v", c.Status)
	}
}
