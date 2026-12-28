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
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), `"Reminder":{`) || !strings.Contains(get.Body.String(), "me@example.com") {
		t.Fatalf("read-only event reminder not shown, status %d", get.Code)
	}

	submit := func(action, days string, want int, snippet string) {
		t.Helper()
		form := url.Values{"reminder_action": {action}, "reminder_days": {days}, "reminder_account": {"work"}, "revision": {strconv.FormatInt(event.Revision, 10)}}
		req := httptest.NewRequest(http.MethodPost, path+"/reminder"+query, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		got := httptest.NewRecorder()
		router.ServeHTTP(got, req)
		if got.Code != want || !strings.Contains(got.Body.String(), snippet) {
			t.Fatalf("%s returned %d, expected %d and %q", action, got.Code, want, snippet)
		}
	}
	submit("save", "0", http.StatusUnprocessableEntity, "enter between 1 and 365 days")
	submit("save", "3", http.StatusOK, "Reminders saved.")
	if pref, _, err := s.calendar.EventReminders(ctx, event); err != nil || len(pref) != 1 || pref[0].Days != 3 || pref[0].Recipient != "me@example.com" {
		t.Fatalf("saved preference = %+v, %v", pref, err)
	}
	submit("remove", "", http.StatusOK, "Reminders removed.")
	if pref, _, err := s.calendar.EventReminders(ctx, event); err != nil || len(pref) != 0 {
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
	if editor := calendarTestPayload[calendarWorkspaceResponse](t, resp).Calendar.Editor; resp.Code != http.StatusOK || editor == nil ||
		len(editor.Reminder.Mailboxes) != 1 || editor.Reminder.Mailboxes[0].Account != "work" {
		t.Fatalf("editor reminder not shown, status %d", resp.Code)
	}

	form := url.Values{
		"title":             {"Updated planning"},
		"timezone":          {"UTC"},
		"start_date":        {start.Format(calendarDateLayout)},
		"end_date":          {start.Format(calendarDateLayout)},
		"start_time":        {"09:00"},
		"end_time":          {"10:00"},
		"revision":          {strconv.FormatInt(event.Revision, 10)},
		"reminder_account":  {"work"},
		"reminder_days":     {"0"},
		"reminder_original": {"[]"},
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
	if pref, _, err := s.calendar.EventReminders(ctx, updated); err != nil || len(pref) != 1 || pref[0].Days != 3 {
		t.Fatalf("updated preference = %+v, %v", pref, err)
	}

	// A reminder-only save from another tab does not bump the event
	// revision. An untouched reminder field should preserve that change.
	if err := s.calendar.SetEventReminders(ctx, event.ID, "", updated.Revision, calendar.ReminderUpdate{Reminders: []calendar.Reminder{{Account: "work", Days: 4, TimeZone: "UTC"}}}); err != nil {
		t.Fatal(err)
	}
	form.Set("revision", strconv.FormatInt(updated.Revision, 10))
	form.Set("title", "Updated again")
	form.Set("reminder_original", `[["work","3"]]`)
	submit(http.StatusSeeOther)
	if pref, _, err := s.calendar.EventReminders(ctx, updated); err != nil || len(pref) != 1 || pref[0].Days != 4 {
		t.Fatalf("edit overwrote separate reminder change = %+v, %v", pref, err)
	}
}

func TestCalendarEditorSavesProviderMeetingRemindersPrivately(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		davtest.Calendar(t, st.DB, 2)
		if _, err := st.DB.Exec("UPDATE calendar_sources SET auto_schedule=1,scheduling_addresses='me@example.com' WHERE id=2"); err != nil {
			t.Fatal(err)
		}
		if err := st.UpsertAccount(config.Account{Name: "work", Provider: "gmail", Email: "me@example.com"}); err != nil {
			t.Fatal(err)
		}
	})
	router := chi.NewRouter()
	s.mountCalendarRoutes(router)
	ctx := t.Context()
	start := time.Now().UTC().AddDate(0, 0, 8).Truncate(time.Hour)
	event, err := s.calendar.SaveEventWithReminders(ctx, calendar.Event{
		CalendarID: 2, Title: "Release planning", Start: start, End: start.Add(time.Hour),
		MailAccount: "work", Organizer: "me@example.com", Attendees: []string{"guest@example.net"},
	}, true, calendar.ReminderUpdate{Reminders: []calendar.Reminder{{Days: 2, Account: "work", TimeZone: "UTC"}}})
	if err != nil || !event.ProviderSchedules {
		t.Fatalf("provider meeting = %+v, %v", event, err)
	}
	path := calendarEventPath(event.ID)
	get := httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequest(http.MethodGet, path+"/edit", nil))
	editor := calendarTestPayload[calendarWorkspaceResponse](t, get).Calendar.Editor
	if get.Code != http.StatusOK || editor == nil || !editor.ProviderSchedules || !editor.HasExistingGuests ||
		editor.Reminder.Action == "" || editor.Reminder.FormID != calendarPrivateReminderForm || editor.Reminder.SavedCount != 1 {
		t.Fatalf("private reminder editor = %+v", editor)
	}
	form := url.Values{
		"revision": {strconv.FormatInt(event.Revision, 10)}, "reminder_editor": {"1"}, "reminder_action": {"save"},
		"reminder_account": {"work", "work"}, "reminder_days": {"3", "7"},
	}
	req := httptest.NewRequest(http.MethodPost, path+"/reminder", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if result := calendarTestPayload[struct{ Reminder calendarEventReminderView }](t, res); res.Code != http.StatusOK || result.Reminder.Notice != "Reminders saved." || len(result.Reminder.Rows) != 2 {
		t.Fatalf("private reminder response = %d %s", res.Code, res.Body.String())
	}
	got, err := s.calendar.Event(ctx, event.ID)
	if err != nil || got.Revision != event.Revision || got.Title != event.Title {
		t.Fatalf("private reminder save changed meeting = %+v, %v", got, err)
	}
	prefs, _, err := s.calendar.EventReminders(ctx, got)
	if err != nil || len(prefs) != 2 || prefs[0].Days != 7 || prefs[1].Days != 3 {
		t.Fatalf("private reminders = %+v, %v", prefs, err)
	}

	form = url.Values{"revision": {strconv.FormatInt(event.Revision, 10)}}
	req = httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Mimux-Calendar-Overlay", "1")
	res = httptest.NewRecorder()
	router.ServeHTTP(res, req)
	editor = calendarTestPayload[calendarWorkspaceResponse](t, res).Calendar.Editor
	if res.Code != http.StatusUnprocessableEntity || editor == nil || editor.Reminder.FormID != calendarPrivateReminderForm ||
		len(editor.Reminder.Rows) != 2 || editor.Reminder.Rows[0].Days != "7" {
		t.Fatalf("validation failed to retain saved reminder rows, status %d", res.Code)
	}
}
