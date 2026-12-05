// Package mail is the official mail addon for Keel: SendGrid and SMTP
// adapters for contracts.Mailer.
//
// New returns the transport selected by mail.provider. Its dynamic type is
// the provider's (*SendGrid or *SMTP), so optional capabilities are found
// with a type assertion:
//
//	if s, ok := mailer.(contracts.ScheduledMailer); ok {
//		res, err := s.Schedule(ctx, m, time.Now().Add(time.Hour))
//	}
package mail

import (
	"fmt"

	"github.com/slice-soft/ss-keel-core/contracts"
)

// Version is the addon version reported in the manifest.
const Version = "1.0.0"

// Transport is what New returns: a contracts.Mailer that also plugs into
// Keel (addon identity, DevPanel, manifest).
type Transport interface {
	contracts.Mailer
	contracts.Addon
	contracts.Debuggable
	contracts.Manifestable
	RegisterWithPanel(r contracts.PanelRegistry)
}

// New validates cfg and returns the transport of cfg.Provider: "smtp"
// (default) or "sendgrid".
func New(cfg Config) (Transport, error) {
	switch cfg.withDefaults().Provider {
	case ProviderSendGrid:
		return NewSendGrid(cfg)
	case ProviderSMTP:
		return NewSMTP(cfg)
	default:
		return nil, fmt.Errorf("ss-keel-mail: unknown mail.provider %q (want smtp or sendgrid)", cfg.Provider)
	}
}
