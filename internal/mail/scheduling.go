// SPDX-License-Identifier: AGPL-3.0-only
package mail

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	emmail "github.com/emersion/go-message/mail"
)

// SendCalendarScheduling delivers a calendar operation through the selected
// mailbox. The calendar service determines the method, identity and recipients.
func (m *Manager) SendCalendarScheduling(ctx context.Context, accountName, sender string, recipients []string, method, title string, data []byte) error {
	a := m.account(accountName)
	if a == nil {
		return fmt.Errorf("unknown account %q", accountName)
	}
	identity := strings.EqualFold(sender, a.cfg.Email)
	for _, alias := range a.cfg.Aliases {
		identity = identity || strings.EqualFold(sender, alias.Email)
	}
	if !identity || len(recipients) == 0 {
		return fmt.Errorf("missing calendar mail identity or recipients")
	}
	var prefix string
	switch method {
	case "REQUEST":
		prefix = "Invitation"
	case "CANCEL":
		prefix = "Cancelled"
	case "REPLY":
		prefix = "Response"
	default:
		return fmt.Errorf("invalid calendar mail method")
	}
	if title == "" {
		title = "(no title)"
	}
	subject := prefix + ": " + strings.NewReplacer("\r", " ", "\n", " ").Replace(title)
	var h emmail.Header
	h.SetAddressList("From", []*emmail.Address{{Name: a.cfg.DisplayNameFor(sender), Address: sender}})
	to := make([]*emmail.Address, 0, len(recipients))
	for _, email := range recipients {
		to = append(to, &emmail.Address{Address: email})
	}
	h.SetAddressList("To", to)
	h.SetDate(time.Now())
	h.SetSubject(subject)
	if err := h.GenerateMessageIDWithHostname(msgIDHost(sender)); err != nil {
		return err
	}
	raw, err := schedulingMessage(h, method, subject, data)
	if err != nil {
		return err
	}
	var token string
	if a.cfg.Auth == "oauth2" {
		token, err = m.accessToken(ctx, accountName)
		if err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := smtpSend(a.cfg, token, sender, recipients, raw); err != nil {
		return err
	}
	if a.cfg.Provider != "gmail" {
		_ = m.appendSent(ctx, a, raw)
	}
	return nil
}

func schedulingMessage(h emmail.Header, method, subject string, data []byte) ([]byte, error) {
	var buf bytes.Buffer
	writer, err := emmail.CreateInlineWriter(&buf, h)
	if err != nil {
		return nil, err
	}
	var text, calendar emmail.InlineHeader
	text.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
	calendar.SetContentType("text/calendar", map[string]string{"charset": "utf-8", "method": method, "component": "VEVENT"})
	for _, part := range []struct {
		header emmail.InlineHeader
		body   []byte
	}{{text, []byte(toCRLF(subject))}, {calendar, data}} {
		w, err := writer.CreatePart(part.header)
		if err != nil {
			return nil, err
		}
		_, writeErr := io.Copy(w, bytes.NewReader(part.body))
		closeErr := w.Close()
		if writeErr != nil {
			return nil, writeErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
