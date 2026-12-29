package smtp_test

import (
	"bufio"
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/smtp"
	"github.com/johnnycube/archivist/internal/app"
)

// server is an SMTP server that speaks no TLS and keeps what it is told.
type server struct {
	ln net.Listener
	mu sync.Mutex
	// commands are the lines the clients sent, data the messages.
	commands []string
	data     []string
}

func newServer(t *testing.T) *server {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &server{ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

func (s *server) port() int { return s.ln.Addr().(*net.TCPAddr).Port }

func (s *server) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(conn)
	say := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	say("220 test ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		s.mu.Lock()
		s.commands = append(s.commands, line)
		s.mu.Unlock()
		switch verb := strings.ToUpper(strings.SplitN(line, " ", 2)[0]); verb {
		case "EHLO", "HELO":
			say("250 test")
		case "DATA":
			say("354 go on")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			s.mu.Lock()
			s.data = append(s.data, b.String())
			s.mu.Unlock()
			say("250 queued")
		case "QUIT":
			say("221 bye")
			return
		case "STARTTLS", "AUTH":
			say("502 not here")
		default:
			say("250 ok")
		}
	}
}

func (s *server) seen() (commands, data []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...), append([]string(nil), s.data...)
}

func TestSendHandsTheMessageToTheServer(t *testing.T) {
	s := newServer(t)
	m, err := smtp.New(smtp.Config{Host: "127.0.0.1", Port: s.port(), From: "Archivist <archive@example.com>", TLS: smtp.TLSNone})
	if err != nil {
		t.Fatal(err)
	}
	err = m.Send(context.Background(), app.Mail{To: "me@example.com", Subject: "Reset your Archivist password", Text: "Open https://archive.example.com/reset-password#token=ABC\n"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	commands, data := s.seen()
	all := strings.Join(commands, "\n")
	if !strings.Contains(all, "MAIL FROM:<archive@example.com>") || !strings.Contains(all, "RCPT TO:<me@example.com>") {
		t.Errorf("envelope:\n%s", all)
	}
	if len(data) != 1 {
		t.Fatalf("%d messages", len(data))
	}
	// The sender's domain, not this machine's name, is what the mail shows.
	host, _ := os.Hostname()
	if !strings.Contains(all, "EHLO example.com") || !strings.Contains(data[0], "@example.com>\r\n") || (host != "" && strings.Contains(all+data[0], host)) {
		t.Errorf("greeting or message id:\n%s\n%s", all, data[0])
	}
	for _, want := range []string{"Subject: Reset your Archivist password", "To: <me@example.com>", `From: "Archivist" <archive@example.com>`, "Auto-Submitted: auto-generated", "Content-Type: text/plain", "reset-password#token=3DABC"} {
		if !strings.Contains(data[0], want) {
			t.Errorf("the message lacks %q:\n%s", want, data[0])
		}
	}
}

// What is no single address never becomes a header or a second recipient.
func TestSendRefusesWhatIsNoAddress(t *testing.T) {
	s := newServer(t)
	m, err := smtp.New(smtp.Config{Host: "127.0.0.1", Port: s.port(), From: "archive@example.com", TLS: smtp.TLSNone})
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"", "not an address", "a@example.com\r\nBcc: b@example.com", "a@example.com, b@example.com"} {
		if err := m.Send(context.Background(), app.Mail{To: to, Subject: "s", Text: "t"}); err == nil {
			t.Errorf("Send to %q succeeded", to)
		}
	}
	if err := m.Send(context.Background(), app.Mail{To: "me@example.com", Subject: "one\r\nBcc: b@example.com", Text: "t"}); err != nil {
		t.Fatal(err)
	}
	commands, data := s.seen()
	if n := strings.Count(strings.Join(commands, "\n"), "RCPT TO:"); n != 1 {
		t.Errorf("%d recipients; want 1", n)
	}
	if len(data) != 1 || strings.Contains(data[0], "\nBcc:") {
		t.Errorf("a subject became a header:\n%v", data)
	}
}

// The default asks for STARTTLS and sends nothing to a server without it.
func TestSendRefusesAServerWithoutTLS(t *testing.T) {
	s := newServer(t)
	for _, mode := range []string{"", smtp.TLSStartTLS} {
		m, err := smtp.New(smtp.Config{Host: "127.0.0.1", Port: s.port(), From: "archive@example.com", Username: "u", Password: "the-secret", TLS: mode})
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Send(context.Background(), app.Mail{To: "me@example.com", Subject: "s", Text: "t"}); err == nil {
			t.Errorf("TLS %q: sent over a connection without TLS", mode)
		} else if strings.Contains(err.Error(), "the-secret") {
			t.Errorf("the error repeats the password: %v", err)
		}
	}
	commands, data := s.seen()
	for _, c := range commands {
		if up := strings.ToUpper(c); strings.HasPrefix(up, "AUTH") || strings.HasPrefix(up, "MAIL") {
			t.Errorf("sent %q without TLS", c)
		}
	}
	if len(data) != 0 {
		t.Error("a message was sent")
	}
}

func TestSendHonoursTheContext(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0") // accepts, then says nothing
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	m, err := smtp.New(smtp.Config{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, From: "archive@example.com", TLS: smtp.TLSNone})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := m.Send(ctx, app.Mail{To: "me@example.com", Subject: "s", Text: "t"}); err == nil {
		t.Error("Send to a silent server succeeded")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("Send took %v after its context ended", took)
	}
}

func TestNewChecksTheConfiguration(t *testing.T) {
	ok := smtp.Config{Host: "mail.example.com", From: "archive@example.com"}
	if _, err := smtp.New(ok); err != nil {
		t.Fatalf("a minimal configuration: %v", err)
	}
	for name, change := range map[string]func(*smtp.Config){
		"no host":                     func(c *smtp.Config) { c.Host = "" },
		"a host with a port":          func(c *smtp.Config) { c.Host = "mail.example.com:587" },
		"a URL as host":               func(c *smtp.Config) { c.Host = "smtp://mail.example.com" },
		"no sender":                   func(c *smtp.Config) { c.From = "" },
		"a sender that is no address": func(c *smtp.Config) { c.From = "Archivist" },
		"a port out of range":         func(c *smtp.Config) { c.Port = 70000 },
		"a username alone":            func(c *smtp.Config) { c.Username = "u" },
		"a password alone":            func(c *smtp.Config) { c.Password = "p" },
		"an unknown TLS mode":         func(c *smtp.Config) { c.TLS = "ssl3" },
		"credentials without TLS":     func(c *smtp.Config) { c.TLS, c.Username, c.Password = smtp.TLSNone, "u", "p" },
	} {
		c := ok
		change(&c)
		if _, err := smtp.New(c); err == nil {
			t.Errorf("%s: accepted", name)
		} else if c.Password != "" && strings.Contains(err.Error(), strconv.Quote(c.Password)) {
			t.Errorf("%s: the error repeats the password", name)
		}
	}
	for _, mode := range []string{smtp.TLSStartTLS, smtp.TLSImplicit, smtp.TLSNone} {
		c := ok
		c.TLS = mode
		if _, err := smtp.New(c); err != nil {
			t.Errorf("TLS %s: %v", mode, err)
		}
	}
}
