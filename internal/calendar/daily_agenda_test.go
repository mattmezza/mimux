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
	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

type agendaTestMail struct {
	calendarTestMail
	account, sender, recipient, subject, body, html string
	attempts                                        int
	err                                             error
}

func (m *agendaTestMail) SendCalendarAgenda(_ context.Context, account, sender, recipient string, message mail.CalendarEmail) error {
	m.account, m.sender, m.recipient, m.subject, m.body = account, sender, recipient, message.Subject, message.Text
	m.html = message.HTML
	m.attempts++
	return m.err
}

func TestDailyAgendaScheduleSelectionAndRestore(t *testing.T) {
	ctx := t.Context()
	m := &agendaTestMail{}
	s := newCalendarTest(t, &m.calendarTestMail)
	s.mail = m
	davtest.Calendar(t, s.store.DB, 2)
	davtest.Calendar(t, s.store.DB, 3)
	if err := s.store.UpsertAccount(config.Account{Name: "work", Provider: "gmail", Email: "me@example.com",
		Aliases: []config.Alias{{Email: "agenda@example.com"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetSetting(store.CalendarDisplaySetting, `{"timezone":"Europe/Zurich"}`); err != nil {
		t.Fatal(err)
	}
	pref, ids, err := s.DailyAgendaSettings(ctx)
	if err != nil || pref.Enabled || pref.Time != "05:00" || pref.Selected || len(ids) != 0 {
		t.Fatalf("defaults = %+v, %v, %v", pref, ids, err)
	}
	zone := s.emailLocation(pref.TimeZone)
	day := time.Date(2026, 3, 29, 0, 0, 0, 0, zone) // daylight saving begins
	work := Event{CalendarID: 2, Title: "Planning", Location: "Room 7", Description: "Bring <notes>", Start: day.Add(9 * time.Hour), End: day.Add(10 * time.Hour)}
	allDay := Event{CalendarID: 2, Title: "All-day conference", Start: day, End: day.AddDate(0, 0, 1), AllDay: true,
		RecurrenceRule: "FREQ=DAILY;COUNT=2"}
	other := Event{CalendarID: 3, Title: "Other calendar", Start: day.Add(12 * time.Hour), End: day.Add(13 * time.Hour)}
	next := Event{CalendarID: 2, Title: "Tomorrow", Start: day.AddDate(0, 0, 1), End: day.AddDate(0, 0, 1).Add(time.Hour)}
	for _, event := range []Event{work, allDay, other, next} {
		if _, err := s.SaveEvent(ctx, event, false); err != nil {
			t.Fatal(err)
		}
	}
	due := time.Date(2026, 3, 29, 5, 0, 0, 0, zone)
	assertAttempts := func(service *Service, now time.Time, want int) {
		t.Helper()
		if err := service.dispatchDailyAgenda(ctx, now); err != nil || m.attempts != want {
			t.Fatalf("dispatch at %s = %d, %v; want %d", now, m.attempts, err, want)
		}
	}
	assertAttempts(s, due, 0)
	pref.Enabled, pref.Selected = true, true
	if err := s.SetDailyAgendaSettings(ctx, pref, []int64{2}); err != nil {
		t.Fatal(err)
	}
	assertAttempts(s, due.Add(-time.Minute), 0)
	assertAttempts(s, due, 1)
	if m.sender != "me@example.com" || m.recipient != m.sender || m.account != "work" ||
		!strings.Contains(m.subject, "Sunday, 29 March") || !strings.Contains(m.body, "10:00–11:00  Planning") ||
		!strings.Contains(m.body, "Room 7") || !strings.Contains(m.body, "All day  All-day conference") ||
		strings.Contains(m.body, "Other calendar") || strings.Contains(m.body, "Tomorrow") ||
		!strings.Contains(m.html, "Bring &lt;notes&gt;") || !strings.Contains(m.html, "10:00–11:00") || strings.Contains(m.html, "Other calendar") {
		t.Fatalf("agenda = %+v", m)
	}
	restarted := New(s.store, m)
	assertAttempts(restarted, due.Add(time.Hour), 1)
	pref.Push = true
	if err := s.SetDailyAgendaSettings(ctx, pref, []int64{2}); err != nil {
		t.Fatal(err)
	}
	m.pushError = errors.New("push temporarily unavailable")
	assertAttempts(s, due.Add(time.Hour), 1)
	assertAttempts(s, due.Add(time.Hour+time.Minute), 1)
	if len(m.pushes) != 1 {
		t.Fatalf("agenda pushes after first failure = %d", len(m.pushes))
	}
	m.pushError = nil
	assertAttempts(restarted, due.Add(time.Hour+11*time.Minute), 1)
	if len(m.pushes) != 2 {
		t.Fatalf("agenda pushes after retry = %d", len(m.pushes))
	}
	push := m.pushes[1]
	if !strings.Contains(push.Body, "2 events") || !strings.Contains(push.Body, "All-day conference") ||
		strings.Contains(push.Body, "Other calendar") || !strings.HasPrefix(push.Path, "/calendar?date=2026-03-29&filter=1&source=2") {
		t.Fatalf("daily push = %+v", push)
	}
	pref.Sender, pref.Recipient = "agenda@example.com", "recipient@example.net"
	if err := s.SetDailyAgendaSettings(ctx, pref, []int64{2}); err != nil {
		t.Fatal(err)
	}
	m.err = mail.ErrCalendarDeliveryUncertain
	assertAttempts(s, due.AddDate(0, 0, 1), 2)
	assertAttempts(restarted, due.AddDate(0, 0, 1).Add(time.Hour), 2)
	if m.sender != pref.Sender || m.recipient != pref.Recipient || !strings.Contains(m.body, "All-day conference") {
		t.Fatalf("next day's agenda = %+v", m)
	}

	if err := s.SetReminderClock(EmailClock{Time: "08:30", TimeZone: "Europe/Zurich"}); err != nil {
		t.Fatal(err)
	}
	export, err := s.store.Export()
	if err != nil {
		t.Fatal(err)
	}
	dst, err := store.Open(filepath.Join(t.TempDir(), "restored.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dst.Close() })
	davtest.Calendar(t, dst.DB, 2)
	if _, err := dst.Import(export); err != nil {
		t.Fatal(err)
	}
	restored := New(dst, m)
	got, restoredIDs, err := restored.DailyAgendaSettings(ctx)
	if err != nil || len(restoredIDs) != 1 || restoredIDs[0] == 2 || got.Sender != pref.Sender ||
		got.Recipient != pref.Recipient || got.EmailClock != pref.EmailClock || !got.Selected || !got.Enabled || !got.Push {
		t.Fatalf("restored agenda = %+v, %v, %v", got, restoredIDs, err)
	}
	if got := restored.ReminderClock(); got.Time != "08:30" || got.TimeZone != "Europe/Zurich" {
		t.Fatalf("restored reminder schedule = %+v", got)
	}
	var count int
	if err := dst.DB.QueryRow("SELECT count(*) FROM calendar_agenda_deliveries").Scan(&count); err != nil || count != 0 {
		t.Fatalf("restored transient delivery rows = %d, %v", count, err)
	}
}

func TestDailyAgendaPushWithoutMailAccount(t *testing.T) {
	ctx := t.Context()
	m := &agendaTestMail{}
	s := newCalendarTest(t, &m.calendarTestMail)
	s.mail = m
	if err := s.store.DeleteAccount("work"); err != nil {
		t.Fatal(err)
	}
	pref := AgendaSettings{Enabled: true, NoEmail: true}
	if err := s.SetDailyAgendaSettings(ctx, pref, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("agenda without a channel returned %v", err)
	}
	pref.Push = true
	if err := s.SetDailyAgendaSettings(ctx, pref, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 8, 0, 0, 0, s.emailLocation(""))
	if err := s.dispatchDailyAgenda(ctx, now); err != nil || m.attempts != 0 || len(m.pushes) != 1 || m.pushes[0].Body != "0 events" {
		t.Fatalf("push-only agenda = %+v, %v", m, err)
	}
}
