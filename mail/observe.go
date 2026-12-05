package mail

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/slice-soft/ss-keel-core/contracts"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "github.com/slice-soft/ss-keel-mail"

// Operation names, used in span names ("mail send"), span attributes, logs
// and panel events.
const (
	opSend             = "send"
	opSendTemplate     = "send_template"
	opSchedule         = "schedule"
	opScheduleTemplate = "schedule_template"
	opCancel           = "cancel"
)

// opInfo describes an operation for the panel. Only the panel sees
// recipients and subject; spans and logs get counts and IDs.
type opInfo struct {
	Recipients  []string
	Subject     string
	TemplateID  string
	Attachments []string // file names only
}

// observer gives every provider operation the same timeout, span, log line
// and panel event. Providers call it from each method instead of being
// wrapped in a decorator: a decorator would hide the optional contracts
// (TemplateMailer, ScheduledMailer) from a type assertion.
type observer struct {
	cfg      Config
	provider string
	events   chan contracts.PanelEvent
}

func newObserver(cfg Config, provider string) *observer {
	return &observer{cfg: cfg, provider: provider, events: make(chan contracts.PanelEvent, 256)}
}

func (o *observer) do(ctx context.Context, op string, info opInfo, fn func(ctx context.Context) (contracts.SendResult, error)) (contracts.SendResult, error) {
	ctx, cancel := context.WithTimeout(ctx, o.cfg.Timeout)
	defer cancel()

	var span trace.Span
	if !o.cfg.DisableTracing {
		ctx, span = otel.Tracer(tracerName).Start(ctx, "mail "+op,
			trace.WithSpanKind(trace.SpanKindClient),
			trace.WithAttributes(
				attribute.String("mail.provider", o.provider),
				attribute.String("mail.operation", op),
				attribute.Int("mail.recipients.count", len(info.Recipients)),
			),
		)
	}

	start := time.Now()
	res, err := fn(ctx)
	elapsed := time.Since(start)

	if span != nil {
		if res.ID != "" {
			span.SetAttributes(attribute.String("mail.message_id", res.ID))
		}
		if res.ScheduleID != "" {
			span.SetAttributes(attribute.String("mail.schedule_id", res.ScheduleID))
		}
		if err != nil {
			safe := redact(err.Error())
			span.RecordError(errors.New(safe))
			span.SetStatus(codes.Error, safe)
		}
		span.End()
	}

	o.log(op, info, res, err, elapsed)
	o.emit(op, info, res, err, elapsed)
	return res, err
}

func (o *observer) log(op string, info opInfo, res contracts.SendResult, err error, elapsed time.Duration) {
	if o.cfg.Logger == nil {
		return
	}
	// No addresses or subject: logs are kept and shipped in production.
	if err != nil {
		o.cfg.Logger.Warn("mail: %s via %s failed (%d recipients, %s): %s", op, o.provider, len(info.Recipients), elapsed.Round(time.Millisecond), redact(err.Error()))
		return
	}
	o.cfg.Logger.Debug("mail: %s via %s ok (%d recipients, id=%s, %s)", op, o.provider, len(info.Recipients), res.ID, elapsed.Round(time.Millisecond))
}

func (o *observer) emit(op string, info opInfo, res contracts.SendResult, err error, elapsed time.Duration) {
	detail := map[string]any{
		"provider":    o.provider,
		"operation":   op,
		"recipients":  info.Recipients,
		"duration_ms": elapsed.Milliseconds(),
	}
	if info.Subject != "" {
		detail["subject"] = info.Subject
	}
	if info.TemplateID != "" {
		detail["template_id"] = info.TemplateID
	}
	if len(info.Attachments) > 0 {
		detail["attachments"] = info.Attachments
	}
	if res.ID != "" {
		detail["id"] = res.ID
	}
	if res.ScheduleID != "" {
		detail["schedule_id"] = res.ScheduleID
	}
	level := "info"
	if err != nil {
		level = "error"
		detail["error"] = err.Error()
	}
	select {
	case o.events <- contracts.PanelEvent{Timestamp: time.Now(), AddonID: "mail", Label: op, Level: level, Detail: detail}:
	default: // panel not draining: drop rather than block a send
	}
}

// emailLike matches anything shaped like an address, including the ones
// inside "<...>" that SMTP servers and go-mail put into error text.
var emailLike = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+`)

// redact removes addresses from error text bound for spans and logs, which
// are kept and shipped in production. The caller still gets the full error.
func redact(s string) string { return emailLike.ReplaceAllString(s, "[redacted]") }
