// Package mail sends one plain-text email over SMTP, always over TLS with a
// verified certificate.
// Issue: DEV-Johnstocker/chatwoot#1
package mail

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

// SMTP is one mail server and the sender to use on it. Port 465 speaks TLS from
// the first byte; every other port must offer STARTTLS.
type SMTP struct {
	Addr     string // host:port
	Username string // empty: no authentication
	Password string
	From     string // "Pronto <no-reply@example.com>" or a bare address

	tlsConfig *tls.Config // tests trust their own certificate
}

// Send sends one email, within ctx. Its errors are safe to log: they carry
// neither the addresses nor the server's words, which can quote them.
func (m SMTP) Send(ctx context.Context, to, subject, body string) error {
	return m.send(ctx, implicitTLS(m.Addr), to, subject, body)
}

func implicitTLS(addr string) bool {
	_, port, err := net.SplitHostPort(addr)
	return err == nil && port == "465"
}

func (m SMTP) send(ctx context.Context, implicit bool, to, subject, body string) error {
	// A line break in a header would let its value add headers of its own.
	if strings.ContainsAny(to+subject+m.From, "\r\n") {
		return errors.New("mail: line break in a header value")
	}
	rcpt, err := netmail.ParseAddress(to)
	if err != nil || rcpt.Address != to {
		return errors.New("mail: the recipient is not one email address")
	}
	from, err := netmail.ParseAddress(m.From)
	if err != nil {
		return errors.New("mail: the sender is not an email address")
	}
	msg, err := message(from, to, subject, body)
	if err != nil {
		return fmt.Errorf("mail: message: %w", err)
	}
	if step, err := m.deliver(ctx, implicit, from.Address, to, msg); err != nil {
		return failed(ctx, step, err)
	}
	return nil
}

// deliver runs one SMTP conversation, naming the step that failed.
func (m SMTP) deliver(ctx context.Context, implicit bool, from, to string, msg []byte) (step string, err error) {
	host, _, err := net.SplitHostPort(m.Addr)
	if err != nil {
		return "address", err
	}
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if m.tlsConfig != nil {
		config = m.tlsConfig.Clone()
	}
	config.ServerName, config.MinVersion = host, tls.VersionTLS12 // also over a test's config

	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", m.Addr)
	if err != nil {
		return "connect", err
	}
	// Closing is what ends a read or write when ctx ends.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	defer conn.Close()

	if implicit {
		conn = tls.Client(conn, config)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return "greeting", err
	}
	if !implicit {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return "starttls", errors.New("the server does not offer it")
		}
		if err := c.StartTLS(config); err != nil {
			return "starttls", err
		}
	}
	if m.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", m.Username, m.Password, host)); err != nil {
			return "auth", err
		}
	}
	if err := c.Mail(from); err != nil {
		return "sender", err
	}
	if err := c.Rcpt(to); err != nil {
		return "recipient", err
	}
	w, err := c.Data()
	if err != nil {
		return "data", err
	}
	if _, err := w.Write(msg); err != nil {
		return "data", err
	}
	if err := w.Close(); err != nil {
		return "data", err
	}
	_ = c.Quit() // the message is accepted already
	return "", nil
}

// failed words an error without anything the server said.
func failed(ctx context.Context, step string, err error) error {
	var answer *textproto.Error
	var garbled textproto.ProtocolError
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("mail: %s: %w", step, ctx.Err())
	case errors.As(err, &answer):
		return fmt.Errorf("mail: %s: server answered %d", step, answer.Code)
	case errors.As(err, &garbled):
		return fmt.Errorf("mail: %s: server answer not understood", step)
	}
	return fmt.Errorf("mail: %s: %w", step, err)
}

// message writes the email. Subject and body may be Thai: the subject as
// RFC 2047 words, the body quoted-printable, which keeps every line short.
func message(from *netmail.Address, to, subject, body string) ([]byte, error) {
	var b strings.Builder
	_, domain, _ := strings.Cut(from.Address, "@")
	// One encoded word per header line, the first below "Subject:" so that line
	// stays short too.
	encoded := mime.BEncoding.Encode("UTF-8", subject)
	if encoded != subject {
		encoded = "\r\n " + strings.ReplaceAll(encoded, "?= =?", "?=\r\n =?")
	}
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\n",
		from, to, encoded, time.Now().Format(time.RFC1123Z), strings.ToLower(rand.Text()), domain)
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	w := quotedprintable.NewWriter(&b)
	if _, err := w.Write([]byte(body)); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}
