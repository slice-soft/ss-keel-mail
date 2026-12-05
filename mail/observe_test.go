package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/slice-soft/ss-keel-core/contracts"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func withSpans(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(prev); _ = tp.Shutdown(context.Background()) })
	return exp
}

type logLine struct{ level, msg string }

type fakeLogger struct {
	mu    sync.Mutex
	lines []logLine
}

func (l *fakeLogger) add(level, format string, args ...interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, logLine{level, fmt.Sprintf(format, args...)})
}
func (l *fakeLogger) Info(f string, a ...interface{})  { l.add("info", f, a...) }
func (l *fakeLogger) Warn(f string, a ...interface{})  { l.add("warn", f, a...) }
func (l *fakeLogger) Error(f string, a ...interface{}) { l.add("error", f, a...) }
func (l *fakeLogger) Debug(f string, a ...interface{}) { l.add("debug", f, a...) }

func (l *fakeLogger) all() []logLine {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]logLine(nil), l.lines...)
}

var testInfo = opInfo{
	Recipients:  []string{"ana@example.com", "bob@example.com"},
	Subject:     "Your secret reset code",
	Attachments: []string{"invoice.pdf"},
}

func spanAttrs(s tracetest.SpanStub) map[string]string {
	attrs := map[string]string{}
	for _, a := range s.Attributes {
		attrs[string(a.Key)] = a.Value.Emit()
	}
	return attrs
}

func TestObserve_SpanHasAttributesAndNoPII(t *testing.T) {
	exp := withSpans(t)
	o := newObserver(Config{}.withDefaults(), ProviderSMTP)
	res, err := o.do(context.Background(), opSend, testInfo, func(context.Context) (contracts.SendResult, error) {
		return contracts.SendResult{ID: "<abc@acme.dev>"}, nil
	})
	if err != nil || res.ID != "<abc@acme.dev>" {
		t.Fatalf("do = %+v, %v", res, err)
	}
	spans := exp.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("got %d spans, want 1", len(spans))
	}
	s := spans[0]
	if s.Name != "mail send" || s.SpanKind != trace.SpanKindClient {
		t.Fatalf("span = %q kind %v", s.Name, s.SpanKind)
	}
	attrs := spanAttrs(s)
	want := map[string]string{
		"mail.provider":         "smtp",
		"mail.operation":        "send",
		"mail.recipients.count": "2",
		"mail.message_id":       "<abc@acme.dev>",
	}
	for k, v := range want {
		if attrs[k] != v {
			t.Fatalf("attr %s = %q, want %q (all: %v)", k, attrs[k], v, attrs)
		}
	}
	for k, v := range attrs {
		if strings.Contains(v, "example.com") || strings.Contains(v, "secret reset") {
			t.Fatalf("attribute %s leaks PII: %q", k, v)
		}
	}
}

func TestObserve_ErrorMarksSpanAndLogsWarn(t *testing.T) {
	exp := withSpans(t)
	log := &fakeLogger{}
	o := newObserver(Config{Logger: log}.withDefaults(), ProviderSendGrid)
	_, err := o.do(context.Background(), opSend, testInfo, func(context.Context) (contracts.SendResult, error) {
		return contracts.SendResult{}, errors.New("sendgrid: 503 upstream down")
	})
	if err == nil {
		t.Fatal("expected the error to reach the caller")
	}
	if s := exp.GetSpans()[0]; s.Status.Code != codes.Error {
		t.Fatalf("span status = %v, want Error", s.Status)
	}
	lines := log.all()
	if len(lines) != 1 || lines[0].level != "warn" {
		t.Fatalf("log lines = %+v, want one warn", lines)
	}
	if strings.Contains(lines[0].msg, "@") || strings.Contains(lines[0].msg, "secret reset") {
		t.Fatalf("log leaks PII: %q", lines[0].msg)
	}
	if !strings.Contains(lines[0].msg, "503 upstream down") {
		t.Fatalf("log misses the error: %q", lines[0].msg)
	}
}

func TestObserve_SuccessLogsDebugWithoutPII(t *testing.T) {
	log := &fakeLogger{}
	o := newObserver(Config{Logger: log}.withDefaults(), ProviderSMTP)
	_, _ = o.do(context.Background(), opSend, testInfo, func(context.Context) (contracts.SendResult, error) {
		return contracts.SendResult{ID: "m1"}, nil
	})
	lines := log.all()
	if len(lines) != 1 || lines[0].level != "debug" {
		t.Fatalf("log lines = %+v, want one debug", lines)
	}
	if strings.Contains(lines[0].msg, "example.com") || strings.Contains(lines[0].msg, "secret reset") {
		t.Fatalf("log leaks PII: %q", lines[0].msg)
	}
}

func TestObserve_EmitsPanelEvent(t *testing.T) {
	o := newObserver(Config{}.withDefaults(), ProviderSMTP)
	_, _ = o.do(context.Background(), opSend, testInfo, func(context.Context) (contracts.SendResult, error) {
		return contracts.SendResult{ID: "m1"}, nil
	})
	select {
	case ev := <-o.events:
		if ev.AddonID != "mail" || ev.Level != "info" {
			t.Fatalf("event = %+v", ev)
		}
		d := ev.Detail
		if d["provider"] != "smtp" || d["operation"] != "send" || d["subject"] != testInfo.Subject || d["id"] != "m1" {
			t.Fatalf("detail = %v", d)
		}
		if rcpts, ok := d["recipients"].([]string); !ok || len(rcpts) != 2 {
			t.Fatalf("recipients = %v", d["recipients"])
		}
		if _, ok := d["body"]; ok {
			t.Fatal("panel event must not carry the body")
		}
	default:
		t.Fatal("no panel event emitted")
	}
}

func TestObserve_FullPanelBufferDoesNotBlock(t *testing.T) {
	o := newObserver(Config{}.withDefaults(), ProviderSMTP)
	done := make(chan struct{})
	go func() {
		for i := 0; i < cap(o.events)+10; i++ {
			_, _ = o.do(context.Background(), opSend, testInfo, func(context.Context) (contracts.SendResult, error) {
				return contracts.SendResult{}, nil
			})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("do blocked on a full panel channel")
	}
}

func TestObserve_AppliesTimeout(t *testing.T) {
	o := newObserver(Config{Timeout: 50 * time.Millisecond}.withDefaults(), ProviderSMTP)
	start := time.Now()
	_, err := o.do(context.Background(), opSend, testInfo, func(ctx context.Context) (contracts.SendResult, error) {
		<-ctx.Done()
		return contracts.SendResult{}, ctx.Err()
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("took %s", time.Since(start))
	}
}

func TestObserve_DisableTracing(t *testing.T) {
	exp := withSpans(t)
	o := newObserver(Config{DisableTracing: true}.withDefaults(), ProviderSMTP)
	_, _ = o.do(context.Background(), opSend, testInfo, func(context.Context) (contracts.SendResult, error) {
		return contracts.SendResult{}, nil
	})
	if n := len(exp.GetSpans()); n != 0 {
		t.Fatalf("got %d spans with tracing disabled", n)
	}
}
