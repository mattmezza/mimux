// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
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

func TestCalendarFragments(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		if err := st.UpsertAccount(config.Account{Name: "Work", Email: "organizer@example.com", Provider: "gmail"}); err != nil {
			t.Fatal(err)
		}
	})
	router := chi.NewRouter()
	davtest.Calendar(t, s.store.DB, 1)
	s.mountCalendarRoutes(router)
	const query = "?date=2026-11-27&density=15&secondary_timezone=Asia%2FTokyo&timezone=Europe%2FZurich&view=day"
	request := func(method, path, target string, restore bool, form url.Values, status int, snippets ...string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("HX-Request", "true")
		r.Header.Set("HX-Target", target)
		if restore {
			r.Header.Set("HX-History-Restore-Request", "true")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, status)
		}
		body := w.Body.String()
		for _, snippet := range snippets {
			if !strings.Contains(body, snippet) {
				t.Errorf("%s %s missing %q", method, path, snippet)
			}
		}
		if !restore && strings.Contains(body, "<html") {
			t.Errorf("%s %s rendered the full page for a fragment", method, path)
		}
		if target == "calendar-overlay" && status >= 400 && w.Header().Get("X-Workspace-Swap") != "true" {
			t.Errorf("%s %s did not mark the error fragment for swapping", method, path)
		}
		return w
	}
	request(http.MethodGet, "/calendar"+query, "calendar-body", false, nil, http.StatusOK, `id="calendar-body"`, `data-calendar-view="day"`)
	request(http.MethodGet, "/calendar"+query, "calendar-body", true, nil, http.StatusOK, "<html", `id="calendar-body"`)
	overlay := request(http.MethodGet, "/calendar/events/new"+query+"&start_time=13%3A15&end_time=14%3A45", "calendar-overlay", false, nil, http.StatusOK,
		`id="calendar-overlay"`, `name="start_date" value="2026-11-27"`, `name="start_time" value="13:15"`, `name="end_time" value="14:45"`,
		`data-calendar-no-invitees`, `data-calendar-save-event>Save event`,
		`data-calendar-notify`, `heroicons.svg#paper-airplane`, `<span>Save and send invitations</span>`, `value="organizer@example.com" selected`)
	if strings.Contains(overlay.Body.String(), `id="calendar-body"`) {
		t.Error("the editor returned the calendar range instead of the overlay alone")
	}
	request(http.MethodGet, "/calendar/events/1234"+query, "calendar-overlay", false, nil, http.StatusNotFound,
		`id="calendar-overlay"`, "This event is no longer available.")
	form := url.Values{
		"calendar": {strconv.FormatInt(calendar.LocalID, 10)}, "start_date": {"2026-11-27"}, "end_date": {"2026-11-27"},
		"start_time": {"13:15"}, "end_time": {"14:45"},
	}
	request(http.MethodPost, "/calendar/events"+query, "calendar-overlay", false, form, http.StatusUnprocessableEntity,
		`id="calendar-overlay"`, `name="start_time" value="13:15"`, "Enter a title.")
	form.Set("title", "Release review")
	form.Set("notify", "1")
	form.Set("attendees", "guest@example.net")
	request(http.MethodPost, "/calendar/events"+query, "calendar-overlay", false, form, http.StatusUnprocessableEntity,
		`name="title" value="Release review"`, "Choose a sending address for your invitations.")
	form.Del("attendees")
	form.Set("identity", "organizer@example.com")
	saved := request(http.MethodPost, "/calendar/events"+query, "calendar-overlay", false, form, http.StatusOK,
		`id="calendar-body"`, "Release review", "Event saved.")
	event, err := s.calendar.Event(t.Context(), 1)
	if err != nil || event.Organizer != "" || event.MailAccount != "" {
		t.Fatalf("personal event persisted an invitation sender: %+v (%v)", event, err)
	}
	if saved.Header().Get("HX-Retarget") != "#calendar-body" || saved.Header().Get("HX-Reswap") != "outerHTML" ||
		saved.Header().Get("HX-Replace-Url") != "/calendar"+query {
		t.Errorf("successful fragment response headers = %v", saved.Header())
	}
}
