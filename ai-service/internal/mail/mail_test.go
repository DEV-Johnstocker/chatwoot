package mail

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"mime"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"strings"
	"sync"
	"testing"
	"time"
)

// testTLS makes a certificate for 127.0.0.1 and a client config that trusts it.
func testTLS(t *testing.T) (server, client *tls.Config) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, &tls.Config{RootCAs: roots}
}

// smtpServer is just enough SMTP to receive one message.
type smtpServer struct {
	addr       string
	tls        *tls.Config
	implicit   bool // TLS from the first byte
	noStartTLS bool
	refuseRcpt bool
	silent     bool // accepts and never speaks

	mu       sync.Mutex
	commands []string // each with whether it came encrypted
	data     string
	accepted int
	done     sync.WaitGroup
}

func startSMTP(t *testing.T, s *smtpServer) *smtpServer {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.addr = l.Addr().String()
	s.done.Go(func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.accepted++
			s.mu.Unlock()
			s.done.Go(func() { s.serve(conn) })
		}
	})
	t.Cleanup(func() { _ = l.Close(); s.done.Wait() })
	return s
}

func (s *smtpServer) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	encrypted := s.implicit
	if s.implicit {
		conn = tls.Server(conn, s.tls)
	}
	r := bufio.NewReader(conn)
	say := func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }
	if s.silent {
		_, _ = r.ReadString('\n') // until the client hangs up
		return
	}
	say("220 test")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		s.mu.Lock()
		if encrypted {
			s.commands = append(s.commands, "tls "+line)
		} else {
			s.commands = append(s.commands, "plain "+line)
		}
		s.mu.Unlock()
		switch verb, _, _ := strings.Cut(strings.ToUpper(line), " "); verb {
		case "EHLO":
			if !encrypted && !s.noStartTLS {
				say("250-test")
				say("250 STARTTLS")
			} else {
				say("250-test")
				say("250 AUTH PLAIN")
			}
		case "STARTTLS":
			say("220 go")
			conn = tls.Server(conn, s.tls)
			r, encrypted = bufio.NewReader(conn), true
		case "AUTH":
			say("235 ok")
		case "RCPT":
			if s.refuseRcpt {
				say("550 no such user person@example.com")
			} else {
				say("250 ok")
			}
		case "DATA":
			say("354 go")
			var data strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				data.WriteString(strings.TrimPrefix(l, "."))
			}
			s.mu.Lock()
			s.data = data.String()
			s.mu.Unlock()
			say("250 ok")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (s *smtpServer) seen() (commands []string, data string, accepted int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...), s.data, s.accepted
}

func sender(s *smtpServer, client *tls.Config) SMTP {
	return SMTP{Addr: s.addr, Username: "user", Password: "smtp-secret", From: "Pronto <no-reply@example.com>", tlsConfig: client}
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return c
}

var (
	subject = "คำเชิญเข้าใช้งาน Pronto / Your Pronto invitation " + strings.Repeat("ยาว", 40)
	body    = strings.Repeat("ภาษาไทยที่ยาวมาก", 100) + "\n\n.a line that starts with a dot\nhttps://app.example.com/admin/welcome?t=abc_-123=\n"
)

// checkMessage reads the received message as a mail client would.
func checkMessage(t *testing.T, data string) {
	t.Helper()
	for line := range strings.SplitSeq(data, "\r\n") {
		if len(line) > 78 {
			t.Errorf("line of %d bytes: %q", len(line), line)
		}
		for _, b := range []byte(line) {
			if b > 126 {
				t.Fatalf("not 7-bit: %q", line)
			}
		}
	}
	m, err := netmail.ReadMessage(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	gotSubject, err := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	if err != nil || gotSubject != subject {
		t.Errorf("subject %q %v", gotSubject, err)
	}
	if m.Header.Get("To") != "person@example.com" || m.Header.Get("From") != `"Pronto" <no-reply@example.com>` ||
		m.Header.Get("Content-Type") != "text/plain; charset=UTF-8" || m.Header.Get("Content-Transfer-Encoding") != "quoted-printable" ||
		m.Header.Get("Mime-Version") != "1.0" || !strings.HasSuffix(m.Header.Get("Message-Id"), "@example.com>") {
		t.Errorf("headers %v", m.Header)
	}
	if _, err := m.Header.Date(); err != nil {
		t.Errorf("date: %v", err)
	}
	got, err := io.ReadAll(quotedprintable.NewReader(m.Body))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(got), "\r\n", "\n") != body {
		t.Errorf("body %q", got)
	}
}

func TestSMTP_Send(t *testing.T) {
	for _, implicit := range []bool{false, true} {
		// Arrange
		server, client := testTLS(t)
		s := startSMTP(t, &smtpServer{tls: server, implicit: implicit})

		// Act
		err := sender(s, client).send(ctx(t), implicit, "person@example.com", subject, body)

		// Assert
		if err != nil {
			t.Fatalf("implicit=%v: %v", implicit, err)
		}
		commands, data, _ := s.seen()
		auth := "AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00user\x00smtp-secret"))
		var authed bool
		for _, c := range commands {
			authed = authed || c == "tls "+auth
			if strings.HasPrefix(c, "plain ") && !strings.HasPrefix(c, "plain EHLO") && c != "plain STARTTLS" {
				t.Errorf("implicit=%v: sent before TLS: %q", implicit, c)
			}
		}
		if !authed {
			t.Errorf("implicit=%v: no AUTH over TLS in %q", implicit, commands)
		}
		checkMessage(t, data)
	}
}

func TestImplicitTLS(t *testing.T) {
	for addr, want := range map[string]bool{"smtp.example.com:465": true, "smtp.example.com:587": false, "smtp.example.com:25": false, "[::1]:465": true} {
		// Act and Assert
		if got := implicitTLS(addr); got != want {
			t.Errorf("%s: %v", addr, got)
		}
	}
}

func TestSMTP_RequiresTLS(t *testing.T) {
	// Arrange
	server, client := testTLS(t)
	s := startSMTP(t, &smtpServer{tls: server, noStartTLS: true})

	// Act
	err := sender(s, client).Send(ctx(t), "person@example.com", "s", "b")

	// Assert
	if err == nil {
		t.Fatal("sent without TLS")
	}
	commands, data, _ := s.seen()
	for _, c := range commands {
		if !strings.HasPrefix(c, "plain EHLO") {
			t.Errorf("sent %q to a server without STARTTLS", c)
		}
	}
	if data != "" {
		t.Fatal("message sent")
	}
}

func TestSMTP_VerifiesTheCertificate(t *testing.T) {
	for _, implicit := range []bool{false, true} {
		// Arrange: the certificate is not one the system trusts.
		server, _ := testTLS(t)
		s := startSMTP(t, &smtpServer{tls: server, implicit: implicit})

		// Act
		err := sender(s, nil).send(ctx(t), implicit, "person@example.com", "s", "b")

		// Assert
		var unknown x509.UnknownAuthorityError
		var verify *tls.CertificateVerificationError
		if !errors.As(err, &unknown) && !errors.As(err, &verify) {
			t.Fatalf("implicit=%v: %v", implicit, err)
		}
		commands, data, _ := s.seen()
		for _, c := range commands {
			if strings.Contains(c, "AUTH") {
				t.Fatalf("password sent: %q", c)
			}
		}
		if data != "" {
			t.Fatal("message sent")
		}
	}
}

func TestSMTP_RefusesHeaderInjection(t *testing.T) {
	// Arrange
	server, client := testTLS(t)
	s := startSMTP(t, &smtpServer{tls: server})
	good := sender(s, client)
	badFrom := good
	badFrom.From = "no-reply@example.com\r\nBcc: other@example.com"
	for name, c := range map[string]struct {
		m           SMTP
		to, subject string
	}{
		"recipient":        {good, "person@example.com\r\nBcc: other@example.com", "s"},
		"recipient LF":     {good, "person@example.com\nother", "s"},
		"two recipients":   {good, "person@example.com, other@example.com", "s"},
		"not an address":   {good, "person", "s"},
		"subject":          {good, "person@example.com", "s\r\nBcc: other@example.com"},
		"subject CR":       {good, "person@example.com", "ก\rBcc: other@example.com"},
		"from":             {badFrom, "person@example.com", "s"},
		"from not address": {SMTP{Addr: s.addr, From: "nobody", tlsConfig: client}, "person@example.com", "s"},
	} {
		// Act
		err := c.m.Send(ctx(t), c.to, c.subject, "body")

		// Assert
		if err == nil || strings.Contains(err.Error(), "@") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, data, accepted := s.seen(); data != "" || accepted != 0 {
		t.Fatalf("something was sent: %d connections", accepted)
	}
}

func TestSMTP_ErrorsCarryNoServerText(t *testing.T) {
	// Arrange: the server quotes the address when it refuses it.
	server, client := testTLS(t)
	s := startSMTP(t, &smtpServer{tls: server, refuseRcpt: true})

	// Act
	err := sender(s, client).Send(ctx(t), "person@example.com", "s", "b")

	// Assert: callers log this.
	if err == nil || !strings.Contains(err.Error(), "550") || strings.Contains(err.Error(), "person") {
		t.Fatalf("%v", err)
	}
}

func TestSMTP_HonoursTheDeadline(t *testing.T) {
	// Arrange
	s := startSMTP(t, &smtpServer{silent: true})
	c, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()

	// Act
	err := sender(s, nil).Send(c, "person@example.com", "s", "b")

	// Assert
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
}
