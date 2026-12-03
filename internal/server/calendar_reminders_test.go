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
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/store"
)

func TestCalendarEmailReminderOnReadOnlyEvent(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		if err := st.UpsertAccount(config.Account{Name: "work", Provider: "gmail", Email: "me@example.com"}); err != nil {
			t.Fatal(err)
		}
	})
	router := chi.NewRouter()
	s.mountCalendarRoutes(router)
	ctx := t.Context()
	start := time.Now().UTC().Truncate(time.Hour).AddDate(0, 0, 7)
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected write to read-only calendar: %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		_, _ = fmt.Fprintf(w, "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Test//EN\r\nBEGIN:VEVENT\r\n"+
			"UID:read-only-reminder\r\nDTSTAMP:%s\r\nDTSTART:%s\r\nDTEND:%s\r\nSUMMARY:Flight\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n",
			start.Format("20060102T150405Z"), start.Format("20060102T150405Z"), start.Add(time.Hour).Format("20060102T150405Z"))
	}))
	defer feed.Close()
	sources, err := s.calendar.Connect(ctx, calendar.Setup{Kind: "ics", URL: feed.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.calendar.Sync(ctx, sources[0].ID); err != nil {
		t.Fatal(err)
	}
	events, err := s.calendar.Events(ctx, start, start.Add(2*time.Hour))
	if err != nil || len(events) != 1 || events[0].CanEdit {
		t.Fatalf("read-only event = %+v, %v", events, err)
	}
	event := events[0]
	path := calendarEventPath(event.ID)
	query := "?view=day&date=" + start.Format(calendarDateLayout)
	get := httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequest(http.MethodGet, path+query, nil))
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), "Email reminder") || !strings.Contains(get.Body.String(), "me@example.com") {
		t.Fatalf("read-only event reminder not shown, status %d", get.Code)
	}

	submit := func(action, days string, want int, snippet string) {
		t.Helper()
		form := url.Values{"reminder_action": {action}, "reminder_days": {days}, "reminder_account": {"work"}, "revision": {strconv.FormatInt(event.Revision, 10)}}
		req := httptest.NewRequest(http.MethodPost, path+"/reminder"+query, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		req.Header.Set("HX-Target", "calendar-overlay")
		got := httptest.NewRecorder()
		router.ServeHTTP(got, req)
		if got.Code != want || !strings.Contains(got.Body.String(), snippet) {
			t.Fatalf("%s returned %d, expected %d and %q", action, got.Code, want, snippet)
		}
	}
	submit("save", "0", http.StatusUnprocessableEntity, "enter between 1 and 365 days")
	submit("save", "3", http.StatusOK, "Email reminder saved.")
	if pref, _, err := s.calendar.EventEmailReminder(ctx, event); err != nil || pref.Days != 3 || pref.Recipient != "me@example.com" {
		t.Fatalf("saved preference = %+v, %v", pref, err)
	}
	submit("remove", "", http.StatusOK, "Email reminder removed.")
	if pref, _, err := s.calendar.EventEmailReminder(ctx, event); err != nil || pref.Days != 0 {
		t.Fatalf("reminder not removed = %+v, %v", pref, err)
	}
}

func TestCalendarEditorSavesEmailReminderWithEvent(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		davtest.Calendar(t, st.DB, calendar.LocalID+1)
		if err := st.UpsertAccount(config.Account{Name: "work", Provider: "gmail", Email: "me@example.com"}); err != nil {
			t.Fatal(err)
		}
	})
	router := chi.NewRouter()
	s.mountCalendarRoutes(router)
	ctx := t.Context()
	start := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 10).Add(9 * time.Hour)
	event, err := s.calendar.SaveEvent(ctx, calendar.Event{Title: "Planning", Start: start, End: start.Add(time.Hour)}, false)
	if err != nil {
		t.Fatal(err)
	}
	path := calendarEventPath(event.ID)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, path+"/edit", nil))
	if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), `name="reminder_choice"`) ||
		!strings.Contains(resp.Body.String(), `value="account:work"`) {
		t.Fatalf("editor reminder not shown, status %d", resp.Code)
	}

	form := url.Values{
		"title":                    {"Updated planning"},
		"timezone":                 {"UTC"},
		"start_date":               {start.Format(calendarDateLayout)},
		"end_date":                 {start.Format(calendarDateLayout)},
		"start_time":               {"09:00"},
		"end_time":                 {"10:00"},
		"revision":                 {strconv.FormatInt(event.Revision, 10)},
		"reminder_choice":          {"account:work"},
		"reminder_days":            {"0"},
		"reminder_original_choice": {""},
		"reminder_original_days":   {"1"},
	}
	submit := func(want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		got := httptest.NewRecorder()
		router.ServeHTTP(got, req)
		if got.Code != want {
			t.Fatalf("event edit returned %d, expected %d", got.Code, want)
		}
	}
	submit(http.StatusUnprocessableEntity)
	if unchanged, err := s.calendar.Event(ctx, event.ID); err != nil || unchanged.Title != event.Title {
		t.Fatalf("invalid reminder changed event = %+v, %v", unchanged, err)
	}

	form.Set("reminder_days", "3")
	submit(http.StatusSeeOther)
	updated, err := s.calendar.Event(ctx, event.ID)
	if err != nil || updated.Title != "Updated planning" {
		t.Fatalf("updated event = %+v, %v", updated, err)
	}
	if pref, _, err := s.calendar.EventEmailReminder(ctx, updated); err != nil || pref.Days != 3 {
		t.Fatalf("updated preference = %+v, %v", pref, err)
	}

	// A reminder-only save from another tab does not bump the event
	// revision. An untouched reminder field should preserve that change.
	if err := s.calendar.SetEventEmailReminder(ctx, event.ID, "", updated.Revision, calendar.EmailReminder{Account: "work", Days: 4, TimeZone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	form.Set("revision", strconv.FormatInt(updated.Revision, 10))
	form.Set("title", "Updated again")
	form.Set("reminder_original_choice", "account:work")
	form.Set("reminder_original_days", "3")
	submit(http.StatusSeeOther)
	if pref, _, err := s.calendar.EventEmailReminder(ctx, updated); err != nil || pref.Days != 4 {
		t.Fatalf("edit overwrote separate reminder change = %+v, %v", pref, err)
	}
}
