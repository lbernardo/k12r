package notify

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"time"
)

// sendEmail delivers ev to recipients through the channel's SMTP server.
func (n *Notifier) sendEmail(ctx context.Context, ch Channel, ev Event, recipients []string) error {
	cfg := ch.Config
	from, err := parseAddress(cfg.From)
	if err != nil {
		return permanent{errors.New("the sender address is invalid")}
	}
	var to []string
	for _, r := range append(append([]string{}, recipients...), cfg.To...) {
		if a, err := parseAddress(r); err == nil && !contains(to, a) {
			to = append(to, a)
		}
	}
	if len(to) == 0 {
		return permanent{errors.New("no recipient has an e-mail address")}
	}
	msg := buildMessage(cfg.From, to, ev, n.opts.Now())

	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	conn, err := dialContext(cfg.AllowPrivate, n.opts.AllowLoopback)(ctx, "tcp", addr)
	if err != nil {
		if errors.Is(err, errBlocked) {
			return permanent{err}
		}
		return fmt.Errorf("connect to the SMTP server: %w", unwrapAll(err))
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	go func() { // abort a blocked read when the context ends
		<-ctx.Done()
		_ = conn.Close()
	}()

	tlsCfg := n.opts.tlsConfig().Clone()
	tlsCfg.ServerName = cfg.Host
	tlsCfg.MinVersion = tls.VersionTLS12
	if cfg.TLS == TLSImplicit {
		conn = tls.Client(conn, tlsCfg)
	}
	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return fmt.Errorf("SMTP greeting: %w", unwrapAll(err))
	}
	defer func() { _ = c.Close() }()
	if cfg.TLS == TLSStartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return permanent{errors.New("the server does not offer STARTTLS")}
		}
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("STARTTLS: %w", unwrapAll(err))
		}
	}
	if cfg.Username != "" {
		// PlainAuth refuses to send the password over a connection that is
		// neither encrypted nor to localhost.
		if err := c.Auth(smtp.PlainAuth("", cfg.Username, ch.Secrets.Password, cfg.Host)); err != nil {
			return permanentIf5xx(fmt.Errorf("SMTP login: %w", unwrapAll(err)))
		}
	}
	if err := c.Mail(from); err != nil {
		return permanentIf5xx(fmt.Errorf("MAIL FROM: %w", err))
	}
	for _, r := range to {
		if err := c.Rcpt(r); err != nil {
			return permanentIf5xx(fmt.Errorf("RCPT TO: %w", err))
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("DATA: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("write message: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("send message: %w", err)
	}
	return c.Quit()
}

// permanentIf5xx treats SMTP 5xx answers and refused plaintext credentials as
// final; everything else may be transient.
func permanentIf5xx(err error) error {
	var te *textproto.Error
	if errors.As(err, &te) && te.Code >= 500 || strings.Contains(err.Error(), "unencrypted connection") {
		return permanent{err}
	}
	return err
}

func unwrapAll(err error) error {
	for {
		u := errors.Unwrap(err)
		if u == nil {
			return err
		}
		err = u
	}
}

func contains(xs []string, v string) bool {
	return slices.Contains(xs, v)
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("\r", " ", "\n", " ").Replace(s)), " ")
}

// buildMessage renders a UTF-8 plain text mail. Header values are single-line
// and the body is base64, so request fields cannot inject headers or lines.
func buildMessage(from string, to []string, ev Event, now time.Time) []byte {
	var body strings.Builder
	body.WriteString(ev.Title() + "\r\n\r\n")
	for _, f := range ev.fields() {
		body.WriteString(f[0] + ": " + oneLine(f[1]) + "\r\n")
	}
	if ev.URL != "" {
		body.WriteString("\r\nOpen in k12r: " + ev.URL + "\r\n")
	}
	var b strings.Builder
	h := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	h("From", oneLine(from))
	h("To", strings.Join(to, ", "))
	h("Subject", mime.QEncoding.Encode("utf-8", oneLine("[k12r] "+ev.Title())))
	h("Date", now.UTC().Format(time.RFC1123Z))
	h("Message-ID", "<"+ev.ID+"."+randomID(4)+"@k12r>")
	h("MIME-Version", "1.0")
	h("Content-Type", `text/plain; charset="utf-8"`)
	h("Content-Transfer-Encoding", "base64")
	b.WriteString("\r\n")
	enc := base64.StdEncoding.EncodeToString([]byte(body.String()))
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
	return []byte(b.String())
}
