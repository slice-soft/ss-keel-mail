package mail

import "github.com/slice-soft/ss-keel-core/contracts"

// ID implements contracts.Addon.
func (s *SendGrid) ID() string { return "mail" }

// ID implements contracts.Addon.
func (s *SMTP) ID() string { return "mail" }

// PanelID implements contracts.Debuggable.
func (s *SendGrid) PanelID() string { return "mail" }

// PanelID implements contracts.Debuggable.
func (s *SMTP) PanelID() string { return "mail" }

// PanelLabel implements contracts.Debuggable.
func (s *SendGrid) PanelLabel() string { return "Mail (sendgrid)" }

// PanelLabel implements contracts.Debuggable.
func (s *SMTP) PanelLabel() string { return "Mail (smtp)" }

// PanelEvents implements contracts.Debuggable: one event per operation,
// with recipients and subject but never the body.
func (s *SendGrid) PanelEvents() <-chan contracts.PanelEvent { return s.obs.events }

// PanelEvents implements contracts.Debuggable.
func (s *SMTP) PanelEvents() <-chan contracts.PanelEvent { return s.obs.events }

// RegisterWithPanel registers the transport with the DevPanel registry.
func (s *SendGrid) RegisterWithPanel(r contracts.PanelRegistry) { r.RegisterAddon(s) }

// RegisterWithPanel registers the transport with the DevPanel registry.
func (s *SMTP) RegisterWithPanel(r contracts.PanelRegistry) { r.RegisterAddon(s) }

// Manifest implements contracts.Manifestable.
func (s *SendGrid) Manifest() contracts.AddonManifest {
	return manifest(
		contracts.EnvVar{Key: "SENDGRID_API_KEY", ConfigKey: "mail.sendgrid.api-key", Description: "SendGrid API key", Required: true, Secret: true, Source: "mail"},
		contracts.EnvVar{Key: "SENDGRID_REGION", ConfigKey: "mail.sendgrid.region", Description: "SendGrid region: global or eu", Default: RegionGlobal, Source: "mail"},
	)
}

// Manifest implements contracts.Manifestable.
func (s *SMTP) Manifest() contracts.AddonManifest {
	return manifest(
		contracts.EnvVar{Key: "SMTP_HOST", ConfigKey: "mail.smtp.host", Description: "SMTP server host", Default: "localhost", Source: "mail"},
		contracts.EnvVar{Key: "SMTP_PORT", ConfigKey: "mail.smtp.port", Description: "SMTP server port", Default: "1025", Source: "mail"},
		contracts.EnvVar{Key: "SMTP_USERNAME", ConfigKey: "mail.smtp.username", Description: "SMTP username (empty: no auth)", Source: "mail"},
		contracts.EnvVar{Key: "SMTP_PASSWORD", ConfigKey: "mail.smtp.password", Description: "SMTP password", Secret: true, Source: "mail"},
		contracts.EnvVar{Key: "SMTP_TLS", ConfigKey: "mail.smtp.tls", Description: "TLS mode: auto, starttls, tls or none", Default: TLSAuto, Source: "mail"},
	)
}

func manifest(provider ...contracts.EnvVar) contracts.AddonManifest {
	common := []contracts.EnvVar{
		{Key: "MAIL_PROVIDER", ConfigKey: "mail.provider", Description: "Mail provider: smtp or sendgrid", Default: ProviderSMTP, Source: "mail"},
		{Key: "MAIL_FROM", ConfigKey: "mail.from", Description: "Default sender (\"Name <email>\")", Required: true, Source: "mail"},
		{Key: "MAIL_REPLY_TO", ConfigKey: "mail.reply-to", Description: "Default reply-to address", Source: "mail"},
	}
	return contracts.AddonManifest{
		ID:           "mail",
		Version:      Version,
		Capabilities: []string{"mail"},
		EnvVars:      append(common, provider...),
	}
}
