package api_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/notify"
)

// newNotifyEnv is a request env whose notifier runs and may reach loopback.
func newNotifyEnv(t *testing.T) *env {
	t.Helper()
	cipher, err := notify.NewCipher([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	n, err := notify.New(notify.Options{
		Store: notify.NewMemStore(), Cipher: cipher, Audit: rec, AllowLoopback: true,
		Attempts: 1, Backoff: func(int) time.Duration { return time.Millisecond },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = n.Start(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	e := newEnv(t, func(c *api.Config) { c.Notifier = n; c.Audit = rec })
	e.audit = rec
	return e
}

func (e *env) channelCall(user, method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var r *http.Request
	if body == nil {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = jsonReq(e.t, method, path, body)
	}
	return e.do(e.asSession(r, user))
}

func TestChannelsAreAdminOnly(t *testing.T) {
	e := newNotifyEnv(t)
	for _, u := range []string{"alice", "vera"} {
		if rec := e.channelCall(u, http.MethodGet, "/api/v1/notifications/channels", nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s: GET = %d", u, rec.Code)
		}
		if rec := e.channelCall(u, http.MethodPost, "/api/v1/notifications/channels", apitypes.NotificationChannelInput{}); rec.Code != http.StatusForbidden {
			t.Errorf("%s: POST = %d", u, rec.Code)
		}
	}
}

func TestChannelSecretsAreWriteOnly(t *testing.T) {
	e := newNotifyEnv(t)
	rec := e.channelCall("root", http.MethodPost, "/api/v1/notifications/channels", apitypes.NotificationChannelInput{
		Name: "slack", Kind: "slack", Enabled: true, Events: []string{"request.created"}, URL: "https://hooks.slack.com/services/T000/B000/XXXXSECRET",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "XXXXSECRET") {
		t.Fatalf("the Slack URL came back: %s", rec.Body)
	}
	saved := decode[apitypes.NotificationChannelSaved](t, rec)
	if saved.Target != "hooks.slack.com" || strings.Join(saved.SecretsSet, ",") != "url" {
		t.Fatalf("saved = %+v", saved)
	}

	hook := e.channelCall("root", http.MethodPost, "/api/v1/notifications/channels", apitypes.NotificationChannelInput{
		Name: "hook", Kind: "webhook", Enabled: true, Events: []string{"request.approved"}, URL: "https://example.com/in",
	})
	gen := decode[apitypes.NotificationChannelSaved](t, hook)
	if !strings.HasPrefix(gen.GeneratedSecret, "whsec_") {
		t.Fatalf("no generated secret: %+v", gen)
	}
	list := e.channelCall("root", http.MethodGet, "/api/v1/notifications/channels", nil)
	if strings.Contains(list.Body.String(), gen.GeneratedSecret) || strings.Contains(list.Body.String(), "XXXXSECRET") {
		t.Fatalf("a secret came back in the list: %s", list.Body)
	}
	if got := decode[apitypes.NotificationChannelList](t, list); len(got.Items) != 2 || len(got.Events) != 5 {
		t.Fatalf("list = %+v", got)
	}

	// Update keeps secrets when left blank; disabling works.
	up := e.channelCall("root", http.MethodPut, "/api/v1/notifications/channels/"+saved.ID, apitypes.NotificationChannelInput{
		Name: "slack", Kind: "slack", Enabled: false, Events: []string{"request.created", "request.denied"},
	})
	if up.Code != http.StatusOK || decode[apitypes.NotificationChannelSaved](t, up).Target != "hooks.slack.com" {
		t.Fatalf("update = %d %s", up.Code, up.Body)
	}
	if rec := e.channelCall("root", http.MethodDelete, "/api/v1/notifications/channels/"+saved.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", rec.Code)
	}
	if rec := e.channelCall("root", http.MethodDelete, "/api/v1/notifications/channels/"+saved.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("second delete = %d", rec.Code)
	}
	for _, typ := range []string{audit.TypeNotifyChannelCreate, audit.TypeNotifyChannelUpdate, audit.TypeNotifyChannelDelete} {
		ev, ok := e.audit.last(typ)
		if !ok || strings.Contains(strings.ToLower(strings.Join(mapStrings(ev.Details), " ")), "secret") {
			t.Errorf("%s audit missing or leaking: %+v", typ, ev)
		}
	}
}

func mapStrings(m map[string]any) []string {
	var out []string
	for k, v := range m {
		out = append(out, k)
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func TestChannelValidationNamesTheField(t *testing.T) {
	e := newNotifyEnv(t)
	rec := e.channelCall("root", http.MethodPost, "/api/v1/notifications/channels", apitypes.NotificationChannelInput{
		Name: "meta", Kind: "webhook", Enabled: true, Events: []string{"request.created"}, URL: "http://169.254.169.254/latest/meta-data",
	})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"field":"url"`) {
		t.Fatalf("metadata URL accepted: %d %s", rec.Code, rec.Body)
	}
}

func TestSendTestReportsFailureAndAudits(t *testing.T) {
	var mu sync.Mutex
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		hits++
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/bad") {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	e := newNotifyEnv(t)
	mk := func(name, path string) string {
		rec := e.channelCall("root", http.MethodPost, "/api/v1/notifications/channels", apitypes.NotificationChannelInput{
			Name: name, Kind: "webhook", Enabled: true, Events: []string{"request.created"}, URL: srv.URL + path,
		})
		return decode[apitypes.NotificationChannelSaved](t, rec).ID
	}
	good, bad := mk("good", "/ok"), mk("bad", "/bad")
	if rec := e.channelCall("root", http.MethodPost, "/api/v1/notifications/channels/"+good+"/test", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("good test = %d %s", rec.Code, rec.Body)
	}
	rec := e.channelCall("root", http.MethodPost, "/api/v1/notifications/channels/"+bad+"/test", nil)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "500") {
		t.Fatalf("bad test = %d %s", rec.Code, rec.Body)
	}
	list := decode[apitypes.NotificationChannelList](t, e.channelCall("root", http.MethodGet, "/api/v1/notifications/channels", nil))
	for _, c := range list.Items {
		switch {
		case c.Name == "good" && (c.LastOK == nil || !*c.LastOK):
			t.Errorf("good: %+v", c)
		case c.Name == "bad" && (c.LastOK == nil || *c.LastOK || c.LastError == ""):
			t.Errorf("bad: %+v", c)
		}
	}
	if _, ok := e.audit.last(audit.TypeNotifyFailed); !ok {
		t.Error("a failed test must be audited as notify.failed")
	}
	if _, ok := e.audit.last(audit.TypeNotifyTest); !ok {
		t.Error("notify.test missing")
	}
}

func TestApprovingARequestNotifiesTheChannel(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
	}))
	defer srv.Close()
	e := newNotifyEnv(t)
	rec := e.channelCall("root", http.MethodPost, "/api/v1/notifications/channels", apitypes.NotificationChannelInput{
		Name: "hook", Kind: "webhook", Enabled: true, Events: []string{"request.approved", "request.revoked"}, URL: srv.URL,
	})
	if rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	e.seedRequest("alice-x", "alice", "dev-edit", v1alpha1.AccessRequestPending)
	if res := e.channelCall("root", http.MethodPost, "/api/v1/accessrequests/alice-x/approve", apitypes.AccessRequestDecision{Comment: "ok"}); res.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", res.Code, res.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(bodies)
		mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 || !strings.Contains(bodies[0], `"type":"request.approved"`) || !strings.Contains(bodies[0], `"actor":"root"`) {
		t.Fatalf("bodies = %v", bodies)
	}
}
