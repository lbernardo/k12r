package notify

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/audit"
)

// Options configures a Notifier; zero values take the defaults.
type Options struct {
	Store    Store
	Cipher   *Cipher
	Audit    audit.Recorder
	Resolver Resolver // e-mail recipients; nil disables e-mail to people
	// ExternalURL builds the link to a request in the console.
	ExternalURL *url.URL

	QueueSize   int                            // events waiting for delivery; default 256
	Workers     int                            // default 4
	Attempts    int                            // tries per delivery, first included; default 3
	Backoff     func(failed int) time.Duration // wait after the n-th failure; default 2s, 10s, ...
	SendTimeout time.Duration                  // per attempt; default 10s

	Now func() time.Time
	Log logr.Logger

	// AllowLoopback and RootCAs exist for tests: production never reaches
	// loopback addresses and trusts the system roots.
	AllowLoopback bool
	RootCAs       *x509.CertPool
}

func (o Options) tlsConfig() *tls.Config {
	return &tls.Config{RootCAs: o.RootCAs, MinVersion: tls.VersionTLS12}
}

// Notifier queues events and delivers them to the configured channels in the
// background. Emitting never blocks and never fails the caller.
type Notifier struct {
	opts    Options
	queue   chan Event
	dropped atomic.Int64
	wg      sync.WaitGroup
}

// New creates a Notifier; Start (or mgr.Add) runs its workers.
func New(o Options) (*Notifier, error) {
	if o.Store == nil || o.Cipher == nil || o.Audit == nil {
		return nil, errors.New("notify: Store, Cipher and Audit are required")
	}
	if o.QueueSize <= 0 {
		o.QueueSize = 256
	}
	if o.Workers <= 0 {
		o.Workers = 4
	}
	if o.Attempts <= 0 {
		o.Attempts = 3
	}
	if o.Backoff == nil {
		o.Backoff = func(failed int) time.Duration { return time.Duration(failed*failed) * 2 * time.Second }
	}
	if o.SendTimeout <= 0 {
		o.SendTimeout = 10 * time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log.GetSink() == nil {
		o.Log = logr.Discard()
	}
	return &Notifier{opts: o, queue: make(chan Event, o.QueueSize)}, nil
}

// NeedLeaderElection: every replica delivers the events its own API emits.
func (n *Notifier) NeedLeaderElection() bool { return false }

// Start runs the workers until ctx ends, then lets them finish what they hold.
func (n *Notifier) Start(ctx context.Context) error {
	for range n.opts.Workers {
		n.wg.Add(1)
		go func() {
			defer n.wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case ev := <-n.queue:
					n.process(ctx, ev)
				}
			}
		}()
	}
	<-ctx.Done()
	n.wg.Wait()
	return nil
}

// AccessRequest emits the event typ for ar. actor is who caused it ("" for
// the controller). It is safe on a nil Notifier.
func (n *Notifier) AccessRequest(typ EventType, ar *v1alpha1.AccessRequest, actor string) {
	if n == nil {
		return
	}
	n.Emit(newEvent(typ, ar, actor, n.opts.Now()))
}

// Emit queues ev. When the queue is full the event is dropped and counted.
func (n *Notifier) Emit(ev Event) {
	if n == nil {
		return
	}
	ev = ev.withLink(n.opts.ExternalURL)
	select {
	case n.queue <- ev:
	default:
		n.dropped.Add(1)
		n.opts.Log.Info("Dropped notification because the queue is full", "event", ev.Type, "request", ev.Request.Name)
	}
}

// Dropped is how many events were dropped because the queue was full.
func (n *Notifier) Dropped() int64 { return n.dropped.Load() }

func (n *Notifier) process(ctx context.Context, ev Event) {
	channels, err := n.opts.Store.List(ctx)
	if err != nil {
		n.opts.Log.Error(err, "Could not list notification channels")
		return
	}
	var wg sync.WaitGroup
	for _, ch := range channels {
		if !ch.subscribed(EventType(ev.Type)) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			n.deliverWithRetry(ctx, ch, ev)
		}()
	}
	wg.Wait()
}

// open decrypts the secrets of ch.
func (n *Notifier) open(ch Channel) (Channel, error) {
	s, err := n.opts.Cipher.Open(ch.ID, ch.Sealed)
	ch.Secrets = s
	return ch, err
}

func (n *Notifier) deliverWithRetry(ctx context.Context, ch Channel, ev Event) {
	ch, err := n.open(ch)
	attempts := 0
	if err == nil {
		for attempts < n.opts.Attempts {
			attempts++
			if err = n.deliver(ctx, ch, ev); err == nil || isPermanent(err) || attempts == n.opts.Attempts {
				break
			}
			select {
			case <-ctx.Done():
				err = ctx.Err()
			case <-time.After(n.opts.Backoff(attempts)):
				continue
			}
			break
		}
	}
	n.record(ctx, ch, ev, attempts, err)
}

// record stores the outcome on the channel and audits failures.
func (n *Notifier) record(ctx context.Context, ch Channel, ev Event, attempts int, err error) {
	now := n.opts.Now()
	ok := err == nil
	st := Status{LastAttemptAt: &now, LastOK: &ok, LastEvent: ev.Type}
	if err != nil {
		st.LastError = scrub(err, ch.Secrets, ch.Config)
	}
	// The request context may be cancelled at shutdown; the outcome is still worth keeping.
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if serr := n.opts.Store.SetStatus(sctx, ch.ID, st); serr != nil && !errors.Is(serr, ErrNotFound) {
		n.opts.Log.Error(serr, "Could not save notification status", "channel", ch.Name)
	}
	if ok {
		return
	}
	n.opts.Log.Info("Notification failed", "channel", ch.Name, "kind", ch.Kind, "event", ev.Type, "error", st.LastError)
	n.opts.Audit.Record(audit.Event{
		Time: now, Type: audit.TypeNotifyFailed, Resource: "notifications", Name: ch.Name,
		Details: map[string]any{
			"channel": ch.ID, "kind": string(ch.Kind), "event": ev.Type, "request": ev.Request.Name,
			"attempts": attempts, "error": st.LastError,
		},
	})
}

// scrub makes an error safe to store, show and audit: secrets and URLs go.
func scrub(err error, s Secrets, cfg Config) string {
	msg := err.Error()
	for _, v := range append(s.values(), cfg.URL, cfg.Username) {
		if len(v) >= 4 {
			msg = strings.ReplaceAll(msg, v, "***")
		}
	}
	msg = strings.Join(strings.Fields(msg), " ")
	if r := []rune(msg); len(r) > 300 {
		msg = string(r[:300]) + "…"
	}
	return msg
}

func (n *Notifier) deliver(ctx context.Context, ch Channel, ev Event) error {
	ctx, cancel := context.WithTimeout(ctx, n.opts.SendTimeout*3)
	defer cancel()
	switch ch.Kind {
	case KindWebhook:
		return n.sendWebhook(ctx, ch, ev)
	case KindSlack:
		return n.sendJSON(ctx, ch, slackPayload(ev))
	case KindTeams:
		return n.sendJSON(ctx, ch, teamsPayload(ev))
	case KindDiscord:
		return n.sendJSON(ctx, ch, discordPayload(ev))
	case KindEmail:
		var to []string
		if n.opts.Resolver != nil {
			var err error
			if to, err = n.opts.Resolver.Recipients(ctx, ev); err != nil {
				return fmt.Errorf("find recipients: %w", err)
			}
		}
		if len(to) == 0 && len(ch.Config.To) == 0 {
			if ev.Cancelled {
				return nil // nobody needs to hear that a requester withdrew their own request
			}
			return permanent{errors.New("no recipient has an e-mail address")}
		}
		return n.sendEmail(ctx, ch, ev, to)
	}
	return permanent{fmt.Errorf("unknown channel kind %q", ch.Kind)}
}
