package mail

import (
	"strings"
	"testing"
	"time"

	"github.com/slice-soft/ss-keel-core/config"
)

func TestConfigWithDefaults_AppliesExpectedDefaults(t *testing.T) {
	c := Config{}.withDefaults()
	if c.Provider != ProviderSMTP {
		t.Fatalf("Provider = %q, want smtp", c.Provider)
	}
	if c.Timeout != 10*time.Second {
		t.Fatalf("Timeout = %s, want 10s", c.Timeout)
	}
	if c.SMTP.Host != "localhost" || c.SMTP.Port != 1025 || c.SMTP.TLS != TLSAuto {
		t.Fatalf("SMTP defaults = %+v", c.SMTP)
	}
	if c.SendGrid.Region != RegionGlobal {
		t.Fatalf("SendGrid.Region = %q, want global", c.SendGrid.Region)
	}
}

func TestConfigWithDefaults_PreservesConfiguredValues(t *testing.T) {
	in := Config{
		Provider: ProviderSendGrid,
		From:     "Acme <noreply@acme.dev>",
		ReplyTo:  "help@acme.dev",
		Timeout:  3 * time.Second,
		SMTP:     SMTPConfig{Host: "smtp.acme.dev", Port: 587, TLS: TLSStartTLS},
		SendGrid: SendGridConfig{APIKey: "SG.x", Region: RegionEU, Sandbox: true},
	}
	out := in.withDefaults()
	if out.Provider != in.Provider || out.From != in.From || out.ReplyTo != in.ReplyTo ||
		out.Timeout != in.Timeout || out.SMTP != in.SMTP || out.SendGrid != in.SendGrid {
		t.Fatalf("withDefaults changed configured values:\n in=%+v\nout=%+v", in, out)
	}
}

func TestConfigWithDefaults_NormalizesCase(t *testing.T) {
	c := Config{Provider: " SendGrid ", SMTP: SMTPConfig{TLS: "STARTTLS"}, SendGrid: SendGridConfig{Region: "EU"}}.withDefaults()
	if c.Provider != ProviderSendGrid || c.SMTP.TLS != TLSStartTLS || c.SendGrid.Region != RegionEU {
		t.Fatalf("not normalized: %+v", c)
	}
}

func TestValidate(t *testing.T) {
	smtpOK := Config{From: "noreply@acme.dev"}
	sgOK := Config{Provider: ProviderSendGrid, From: "noreply@acme.dev", SendGrid: SendGridConfig{APIKey: "SG.x"}}

	cases := []struct {
		name    string
		cfg     Config
		wantErr string
	}{
		{"smtp ok", smtpOK, ""},
		{"sendgrid ok", sgOK, ""},
		{"unknown provider", Config{Provider: "ses", From: "a@b.dev"}, "mail.provider"},
		{"sendgrid without key", Config{Provider: ProviderSendGrid, From: "a@b.dev"}, "mail.sendgrid.api-key"},
		{"empty from", Config{}, "mail.from"},
		{"invalid from", Config{From: "no-at"}, "mail.from"},
		{"invalid reply-to", Config{From: "a@b.dev", ReplyTo: "nope"}, "mail.reply-to"},
		{"bad region", Config{Provider: ProviderSendGrid, From: "a@b.dev", SendGrid: SendGridConfig{APIKey: "k", Region: "us"}}, "mail.sendgrid.region"},
		{"bad tls", Config{From: "a@b.dev", SMTP: SMTPConfig{TLS: "ssl"}}, "mail.smtp.tls"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.withDefaults().validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("validate() = %v, want error mentioning %q", err, tc.wantErr)
			}
		})
	}
}

func TestParseAddress(t *testing.T) {
	name, email, err := parseAddress("Acme <noreply@acme.dev>")
	if err != nil || name != "Acme" || email != "noreply@acme.dev" {
		t.Fatalf("parseAddress = %q, %q, %v", name, email, err)
	}
	name, email, err = parseAddress("noreply@acme.dev")
	if err != nil || name != "" || email != "noreply@acme.dev" {
		t.Fatalf("parseAddress bare = %q, %q, %v", name, email, err)
	}
	if _, _, err := parseAddress("no-at"); err == nil {
		t.Fatal("expected error for invalid address")
	}
}

func TestConfig_LoadsFromProperties(t *testing.T) {
	t.Setenv("mail.provider", "sendgrid")
	t.Setenv("mail.from", "Acme <noreply@acme.dev>")
	t.Setenv("mail.timeout", "4s")
	t.Setenv("mail.smtp.host", "smtp.acme.dev")
	t.Setenv("mail.smtp.port", "2525")
	t.Setenv("mail.sendgrid.api-key", "SG.loaded")
	t.Setenv("mail.sendgrid.sandbox", "true")

	c, err := config.LoadConfig[Config]()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if c.Provider != "sendgrid" || c.From != "Acme <noreply@acme.dev>" || c.Timeout != 4*time.Second {
		t.Fatalf("top-level fields = %+v", c)
	}
	if c.SMTP.Host != "smtp.acme.dev" || c.SMTP.Port != 2525 {
		t.Fatalf("SMTP = %+v", c.SMTP)
	}
	if c.SendGrid.APIKey != "SG.loaded" || !c.SendGrid.Sandbox {
		t.Fatalf("SendGrid = %+v", c.SendGrid)
	}
}
