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

type CalendarSchedulingMessage struct {
	Method, Title, ReplySubject, InReplyTo, References string
	Data                                               []byte
}

type CalendarEmail struct {
	Subject, Text, HTML string
}

// SendCalendarScheduling delivers a calendar operation through the selected
// mailbox. The calendar service determines the method, identity and recipients.
func (m *Manager) SendCalendarScheduling(ctx context.Context, accountName, sender string, recipients []string, message CalendarSchedulingMessage) error {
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
	subject := calendarSchedulingSubject(message)
	if subject == "" {
		return fmt.Errorf("invalid calendar mail method")
	}
	var h emmail.Header
	h.SetAddressList("From", []*emmail.Address{{Name: a.cfg.DisplayNameFor(sender), Address: sender}})
	to := make([]*emmail.Address, 0, len(recipients))
	for _, email := range recipients {
		to = append(to, &emmail.Address{Address: email})
	}
	h.SetAddressList("To", to)
	h.SetDate(time.Now())
	h.SetSubject(subject)
	if message.Method == "REPLY" && message.InReplyTo != "" {
		h.SetMsgIDList("In-Reply-To", []string{strings.Trim(message.InReplyTo, "<> ")})
		if message.References != "" {
			h.Set("References", message.References)
		}
	}
	if err := h.GenerateMessageIDWithHostname(msgIDHost(sender)); err != nil {
		return err
	}
	raw, err := schedulingMessage(h, message.Method, subject, message.Data)
	if err != nil {
		return err
	}
	return m.submitCalendarMail(ctx, a, sender, recipients, raw)
}

// SendCalendarReminder sends an ordinary email to the selected mailbox. Check
// the saved recipient so reusing an account name cannot redirect old reminders.
func (m *Manager) SendCalendarReminder(ctx context.Context, accountName, recipient string, message CalendarEmail) error {
	a := m.account(accountName)
	if a == nil || !strings.EqualFold(a.cfg.Email, recipient) {
		return errors.New("the reminder mailbox is no longer available")
	}
	raw, _, err := buildMessage(a.cfg, ComposeInput{
		To: []string{a.cfg.Email}, Subject: message.Subject,
	}, time.Now(), message.Text, message.HTML)
	if err != nil {
		return err
	}
	return m.submitCalendarMail(ctx, a, a.cfg.Email, []string{a.cfg.Email}, raw)
}

// SendCalendarAgenda uses a configured sending identity and a single recipient.
func (m *Manager) SendCalendarAgenda(ctx context.Context, accountName, sender, recipient string, message CalendarEmail) error {
	a := m.account(accountName)
	if a == nil || sender == "" || recipient == "" {
		return errors.New("the daily agenda sender or recipient is unavailable")
	}
	identity := strings.EqualFold(sender, a.cfg.Email)
	for _, alias := range a.cfg.Aliases {
		identity = identity || strings.EqualFold(sender, alias.Email)
	}
	if !identity {
		return errors.New("the daily agenda sender is unavailable")
	}
	raw, _, err := buildMessage(a.cfg, ComposeInput{
		From: sender, To: []string{recipient}, Subject: message.Subject,
	}, time.Now(), message.Text, message.HTML)
	if err != nil {
		return err
	}
	return m.submitCalendarMail(ctx, a, sender, []string{recipient}, raw)
}

func (m *Manager) submitCalendarMail(ctx context.Context, a *account, sender string, recipients []string, raw []byte) error {
	var token string
	if a.cfg.Auth == "oauth2" {
		var err error
		token, err = m.accessToken(ctx, a.cfg.Name)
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

func calendarSchedulingSubject(message CalendarSchedulingMessage) string {
	clean := strings.NewReplacer("\r", " ", "\n", " ")
	title := strings.TrimSpace(clean.Replace(message.Title))
	if title == "" {
		title = "(no title)"
	}
	switch message.Method {
	case "REQUEST":
		return "Invitation: " + title
	case "CANCEL":
		return "Cancelled: " + title
	case "REPLY":
		subject := strings.TrimSpace(clean.Replace(message.ReplySubject))
		if subject == "" {
			subject = title
		}
		if strings.HasPrefix(strings.ToLower(subject), "re:") {
			return subject
		}
		return "Re: " + subject
	}
	return ""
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
	body := subject
	if method == "REPLY" {
		body = schedulingReplyText(data)
	}
	for _, part := range []struct {
		header emmail.InlineHeader
		body   []byte
	}{{text, []byte(toCRLF(body))}, {calendar, data}} {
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

func schedulingReplyText(data []byte) string {
	// Keep the optional organizer note readable in clients without calendar support.
	if cal, err := ical.NewDecoder(bytes.NewReader(data)).Decode(); err == nil {
		for _, event := range cal.Children {
			if event.Name != ical.CompEvent {
				continue
			}
			if comment := event.Props.Get(ical.PropComment); comment != nil {
				if note, err := comment.Text(); err == nil && note != "" {
					return note
				}
			}
			if attendee := event.Props.Get(ical.PropAttendee); attendee != nil {
				return "I " + partStatVerb(attendee.Params.Get(ical.ParamParticipationStatus)) + " the invitation."
			}
			break
		}
	}
	return "I responded to the invitation."
}
