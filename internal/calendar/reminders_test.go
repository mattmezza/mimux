// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/mail"
)

type reminderTestMessage struct{ account, recipient, subject, body, html string }

type reminderTestMail struct {
	calendarTestMail
	messages []reminderTestMessage
	sendErr  error
}

func (m *reminderTestMail) SendCalendarReminder(_ context.Context, account, recipient string, message mail.CalendarEmail) error {
	m.messages = append(m.messages, reminderTestMessage{account, recipient, message.Subject, message.Text, message.HTML})
	return m.sendErr
}

func TestEmailReminderFollowsEventChangesAndSurvivesRestart(t *testing.T) {
	ctx := t.Context()
	m := &reminderTestMail{}
	s := newCalendarTest(t, &m.calendarTestMail)
	davtest.Calendar(t, s.store.DB, LocalID+1)
	s.mail = m
	start := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, 10)
	pref := Reminder{Days: 2, Account: "work", TimeZone: "UTC"}
	event, err := s.SaveEventWithReminders(ctx, Event{
		Title: "Planning", Start: start, End: start.Add(time.Hour), Attendees: []string{"guest@example.net"},
	}, false, ReminderUpdate{Reminders: []Reminder{pref}})
	if err != nil {
		t.Fatal(err)
	}
	if got, inherited, err := s.EventReminders(ctx, event); err != nil || inherited || len(got) != 1 || got[0].Recipient != "me@example.com" || got[0].Days != 2 {
		t.Fatalf("saved preference = %+v (inherited %t), %v", got, inherited, err)
	}
	event.Title, event.Location, event.Description = "Release planning", "Room 7", "Bring the agenda."
	event.Start, event.End = start.AddDate(0, 0, 1), start.AddDate(0, 0, 1).Add(time.Hour)
	if _, err := s.SaveEvent(ctx, event, false); err != nil {
		t.Fatal(err)
	}
	oldDue := start.AddDate(0, 0, -pref.Days)
	if err := s.dispatchReminders(ctx, oldDue); err != nil || len(m.messages) != 0 {
		t.Fatalf("reminder at old time = %+v, %v", m.messages, err)
	}

	newDue := event.Start.AddDate(0, 0, -pref.Days)
	if err := s.dispatchReminders(ctx, newDue); err != nil || len(m.messages) != 1 {
		t.Fatalf("reminder at new time = %+v, %v", m.messages, err)
	}
	got := m.messages[0]
	if got.account != "work" || got.recipient != "me@example.com" || got.subject != "Reminder: Release planning" ||
		!strings.Contains(got.body, event.Start.Format("Mon, 2 Jan 2006 at 15:04")+"–"+event.End.Format("15:04 MST")) ||
		!strings.Contains(got.body, "Room 7") || !strings.Contains(got.body, "Bring the agenda.") ||
		!strings.Contains(got.html, "2 days before") || !strings.Contains(got.html, "Room 7") {
		t.Fatalf("reminder contents = %+v", got)
	}
	restarted := New(s.store, m)
	if err := restarted.dispatchReminders(ctx, newDue.Add(time.Minute)); err != nil || len(m.messages) != 1 {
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
	series, err := s.SaveEventWithReminders(ctx, Event{
		Title: "Weekly planning", Start: start, End: start.Add(time.Hour), RecurrenceRule: "FREQ=WEEKLY;COUNT=3",
	}, false, ReminderUpdate{Reminders: []Reminder{{Days: 1, Account: "work", TimeZone: "UTC"}}})
	if err != nil {
		t.Fatal(err)
	}
	items, err := s.Events(ctx, start, start.AddDate(0, 0, 16))
	if err != nil || len(items) != 3 {
		t.Fatalf("projected events = %+v, %v", items, err)
	}
	first, second, third := items[0], items[1], items[2]
	if pref, inherited, err := s.EventReminders(ctx, first); err != nil || !inherited || len(pref) != 1 || pref[0].Days != 1 {
		t.Fatalf("series preference = %+v (inherited %t), %v", pref, inherited, err)
	}
	if err := s.SetEventReminders(ctx, series.ID, first.Occurrence, first.Revision, ReminderUpdate{}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEventReminders(ctx, series.ID, second.Occurrence, second.Revision, ReminderUpdate{Reminders: []Reminder{{Days: 2, Account: "work", TimeZone: "UTC"}}}); err != nil {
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
	if err := s.dispatchReminders(ctx, first.Start.AddDate(0, 0, -1)); err != nil || len(m.messages) != 0 {
		t.Fatalf("disabled occurrence delivered = %+v, %v", m.messages, err)
	}
	if err := s.dispatchReminders(ctx, moved.Start.AddDate(0, 0, -2)); err != nil || len(m.messages) != 1 || m.messages[0].subject != "Reminder: Moved planning" {
		t.Fatalf("moved occurrence override = %+v, %v", m.messages, err)
	}
	if err := s.dispatchReminders(ctx, third.Start.AddDate(0, 0, -1)); err != nil || len(m.messages) != 1 {
		t.Fatalf("cancelled occurrence delivered = %+v, %v", m.messages, err)
	}

	current, err := s.EventOccurrence(ctx, series.ID, first.Occurrence)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetEventReminders(ctx, series.ID, first.Occurrence, current.Revision, ReminderUpdate{Inherit: true}); err != nil {
		t.Fatal(err)
	}
	if pref, inherited, err := s.EventReminders(ctx, current); err != nil || !inherited || len(pref) != 1 || pref[0].Days != 1 {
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
	event, err := s.SaveEventWithReminders(ctx, Event{
		Title: "Deadline", Start: start, End: start.Add(time.Hour),
	}, false, ReminderUpdate{Reminders: []Reminder{{Days: 1, Account: "work", TimeZone: "UTC"}}})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	deliver := func(at time.Time, attempts int, state string) {
		t.Helper()
		if err := s.dispatchReminders(ctx, at); err != nil || len(m.messages) != attempts {
			t.Fatalf("attempts at %s = %d, %v, want %d", at, len(m.messages), err, attempts)
		}
		pref, _, err := s.EventReminders(ctx, event)
		if err != nil || len(pref) != 1 {
			t.Fatalf("expected one preference, got %+v, %v", pref, err)
		}
		got, err := s.EventReminderDelivery(ctx, event, pref[0], false)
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

func TestRemindersDeliverPushAndEmailIndependently(t *testing.T) {
	ctx := t.Context()
	m := &reminderTestMail{}
	s := newCalendarTest(t, &m.calendarTestMail)
	davtest.Calendar(t, s.store.DB, LocalID+1)
	s.mail = m
	start := time.Now().UTC().AddDate(0, 0, 10).Truncate(time.Second)
	pref := Reminder{Days: 1, Account: "work", TimeZone: "UTC", Push: true}
	series, err := s.SaveEventWithReminders(ctx, Event{
		Title: "Design review", Start: start, End: start.Add(time.Hour), RecurrenceRule: "FREQ=WEEKLY;COUNT=2",
	}, false, ReminderUpdate{Reminders: []Reminder{pref}})
	if err != nil {
		t.Fatal(err)
	}
	events, err := s.Events(ctx, start, start.AddDate(0, 0, 8))
	if err != nil || len(events) != 2 {
		t.Fatalf("events = %v, %v", events, err)
	}
	first, second := events[0], events[1]
	override := Reminder{Days: 2, Push: true, TimeZone: "UTC"}
	if err := s.SetEventReminders(ctx, series.ID, second.Occurrence, second.Revision, ReminderUpdate{Reminders: []Reminder{override}}); err != nil {
		t.Fatal(err)
	}

	due := first.Start.AddDate(0, 0, -1)
	dispatch := func(now time.Time, email, push int) {
		t.Helper()
		if err := s.dispatchReminders(ctx, now); err != nil || len(m.messages) != email || len(m.pushes) != push {
			t.Fatalf("attempts at %s = %d email, %d push; want %d, %d (%v)", now, len(m.messages), len(m.pushes), email, push, err)
		}
	}
	m.pushError = errors.New("push temporarily unavailable")
	dispatch(due.Add(-time.Minute), 0, 0)
	dispatch(due, 1, 1)
	dispatch(due.Add(time.Minute), 1, 1)
	m.pushError = nil
	dispatch(due.Add(11*time.Minute), 1, 2)
	dispatch(due.Add(22*time.Minute), 1, 2)
	if m.pushes[0].Key != m.pushes[1].Key {
		t.Fatalf("retry changed notification identity: %+v", m.pushes)
	}
	dispatch(second.Start.AddDate(0, 0, -2), 1, 3)
	push := m.pushes[2]
	target, err := url.Parse(push.Path)
	if err != nil || target.Path != "/calendar/events/"+strconv.FormatInt(series.ID, 10) ||
		target.Query().Get("occurrence") != second.Occurrence || push.Title != series.Title ||
		push.Key == m.pushes[0].Key || !strings.Contains(push.Body, second.Start.Format("15:04")) {
		t.Fatalf("push for occurrence = %+v, %v", push, err)
	}
}

func TestEmailReminderTimesAcrossDaylightSaving(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC)
	pref := Reminder{Days: 2, TimeZone: zone.String()}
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

func TestMultipleEmailRemindersWithConfiguredClock(t *testing.T) {
	ctx := t.Context()
	m := &reminderTestMail{}
	s := newCalendarTest(t, &m.calendarTestMail)
	davtest.Calendar(t, s.store.DB, LocalID+1)
	s.mail = m
	zone, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetReminderClock(EmailClock{Time: "06:30", TimeZone: zone.String()}); err != nil {
		t.Fatal(err)
	}
	start := time.Now().In(zone).AddDate(0, 0, 30).Truncate(time.Second)
	prefs := ReminderUpdate{Reminders: []Reminder{
		{Days: 7, Account: "work", TimeZone: "UTC"},
		{Days: 2, Account: "work", TimeZone: "UTC"},
	}}
	series, err := s.SaveEventWithReminders(ctx, Event{
		Title: "Weekly planning", Start: start, End: start.Add(time.Hour), RecurrenceRule: "FREQ=WEEKLY;COUNT=3",
	}, false, prefs)
	if err != nil {
		t.Fatal(err)
	}
	items, err := s.Events(ctx, start, start.AddDate(0, 0, 16))
	if err != nil || len(items) != 3 {
		t.Fatalf("occurrences = %+v, %v", items, err)
	}
	first, second := items[0], items[1]
	if err := s.SetEventReminders(ctx, series.ID, second.Occurrence, second.Revision, ReminderUpdate{}); err != nil {
		t.Fatal(err)
	}
	dispatch := func(at time.Time, want int) {
		t.Helper()
		if err := s.dispatchReminders(ctx, at); err != nil || len(m.messages) != want {
			t.Fatalf("dispatch at %s = %d, %v; want %d", at, len(m.messages), err, want)
		}
	}
	firstDue := scheduledCalendarTime(first.Start.In(zone).AddDate(0, 0, -7), "06:30")
	secondDue := scheduledCalendarTime(first.Start.In(zone).AddDate(0, 0, -2), "06:30")
	dispatch(firstDue.Add(-time.Minute), 0)
	dispatch(firstDue, 1)
	dispatch(firstDue.Add(time.Minute), 1)
	dispatch(secondDue, 2)
	got, inherited, err := s.EventReminders(ctx, first)
	if err != nil || !inherited || len(got) != 2 {
		t.Fatalf("inherited rules = %+v, %v, %v", got, inherited, err)
	}
	for _, pref := range got {
		if state, err := s.EventReminderDelivery(ctx, first, pref, false); err != nil || state != "sent" {
			t.Fatalf("delivery for %d days = %q, %v", pref.Days, state, err)
		}
	}
	if got, inherited, err := s.EventReminders(ctx, second); err != nil || inherited || len(got) != 0 {
		t.Fatalf("explicitly disabled rules = %+v, %v, %v", got, inherited, err)
	}
	dispatch(scheduledCalendarTime(second.Start.In(zone).AddDate(0, 0, -2), "06:30"), 2)
}
