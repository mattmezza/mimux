// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/store"
)

func calendarTestPayload[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var result T
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("calendar response content type = %q, status %d", w.Header().Get("Content-Type"), w.Code)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode calendar response: %v", err)
	}
	return result
}

func TestCalendarWorkspaceResources(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		if err := st.UpsertAccount(config.Account{Name: "Work", Email: "organizer@example.com", Provider: "gmail"}); err != nil {
			t.Fatal(err)
		}
	})
	davtest.Calendar(t, s.store.DB, 1)
	router := chi.NewRouter()
	s.mountCalendarRoutes(router)
	const query = "?date=2026-11-27&view=day"
	request := func(method, path string, overlay bool, form url.Values, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Accept", "application/json")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if overlay {
			r.Header.Set("X-Mimux-Calendar-Overlay", "1")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, status)
		}
		return w
	}
	schedule := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, "/calendar"+query, false, nil, http.StatusOK))
	if schedule.CSRF == "" || !schedule.Calendar.TimedGrid || len(schedule.Calendar.Days) != 1 {
		t.Fatalf("invalid calendar workspace response: %+v", schedule.Calendar)
	}
	selection := "&start_date=2026-11-27&end_date=2026-11-27&start_time=13%3A15&end_time=14%3A45"
	initial := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, "/calendar/events/new"+query+selection, false, nil, http.StatusOK))
	if initial.Calendar.Editor == nil || len(initial.Calendar.Days) != 1 {
		t.Fatal("opening the editor directly should include the schedule and editor")
	}
	editor := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, "/calendar/events/new"+query+selection, true, nil, http.StatusOK)).Calendar
	if editor.Editor == nil || editor.Editor.StartTime != "13:15" || editor.Editor.EndTime != "14:45" || len(editor.Days) != 0 {
		t.Fatalf("opening the editor over a loaded schedule = %+v", editor)
	}
	missing := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, "/calendar/events/999"+query, true, nil, http.StatusNotFound)).Calendar
	if !missing.OverlayError || missing.Error != "This event is no longer available." {
		t.Fatalf("missing event = %+v", missing)
	}
	form := url.Values{
		"calendar": {strconv.FormatInt(calendar.LocalID, 10)}, "start_date": {"2026-11-27"}, "end_date": {"2026-11-27"},
		"start_time": {"13:15"}, "end_time": {"14:45"},
	}
	invalid := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodPost, "/calendar/events"+query, true, form, http.StatusUnprocessableEntity)).Calendar
	if invalid.Editor == nil || invalid.Editor.StartTime != "13:15" || invalid.Error != "Enter a title." {
		t.Fatalf("invalid editor response = %+v", invalid)
	}
	form.Set("title", "Release review")
	form.Set("notify", "1")
	form.Set("attendees", "guest@example.net")
	invalid = calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodPost, "/calendar/events"+query, true, form, http.StatusUnprocessableEntity)).Calendar
	if invalid.Editor == nil || invalid.Editor.Title != "Release review" || invalid.Error != "Choose a sending address for your invitations." {
		t.Fatalf("invalid sending address response = %+v", invalid)
	}
	form.Del("attendees")
	form.Set("identity", "organizer@example.com")
	saved := calendarTestPayload[map[string]string](t, request(http.MethodPost, "/calendar/events"+query, true, form, http.StatusOK))
	if saved["URL"] != "/calendar"+query || saved["Notice"] != "Event saved." {
		t.Fatalf("event save = %+v", saved)
	}
	event, err := s.calendar.Event(t.Context(), 1)
	if err != nil || event.Organizer != "" || event.MailAccount != "" {
		t.Fatalf("personal event persisted an invitation sender: %+v (%v)", event, err)
	}
}
