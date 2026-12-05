package mail

import (
	"fmt"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/slice-soft/ss-keel-core/contracts"
)

// Providers.
const (
	ProviderSMTP     = "smtp"
	ProviderSendGrid = "sendgrid"
)

// SMTP TLS modes (mail.smtp.tls).
const (
	// TLSAuto uses STARTTLS when the server offers it. With credentials and a
	// host other than localhost it requires STARTTLS, so a password is never
	// sent in clear text.
	TLSAuto = "auto"
	// TLSStartTLS requires STARTTLS.
	TLSStartTLS = "starttls"
	// TLSImplicit connects over TLS from the start (port 465).
	TLSImplicit = "tls"
	// TLSNone never uses TLS (local tools such as Mailpit).
	TLSNone = "none"
)

// SendGrid regions (mail.sendgrid.region).
const (
	RegionGlobal = "global"
	RegionEU     = "eu"
)

// Config configures the mailer. The keel tags map application.properties
// keys, so config.MustLoadConfig[mail.Config]() fills it. Only the block of
// the selected provider is used.
type Config struct {
	// Provider selects the transport: "smtp" (default) or "sendgrid".
	Provider string `keel:"mail.provider"`
	// From is the default sender, "noreply@acme.dev" or
	// "Acme <noreply@acme.dev>". Used when a message has no From.
	From string `keel:"mail.from"`
	// ReplyTo is the default reply address. Optional.
	ReplyTo string `keel:"mail.reply-to"`
	// Timeout caps each provider call, on top of the caller's context.
	// Default 10s.
	Timeout time.Duration `keel:"mail.timeout"`
	// DisableTracing turns off the OpenTelemetry span of each operation.
	DisableTracing bool `keel:"mail.disable-tracing"`

	SMTP     SMTPConfig
	SendGrid SendGridConfig

	// Logger receives failures (Warn) and sends (Debug). Optional.
	Logger contracts.Logger
}

// SMTPConfig configures the SMTP transport. The defaults point at Mailpit
// (localhost:1025).
type SMTPConfig struct {
	Host     string `keel:"mail.smtp.host"`
	Port     int    `keel:"mail.smtp.port"`
	Username string `keel:"mail.smtp.username"`
	Password string `keel:"mail.smtp.password"`
	// TLS is "auto" (default), "starttls", "tls" or "none".
	TLS string `keel:"mail.smtp.tls"`
}

// SendGridConfig configures the SendGrid transport (v3 Web API).
type SendGridConfig struct {
	APIKey string `keel:"mail.sendgrid.api-key"`
	// Region is "global" (api.sendgrid.com, default) or "eu"
	// (api.eu.sendgrid.com, for EU subusers).
	Region string `keel:"mail.sendgrid.region"`
	// Sandbox validates requests without delivering them
	// (mail_settings.sandbox_mode).
	Sandbox bool `keel:"mail.sendgrid.sandbox"`
	// BaseURL overrides the API URL (tests). Not read from properties.
	BaseURL string `keel:"-"`
}

const defaultTimeout = 10 * time.Second

func (c Config) withDefaults() Config {
	c.Provider = strings.ToLower(strings.TrimSpace(c.Provider))
	if c.Provider == "" {
		c.Provider = ProviderSMTP
	}
	c.From = strings.TrimSpace(c.From)
	c.ReplyTo = strings.TrimSpace(c.ReplyTo)
	if c.Timeout <= 0 {
		c.Timeout = defaultTimeout
	}

	c.SMTP.Host = strings.TrimSpace(c.SMTP.Host)
	if c.SMTP.Host == "" {
		c.SMTP.Host = "localhost"
	}
	if c.SMTP.Port == 0 {
		c.SMTP.Port = 1025
	}
	c.SMTP.TLS = strings.ToLower(strings.TrimSpace(c.SMTP.TLS))
	if c.SMTP.TLS == "" {
		c.SMTP.TLS = TLSAuto
	}

	c.SendGrid.APIKey = strings.TrimSpace(c.SendGrid.APIKey)
	c.SendGrid.Region = strings.ToLower(strings.TrimSpace(c.SendGrid.Region))
	if c.SendGrid.Region == "" {
		c.SendGrid.Region = RegionGlobal
	}
	return c
}

// validate checks a config that already went through withDefaults. Errors
// name the property key to fix.
func (c Config) validate() error {
	if c.From == "" {
		return fmt.Errorf("ss-keel-mail: mail.from is required")
	}
	if _, _, err := parseAddress(c.From); err != nil {
		return fmt.Errorf("ss-keel-mail: invalid mail.from %q: %w", c.From, err)
	}
	if c.ReplyTo != "" {
		if _, _, err := parseAddress(c.ReplyTo); err != nil {
			return fmt.Errorf("ss-keel-mail: invalid mail.reply-to %q: %w", c.ReplyTo, err)
		}
	}

	switch c.Provider {
	case ProviderSMTP:
		switch c.SMTP.TLS {
		case TLSAuto, TLSStartTLS, TLSImplicit, TLSNone:
		default:
			return fmt.Errorf("ss-keel-mail: invalid mail.smtp.tls %q (want auto, starttls, tls or none)", c.SMTP.TLS)
		}
		if c.SMTP.Port < 1 || c.SMTP.Port > 65535 {
			return fmt.Errorf("ss-keel-mail: invalid mail.smtp.port %d", c.SMTP.Port)
		}
	case ProviderSendGrid:
		if c.SendGrid.APIKey == "" {
			return fmt.Errorf("ss-keel-mail: mail.sendgrid.api-key is required with mail.provider=sendgrid")
		}
		switch c.SendGrid.Region {
		case RegionGlobal, RegionEU:
		default:
			return fmt.Errorf("ss-keel-mail: invalid mail.sendgrid.region %q (want global or eu)", c.SendGrid.Region)
		}
	default:
		return fmt.Errorf("ss-keel-mail: unknown mail.provider %q (want smtp or sendgrid)", c.Provider)
	}
	return nil
}

// parseAddress splits "Name <email>" or "email" into its parts.
func parseAddress(s string) (name, email string, err error) {
	addr, err := netmail.ParseAddress(strings.TrimSpace(s))
	if err != nil {
		return "", "", err
	}
	return addr.Name, addr.Address, nil
}
