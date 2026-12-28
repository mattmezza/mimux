// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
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

func TestCalendarWebCreateEditRemove(t *testing.T) {
	s := serverWith(t, nil, nil)
	davtest.Calendar(t, s.store.DB, 1)
	router := chi.NewRouter()
	s.mountCalendarRoutes(router)
	request := func(method, path string, form url.Values, status int, snippets ...string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, status)
		}
		for _, snippet := range snippets {
			if !strings.Contains(w.Body.String(), snippet) {
				t.Errorf("%s %s missing %q", method, path, snippet)
			}
		}
		return w
	}
	const date = "2026-11-27"
	const query = "?date=" + date + "&view=agenda"
	request(http.MethodGet, "/calendar"+query, nil, http.StatusOK, "No events in this range.")
	request(http.MethodGet, "/calendar/events/new"+query, nil, http.StatusOK, `"StartDate":"`+date+`"`)
	form := url.Values{
		"calendar":   {strconv.FormatInt(calendar.LocalID, 10)},
		"title":      {"Release planning"},
		"start_date": {date},
		"end_date":   {date},
		"start_time": {"09:00"},
		"end_time":   {"10:00"},
	}
	created := request(http.MethodPost, "/calendar/events"+query, form, http.StatusSeeOther)
	detail := created.Header().Get("Location")
	request(http.MethodGet, detail, nil, http.StatusOK, "Release planning", "Event saved.")
	request(http.MethodGet, "/calendar"+query, nil, http.StatusOK, `"AgendaView":true`, "Release planning")
	request(http.MethodGet, "/calendar?date="+date, nil, http.StatusOK, `"TimedGrid":true`, "--event-top:", "Release planning")
	detailURL, err := url.Parse(detail)
	if err != nil {
		t.Fatal(err)
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(detailURL.Path, "/calendar/events/"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	event, err := s.calendar.Event(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	form.Set("revision", strconv.FormatInt(event.Revision, 10))
	editor := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, detailURL.Path+"/edit"+query, nil, http.StatusOK, `"Title":"Release planning"`)).Calendar
	if editor.Editor == nil || (editor.Event != nil && editor.Event.Actions) {
		t.Error("the event editor included the detail actions")
	}
	form.Set("title", "Updated release planning")
	updated := request(http.MethodPost, detailURL.Path+query, form, http.StatusSeeOther)
	request(http.MethodGet, updated.Header().Get("Location"), nil, http.StatusOK, "Updated release planning")
	request(http.MethodPost, detailURL.Path+query, form, http.StatusConflict, "This event changed.")
	request(http.MethodPost, detailURL.Path+"/remove"+query, form, http.StatusConflict, "This event changed.")
	event, err = s.calendar.Event(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	form.Set("revision", strconv.FormatInt(event.Revision, 10))
	request(http.MethodGet, detailURL.Path+"/remove"+query, nil, http.StatusOK, `"ConfirmRemove":true`)
	removed := request(http.MethodPost, detailURL.Path+"/remove"+query, form, http.StatusSeeOther)
	request(http.MethodGet, removed.Header().Get("Location"), nil, http.StatusOK, "Event removed.", "No events in this range.")
}

func TestCalendarEditorAllDayDates(t *testing.T) {
	loc := time.FixedZone("UTC-8", -8*3600)
	q := calendarQuery{Date: time.Date(2026, time.November, 27, 0, 0, 0, 0, loc), Layout: "week"}
	editor := calendarEditor{Title: "Conference", CalendarID: calendar.LocalID, AllDay: true, StartDate: "2026-11-27", EndDate: "2026-11-28"}
	event, err := (&Server{}).calendarEditorEvent(q, editor, calendar.Event{})
	if err != nil {
		t.Fatal(err)
	}
	if event.Start.Format(time.RFC3339) != "2026-11-27T00:00:00Z" || event.End.Format(time.RFC3339) != "2026-11-29T00:00:00Z" {
		t.Fatalf("all-day date range = %s through %s", event.Start, event.End)
	}
	reopened := calendarEditorFor(q, event)
	if reopened.StartDate != editor.StartDate || reopened.EndDate != editor.EndDate {
		t.Fatalf("editor dates = %s through %s", reopened.StartDate, reopened.EndDate)
	}
}

func TestCalendarEventDefaultsUseAvailableCalendarAndIdentity(t *testing.T) {
	accounts := []config.Account{
		{Name: "Work", Email: "work@example.com", Provider: "gmail"},
		{Name: "Home", Email: "home@example.com", Provider: "gmail"},
	}
	s := serverWith(t, nil, func(st *store.Store) {
		for _, account := range accounts {
			if err := st.UpsertAccount(account); err != nil {
				t.Fatal(err)
			}
		}
	})
	if _, err := s.store.DB.Exec(`INSERT INTO calendar_sources (id, name, kind, endpoint, writable)
		VALUES (2, 'Work', 'caldav', 'https://example.com', 1)`); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	s.mountCalendarRoutes(router)
	s.mountCalendarSettings(router)
	checkNew := func(cal int64, color int, sender string) {
		t.Helper()
		result := httptest.NewRecorder()
		router.ServeHTTP(result, httptest.NewRequest(http.MethodGet, "/calendar/events/new", nil))
		view := calendarTestPayload[calendarWorkspaceResponse](t, result).Calendar
		if view.Editor == nil || view.Editor.CalendarID != cal || view.Editor.Identity != sender ||
			!slices.ContainsFunc(view.Sources, func(source calendarSourceView) bool { return source.ID == cal && source.Color == color }) {
			t.Fatalf("new event omitted default calendar or identity: %+v", view.Editor)
		}
	}
	post := func(cal, sender, want string) {
		t.Helper()
		form := url.Values{"calendar": {cal}, "identity": {sender}}
		req := httptest.NewRequest(http.MethodPost, calendarSettingsPath+"/event-defaults", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		if result.Code != http.StatusSeeOther || result.Header().Get("Location") != calendarSettingsPath+"?result="+want {
			t.Fatalf("save event defaults: status %d, headers %v", result.Code, result.Header())
		}
	}
	first := s.calendarIdentities()[0].Address
	checkNew(2, 0, first)
	post("1", "work@example.com", "error")
	post("2", "work@example.com", "saved")
	checkNew(2, 0, "work@example.com")
	post("2", "other@example.org", "error")
	if _, err := s.store.DB.Exec("DELETE FROM calendar_sources WHERE id = 2"); err != nil {
		t.Fatal(err)
	}
	result := httptest.NewRecorder()
	router.ServeHTTP(result, httptest.NewRequest(http.MethodGet, "/calendar/events/new", nil))
	if view := calendarTestPayload[calendarWorkspaceResponse](t, result).Calendar; view.CanCreate || view.Editor == nil {
		t.Fatal("new event should open the connection prompt after disconnecting")
	}
}
