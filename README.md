<img src="https://cdn.slicesoft.dev/boat.svg" width="400" />

# ss-keel-mail
Official mail addon for Keel — SendGrid and SMTP adapters for contracts.Mailer.

[![CI](https://github.com/slice-soft/ss-keel-mail/actions/workflows/ci.yml/badge.svg)](https://github.com/slice-soft/ss-keel-mail/actions)
[![Release](https://img.shields.io/github/v/release/slice-soft/ss-keel-mail)](https://github.com/slice-soft/ss-keel-mail/releases)
![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)
[![Go Report Card](https://goreportcard.com/badge/github.com/slice-soft/ss-keel-mail)](https://goreportcard.com/report/github.com/slice-soft/ss-keel-mail)
[![Go Reference](https://pkg.go.dev/badge/github.com/slice-soft/ss-keel-mail.svg)](https://pkg.go.dev/github.com/slice-soft/ss-keel-mail)
![License](https://img.shields.io/badge/License-MIT-green)
![Made in Colombia](https://img.shields.io/badge/Made%20in-Colombia-FCD116?labelColor=003893)


## Email for Keel

`ss-keel-mail` sends email from a [Keel](https://keel-go.dev) project through **SendGrid** or any **SMTP** server.
It is an adapter, not a mail service: deliverability, sender reputation, SPF/DKIM/DMARC and bounces stay with your provider. Your code depends on `contracts.Mailer` from `ss-keel-core`, and the provider is configuration.

| | `Send` | `SendTemplate` | `Schedule` / `Cancel` |
|---|---|---|---|
| **SendGrid** | ✅ | ✅ dynamic templates | ✅ up to 72 h ahead |
| **SMTP** (Mailpit, Gmail, any relay) | ✅ | — | — |

---

## 🚀 Installation

```bash
keel add mail
```

The Keel CLI will:
1. Add `github.com/slice-soft/ss-keel-mail` as a dependency.
2. Create `cmd/setup_mail.go` and inject `mailer := setupMail(app, appLogger)` into `cmd/main.go`.
3. Add `mail.*` properties to `application.properties` and `MAIL_*`, `SMTP_*` and `SENDGRID_*` examples to `.env` and `.env.example`.
4. With DevPanel installed, register `mailer` with the panel.

The defaults send over SMTP to [Mailpit](https://mailpit.axllent.org) on `localhost:1025`, so a new project sends mail without an account:

```bash
docker run -d -p 1025:1025 -p 8025:8025 axllent/mailpit
# inbox: http://localhost:8025
```

---

## ⚙️ Configuration

| Property | Env var | Default | |
|---|---|---|---|
| `mail.provider` | `MAIL_PROVIDER` | `smtp` | `smtp` or `sendgrid` |
| `mail.from` | `MAIL_FROM` | `noreply@example.com` | Default sender, `Acme <noreply@acme.dev>` |
| `mail.reply-to` | `MAIL_REPLY_TO` | — | Default reply-to |
| `mail.timeout` | `MAIL_TIMEOUT` | `10s` | Cap for each provider call |
| `mail.disable-tracing` | — | `false` | No OpenTelemetry span per operation |
| `mail.smtp.host` | `SMTP_HOST` | `localhost` | |
| `mail.smtp.port` | `SMTP_PORT` | `1025` | |
| `mail.smtp.username` | `SMTP_USERNAME` | — | Empty: no authentication |
| `mail.smtp.password` | `SMTP_PASSWORD` | — | Secret |
| `mail.smtp.tls` | `SMTP_TLS` | `auto` | `auto`, `starttls`, `tls` (port 465) or `none` |
| `mail.sendgrid.api-key` | `SENDGRID_API_KEY` | — | Secret, required with `sendgrid` |
| `mail.sendgrid.region` | `SENDGRID_REGION` | `global` | `eu` for EU subusers |
| `mail.sendgrid.sandbox` | `SENDGRID_SANDBOX` | `false` | Validate without delivering |

`mail.smtp.tls=auto` uses STARTTLS when the server offers it, and requires it when credentials go to a host other than localhost, so a password never travels in clear text.

`New` fails at startup on an unknown provider, a missing or invalid `mail.from`, a SendGrid provider without an API key, or an unknown TLS mode or region.

In code:

```go
mailer, err := ssmail.New(ssmail.Config{
    Provider: ssmail.ProviderSendGrid,
    From:     "Acme <noreply@acme.dev>",
    SendGrid: ssmail.SendGridConfig{APIKey: os.Getenv("SENDGRID_API_KEY")},
    Logger:   appLogger,
})
```

---

## ✉️ Sending

Pass `mailer` to your modules as a `contracts.Mailer`:

```go
res, err := mailer.Send(ctx, contracts.Mail{
    To:       []string{"Ana <ana@example.com>"},
    Subject:  "Reset your password",
    TextBody: "Your code is 123456",
    HTMLBody: "<p>Your code is <b>123456</b></p>",
    Attachments: []contracts.MailAttachment{
        {Filename: "invoice.pdf", ContentType: "application/pdf", Data: pdf},
    },
    Tags:     []string{"password-reset"},          // SendGrid categories
    Metadata: map[string]string{"user_id": "u1"},  // SendGrid custom_args
})
// res.ID is the provider's message ID
```

A message without recipients, or with an invalid address, fails before the provider is called. Every provider error is returned to the caller. `Headers` cannot override the headers built from the message (`From`, `To`, `Subject`, `Content-*`, …), and header and `Metadata` names must be plain field names (printable ASCII, no spaces or `:`), so user data cannot inject headers.

### Templates and scheduling (SendGrid)

`New` returns the provider's own type, so optional capabilities are found with a type assertion:

```go
if t, ok := mailer.(contracts.TemplateMailer); ok {
    _, err = t.SendTemplate(ctx, contracts.TemplateMail{
        To:         []string{"ana@example.com"},
        TemplateID: "d-1234567890abcdef",
        Data:       map[string]any{"name": "Ana"},
    })
}

if s, ok := mailer.(contracts.ScheduledMailer); ok {
    res, err := s.Schedule(ctx, msg, time.Now().Add(2*time.Hour))
    // later, at least 10 minutes before the send time:
    err = s.Cancel(ctx, res.ScheduleID)
}
```

SMTP does not implement them, so a scheduled message never goes out immediately by mistake. SendGrid accepts `at` up to 72 hours ahead and refuses to cancel within 10 minutes of the send time.

---

## 🔭 Tracing, logs and DevPanel

Each operation records an OpenTelemetry span `mail send` (`send_template`, `schedule`, `cancel`, …) with the provider, the operation, the number of recipients and the message ID. Spans and logs never include addresses, subject or body: logs are kept and shipped in production. Failures log with `Warn`, successes with `Debug`.

With DevPanel installed, each operation appears in the Addons tab with its recipients and subject (never the body).

---

## 🤚 CI/CD and releases

- **CI** runs on every pull request targeting `main` via `.github/workflows/ci.yml`.
- **Releases** are created automatically on merge to `main` via `.github/workflows/release.yml` using Release Please.

---

## 💡 Recommendations

* Use Mailpit locally and in CI; switch to SendGrid with `MAIL_PROVIDER=sendgrid` per environment, without code changes.
* Set `MAIL_FROM` to a sender verified in your provider, or SendGrid rejects the message.
* Send from a background job when the request should not wait for the provider, and pass the job's `ctx` so shutdown can cancel it.

---

## Contributing

See [CONTRIBUTING.md](./CONTRIBUTING.md) for setup and repository-specific rules.
The base workflow, commit conventions, and community standards live in [ss-community](https://github.com/slice-soft/ss-community/blob/main/CONTRIBUTING.md).

## Community

- 💬 **Questions and chat:** [SliceSoft Discord](https://discord.gg/JTTXyX5cEQ), channel `#help`
- 🐛 **Bugs, ideas and proposals:** [open an issue](https://github.com/slice-soft/ss-keel-mail/issues/new/choose)
- 📜 **Governance:** the rules for every SliceSoft project live in [ss-community](https://github.com/slice-soft/ss-community). Key documents:

| Document | |
|---|---|
| [CONTRIBUTING.md](https://github.com/slice-soft/ss-community/blob/main/CONTRIBUTING.md) | Workflow, commit conventions, and PR guidelines |
| [GOVERNANCE.md](https://github.com/slice-soft/ss-community/blob/main/GOVERNANCE.md) | Decision-making, roles, and release process |
| [CODE_OF_CONDUCT.md](https://github.com/slice-soft/ss-community/blob/main/CODE_OF_CONDUCT.md) | Community standards |
| [VERSIONING.md](https://github.com/slice-soft/ss-community/blob/main/VERSIONING.md) | SemVer policy and breaking changes |
| [SECURITY.md](https://github.com/slice-soft/ss-community/blob/main/SECURITY.md) | How to report vulnerabilities |
| [MAINTAINERS.md](https://github.com/slice-soft/ss-community/blob/main/MAINTAINERS.md) | Active maintainers |

## License

MIT License - see [LICENSE](LICENSE) for details.

## Links

- Website: [keel-go.dev](https://keel-go.dev)
- GitHub: [github.com/slice-soft/ss-keel-mail](https://github.com/slice-soft/ss-keel-mail)
- Documentation: [docs.keel-go.dev](https://docs.keel-go.dev)

---

Made by [SliceSoft](https://slicesoft.dev) — Colombia 💙
