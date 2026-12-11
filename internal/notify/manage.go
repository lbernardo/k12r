package notify

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"slices"
)

// Input is a channel as an admin submits it. Empty secrets keep the stored
// ones on update; nothing secret is ever returned.
type Input struct {
	Name    string
	Kind    Kind
	Enabled bool
	Events  []EventType
	Config  Config
	Secrets Secrets
	// RotateSecret makes the server generate a new webhook signing secret.
	RotateSecret bool
}

// Saved is the result of Create and Update. GeneratedSecret is set when the
// server generated the webhook secret; it is the only time it is shown.
type Saved struct {
	Channel         Channel
	GeneratedSecret string
}

func newSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return "whsec_" + base64.RawURLEncoding.EncodeToString(b)
}

// List returns every channel, secrets still sealed.
func (n *Notifier) List(ctx context.Context) ([]Channel, error) { return n.opts.Store.List(ctx) }

// Get returns one channel, secrets still sealed.
func (n *Notifier) Get(ctx context.Context, id string) (Channel, error) {
	return n.opts.Store.Get(ctx, id)
}

// SecretsSet says which secrets a channel holds, without revealing them.
func (n *Notifier) SecretsSet(ch Channel) map[string]bool {
	s, err := n.opts.Cipher.Open(ch.ID, ch.Sealed)
	if err != nil {
		return map[string]bool{}
	}
	out := map[string]bool{}
	for k, v := range map[string]string{"url": s.URL, "secret": s.Secret, "password": s.Password} {
		if v != "" {
			out[k] = true
		}
	}
	return out
}

func (n *Notifier) prepare(c *Channel, in Input) (generated string, err error) {
	c.Name, c.Kind, c.Enabled, c.Config = in.Name, in.Kind, in.Enabled, in.Config
	c.Events = slices.Compact(slices.Sorted(slices.Values(in.Events)))
	// Only the fields of the kind are kept, so a changed kind leaves nothing behind.
	switch c.Kind {
	case KindWebhook:
		c.Config = Config{URL: in.Config.URL, AllowPrivate: in.Config.AllowPrivate}
		if in.Secrets.Secret != "" {
			c.Secrets.Secret = in.Secrets.Secret
		}
		if c.Secrets.Secret == "" || in.RotateSecret {
			generated = newSecret()
			c.Secrets.Secret = generated
		}
		c.Secrets.URL, c.Secrets.Password = "", ""
	case KindSlack, KindTeams, KindDiscord:
		c.Config = Config{AllowPrivate: in.Config.AllowPrivate}
		if in.Secrets.URL != "" {
			c.Secrets.URL = in.Secrets.URL
		}
		c.Secrets.Secret, c.Secrets.Password = "", ""
	case KindEmail:
		c.Config.URL = ""
		if in.Secrets.Password != "" {
			c.Secrets.Password = in.Secrets.Password
		}
		if c.Config.Username == "" {
			c.Secrets.Password = ""
		}
		c.Secrets.URL, c.Secrets.Secret = "", ""
	}
	if err := c.validate(n.opts.AllowLoopback); err != nil {
		return "", err
	}
	c.Sealed, err = n.opts.Cipher.Seal(c.ID, c.Secrets)
	return generated, err
}

// Create validates and stores a new channel.
func (n *Notifier) Create(ctx context.Context, in Input) (Saved, error) {
	all, err := n.opts.Store.List(ctx)
	if err != nil {
		return Saved{}, err
	}
	if len(all) >= maxChannel {
		return Saved{}, invalid("name", "at most %d channels are allowed", maxChannel)
	}
	c := Channel{ID: "ch_" + randomID(6)}
	gen, err := n.prepare(&c, in)
	if err != nil {
		return Saved{}, err
	}
	if err := n.opts.Store.Create(ctx, c); err != nil {
		return Saved{}, mapStoreErr(err)
	}
	c.Secrets = Secrets{}
	return Saved{Channel: c, GeneratedSecret: gen}, nil
}

// Update replaces a channel's settings; blank secrets keep their stored value.
func (n *Notifier) Update(ctx context.Context, id string, in Input) (Saved, error) {
	c, err := n.opts.Store.Get(ctx, id)
	if err != nil {
		return Saved{}, err
	}
	if c.Secrets, err = n.opts.Cipher.Open(c.ID, c.Sealed); err != nil {
		c.Secrets = Secrets{} // unreadable: the admin has to enter them again
	}
	if in.Kind != c.Kind {
		c.Secrets = Secrets{}
	}
	gen, err := n.prepare(&c, in)
	if err != nil {
		return Saved{}, err
	}
	if err := n.opts.Store.Update(ctx, c); err != nil {
		return Saved{}, mapStoreErr(err)
	}
	c.Secrets = Secrets{}
	return Saved{Channel: c, GeneratedSecret: gen}, nil
}

// Delete removes a channel.
func (n *Notifier) Delete(ctx context.Context, id string) error {
	return n.opts.Store.Delete(ctx, id)
}

func mapStoreErr(err error) error {
	if errors.Is(err, ErrNameTaken) {
		return invalid("name", "%s", ErrNameTaken.Error())
	}
	return err
}

// Test sends a sample event to one channel now and waits for the result (one
// attempt, no retries). to is the address an e-mail test goes to. The outcome
// is also saved as the channel's last status and audited when it fails.
func (n *Notifier) Test(ctx context.Context, id, to string) error {
	ch, err := n.opts.Store.Get(ctx, id)
	if err != nil {
		return err
	}
	ch, err = n.open(ch)
	if err == nil {
		ev := Event{
			ID: randomID(8), Type: string(EventTest), Time: n.opts.Now(),
			Request: Request{Name: "example", User: "alice", RolePermission: "example-permission", Duration: "1h0m0s", Reason: "This is a test message from k12r."},
		}.withLink(n.opts.ExternalURL)
		if ch.Kind == KindEmail {
			if to != "" {
				ch.Config.To = append(slices.Clone(ch.Config.To), to)
			}
			err = n.sendEmailTest(ctx, ch, ev)
		} else {
			err = n.deliver(ctx, ch, ev)
		}
		n.record(ctx, ch, ev, 1, err)
		if err != nil {
			return errors.New(scrub(err, ch.Secrets, ch.Config))
		}
		return nil
	}
	return err
}

func (n *Notifier) sendEmailTest(ctx context.Context, ch Channel, ev Event) error {
	if len(ch.Config.To) == 0 {
		return permanent{errors.New("set an address in \"Extra recipients\" or give the test an address")}
	}
	return n.sendEmail(ctx, ch, ev, nil)
}

// Reveal opens the secrets of ch for the manager's own use (never for the API).
func (n *Notifier) Reveal(ch Channel) (Channel, error) { return n.open(ch) }
