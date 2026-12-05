package mail

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/slice-soft/ss-keel-core/contracts"
)

type sgRequest struct {
	Method, Path, Auth string
	Body               map[string]any
}

type sgServer struct {
	mu       sync.Mutex
	requests []sgRequest
	// status/body override the reply to /v3/mail/send when set.
	status int
	body   string
}

func (s *sgServer) calls() []sgRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sgRequest(nil), s.requests...)
}

func (s *sgServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	req := sgRequest{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization")}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &req.Body)
	}
	s.mu.Lock()
	s.requests = append(s.requests, req)
	s.mu.Unlock()

	switch r.URL.Path {
	case "/v3/mail/send":
		if s.status != 0 {
			w.WriteHeader(s.status)
			_, _ = io.WriteString(w, s.body)
			return
		}
		w.Header().Set("X-Message-Id", "abc123")
		w.WriteHeader(http.StatusAccepted)
	case "/v3/mail/batch":
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"batch_id":"b1"}`)
	case "/v3/user/scheduled_sends":
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"batch_id":"b1","status":"cancel"}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newTestSendGrid(t *testing.T, mutate ...func(*Config)) (*SendGrid, *sgServer) {
	t.Helper()
	srv := &sgServer{}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	cfg := Config{
		Provider: ProviderSendGrid,
		From:     "Acme <noreply@acme.dev>",
		SendGrid: SendGridConfig{APIKey: "SG.test", BaseURL: ts.URL},
	}
	for _, m := range mutate {
		m(&cfg)
	}
	sg, err := NewSendGrid(cfg)
	if err != nil {
		t.Fatalf("NewSendGrid: %v", err)
	}
	return sg, srv
}

// asJSON round-trips v through JSON so it compares with a decoded body.
func asJSON(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSendGridSend_BuildsPayload(t *testing.T) {
	sg, srv := newTestSendGrid(t)
	res, err := sg.Send(context.Background(), contracts.Mail{
		To:          []string{"Ana <ana@example.com>"},
		CC:          []string{"cc@example.com"},
		BCC:         []string{"bcc@example.com"},
		ReplyTo:     "help@acme.dev",
		Subject:     "Welcome",
		TextBody:    "hi",
		HTMLBody:    "<p>hi</p>",
		Attachments: []contracts.MailAttachment{{Filename: "a.txt", ContentType: "text/plain", Data: []byte("x")}},
		Headers:     map[string]string{"X-Request-ID": "r1"},
		Tags:        []string{"welcome"},
		Metadata:    map[string]string{"user_id": "u1"},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.ID != "abc123" || res.ScheduleID != "" {
		t.Fatalf("result = %+v", res)
	}
	calls := srv.calls()
	if len(calls) != 1 {
		t.Fatalf("got %d calls", len(calls))
	}
	c := calls[0]
	if c.Method != http.MethodPost || c.Path != "/v3/mail/send" || c.Auth != "Bearer SG.test" {
		t.Fatalf("request = %s %s auth=%q", c.Method, c.Path, c.Auth)
	}
	want := asJSON(t, map[string]any{
		"personalizations": []any{map[string]any{
			"to":  []any{map[string]any{"email": "ana@example.com", "name": "Ana"}},
			"cc":  []any{map[string]any{"email": "cc@example.com"}},
			"bcc": []any{map[string]any{"email": "bcc@example.com"}},
		}},
		"from":     map[string]any{"email": "noreply@acme.dev", "name": "Acme"},
		"reply_to": map[string]any{"email": "help@acme.dev"},
		"subject":  "Welcome",
		"content": []any{
			map[string]any{"type": "text/plain", "value": "hi"},
			map[string]any{"type": "text/html", "value": "<p>hi</p>"},
		},
		"attachments": []any{map[string]any{
			"content": base64.StdEncoding.EncodeToString([]byte("x")), "filename": "a.txt", "type": "text/plain",
		}},
		"headers":     map[string]any{"X-Request-ID": "r1"},
		"categories":  []any{"welcome"},
		"custom_args": map[string]any{"user_id": "u1"},
	})
	if !reflect.DeepEqual(asJSON(t, c.Body), want) {
		got, _ := json.MarshalIndent(c.Body, "", "  ")
		t.Fatalf("payload mismatch:\n%s", got)
	}
}

func TestSendGridSend_MessageFromOverridesDefault(t *testing.T) {
	sg, srv := newTestSendGrid(t)
	_, err := sg.Send(context.Background(), contracts.Mail{From: "billing@acme.dev", To: []string{"a@example.com"}, Subject: "s", TextBody: "t"})
	if err != nil {
		t.Fatal(err)
	}
	from := srv.calls()[0].Body["from"].(map[string]any)
	if from["email"] != "billing@acme.dev" || from["name"] != nil {
		t.Fatalf("from = %v", from)
	}
}

func TestSendGridSend_DefaultContentType(t *testing.T) {
	sg, srv := newTestSendGrid(t)
	_, err := sg.Send(context.Background(), contracts.Mail{
		To: []string{"a@example.com"}, Subject: "s", TextBody: "t",
		Attachments: []contracts.MailAttachment{{Filename: "blob.bin", Data: []byte{1, 2}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	att := srv.calls()[0].Body["attachments"].([]any)[0].(map[string]any)
	if att["type"] != "application/octet-stream" {
		t.Fatalf("attachment type = %v", att["type"])
	}
}

func TestSendGridSend_NoRecipients(t *testing.T) {
	sg, srv := newTestSendGrid(t)
	if _, err := sg.Send(context.Background(), contracts.Mail{Subject: "s", TextBody: "t"}); err == nil {
		t.Fatal("expected an error without recipients")
	}
	if n := len(srv.calls()); n != 0 {
		t.Fatalf("server got %d calls, want 0", n)
	}
}

func TestSendGridSend_InvalidRecipient(t *testing.T) {
	sg, srv := newTestSendGrid(t)
	if _, err := sg.Send(context.Background(), contracts.Mail{To: []string{"not-an-address"}, Subject: "s", TextBody: "t"}); err == nil {
		t.Fatal("expected an error for an invalid recipient")
	}
	if n := len(srv.calls()); n != 0 {
		t.Fatalf("server got %d calls, want 0", n)
	}
}

func TestSendGridSendTemplate_Payload(t *testing.T) {
	sg, srv := newTestSendGrid(t)
	res, err := sg.SendTemplate(context.Background(), contracts.TemplateMail{
		To:         []string{"ana@example.com"},
		TemplateID: "d-123",
		Data:       map[string]any{"name": "Ana"},
	})
	if err != nil || res.ID != "abc123" {
		t.Fatalf("SendTemplate = %+v, %v", res, err)
	}
	body := srv.calls()[0].Body
	if body["template_id"] != "d-123" {
		t.Fatalf("template_id = %v", body["template_id"])
	}
	p := body["personalizations"].([]any)[0].(map[string]any)
	if !reflect.DeepEqual(p["dynamic_template_data"], map[string]any{"name": "Ana"}) {
		t.Fatalf("dynamic_template_data = %v", p["dynamic_template_data"])
	}
	if _, ok := body["subject"]; ok {
		t.Fatal("template send must not set subject")
	}
	if _, ok := body["content"]; ok {
		t.Fatal("template send must not set content")
	}
}

func TestSendGridSendTemplate_RequiresTemplateID(t *testing.T) {
	sg, srv := newTestSendGrid(t)
	if _, err := sg.SendTemplate(context.Background(), contracts.TemplateMail{To: []string{"a@example.com"}}); err == nil {
		t.Fatal("expected an error without TemplateID")
	}
	if n := len(srv.calls()); n != 0 {
		t.Fatalf("server got %d calls", n)
	}
}

func TestSendGridSchedule_CreatesBatchThenSends(t *testing.T) {
	sg, srv := newTestSendGrid(t)
	bogota, err := time.LoadLocation("America/Bogota")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().In(bogota).Add(2 * time.Hour).Truncate(time.Second)
	res, err := sg.Schedule(context.Background(), contracts.Mail{To: []string{"a@example.com"}, Subject: "s", TextBody: "t"}, at)
	if err != nil {
		t.Fatalf("Schedule: %v", err)
	}
	if res.ID != "abc123" || res.ScheduleID != "b1" {
		t.Fatalf("result = %+v", res)
	}
	calls := srv.calls()
	if len(calls) != 2 || calls[0].Path != "/v3/mail/batch" || calls[1].Path != "/v3/mail/send" {
		t.Fatalf("calls = %+v", calls)
	}
	send := calls[1].Body
	if send["batch_id"] != "b1" {
		t.Fatalf("batch_id = %v", send["batch_id"])
	}
	if got := int64(send["send_at"].(float64)); got != at.Unix() {
		t.Fatalf("send_at = %d, want %d", got, at.Unix())
	}
}

func TestSendGridSchedule_RejectsPastAndBeyond72h(t *testing.T) {
	sg, srv := newTestSendGrid(t)
	m := contracts.Mail{To: []string{"a@example.com"}, Subject: "s", TextBody: "t"}
	for _, at := range []time.Time{time.Now().Add(-time.Minute), time.Now().Add(73 * time.Hour)} {
		if _, err := sg.Schedule(context.Background(), m, at); err == nil {
			t.Fatalf("Schedule(%s) = nil error", at)
		}
	}
	if n := len(srv.calls()); n != 0 {
		t.Fatalf("server got %d calls, want 0", n)
	}
}

func TestSendGridScheduleTemplate(t *testing.T) {
	sg, srv := newTestSendGrid(t)
	at := time.Now().Add(time.Hour)
	res, err := sg.ScheduleTemplate(context.Background(), contracts.TemplateMail{To: []string{"a@example.com"}, TemplateID: "d-9"}, at)
	if err != nil || res.ScheduleID != "b1" {
		t.Fatalf("ScheduleTemplate = %+v, %v", res, err)
	}
	send := srv.calls()[1].Body
	if send["template_id"] != "d-9" || send["batch_id"] != "b1" {
		t.Fatalf("send body = %v", send)
	}
}

func TestSendGridCancel(t *testing.T) {
	sg, srv := newTestSendGrid(t)
	if err := sg.Cancel(context.Background(), "b1"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	c := srv.calls()[0]
	if c.Method != http.MethodPost || c.Path != "/v3/user/scheduled_sends" {
		t.Fatalf("request = %s %s", c.Method, c.Path)
	}
	if !reflect.DeepEqual(c.Body, map[string]any{"batch_id": "b1", "status": "cancel"}) {
		t.Fatalf("body = %v", c.Body)
	}
	if err := sg.Cancel(context.Background(), " "); err == nil {
		t.Fatal("expected an error for an empty schedule ID")
	}
}

func TestSendGrid_ErrorStatus(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   []string
	}{
		{400, `{"errors":[{"message":"bad from","field":"from"}]}`, []string{"400", "bad from"}},
		{503, "upstream down", []string{"503", "upstream down"}},
		{429, "", []string{"429"}},
	}
	for _, tc := range cases {
		sg, srv := newTestSendGrid(t)
		srv.status, srv.body = tc.status, tc.body
		_, err := sg.Send(context.Background(), contracts.Mail{To: []string{"a@example.com"}, Subject: "s", TextBody: "t"})
		if err == nil {
			t.Fatalf("status %d: expected an error", tc.status)
		}
		for _, w := range tc.want {
			if !strings.Contains(err.Error(), w) {
				t.Fatalf("status %d: error %q misses %q", tc.status, err, w)
			}
		}
		if strings.Contains(err.Error(), "SG.test") {
			t.Fatalf("error leaks the API key: %q", err)
		}
	}
}

func TestSendGrid_ErrorBodyIsTruncated(t *testing.T) {
	sg, srv := newTestSendGrid(t)
	srv.status, srv.body = 500, strings.Repeat("x", 5000)
	_, err := sg.Send(context.Background(), contracts.Mail{To: []string{"a@example.com"}, Subject: "s", TextBody: "t"})
	if err == nil || len(err.Error()) > 700 {
		t.Fatalf("error length = %d", len(err.Error()))
	}
}

func TestSendGrid_RegionBaseURL(t *testing.T) {
	cases := map[string]string{
		RegionGlobal: "https://api.sendgrid.com",
		RegionEU:     "https://api.eu.sendgrid.com",
	}
	for region, want := range cases {
		sg, err := NewSendGrid(Config{Provider: ProviderSendGrid, From: "a@acme.dev", SendGrid: SendGridConfig{APIKey: "k", Region: region}})
		if err != nil {
			t.Fatal(err)
		}
		if sg.baseURL != want {
			t.Fatalf("region %s: baseURL = %q, want %q", region, sg.baseURL, want)
		}
	}
}

func TestSendGrid_Sandbox(t *testing.T) {
	sg, srv := newTestSendGrid(t, func(c *Config) { c.SendGrid.Sandbox = true })
	if _, err := sg.Send(context.Background(), contracts.Mail{To: []string{"a@example.com"}, Subject: "s", TextBody: "t"}); err != nil {
		t.Fatal(err)
	}
	ms := srv.calls()[0].Body["mail_settings"].(map[string]any)
	if ms["sandbox_mode"].(map[string]any)["enable"] != true {
		t.Fatalf("mail_settings = %v", ms)
	}
}

func TestNewSendGrid_RejectsInvalidConfig(t *testing.T) {
	if _, err := NewSendGrid(Config{From: "a@acme.dev"}); err == nil {
		t.Fatal("expected an error without an API key")
	}
}
