package mail

import (
	"errors"
	"fmt"
	"strings"

	"github.com/slice-soft/ss-keel-core/contracts"
)

// ErrNoRecipients is returned when a message has no To, CC or BCC. The
// provider is not called.
var ErrNoRecipients = errors.New("ss-keel-mail: message has no recipients")

const defaultContentType = "application/octet-stream"

// recipients returns every address of a message and checks that there is
// at least one and that each one parses.
func recipients(to, cc, bcc []string) ([]string, error) {
	all := make([]string, 0, len(to)+len(cc)+len(bcc))
	for _, list := range [][]string{to, cc, bcc} {
		for _, addr := range list {
			if _, _, err := parseAddress(addr); err != nil {
				return nil, fmt.Errorf("ss-keel-mail: invalid recipient %q: %w", addr, err)
			}
			all = append(all, addr)
		}
	}
	if len(all) == 0 {
		return nil, ErrNoRecipients
	}
	return all, nil
}

func attachmentNames(atts []contracts.MailAttachment) []string {
	if len(atts) == 0 {
		return nil
	}
	names := make([]string, len(atts))
	for i, a := range atts {
		names[i] = a.Filename
	}
	return names
}

func contentType(a contracts.MailAttachment) string {
	if a.ContentType == "" {
		return defaultContentType
	}
	return a.ContentType
}

// orDefault returns v, or def when v is empty.
func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// reservedHeaders are set by the transport from the Mail fields; a custom
// header with one of these names would duplicate or override them.
var reservedHeaders = map[string]bool{
	"from": true, "to": true, "cc": true, "bcc": true, "reply-to": true,
	"subject": true, "message-id": true, "date": true, "mime-version": true,
	"sender": true, "return-path": true,
}

// checkHeaders rejects header and metadata names that are not RFC 5322
// field names (printable ASCII without ':' or spaces), and custom headers
// that would override the ones built from the Mail fields. A name with CR or
// LF would otherwise inject headers or body content into an SMTP message.
func checkHeaders(headers, metadata map[string]string) error {
	for k := range headers {
		if !validFieldName(k) {
			return fmt.Errorf("ss-keel-mail: invalid header name %q", k)
		}
		lk := strings.ToLower(k)
		if reservedHeaders[lk] || strings.HasPrefix(lk, "content-") {
			return fmt.Errorf("ss-keel-mail: header %q is set from the Mail fields and cannot be overridden", k)
		}
	}
	for k := range metadata {
		if !validFieldName(k) {
			return fmt.Errorf("ss-keel-mail: invalid metadata key %q", k)
		}
	}
	return nil
}

func validFieldName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c < 33 || c > 126 || c == ':' {
			return false
		}
	}
	return true
}
