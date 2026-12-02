// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/mail"
)

type reminderTestMessage struct{ account, recipient, subject, body string }

type reminderTestMail struct {
	calendarTestMail
	messages []reminderTestMessage
	sendErr  error
}

func (m *reminderTestMail) SendCalendarReminder(_ context.Context, account, recipient, subject, body string) error {
	m.messages = append(m.messages, reminderTestMessage{account, recipient, subject, body})
	return m.sendErr
}

func TestEmailReminderFollowsEventChangesAndSurvivesRestart(t *testing.T) {
	ctx := t.Context()
	m := &reminderTestMail{}
	s := newCalendarTest(t, &m.calendarTestMail)
	davtest.Calendar(t, s.store.DB, LocalID+1)
	s.mail = m
	start := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, 10)
	pref := EmailReminder{Days: 2, Account: "work", TimeZone: "UTC"}
	event, err := s.SaveEventWithReminder(ctx, Event{
		Title: "Planning", Start: start, End: start.Add(time.Hour), Attendees: []string{"guest@example.net"},
	}, false, pref)
	if err != nil {
		t.Fatal(err)
	}
	if got, inherited, err := s.EventEmailReminder(ctx, event); err != nil || inherited || got.Recipient != "me@example.com" || got.Days != 2 {
		t.Fatalf("saved preference = %+v (inherited %t), %v", got, inherited, err)
	}
	event.Title, event.Location, event.Description = "Release planning", "Room 7", "Bring the agenda."
	event.Start, event.End = start.AddDate(0, 0, 1), start.AddDate(0, 0, 1).Add(time.Hour)
	if _, err := s.SaveEvent(ctx, event, false); err != nil {
		t.Fatal(err)
	}
	oldDue := start.AddDate(0, 0, -pref.Days)
	if err := s.dispatchEmailReminders(ctx, oldDue); err != nil || len(m.messages) != 0 {
		t.Fatalf("reminder at old time = %+v, %v", m.messages, err)
	}

	newDue := event.Start.AddDate(0, 0, -pref.Days)
	if err := s.dispatchEmailReminders(ctx, newDue); err != nil || len(m.messages) != 1 {
		t.Fatalf("reminder at new time = %+v, %v", m.messages, err)
	}
	got := m.messages[0]
	if got.account != "work" || got.recipient != "me@example.com" || got.subject != "Reminder: Release planning" ||
		!strings.Contains(got.body, event.Start.Format("Mon, 2 Jan 2006 at 15:04 MST")) ||
		!strings.Contains(got.body, "Room 7") || !strings.Contains(got.body, "Bring the agenda.") {
		t.Fatalf("reminder contents = %+v", got)
	}
	restarted := New(s.store, m)
	if err := restarted.dispatchEmailReminders(ctx, newDue.Add(time.Minute)); err != nil || len(m.messages) != 1 {
		t.Fatalf("reminder duplicated after restart = %+v, %v", m.messages, err)
	}
}

func TestEmailReminderSeriesAndOccurrenceOverrides(t *testing.T) {
	ctx := t.Context()
	m := &reminderTestMail{}
	s := newCalendarTest(t, &m.calendarTestMail)
	davtest.Calendar(t, s.store.DB, LocalID+1)
	s.mail = m
	start := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, 15)
	series, err := s.SaveEventWithReminder(ctx, Event{
		Title: "Weekly planning", Start: start, End: start.Add(time.Hour), RecurrenceRule: "FREQ=WEEKLY;COUNT=3",
	}, false, EmailReminder{Days: 1, Account: "work", TimeZone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	items, err := s.Events(ctx, start, start.AddDate(0, 0, 16))
	if err != nil || len(items) != 3 {
		t.Fatalf("projected events = %+v, %v", items, err)
	}
	first, second, third := items[0], items[1], items[2]
	if pref, inherited, err := s.EventEmailReminder(ctx, first); err != nil || !inherited || pref.Days != 1 {
		t.Fatalf("series preference = %+v (inherited %t), %v", pref, inherited, err)
	}
	if err := s.SetEventEmailReminder(ctx, series.ID, first.Occurrence, first.Revision, EmailReminder{}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEventEmailReminder(ctx, series.ID, second.Occurrence, second.Revision, EmailReminder{Days: 2, Account: "work", TimeZone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	second.Title = "Moved planning"
	second.Start, second.End = second.Start.Add(time.Hour), second.End.Add(time.Hour)
	moved, err := s.SaveEvent(ctx, second, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteEventOccurrence(ctx, series.ID, 0, third.Occurrence, false); err != nil {
		t.Fatal(err)
	}
	if err := s.dispatchEmailReminders(ctx, first.Start.AddDate(0, 0, -1)); err != nil || len(m.messages) != 0 {
		t.Fatalf("disabled occurrence delivered = %+v, %v", m.messages, err)
	}
	if err := s.dispatchEmailReminders(ctx, moved.Start.AddDate(0, 0, -2)); err != nil || len(m.messages) != 1 || m.messages[0].subject != "Reminder: Moved planning" {
		t.Fatalf("moved occurrence override = %+v, %v", m.messages, err)
	}
	if err := s.dispatchEmailReminders(ctx, third.Start.AddDate(0, 0, -1)); err != nil || len(m.messages) != 1 {
		t.Fatalf("cancelled occurrence delivered = %+v, %v", m.messages, err)
	}

	current, err := s.EventOccurrence(ctx, series.ID, first.Occurrence)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetEventEmailReminder(ctx, series.ID, first.Occurrence, current.Revision, EmailReminder{Days: -1}); err != nil {
		t.Fatal(err)
	}
	if pref, inherited, err := s.EventEmailReminder(ctx, current); err != nil || !inherited || pref.Days != 1 {
		t.Fatalf("restored series preference = %+v (inherited %t), %v", pref, inherited, err)
	}
}

func TestEmailReminderDeliveryRetriesCertainFailures(t *testing.T) {
	ctx := t.Context()
	m := &reminderTestMail{sendErr: errors.New("temporary SMTP failure")}
	s := newCalendarTest(t, &m.calendarTestMail)
	davtest.Calendar(t, s.store.DB, LocalID+1)
	s.mail = m
	start := time.Now().UTC().Truncate(time.Second).Add(12 * time.Hour)
	event, err := s.SaveEventWithReminder(ctx, Event{
		Title: "Deadline", Start: start, End: start.Add(time.Hour),
	}, false, EmailReminder{Days: 1, Account: "work", TimeZone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	deliver := func(at time.Time, attempts int, state string) {
		t.Helper()
		if err := s.dispatchEmailReminders(ctx, at); err != nil || len(m.messages) != attempts {
			t.Fatalf("attempts at %s = %d, %v, want %d", at, len(m.messages), err, attempts)
		}
		pref, _, err := s.EventEmailReminder(ctx, event)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.EventEmailReminderDelivery(ctx, event, pref)
		if err != nil || got != state {
			t.Fatalf("delivery state = %q, %v, want %q", got, err, state)
		}
	}
	deliver(now, 1, "retry")
	deliver(now.Add(time.Minute), 1, "retry")
	m.sendErr = mail.ErrCalendarDeliveryUncertain
	deliver(now.Add(11*time.Minute), 2, "uncertain")
	m.sendErr = nil
	deliver(now.Add(22*time.Minute), 2, "uncertain")
}

func TestEmailReminderTimesAcrossDaylightSaving(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC)
	pref := EmailReminder{Days: 2, TimeZone: zone.String()}
	start, due := reminderTimes(Event{AllDay: true, Start: date}, pref)
	if start.Format(time.RFC3339) != "2026-03-30T00:00:00+02:00" || due.Format(time.RFC3339) != "2026-03-28T09:00:00+01:00" {
		t.Fatalf("all-day window = %s, %s", start, due)
	}
	start, due = reminderTimes(Event{TimeZone: zone.String(), Start: date.Add(13 * time.Hour)}, pref)
	if start.Format(time.RFC3339) != "2026-03-30T15:00:00+02:00" || due.Format(time.RFC3339) != "2026-03-28T15:00:00+01:00" {
		t.Fatalf("timed window = %s, %s", start, due)
	}
	_, fallback := reminderTimes(Event{Start: date.Add(13 * time.Hour)}, pref)
	if !fallback.Equal(due) {
		t.Fatalf("timed event without a zone is due at %s, want %s", fallback, due)
	}
}
