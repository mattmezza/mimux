// SPDX-License-Identifier: AGPL-3.0-only
package mail

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	emmail "github.com/emersion/go-message/mail"
	"github.com/emersion/go-smtp"

	"github.com/mattmezza/mimux/internal/config"
)

var ErrCalendarDeliveryUncertain = errors.New("the SMTP server may have accepted the calendar message")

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
	if err := sendCalendarSMTP(a.cfg, token, sender, recipients, raw); err != nil {
		return err
	}
	if a.cfg.Provider != "gmail" {
		_ = m.appendSent(ctx, a, raw)
	}
	return nil
}

func sendCalendarSMTP(cfg config.Account, token, from string, to []string, raw []byte) error {
	c, err := dialSMTP(cfg)
	if err != nil {
		return fmt.Errorf("smtp: dial: %w", err)
	}
	defer func() { _ = c.Close() }()
	c.CommandTimeout = 30 * time.Second
	c.SubmissionTimeout = 45 * time.Second
	if err := smtpAuth(c, cfg, token); err != nil {
		return fmt.Errorf("smtp: auth: %w", err)
	}
	utf8Address := func(address string) bool {
		return strings.IndexFunc(address, func(r rune) bool { return r > 127 }) >= 0
	}
	utf8 := utf8Address(from)
	for _, recipient := range to {
		utf8 = utf8 || utf8Address(recipient)
	}
	if err := c.Mail(from, &smtp.MailOptions{UTF8: utf8}); err != nil {
		return err
	}
	for _, recipient := range to {
		if err := c.Rcpt(recipient, nil); err != nil {
			return err
		}
	}
	body, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := body.Write(raw); err != nil {
		return err
	}
	if err := body.Close(); err != nil {
		var smtpErr *smtp.SMTPError
		if errors.As(err, &smtpErr) && smtpErr.Code >= 400 && smtpErr.Code < 600 {
			return err
		}
		return fmt.Errorf("%w: %v", ErrCalendarDeliveryUncertain, err)
	}
	// Acceptance is final after DATA. QUIT cannot turn it into a failure.
	_ = c.Quit()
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
	if method == "REPLY" {
		// The same queued iTIP payload supplies the plain-text body so the
		// organizer can read the note in a client without calendar support.
		if cal, err := ical.NewDecoder(bytes.NewReader(data)).Decode(); err == nil {
			for _, c := range cal.Children {
				if c.Name == ical.CompEvent {
					if p := c.Props.Get(ical.PropComment); p != nil {
						if note, err := p.Text(); err == nil && note != "" {
							subject += "\n\n" + note
						}
					}
					break
				}
			}
		}
	}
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
