package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Header names of the generic webhook.
const (
	HeaderSignature = "X-K12R-Signature"
	HeaderTimestamp = "X-K12R-Timestamp"
	HeaderEvent     = "X-K12R-Event"
	HeaderDelivery  = "X-K12R-Delivery"
)

// Sign returns "sha256=<hex>", the HMAC-SHA256 of "<timestamp>.<body>". Receivers
// recompute it with the shared secret and should reject old timestamps.
func Sign(secret string, timestamp int64, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(strconv.FormatInt(timestamp, 10)))
	m.Write([]byte{'.'})
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// permanent marks an error that retrying cannot fix.
type permanent struct{ error }

func (p permanent) Unwrap() error { return p.error }

func isPermanent(err error) bool {
	var p permanent
	return errors.As(err, &p)
}

func (n *Notifier) httpClient(allowPrivate bool) *http.Client {
	return &http.Client{
		Timeout: n.opts.SendTimeout,
		Transport: &http.Transport{
			Proxy:             nil, // never route through an environment proxy: the guard must see the real peer
			DialContext:       dialContext(allowPrivate, n.opts.AllowLoopback),
			TLSClientConfig:   n.opts.tlsConfig(),
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// post sends body as JSON. Transport errors are reduced to their cause so the
// message never carries the URL (which may hold a token).
func (n *Notifier) post(ctx context.Context, ch Channel, target string, body []byte, hdr map[string]string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return permanent{errors.New("invalid URL")}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "k12r-notifier")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := n.httpClient(ch.Config.AllowPrivate).Do(req)
	if err != nil {
		var cause = err
		for {
			u, ok := cause.(interface{ Unwrap() error })
			if !ok || u.Unwrap() == nil {
				break
			}
			cause = u.Unwrap()
		}
		if errors.Is(err, errBlocked) {
			return permanent{cause}
		}
		return errors.New("request failed: " + cause.Error())
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	switch {
	case res.StatusCode < 300:
		return nil
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500:
		return fmt.Errorf("the server answered %d", res.StatusCode)
	default:
		return permanent{fmt.Errorf("the server answered %d", res.StatusCode)}
	}
}

func (n *Notifier) sendWebhook(ctx context.Context, ch Channel, ev Event) error {
	body, err := json.Marshal(ev)
	if err != nil {
		return permanent{err}
	}
	ts := n.opts.Now().Unix()
	return n.post(ctx, ch, ch.Config.URL, body, map[string]string{
		HeaderSignature: Sign(ch.Secrets.Secret, ts, body),
		HeaderTimestamp: strconv.FormatInt(ts, 10),
		HeaderEvent:     ev.Type,
		HeaderDelivery:  ev.ID,
	})
}

func (n *Notifier) sendJSON(ctx context.Context, ch Channel, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return permanent{err}
	}
	return n.post(ctx, ch, ch.Secrets.URL, body, nil)
}

func slackEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func slackPayload(ev Event) map[string]any {
	var b strings.Builder
	b.WriteString("*" + slackEscape(ev.Title()) + "*")
	for _, f := range ev.fields() {
		b.WriteString("\n*" + f[0] + ":* " + slackEscape(f[1]))
	}
	blocks := []any{map[string]any{keyType: "section", keyText: map[string]any{keyType: "mrkdwn", keyText: b.String()}}}
	if ev.URL != "" {
		blocks = append(blocks, map[string]any{keyType: "actions", "elements": []any{map[string]any{
			keyType: "button", keyText: map[string]any{keyType: "plain_text", keyText: "Open in k12r"}, "url": ev.URL,
		}}})
	}
	return map[string]any{keyText: ev.Title(), "blocks": blocks}
}

func teamsPayload(ev Event) map[string]any {
	evFields := ev.fields()
	facts := make([]any, 0, len(evFields))
	for _, f := range evFields {
		facts = append(facts, map[string]any{"title": f[0], "value": f[1]})
	}
	card := map[string]any{
		"$schema": "http://adaptivecards.io/schemas/adaptive-card.json", keyType: "AdaptiveCard", "version": "1.4",
		"body": []any{
			map[string]any{keyType: "TextBlock", keyText: ev.Title(), "weight": "Bolder", "size": "Medium", "wrap": true},
			map[string]any{keyType: "FactSet", "facts": facts},
		},
	}
	if ev.URL != "" {
		card["actions"] = []any{map[string]any{keyType: "Action.OpenUrl", "title": "Open in k12r", "url": ev.URL}}
	}
	return map[string]any{keyType: "message", "attachments": []any{map[string]any{
		"contentType": "application/vnd.microsoft.card.adaptive", "content": card,
	}}}
}

func discordPayload(ev Event) map[string]any {
	colors := map[EventType]int{EventCreated: 0xf0ad4e, EventApproved: 0x2ea043, EventDenied: 0xd1242f, EventRevoked: 0x6e7781, EventExpired: 0x6e7781}
	evFields := ev.fields()
	fields := make([]any, 0, len(evFields))
	for _, f := range evFields {
		fields = append(fields, map[string]any{"name": f[0], "value": truncate(f[1], 1000), "inline": len(f[1]) < 30})
	}
	embed := map[string]any{"title": truncate(ev.Title(), 250), "fields": fields, "color": colors[EventType(ev.Type)], "timestamp": ev.Time.UTC().Format(time.RFC3339)}
	if ev.URL != "" {
		embed["url"] = ev.URL
	}
	// An empty allowed_mentions list stops "@everyone" in a reason from pinging anyone.
	return map[string]any{"embeds": []any{embed}, "allowed_mentions": map[string]any{"parse": []string{}}}
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// JSON keys shared by the chat webhook payloads.
const (
	keyText = "text"
	keyType = "type"
)
