// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

type capturedMeetingMail struct {
	account, from, method, data string
	to                          []string
}

type calendarTestMail struct {
	data      map[int64]string
	sent      []capturedMeetingMail
	sendError error
}

func (m *calendarTestMail) CalendarData(_ context.Context, msg *store.Message) ([]byte, error) {
	return []byte(m.data[msg.ID]), nil
}

func (m *calendarTestMail) SendCalendarScheduling(_ context.Context, account, from string, to []string, method, _ string, data []byte) error {
	m.sent = append(m.sent, capturedMeetingMail{account, from, method, string(data), to})
	return m.sendError
}

func newCalendarTest(t *testing.T, m *calendarTestMail) *Service {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	err = st.UpsertAccount(config.Account{Name: "work", Email: "me@example.com", IMAPHost: "imap.example.com", SMTPHost: "smtp.example.com",
		Aliases: []config.Alias{{Email: "alias@example.com"}}})
	if err != nil {
		t.Fatal(err)
	}
	return New(st, m)
}

const meetingRequest = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//Test//EN
METHOD:REQUEST
BEGIN:VEVENT
UID:original-1
DTSTAMP:20261126T123000Z
SEQUENCE:0
DTSTART:20261127T123000Z
DTEND:20261127T130000Z
SUMMARY:Planning
ORGANIZER:mailto:host@example.net
ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:alias@example.com
END:VEVENT
END:VCALENDAR`

func TestReplyUsesMatchingAliasAndKeepsOneCalendarEvent(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{data: map[int64]string{5: meetingRequest}}
	s := newCalendarTest(t, m)
	msg := &store.Message{ID: 5, Account: "work", FromAddress: "host@example.net"}
	event, err := s.RespondToMessage(ctx, msg, "accept")
	if err != nil || event.Response != "accepted" || event.ScheduleStatus != "pending" || event.MessageID != msg.ID {
		t.Fatalf("reply = %+v, %v", event, err)
	}
	duplicate, err := s.RespondToMessage(ctx, msg, "accept")
	if err != nil || duplicate.ID != event.ID {
		t.Fatalf("duplicate reply = %+v, %v", duplicate, err)
	}
	if delivered, err := s.dispatch(ctx); !delivered || err != nil {
		t.Fatalf("dispatch = %v, %v", delivered, err)
	}
	if delivered, err := s.dispatch(ctx); delivered || err != nil {
		t.Fatalf("duplicate dispatch = %v, %v", delivered, err)
	}
	if len(m.sent) != 1 {
		t.Fatalf("sent %d replies", len(m.sent))
	}
	reply := m.sent[0]
	if reply.account != "work" || reply.from != "alias@example.com" || reply.method != "REPLY" ||
		len(reply.to) != 1 || reply.to[0] != "host@example.net" ||
		!strings.Contains(reply.data, "PARTSTAT=ACCEPTED") || !strings.Contains(reply.data, "UID:original-1") {
		t.Fatalf("unexpected reply %+v", reply)
	}

	declined, err := s.Respond(ctx, event.ID, "decline")
	if err != nil || declined.ID != event.ID || declined.Response != "declined" {
		t.Fatalf("decline = %+v, %v", declined, err)
	}
	list, err := s.Events(ctx, event.Start.Add(-time.Hour), event.End.Add(time.Hour))
	if err != nil || len(list) != 0 {
		t.Fatalf("declined event appears in range: %+v, %v", list, err)
	}

	copy, err := s.AddMessageCopy(ctx, msg, LocalID)
	if err != nil || copy.ID == event.ID || copy.UID == event.UID || copy.Organizer != "" || len(copy.Attendees) != 0 {
		t.Fatalf("independent copy = %+v, %v", copy, err)
	}
	retry, err := s.AddMessageCopy(ctx, msg, LocalID)
	if err != nil || retry.ID != copy.ID {
		t.Fatalf("second copy = %+v, %v", retry, err)
	}
	linked, err := s.MessageCopy(ctx, msg.ID)
	if err != nil || linked.ID != copy.ID {
		t.Fatalf("linked copy = %+v, %v", linked, err)
	}
}

func TestCalendarMailRetriesOnlyDefiniteFailures(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{sendError: errors.New("SMTP rejected")}
	s := newCalendarTest(t, m)
	start := time.Date(2026, 11, 27, 12, 30, 0, 0, time.UTC)
	event, err := s.SaveEvent(ctx, Event{Title: "Planning", MailAccount: "work", Attendees: []string{"guest@example.net"},
		Start: start, End: start.Add(time.Hour)}, true)
	if err != nil || event.ScheduleStatus != "pending" {
		t.Fatalf("save = %+v, %v", event, err)
	}
	if worked, err := s.dispatch(ctx); !worked || err != nil {
		t.Fatalf("dispatch = %v, %v", worked, err)
	}
	m.sendError = mail.ErrCalendarDeliveryUncertain
	retried, err := s.RetryScheduling(ctx, event.ID, event.Revision)
	if err != nil || retried.ScheduleStatus != "pending" {
		t.Fatalf("retry = %+v, %v", retried, err)
	}
	if worked, err := s.dispatch(ctx); !worked || err != nil {
		t.Fatalf("dispatch retry = %v, %v", worked, err)
	}
	uncertain, err := s.Event(ctx, event.ID)
	if err != nil || uncertain.ScheduleStatus != "uncertain" {
		t.Fatalf("uncertain = %+v, %v", uncertain, err)
	}
	if _, err := s.RetryScheduling(ctx, event.ID, event.Revision); !errors.Is(err, ErrConflict) {
		t.Fatalf("uncertain retry = %v, want a conflict", err)
	}
	if len(m.sent) != 2 || m.sent[0].method != "REQUEST" || m.sent[0].data != m.sent[1].data {
		t.Fatalf("retry changed the payload or sent an extra message: %+v", m.sent)
	}
}
