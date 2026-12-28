// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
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
		r.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code == http.StatusOK && status == http.StatusOK {
			result := calendarTestPayload[map[string]string](t, w)
			if result["Notice"] != "Event time updated." || result["URL"] == "" {
				t.Fatalf("time update returned %+v", result)
			}
			w = httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, result["URL"], nil))
		}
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
	post("move", "1500", event.Revision, http.StatusOK, `"GridStart":"2026-11-28T14:10"`)
	moved := read()
	if !moved.Start.Equal(start.Add(25*time.Hour)) || moved.End.Sub(moved.Start) != 90*time.Minute ||
		moved.Title != event.Title || moved.Description != event.Description || moved.Location != event.Location || moved.TimeZone != event.TimeZone {
		t.Fatalf("moved event = %+v", moved)
	}
	post("end", "2026-11-28T16:00", event.Revision, http.StatusConflict, "This event changed elsewhere.")
	post("end", "2026-11-28T14:00", moved.Revision, http.StatusUnprocessableEntity, "Choose a valid start and end time")
	post("end", "2026-11-28T16:00", moved.Revision, http.StatusOK, `"GridEnd":"2026-11-28T16:00"`)
	resized := read()
	if !resized.Start.Equal(moved.Start) || resized.End.Sub(resized.Start) != 110*time.Minute {
		t.Fatalf("resized event = %+v", resized)
	}
}

func TestCalendarGridEditTwiceBeforeSync(t *testing.T) {
	var mu sync.Mutex
	var data, etag string
	var writes int
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			if writes > 0 && r.Header.Get("If-Match") != etag {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read calendar write: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			writes++
			etag = fmt.Sprintf(`"%d"`, writes)
			data = strings.Replace(string(body), "END:VEVENT", "X-PROVIDER-EDIT:yes\r\nEND:VEVENT", 1)
			w.WriteHeader(http.StatusNoContent) // A normalizing provider omits the ETag on PUT.
		case http.MethodGet:
			w.Header().Set("ETag", etag)
			_, _ = io.WriteString(w, data)
		default:
			t.Errorf("unexpected calendar request %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer remote.Close()
	s := serverWith(t, nil, nil)
	if _, err := s.store.DB.Exec(`INSERT INTO calendar_sources (id,name,kind,endpoint,collection,writable)
		VALUES (2,'Provider calendar','caldav',?,'/calendar/',1)`, remote.URL); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, time.November, 27, 12, 0, 0, 0, time.UTC)
	event, err := s.calendar.SaveEvent(t.Context(), calendar.Event{
		CalendarID: 2, Title: "Planning", Start: start, End: start.Add(time.Hour), TimeZone: "UTC",
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	s.mountCalendarRoutes(router)
	post := func(revision int64, status int, content string) {
		t.Helper()
		form := url.Values{"operation": {"move"}, "value": {"30"}, "revision": {strconv.FormatInt(revision, 10)}, "zone": {"UTC"}}
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/calendar/events/%d/time?date=2026-11-27&timezone=UTC", event.ID), strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK && status == http.StatusOK {
			result := calendarTestPayload[map[string]string](t, rec)
			if result["Notice"] != "Event time updated." || result["URL"] == "" {
				t.Fatalf("time update returned %+v", result)
			}
			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, result["URL"], nil))
		}
		if rec.Code != status || !strings.Contains(rec.Body.String(), content) {
			t.Fatalf("time update status = %d, want %d with %q", rec.Code, status, content)
		}
	}
	post(event.Revision, http.StatusOK, `"GridStart":"2026-11-27T12:30"`)
	event, err = s.calendar.Event(t.Context(), event.ID)
	if err != nil {
		t.Fatal(err)
	}
	post(event.Revision, http.StatusOK, `"GridStart":"2026-11-27T13:00"`)
	event, err = s.calendar.Event(t.Context(), event.ID)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	etag = `"another-client"`
	mu.Unlock()
	post(event.Revision, http.StatusConflict, "This event changed elsewhere.")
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
