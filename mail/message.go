package mail

import (
	"errors"
	"fmt"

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
