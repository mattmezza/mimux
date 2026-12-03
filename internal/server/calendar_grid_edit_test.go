// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/dav/davtest"
)

func TestCalendarGridEdit(t *testing.T) {
	s := serverWith(t, nil, nil)
	davtest.Calendar(t, s.store.DB, 1)
	router := chi.NewRouter()
	s.mountCalendarRoutes(router)
	start := time.Date(2026, time.November, 27, 12, 10, 0, 0, time.UTC)
	event, err := s.calendar.SaveEvent(t.Context(), calendar.Event{
		CalendarID: calendar.LocalID, Title: "Planning", Description: "Agenda inside", Location: "Room 2",
		TimeZone: "Asia/Tokyo", Start: start, End: start.Add(90 * time.Minute),
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/calendar/events/%d/time?date=2026-11-27&timezone=Europe%%2FZurich", event.ID)
	post := func(operation, value string, revision int64, status int, content string) {
		t.Helper()
		form := url.Values{"operation": {operation}, "value": {value}, "revision": {strconv.FormatInt(revision, 10)}, "zone": {"Europe/Zurich"}}
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("HX-Request", "true")
		r.Header.Set("HX-Target", "calendar-body")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status || !strings.Contains(w.Body.String(), content) {
			t.Fatalf("%s to %s returned %d, want %d with %q", operation, value, w.Code, status, content)
		}
	}
	read := func() calendar.Event {
		t.Helper()
		ev, err := s.calendar.Event(t.Context(), event.ID)
		if err != nil {
			t.Fatal(err)
		}
		return ev
	}
	post("move", "1500", event.Revision, http.StatusOK, `data-calendar-start="2026-11-28T14:10"`)
	moved := read()
	if !moved.Start.Equal(start.Add(25*time.Hour)) || moved.End.Sub(moved.Start) != 90*time.Minute ||
		moved.Title != event.Title || moved.Description != event.Description || moved.Location != event.Location || moved.TimeZone != event.TimeZone {
		t.Fatalf("moved event = %+v", moved)
	}
	post("end", "2026-11-28T16:00", event.Revision, http.StatusConflict, "This event changed elsewhere.")
	post("end", "2026-11-28T14:00", moved.Revision, http.StatusUnprocessableEntity, "Choose a valid start and end time")
	post("end", "2026-11-28T16:00", moved.Revision, http.StatusOK, `data-calendar-end="2026-11-28T16:00"`)
	resized := read()
	if !resized.Start.Equal(moved.Start) || resized.End.Sub(resized.Start) != 110*time.Minute {
		t.Fatalf("resized event = %+v", resized)
	}
}

func TestCalendarGridTimesAcrossClockChanges(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, time.March, 28, 2, 30, 0, 0, zone)
	ev := calendar.Event{Start: start, End: start.Add(time.Hour)}
	if _, _, err := calendarGridTimes(ev, zone, "move", "1440"); err == nil {
		t.Fatal("moving into a skipped clock hour should fail")
	}
	moved, end, err := calendarGridTimes(ev, zone, "move", "1500")
	if err != nil || moved.Format(time.RFC3339) != "2026-03-29T03:30:00+02:00" || end.Sub(moved) != time.Hour {
		t.Fatalf("moved across spring clock change: %s to %s, %v", moved, end, err)
	}
	day := calendarCivil(start)
	allDay := calendar.Event{AllDay: true, Start: day, End: day.AddDate(0, 0, 2)}
	moved, end, err = calendarGridTimes(allDay, time.UTC, "move", "1440")
	if err != nil || !moved.Equal(day.AddDate(0, 0, 1)) || !end.Equal(day.AddDate(0, 0, 3)) {
		t.Fatalf("moved all-day event: %s to %s, %v", moved, end, err)
	}
}
