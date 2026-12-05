package mail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/slice-soft/ss-keel-core/contracts"
)

// maxScheduleAhead is how far ahead SendGrid accepts send_at.
const maxScheduleAhead = 72 * time.Hour

// maxErrorBody caps the provider body copied into an error.
const maxErrorBody = 512

// SendGrid sends through the SendGrid v3 Web API. It implements
// contracts.Mailer, contracts.TemplateMailer and contracts.ScheduledMailer.
type SendGrid struct {
	cfg     Config
	obs     *observer
	client  *http.Client
	baseURL string
}

// NewSendGrid returns the SendGrid transport. cfg.Provider is ignored.
func NewSendGrid(cfg Config) (*SendGrid, error) {
	cfg.Provider = ProviderSendGrid
	cfg = cfg.withDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	base := strings.TrimRight(cfg.SendGrid.BaseURL, "/")
	if base == "" {
		base = "https://api.sendgrid.com"
		if cfg.SendGrid.Region == RegionEU {
			base = "https://api.eu.sendgrid.com"
		}
	}
	return &SendGrid{cfg: cfg, obs: newObserver(cfg, ProviderSendGrid), client: &http.Client{}, baseURL: base}, nil
}

// Send implements contracts.Mailer.
func (s *SendGrid) Send(ctx context.Context, m contracts.Mail) (contracts.SendResult, error) {
	return s.send(ctx, opSend, s.mailPayload(m), m.To, m.CC, m.BCC, opInfo{Subject: m.Subject, Attachments: attachmentNames(m.Attachments)}, time.Time{})
}

// SendTemplate implements contracts.TemplateMailer with a dynamic
// transactional template.
func (s *SendGrid) SendTemplate(ctx context.Context, m contracts.TemplateMail) (contracts.SendResult, error) {
	if strings.TrimSpace(m.TemplateID) == "" {
		return contracts.SendResult{}, errors.New("ss-keel-mail: TemplateMail.TemplateID is required")
	}
	return s.send(ctx, opSendTemplate, s.templatePayload(m), m.To, m.CC, m.BCC, opInfo{TemplateID: m.TemplateID, Attachments: attachmentNames(m.Attachments)}, time.Time{})
}

// Schedule implements contracts.ScheduledMailer. at must be in the future
// and at most 72 hours ahead. ScheduleID is the SendGrid batch ID.
func (s *SendGrid) Schedule(ctx context.Context, m contracts.Mail, at time.Time) (contracts.SendResult, error) {
	return s.send(ctx, opSchedule, s.mailPayload(m), m.To, m.CC, m.BCC, opInfo{Subject: m.Subject, Attachments: attachmentNames(m.Attachments)}, at)
}

// ScheduleTemplate implements contracts.ScheduledMailer for templates.
func (s *SendGrid) ScheduleTemplate(ctx context.Context, m contracts.TemplateMail, at time.Time) (contracts.SendResult, error) {
	if strings.TrimSpace(m.TemplateID) == "" {
		return contracts.SendResult{}, errors.New("ss-keel-mail: TemplateMail.TemplateID is required")
	}
	return s.send(ctx, opScheduleTemplate, s.templatePayload(m), m.To, m.CC, m.BCC, opInfo{TemplateID: m.TemplateID, Attachments: attachmentNames(m.Attachments)}, at)
}

// Cancel implements contracts.ScheduledMailer: it cancels the batch.
// SendGrid refuses within 10 minutes of the send time; that error is
// returned as is.
func (s *SendGrid) Cancel(ctx context.Context, scheduleID string) error {
	id := strings.TrimSpace(scheduleID)
	if id == "" {
		return errors.New("ss-keel-mail: Cancel needs a schedule ID")
	}
	_, err := s.obs.do(ctx, opCancel, opInfo{}, func(ctx context.Context) (contracts.SendResult, error) {
		body := map[string]string{"batch_id": id, "status": "cancel"}
		if _, _, err := s.post(ctx, "/v3/user/scheduled_sends", body); err != nil {
			return contracts.SendResult{}, err
		}
		return contracts.SendResult{ScheduleID: id}, nil
	})
	return err
}

// send validates, then runs one operation through the observer. A zero at
// sends now; otherwise it creates a batch and schedules the payload.
func (s *SendGrid) send(ctx context.Context, op string, p sgPayload, to, cc, bcc []string, info opInfo, at time.Time) (contracts.SendResult, error) {
	rcpts, err := recipients(to, cc, bcc)
	if err != nil {
		return contracts.SendResult{}, err
	}
	if err := checkHeaders(p.Headers, p.CustomArgs); err != nil {
		return contracts.SendResult{}, err
	}
	if !at.IsZero() {
		if err := checkScheduleTime(at); err != nil {
			return contracts.SendResult{}, err
		}
	}
	if p.err != nil {
		return contracts.SendResult{}, p.err
	}
	info.Recipients = rcpts

	return s.obs.do(ctx, op, info, func(ctx context.Context) (contracts.SendResult, error) {
		var res contracts.SendResult
		if !at.IsZero() {
			batchID, err := s.createBatch(ctx)
			if err != nil {
				return res, err
			}
			p.BatchID, p.SendAt = batchID, at.Unix()
			res.ScheduleID = batchID
		}
		hdr, _, err := s.post(ctx, "/v3/mail/send", p)
		if err != nil {
			return res, err
		}
		res.ID = hdr.Get("X-Message-Id")
		return res, nil
	})
}

func checkScheduleTime(at time.Time) error {
	now := time.Now()
	if !at.After(now) {
		return fmt.Errorf("ss-keel-mail: schedule time %s is not in the future", at.Format(time.RFC3339))
	}
	if at.Sub(now) > maxScheduleAhead {
		return fmt.Errorf("ss-keel-mail: SendGrid schedules at most 72h ahead, got %s", at.Format(time.RFC3339))
	}
	return nil
}

func (s *SendGrid) createBatch(ctx context.Context) (string, error) {
	_, body, err := s.post(ctx, "/v3/mail/batch", nil)
	if err != nil {
		return "", err
	}
	var out struct {
		BatchID string `json:"batch_id"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.BatchID == "" {
		return "", fmt.Errorf("ss-keel-mail: sendgrid: unexpected batch response %q", truncate(body))
	}
	return out.BatchID, nil
}

// post sends a JSON body and returns the response headers and body. Any
// status other than 2xx is an error carrying the status and the provider's
// messages, never the API key.
func (s *SendGrid) post(ctx context.Context, path string, payload any) (http.Header, []byte, error) {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, nil, fmt.Errorf("ss-keel-mail: encode request: %w", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+path, body)
	if err != nil {
		return nil, nil, fmt.Errorf("ss-keel-mail: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.SendGrid.APIKey)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("ss-keel-mail: sendgrid %s: %w", path, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, nil, sendgridError(path, resp.StatusCode, respBody)
	}
	return resp.Header, respBody, nil
}

func sendgridError(path string, status int, body []byte) error {
	var parsed struct {
		Errors []struct {
			Message string `json:"message"`
			Field   string `json:"field"`
		} `json:"errors"`
	}
	detail := strings.TrimSpace(truncate(body))
	if json.Unmarshal(body, &parsed) == nil && len(parsed.Errors) > 0 {
		msgs := make([]string, 0, len(parsed.Errors))
		for _, e := range parsed.Errors {
			if e.Field != "" {
				msgs = append(msgs, e.Field+": "+e.Message)
			} else {
				msgs = append(msgs, e.Message)
			}
		}
		detail = truncate([]byte(strings.Join(msgs, "; ")))
	}
	if detail == "" {
		return fmt.Errorf("ss-keel-mail: sendgrid %s: status %d", path, status)
	}
	return fmt.Errorf("ss-keel-mail: sendgrid %s: status %d: %s", path, status, detail)
}

func truncate(b []byte) string {
	if len(b) > maxErrorBody {
		return string(b[:maxErrorBody]) + "…"
	}
	return string(b)
}

// --- payload ---

type sgAddress struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

type sgPersonalization struct {
	To                  []sgAddress    `json:"to,omitempty"`
	CC                  []sgAddress    `json:"cc,omitempty"`
	BCC                 []sgAddress    `json:"bcc,omitempty"`
	DynamicTemplateData map[string]any `json:"dynamic_template_data,omitempty"`
}

type sgContent struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type sgAttachment struct {
	Content  string `json:"content"`
	Filename string `json:"filename"`
	Type     string `json:"type"`
}

type sgMailSettings struct {
	SandboxMode struct {
		Enable bool `json:"enable"`
	} `json:"sandbox_mode"`
}

type sgPayload struct {
	Personalizations []sgPersonalization `json:"personalizations"`
	From             sgAddress           `json:"from"`
	ReplyTo          *sgAddress          `json:"reply_to,omitempty"`
	Subject          string              `json:"subject,omitempty"`
	Content          []sgContent         `json:"content,omitempty"`
	Attachments      []sgAttachment      `json:"attachments,omitempty"`
	TemplateID       string              `json:"template_id,omitempty"`
	Headers          map[string]string   `json:"headers,omitempty"`
	Categories       []string            `json:"categories,omitempty"`
	CustomArgs       map[string]string   `json:"custom_args,omitempty"`
	SendAt           int64               `json:"send_at,omitempty"`
	BatchID          string              `json:"batch_id,omitempty"`
	MailSettings     *sgMailSettings     `json:"mail_settings,omitempty"`

	err error // address errors found while building; returned before sending
}

func (s *SendGrid) mailPayload(m contracts.Mail) sgPayload {
	p := s.basePayload(m.From, m.ReplyTo, m.To, m.CC, m.BCC, m.Attachments, m.Headers, m.Tags, m.Metadata)
	p.Subject = m.Subject
	if m.TextBody != "" {
		p.Content = append(p.Content, sgContent{Type: "text/plain", Value: m.TextBody})
	}
	if m.HTMLBody != "" {
		p.Content = append(p.Content, sgContent{Type: "text/html", Value: m.HTMLBody})
	}
	return p
}

func (s *SendGrid) templatePayload(m contracts.TemplateMail) sgPayload {
	p := s.basePayload(m.From, m.ReplyTo, m.To, m.CC, m.BCC, m.Attachments, m.Headers, m.Tags, m.Metadata)
	p.TemplateID = m.TemplateID
	p.Personalizations[0].DynamicTemplateData = m.Data
	return p
}

func (s *SendGrid) basePayload(from, replyTo string, to, cc, bcc []string, atts []contracts.MailAttachment, headers map[string]string, tags []string, meta map[string]string) sgPayload {
	var p sgPayload
	addr := func(raw string) sgAddress {
		name, email, err := parseAddress(raw)
		if err != nil && p.err == nil {
			p.err = fmt.Errorf("ss-keel-mail: invalid address %q: %w", raw, err)
		}
		return sgAddress{Email: email, Name: name}
	}
	list := func(in []string) []sgAddress {
		if len(in) == 0 {
			return nil
		}
		out := make([]sgAddress, len(in))
		for i, a := range in {
			out[i] = addr(a)
		}
		return out
	}

	p.Personalizations = []sgPersonalization{{To: list(to), CC: list(cc), BCC: list(bcc)}}
	p.From = addr(orDefault(from, s.cfg.From))
	if rt := orDefault(replyTo, s.cfg.ReplyTo); rt != "" {
		a := addr(rt)
		p.ReplyTo = &a
	}
	for _, a := range atts {
		p.Attachments = append(p.Attachments, sgAttachment{
			Content:  base64.StdEncoding.EncodeToString(a.Data),
			Filename: a.Filename,
			Type:     contentType(a),
		})
	}
	p.Headers = headers
	p.Categories = tags
	p.CustomArgs = meta
	if s.cfg.SendGrid.Sandbox {
		p.MailSettings = &sgMailSettings{}
		p.MailSettings.SandboxMode.Enable = true
	}
	return p
}
