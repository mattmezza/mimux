// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/dav/davtest"
)

func TestMoveAndRescheduleSeriesKeepsEventIDAndReminder(t *testing.T) {
	ctx := t.Context()
	s := newCalendarTest(t, &calendarTestMail{})
	davtest.Calendar(t, s.store.DB, LocalID)
	davtest.Calendar(t, s.store.DB, LocalID+1)
	start := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	series, err := s.SaveEventWithReminder(ctx, Event{
		CalendarID: LocalID, Title: "Lunch", Start: start, End: start.Add(time.Hour),
		RecurrenceRule: "FREQ=WEEKLY;BYDAY=FR;COUNT=3",
	}, false, EmailReminder{Days: 1, Account: "work", Recipient: "me@example.com", TimeZone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	oldResource, err := s.entry(ctx, series.ID)
	if err != nil {
		t.Fatal(err)
	}
	occurrence, err := s.EventOccurrence(ctx, series.ID, "20261211T120000Z")
	if err != nil {
		t.Fatal(err)
	}
	occurrence.Title = "Special lunch"
	if _, err := s.SaveEvent(ctx, occurrence, false); err != nil {
		t.Fatal(err)
	}
	series, err = s.Event(ctx, series.ID)
	if err != nil {
		t.Fatal(err)
	}
	series.CalendarID = LocalID + 1
	series.Start = start.Add(3*24*time.Hour + 90*time.Minute)
	series.End = series.Start.Add(time.Hour)
	series.RecurrenceRule = "FREQ=WEEKLY;BYDAY=MO;COUNT=3"
	moved, err := s.SaveEvent(ctx, series, false)
	if err != nil || moved.ID != series.ID || moved.CalendarID != LocalID+1 || moved.UID != series.UID {
		t.Fatalf("moved = %+v, %v", moved, err)
	}
	items, err := s.Events(ctx, start.AddDate(0, 0, -1), start.AddDate(0, 0, 21))
	if err != nil || len(items) != 3 {
		t.Fatalf("rescheduled items = %+v, %v", items, err)
	}
	for i, event := range items {
		if event.CalendarID != moved.CalendarID || !event.Start.Equal(moved.Start.AddDate(0, 0, 7*i)) || event.Title != "Lunch" {
			t.Fatalf("old time or override still appears: %+v", event)
		}
	}
	original, err := s.source(ctx, LocalID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := remoteEventETag(ctx, original, oldResource.href); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old event still exists on provider: %v", err)
	}
	var reminders int
	if err := s.store.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM calendar_email_reminders WHERE event_id=?", moved.ID).
		Scan(&reminders); err != nil || reminders != 1 {
		t.Fatalf("reminders = %d, %v", reminders, err)
	}
}

func TestMoveRollsBackDestinationWhenSourceChanged(t *testing.T) {
	ctx := t.Context()
	s := newCalendarTest(t, &calendarTestMail{})
	var blockDelete atomic.Bool
	original := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			w.Header().Set("ETag", `"old"`)
			w.WriteHeader(http.StatusCreated)
		case http.MethodDelete:
			if blockDelete.Load() {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			w.Header().Set("ETag", `"new"`)
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected method %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(original.Close)
	if _, err := s.store.DB.Exec(`UPDATE calendar_sources SET endpoint=?, kind='caldav', collection='/calendar/' WHERE id=?`, original.URL, LocalID); err != nil {
		t.Fatal(err)
	}
	davtest.Calendar(t, s.store.DB, LocalID+1)
	start := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	event, err := s.SaveEvent(ctx, Event{CalendarID: LocalID, Title: "Lunch", Start: start, End: start.Add(time.Hour)}, false)
	if err != nil {
		t.Fatal(err)
	}
	// Switch the simulated source to report a conflicting update on DELETE.
	blockDelete.Store(true)
	event.CalendarID = LocalID + 1
	if _, err := s.SaveEvent(ctx, event, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("move with stale source ETag = %v", err)
	}
	result, err := s.Event(ctx, event.ID)
	if err != nil || result.CalendarID != LocalID || result.Revision != event.Revision {
		t.Fatalf("original should still be intact: %+v, %v", result, err)
	}
	destination, err := s.source(ctx, LocalID+1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := remoteEventETag(ctx, destination, event.UID+".ics"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("destination copy was left behind: %v", err)
	}
}

func TestSharedGoogleOrganizerBelongsToItsCalendar(t *testing.T) {
	const raw = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Test//EN\r\nBEGIN:VEVENT\r\nUID:shared\r\n" +
		"DTSTAMP:20261204T110000Z\r\nDTSTART:20261204T120000Z\r\nDTEND:20261204T123000Z\r\n" +
		"ORGANIZER;CN=Family:mailto:family@group.calendar.google.com\r\nATTENDEE:mailto:guest@example.net\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	cal, err := parseCalendar([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	r := entry{kind: "caldav", writable: true, autoSchedule: true, googleAccount: "google-user",
		collection: "/caldav/v2/family%40group.calendar.google.com/events/"}
	item := r.view(cal.Events()[0].Component, nil)
	if !item.SharedOrganizer || !item.ProviderSchedules || !item.CanEdit || item.CanRespond || item.OrganizerName != "Family" {
		t.Fatalf("shared calendar event = %+v", item)
	}
	r.collection = "/caldav/v2/other%40group.calendar.google.com/events/"
	if item := r.view(cal.Events()[0].Component, nil); item.SharedOrganizer || item.CanEdit {
		t.Fatalf("an event imported into another calendar must retain the external organizer: %+v", item)
	}
}
