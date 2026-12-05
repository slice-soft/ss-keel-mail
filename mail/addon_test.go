package mail

import (
	"testing"

	"github.com/slice-soft/ss-keel-core/contracts"
)

// Compile-time capability matrix.
var (
	_ Transport                 = (*SendGrid)(nil)
	_ Transport                 = (*SMTP)(nil)
	_ contracts.TemplateMailer  = (*SendGrid)(nil)
	_ contracts.ScheduledMailer = (*SendGrid)(nil)
)

type panelRegistry struct{ addons []contracts.Debuggable }

func (p *panelRegistry) RegisterAddon(d contracts.Debuggable) { p.addons = append(p.addons, d) }

func TestNew_ReturnsProviderType(t *testing.T) {
	sg, err := New(Config{Provider: "sendgrid", From: "a@acme.dev", SendGrid: SendGridConfig{APIKey: "k"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := sg.(*SendGrid); !ok {
		t.Fatalf("sendgrid provider returned %T", sg)
	}
	if _, ok := sg.(contracts.ScheduledMailer); !ok {
		t.Fatal("sendgrid transport should expose ScheduledMailer through the interface")
	}

	sm, err := New(Config{From: "a@acme.dev"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := sm.(*SMTP); !ok {
		t.Fatalf("default provider returned %T, want *SMTP", sm)
	}

	if _, err := New(Config{Provider: "ses", From: "a@acme.dev"}); err == nil {
		t.Fatal("expected an error for an unknown provider")
	}
	if _, err := New(Config{Provider: "sendgrid", From: "a@acme.dev"}); err == nil {
		t.Fatal("expected an error for sendgrid without an API key")
	}
}

func TestTransport_AddonIdentity(t *testing.T) {
	sg, _ := New(Config{Provider: "sendgrid", From: "a@acme.dev", SendGrid: SendGridConfig{APIKey: "k"}})
	sm, _ := New(Config{From: "a@acme.dev"})
	cases := map[Transport]string{sg: "Mail (sendgrid)", sm: "Mail (smtp)"}
	for tr, label := range cases {
		if tr.ID() != "mail" || tr.PanelID() != "mail" || tr.PanelLabel() != label {
			t.Fatalf("%T: ID=%q PanelID=%q PanelLabel=%q", tr, tr.ID(), tr.PanelID(), tr.PanelLabel())
		}
		if tr.PanelEvents() == nil {
			t.Fatalf("%T: nil PanelEvents channel", tr)
		}
	}
}

func TestRegisterWithPanel(t *testing.T) {
	sm, _ := New(Config{From: "a@acme.dev"})
	reg := &panelRegistry{}
	sm.RegisterWithPanel(reg)
	if len(reg.addons) != 1 || reg.addons[0].PanelID() != "mail" {
		t.Fatalf("registered = %v", reg.addons)
	}
}

func TestManifest(t *testing.T) {
	sg, _ := New(Config{Provider: "sendgrid", From: "a@acme.dev", SendGrid: SendGridConfig{APIKey: "k"}})
	sm, _ := New(Config{From: "a@acme.dev"})

	keys := func(m contracts.AddonManifest) map[string]contracts.EnvVar {
		out := map[string]contracts.EnvVar{}
		for _, e := range m.EnvVars {
			out[e.Key] = e
		}
		return out
	}

	mg := sg.Manifest()
	if mg.ID != "mail" || len(mg.Capabilities) != 1 || mg.Capabilities[0] != "mail" {
		t.Fatalf("manifest = %+v", mg)
	}
	ks := keys(mg)
	for _, k := range []string{"MAIL_PROVIDER", "MAIL_FROM", "SENDGRID_API_KEY"} {
		if _, ok := ks[k]; !ok {
			t.Fatalf("sendgrid manifest misses %s: %+v", k, mg.EnvVars)
		}
	}
	if !ks["SENDGRID_API_KEY"].Secret {
		t.Fatal("SENDGRID_API_KEY must be marked secret")
	}
	if _, ok := ks["SMTP_HOST"]; ok {
		t.Fatal("sendgrid manifest should not list SMTP vars")
	}

	ks = keys(sm.Manifest())
	for _, k := range []string{"MAIL_PROVIDER", "MAIL_FROM", "SMTP_HOST"} {
		if _, ok := ks[k]; !ok {
			t.Fatalf("smtp manifest misses %s", k)
		}
	}
}
