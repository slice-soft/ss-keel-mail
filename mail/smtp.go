package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	gomail "github.com/wneessen/go-mail"

	"github.com/slice-soft/ss-keel-core/contracts"
)

// tlsMode is the TLS behaviour resolved from mail.smtp.tls.
type tlsMode int

const (
	tlsOpportunistic tlsMode = iota // STARTTLS when offered
	tlsRequired                     // STARTTLS or fail
	tlsImplicit                     // TLS from the first byte
	tlsOff                          // never TLS
)

func (m tlsMode) String() string {
	return [...]string{"opportunistic", "required", "implicit", "off"}[m]
}

// tlsPolicy resolves mail.smtp.tls. "auto" requires STARTTLS when there are
// credentials and the host is not the local machine, so a password never
// travels in clear text to a remote server.
func tlsPolicy(c SMTPConfig) tlsMode {
	switch c.TLS {
	case TLSStartTLS:
		return tlsRequired
	case TLSImplicit:
		return tlsImplicit
	case TLSNone:
		return tlsOff
	}
	if c.Username != "" && !isLocalHost(c.Host) {
		return tlsRequired
	}
	return tlsOpportunistic
}

func isLocalHost(host string) bool {
	switch strings.ToLower(strings.Trim(host, "[]")) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// SMTP sends through any SMTP server: Mailpit locally, Gmail, or the SMTP
// relay of a provider. It implements contracts.Mailer only: SMTP has no
// templates or scheduling.
type SMTP struct {
	cfg Config
	obs *observer
}

// NewSMTP returns the SMTP transport. cfg.Provider is ignored.
func NewSMTP(cfg Config) (*SMTP, error) {
	cfg.Provider = ProviderSMTP
	cfg = cfg.withDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &SMTP{cfg: cfg, obs: newObserver(cfg, ProviderSMTP)}, nil
}

// Send implements contracts.Mailer. It opens one connection per message.
// The result ID is the Message-ID header it generates.
func (s *SMTP) Send(ctx context.Context, m contracts.Mail) (contracts.SendResult, error) {
	rcpts, err := recipients(m.To, m.CC, m.BCC)
	if err != nil {
		return contracts.SendResult{}, err
	}
	if err := checkHeaders(m.Headers, m.Metadata); err != nil {
		return contracts.SendResult{}, err
	}
	msg, id, err := s.buildMessage(m)
	if err != nil {
		return contracts.SendResult{}, err
	}
	info := opInfo{Recipients: rcpts, Subject: m.Subject, Attachments: attachmentNames(m.Attachments)}
	return s.obs.do(ctx, opSend, info, func(ctx context.Context) (contracts.SendResult, error) {
		// go-mail uses ctx only to dial; each later SMTP command is bounded
		// by the client timeout. Use what is left of ctx (the caller's
		// deadline or mail.timeout, whichever comes first) and close the
		// connection when ctx ends, so a stalled server cannot outlive it.
		timeout := s.cfg.Timeout
		if dl, ok := ctx.Deadline(); ok {
			timeout = time.Until(dl)
		}
		if timeout <= 0 {
			return contracts.SendResult{}, ctx.Err()
		}
		client, err := s.client(timeout)
		if err != nil {
			return contracts.SendResult{}, err
		}
		stop := context.AfterFunc(ctx, func() { _ = client.Close() })
		defer stop()
		if err := client.DialAndSendWithContext(ctx, msg); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return contracts.SendResult{}, fmt.Errorf("ss-keel-mail: smtp %s:%d: %w", s.cfg.SMTP.Host, s.cfg.SMTP.Port, ctxErr)
			}
			return contracts.SendResult{}, fmt.Errorf("ss-keel-mail: smtp %s:%d: %w", s.cfg.SMTP.Host, s.cfg.SMTP.Port, err)
		}
		return contracts.SendResult{ID: id}, nil
	})
}

func (s *SMTP) client(timeout time.Duration) (*gomail.Client, error) {
	c := s.cfg.SMTP
	opts := []gomail.Option{
		gomail.WithPort(c.Port),
		gomail.WithTimeout(timeout),
	}
	switch tlsPolicy(c) {
	case tlsRequired:
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSMandatory))
	case tlsImplicit:
		opts = append(opts, gomail.WithSSL())
	case tlsOff:
		opts = append(opts, gomail.WithTLSPolicy(gomail.NoTLS))
	default:
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSOpportunistic))
	}
	if c.Username != "" {
		opts = append(opts,
			gomail.WithSMTPAuth(gomail.SMTPAuthAutoDiscover),
			gomail.WithUsername(c.Username),
			gomail.WithPassword(c.Password),
		)
	}
	client, err := gomail.NewClient(c.Host, opts...)
	if err != nil {
		return nil, fmt.Errorf("ss-keel-mail: smtp client: %w", err)
	}
	return client, nil
}

func (s *SMTP) buildMessage(m contracts.Mail) (*gomail.Msg, string, error) {
	msg := gomail.NewMsg(gomail.WithNoDefaultUserAgent())

	from := orDefault(m.From, s.cfg.From)
	name, addr, err := parseAddress(from)
	if err != nil {
		return nil, "", fmt.Errorf("ss-keel-mail: invalid from %q: %w", from, err)
	}
	if err := msg.FromFormat(name, addr); err != nil {
		return nil, "", fmt.Errorf("ss-keel-mail: invalid from %q: %w", from, err)
	}
	if err := setAddresses(msg.To, m.To); err != nil {
		return nil, "", err
	}
	if err := setAddresses(msg.Cc, m.CC); err != nil {
		return nil, "", err
	}
	if err := setAddresses(msg.Bcc, m.BCC); err != nil {
		return nil, "", err
	}
	if rt := orDefault(m.ReplyTo, s.cfg.ReplyTo); rt != "" {
		if err := msg.ReplyTo(rt); err != nil {
			return nil, "", fmt.Errorf("ss-keel-mail: invalid reply-to %q: %w", rt, err)
		}
	}
	msg.Subject(m.Subject)
	msg.SetDate()

	switch {
	case m.TextBody != "" && m.HTMLBody != "":
		msg.SetBodyString(gomail.TypeTextPlain, m.TextBody)
		msg.AddAlternativeString(gomail.TypeTextHTML, m.HTMLBody)
	case m.HTMLBody != "":
		msg.SetBodyString(gomail.TypeTextHTML, m.HTMLBody)
	default:
		msg.SetBodyString(gomail.TypeTextPlain, m.TextBody)
	}

	for _, a := range m.Attachments {
		if err := msg.AttachReader(a.Filename, bytes.NewReader(a.Data), gomail.WithFileContentType(gomail.ContentType(contentType(a)))); err != nil {
			return nil, "", fmt.Errorf("ss-keel-mail: attach %q: %w", a.Filename, err)
		}
	}

	for _, k := range sortedKeys(m.Headers) {
		msg.SetGenHeader(gomail.Header(k), m.Headers[k])
	}
	if len(m.Tags) > 0 {
		msg.SetGenHeader("X-Keel-Tags", strings.Join(m.Tags, ","))
	}
	for _, k := range sortedKeys(m.Metadata) {
		msg.SetGenHeader(gomail.Header("X-Keel-Meta-"+k), m.Metadata[k])
	}

	idValue, err := messageID(addr)
	if err != nil {
		return nil, "", err
	}
	msg.SetMessageIDWithValue(idValue)
	return msg, "<" + idValue + ">", nil
}

func setAddresses(set func(...string) error, addrs []string) error {
	if len(addrs) == 0 {
		return nil
	}
	if err := set(addrs...); err != nil {
		return fmt.Errorf("ss-keel-mail: invalid recipient: %w", err)
	}
	return nil
}

// messageID returns "<random>@<sender domain>" without the angle brackets.
func messageID(from string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("ss-keel-mail: message id: %w", err)
	}
	domain := "localhost"
	if at := strings.LastIndex(from, "@"); at >= 0 && at < len(from)-1 {
		domain = from[at+1:]
	}
	return hex.EncodeToString(b[:]) + "@" + domain, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
