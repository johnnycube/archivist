// Package smtp is the app.Mailer that hands mail to an SMTP server
// (github.com/wneessen/go-mail).
package smtp

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/wneessen/go-mail"

	"github.com/johnnycube/archivist/internal/app"
)

// How the connection to the server is protected.
const (
	// TLSStartTLS upgrades the connection with STARTTLS and refuses a server
	// that does not offer it (the default; port 587).
	TLSStartTLS = "starttls"
	// TLSImplicit speaks TLS from the first byte (port 465).
	TLSImplicit = "tls"
	// TLSNone sends in the clear (port 25): for a relay on the same host or
	// network only. Refused together with a username.
	TLSNone = "none"
)

// sendTimeout bounds one connection attempt and each command after it. A
// context deadline that is nearer takes its place.
const sendTimeout = 15 * time.Second

// Config is what the Mailer needs to know about the server.
type Config struct {
	Host string
	// Port, or 0 for the usual port of TLS.
	Port int
	// Username and Password authenticate at the server; both empty = none.
	Username string
	Password string
	// From is the sender: an address, or "Name <address>".
	From string
	// TLS is TLSStartTLS (also when empty), TLSImplicit or TLSNone.
	TLS string
}

// Mailer sends through one SMTP server, with a connection per message: the
// server sends a mail now and then, not a stream of them.
type Mailer struct {
	host string
	from string
	// domain is the sender's: what the server is greeted with and what
	// message ids end in, instead of this machine's host name.
	domain string
	opts   []mail.Option
}

var _ app.Mailer = (*Mailer)(nil)

// New checks cfg and returns its Mailer. It does not connect: a mail server
// that is down must not keep the server from starting.
func New(cfg Config) (*Mailer, error) {
	if cfg.Host == "" || strings.ContainsAny(cfg.Host, " /:") && !strings.Contains(cfg.Host, "::") {
		return nil, errors.New("the host is missing or is not a host name (the port has its own setting)")
	}
	from, err := netmail.ParseAddress(cfg.From)
	if err != nil {
		return nil, errors.New("the sender is missing or is not an address like archivist@example.com")
	}
	domain := from.Address[strings.LastIndexByte(from.Address, '@')+1:]
	if cfg.Port < 0 || cfg.Port > 65535 {
		return nil, errors.New("the port is out of range")
	}
	if (cfg.Username == "") != (cfg.Password == "") {
		return nil, errors.New("a username needs a password and the other way round")
	}
	opts := []mail.Option{mail.WithTimeout(sendTimeout), mail.WithHELO(domain)}
	port := cfg.Port
	switch cfg.TLS {
	case "", TLSStartTLS:
		opts = append(opts, mail.WithTLSPolicy(mail.TLSMandatory))
		port = orPort(port, 587)
	case TLSImplicit:
		opts = append(opts, mail.WithSSL())
		port = orPort(port, 465)
	case TLSNone:
		if cfg.Username != "" {
			return nil, errors.New("no credentials over a connection without TLS")
		}
		opts = append(opts, mail.WithTLSPolicy(mail.NoTLS))
		port = orPort(port, 25)
	default:
		return nil, fmt.Errorf("TLS is %q; want %s, %s or %s", cfg.TLS, TLSStartTLS, TLSImplicit, TLSNone)
	}
	opts = append(opts, mail.WithPort(port))
	if cfg.Username != "" {
		opts = append(opts, mail.WithSMTPAuth(mail.SMTPAuthAutoDiscover), mail.WithUsername(cfg.Username), mail.WithPassword(cfg.Password))
	}
	// Built once here so that a setting the library refuses is a boot error.
	if _, err := mail.NewClient(cfg.Host, opts...); err != nil {
		return nil, err
	}
	return &Mailer{host: cfg.Host, from: cfg.From, domain: domain, opts: opts}, nil
}

func orPort(port, usual int) int {
	if port == 0 {
		return usual
	}
	return port
}

// Send hands m to the server. Addresses and subject go through the library's
// header encoding; an address it cannot parse is an error, not a header.
func (m *Mailer) Send(ctx context.Context, msg app.Mail) error {
	out := mail.NewMsg()
	if err := out.From(m.from); err != nil {
		return fmt.Errorf("smtp: sender: %w", err)
	}
	if err := out.To(msg.To); err != nil {
		return fmt.Errorf("smtp: recipient: %w", err)
	}
	out.Subject(msg.Subject)
	out.SetBodyString(mail.TypeTextPlain, msg.Text)
	// Automatic mail: no out-of-office answers to it (RFC 3834).
	out.SetGenHeader("Auto-Submitted", "auto-generated")
	out.SetMessageIDWithValue(rand.Text() + "@" + m.domain)
	// The library bounds the dial by ctx but each command by its own
	// timeout: a deadline that is nearer becomes that timeout.
	opts := m.opts
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < sendTimeout {
		opts = append(opts[:len(opts):len(opts)], mail.WithTimeout(max(time.Until(deadline), time.Millisecond)))
	}
	client, err := mail.NewClient(m.host, opts...)
	if err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	if err := client.DialAndSendWithContext(ctx, out); err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	return nil
}
