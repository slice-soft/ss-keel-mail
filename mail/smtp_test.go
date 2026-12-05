package mail

import (
	"bufio"
	"context"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/slice-soft/ss-keel-core/contracts"
)

// fakeSMTP is a minimal plaintext SMTP server: it accepts any sender and
// recipient and records the DATA of each message. No STARTTLS, no AUTH.
type fakeSMTP struct {
	ln    net.Listener
	mu    sync.Mutex
	conns int
	rcpts []string
	data  []string

	// rcptReply, when set, answers RCPT TO instead of "250 ok".
	rcptReply string
	// stallOnMail makes the server stop answering after MAIL FROM.
	stallOnMail bool
}

func startFakeSMTP(t *testing.T) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSMTP{ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns++
			s.mu.Unlock()
			go s.serve(c)
		}
	}()
	return s
}

func (s *fakeSMTP) port() int { return s.ln.Addr().(*net.TCPAddr).Port }

func (s *fakeSMTP) snapshot() (conns int, rcpts, data []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns, append([]string(nil), s.rcpts...), append([]string(nil), s.data...)
}

func (s *fakeSMTP) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	w := func(line string) { _, _ = c.Write([]byte(line + "\r\n")) }
	w("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			w("250-fake")
			w("250 8BITMIME")
		case strings.HasPrefix(cmd, "MAIL FROM"):
			if s.stallOnMail {
				_, _ = r.ReadString('\n') // block until the client gives up
				return
			}
			w("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO"):
			s.mu.Lock()
			s.rcpts = append(s.rcpts, strings.TrimSpace(line[len("RCPT TO:"):]))
			s.mu.Unlock()
			if s.rcptReply != "" {
				w(s.rcptReply)
				continue
			}
			w("250 ok")
		case cmd == "DATA":
			w("354 go ahead")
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
			w("250 queued")
		case cmd == "RSET", cmd == "NOOP":
			w("250 ok")
		case cmd == "QUIT":
			w("221 bye")
			return
		default:
			w("502 not implemented")
		}
	}
}

func newTestSMTP(t *testing.T, srv *fakeSMTP) *SMTP {
	t.Helper()
	s, err := NewSMTP(Config{
		From: "Acme <noreply@acme.dev>",
		SMTP: SMTPConfig{Host: "127.0.0.1", Port: srv.port(), TLS: TLSNone},
	})
	if err != nil {
		t.Fatalf("NewSMTP: %v", err)
	}
	return s
}

func TestSMTPSend_Multipart(t *testing.T) {
	srv := startFakeSMTP(t)
	s := newTestSMTP(t, srv)
	res, err := s.Send(context.Background(), contracts.Mail{
		To:          []string{"Ana <ana@example.com>"},
		BCC:         []string{"audit@example.com"},
		Subject:     "Welcome",
		TextBody:    "plain body",
		HTMLBody:    "<p>html body</p>",
		Attachments: []contracts.MailAttachment{{Filename: "a.txt", ContentType: "text/plain", Data: []byte("x")}},
		Headers:     map[string]string{"X-Request-ID": "r1"},
		Tags:        []string{"welcome", "onboarding"},
		Metadata:    map[string]string{"user_id": "u1"},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	_, rcpts, data := srv.snapshot()
	if len(data) != 1 {
		t.Fatalf("got %d messages", len(data))
	}
	if len(rcpts) != 2 {
		t.Fatalf("RCPT TO = %v, want To and BCC", rcpts)
	}
	msg := data[0]
	for _, want := range []string{
		`From: "Acme" <noreply@acme.dev>`,
		"Subject: Welcome",
		"plain body",
		"<p>html body</p>",
		`filename="a.txt"`,
		"X-Request-ID: r1",
		"X-Keel-Tags: welcome,onboarding",
		"X-Keel-Meta-user_id: u1",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message misses %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "audit@example.com") {
		t.Fatal("BCC must not appear in the message headers")
	}
	if res.ID == "" || !strings.Contains(msg, "Message-ID: "+res.ID) {
		t.Fatalf("result ID %q not in message:\n%s", res.ID, msg)
	}
	if !strings.HasSuffix(strings.Trim(res.ID, "<>"), "@acme.dev") {
		t.Fatalf("Message-ID %q should use the sender's domain", res.ID)
	}
}

func TestSMTPSend_DefaultContentType(t *testing.T) {
	srv := startFakeSMTP(t)
	s := newTestSMTP(t, srv)
	_, err := s.Send(context.Background(), contracts.Mail{
		To: []string{"a@example.com"}, Subject: "s", TextBody: "t",
		Attachments: []contracts.MailAttachment{{Filename: "blob.bin", Data: []byte{1, 2}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, data := srv.snapshot()
	if !strings.Contains(data[0], "application/octet-stream") {
		t.Fatalf("attachment without type should be application/octet-stream:\n%s", data[0])
	}
}

func TestSMTPSend_NoRecipients(t *testing.T) {
	srv := startFakeSMTP(t)
	s := newTestSMTP(t, srv)
	if _, err := s.Send(context.Background(), contracts.Mail{Subject: "s", TextBody: "t"}); err == nil {
		t.Fatal("expected an error without recipients")
	}
	if conns, _, _ := srv.snapshot(); conns != 0 {
		t.Fatalf("server got %d connections, want 0", conns)
	}
}

func TestSMTPSend_UnreachableHostRespectsTimeout(t *testing.T) {
	s, err := NewSMTP(Config{
		From:    "noreply@acme.dev",
		Timeout: 200 * time.Millisecond,
		SMTP:    SMTPConfig{Host: "10.255.255.1", Port: 25, TLS: TLSNone},
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = s.Send(context.Background(), contracts.Mail{To: []string{"a@example.com"}, Subject: "s", TextBody: "t"})
	if err == nil {
		t.Fatal("expected an error for an unreachable host")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("took %s, want under 2s", took)
	}
}

func TestSMTPSend_CancelledContext(t *testing.T) {
	srv := startFakeSMTP(t)
	s := newTestSMTP(t, srv)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Send(ctx, contracts.Mail{To: []string{"a@example.com"}, Subject: "s", TextBody: "t"}); err == nil {
		t.Fatal("expected an error with a cancelled context")
	}
}

func TestSMTPTLSPolicy(t *testing.T) {
	cases := []struct {
		cfg  SMTPConfig
		want tlsMode
	}{
		{SMTPConfig{Host: "localhost", TLS: TLSAuto}, tlsOpportunistic},
		{SMTPConfig{Host: "localhost", TLS: TLSAuto, Username: "u", Password: "p"}, tlsOpportunistic},
		{SMTPConfig{Host: "127.0.0.1", TLS: TLSAuto, Username: "u", Password: "p"}, tlsOpportunistic},
		{SMTPConfig{Host: "::1", TLS: TLSAuto, Username: "u", Password: "p"}, tlsOpportunistic},
		{SMTPConfig{Host: "smtp.acme.dev", TLS: TLSAuto}, tlsOpportunistic},
		{SMTPConfig{Host: "smtp.acme.dev", TLS: TLSAuto, Username: "u", Password: "p"}, tlsRequired},
		{SMTPConfig{Host: "smtp.acme.dev", TLS: TLSStartTLS}, tlsRequired},
		{SMTPConfig{Host: "smtp.acme.dev", TLS: TLSImplicit}, tlsImplicit},
		{SMTPConfig{Host: "smtp.acme.dev", TLS: TLSNone, Username: "u", Password: "p"}, tlsOff},
	}
	for _, tc := range cases {
		if got := tlsPolicy(tc.cfg); got != tc.want {
			t.Fatalf("tlsPolicy(%+v) = %v, want %v", tc.cfg, got, tc.want)
		}
	}
}

func TestSMTP_IsOnlyAMailer(t *testing.T) {
	srv := startFakeSMTP(t)
	var m any = newTestSMTP(t, srv)
	if _, ok := m.(contracts.ScheduledMailer); ok {
		t.Fatal("SMTP must not implement ScheduledMailer")
	}
	if _, ok := m.(contracts.TemplateMailer); ok {
		t.Fatal("SMTP must not implement TemplateMailer")
	}
}

func TestNewSMTP_RejectsInvalidConfig(t *testing.T) {
	if _, err := NewSMTP(Config{From: "a@acme.dev", SMTP: SMTPConfig{TLS: "ssl"}}); err == nil {
		t.Fatal("expected an error for an unknown TLS mode")
	}
	if _, err := NewSMTP(Config{From: "a@acme.dev", SMTP: SMTPConfig{Port: 70000}}); err == nil {
		t.Fatal("expected an error for an invalid port " + strconv.Itoa(70000))
	}
}

func TestSMTPSend_RejectsUnsafeHeaderNames(t *testing.T) {
	cases := []contracts.Mail{
		{Headers: map[string]string{"X-Evil\r\nBcc: victim@evil.com\r\nX-A": "v"}},
		{Headers: map[string]string{"From": "spoof@evil.com"}},
		{Headers: map[string]string{"content-type": "text/plain"}},
		{Headers: map[string]string{"X Space": "v"}},
		{Metadata: map[string]string{"a b:c": "v"}},
		{Metadata: map[string]string{"k\r\n": "v"}},
	}
	for _, m := range cases {
		srv := startFakeSMTP(t)
		s := newTestSMTP(t, srv)
		m.To, m.Subject, m.TextBody = []string{"a@example.com"}, "s", "t"
		if _, err := s.Send(context.Background(), m); err == nil {
			t.Fatalf("Send(headers=%q metadata=%q) = nil error", m.Headers, m.Metadata)
		}
		if conns, _, _ := srv.snapshot(); conns != 0 {
			t.Fatalf("server got %d connections for an unsafe header", conns)
		}
	}
}

func TestSMTPSend_CallerDeadlineCutsStalledServer(t *testing.T) {
	srv := startFakeSMTP(t)
	srv.stallOnMail = true
	s, err := NewSMTP(Config{
		From:    "noreply@acme.dev",
		Timeout: 3 * time.Second,
		SMTP:    SMTPConfig{Host: "127.0.0.1", Port: srv.port(), TLS: TLSNone},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := s.Send(ctx, contracts.Mail{To: []string{"a@example.com"}, Subject: "s", TextBody: "t"}); err == nil {
		t.Fatal("expected an error from a stalled server")
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("took %s; the caller's 150ms deadline was ignored", took)
	}
}

func TestSMTPSend_RejectedRecipientKeepsAddressOutOfLogsAndSpans(t *testing.T) {
	exp := withSpans(t)
	srv := startFakeSMTP(t)
	srv.rcptReply = "550 5.1.1 <secret.person@victim.dev>: Recipient address rejected"
	log := &fakeLogger{}
	s, err := NewSMTP(Config{
		From:   "noreply@acme.dev",
		Logger: log,
		SMTP:   SMTPConfig{Host: "127.0.0.1", Port: srv.port(), TLS: TLSNone},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Send(context.Background(), contracts.Mail{To: []string{"secret.person@victim.dev"}, Subject: "s", TextBody: "t"})
	if err == nil {
		t.Fatal("expected an error for a rejected recipient")
	}
	if !strings.Contains(err.Error(), "550") {
		t.Fatalf("caller error lost the reply: %v", err)
	}
	for _, l := range log.all() {
		if strings.Contains(l.msg, "victim.dev") {
			t.Fatalf("log leaks the recipient: %q", l.msg)
		}
	}
	for _, sp := range exp.GetSpans() {
		if strings.Contains(sp.Status.Description, "victim.dev") {
			t.Fatalf("span status leaks the recipient: %q", sp.Status.Description)
		}
		for _, ev := range sp.Events {
			for _, a := range ev.Attributes {
				if strings.Contains(a.Value.Emit(), "victim.dev") {
					t.Fatalf("span event leaks the recipient: %q", a.Value.Emit())
				}
			}
		}
	}
}
