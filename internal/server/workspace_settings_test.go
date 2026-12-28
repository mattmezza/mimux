// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestWorkspaceSettingsAPI(t *testing.T) {
	s := serverWith(t, nil, nil)
	if _, err := s.store.DB.Exec(`INSERT INTO calendar_objects (calendar_id,href,data)
		VALUES (1,'legacy-event.ics','BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//Fixture//EN
END:VCALENDAR
')`); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Get("/settings/{section}", s.handleSettingsSection)
	s.mountCalendarSettings(router)
	s.mountContactRoutes(router)

	request := func(method, path string, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s returned %d, want 200", method, path, w.Code)
		}
		return w
	}
	check := func(w *httptest.ResponseRecorder, want string) {
		t.Helper()
		if !strings.Contains(w.Body.String(), want) || strings.Contains(w.Body.String(), "synthetic-password") {
			t.Errorf("missing %s or leaked credential, status %d", want, w.Code)
		}
	}
	check(request("GET", calendarSettingsPath, nil), "CalendarSettings")
	check(request("GET", calendarSettingsPath+"?manage=1", nil), "Management")
	w := request("POST", calendarSettingsPath+"/1/rename", url.Values{"name": {"Renamed calendar"}})
	check(w, calendarSettingsPath+"?manage=1")
	check(request("GET", calendarSettingsPath, nil), "Renamed calendar")
	w = request("POST", peopleSettingsPath+"/display", url.Values{"name_format": {"last-first"}})
	check(w, "Name display updated.")
	check(w, `"URL":""`)
	check(request("GET", peopleSettingsPath, nil), `"NameFormat":"last-first"`)
	w = request("POST", peopleSettingsPath+"/connect", url.Values{"url": {"http://example.test/dav/"}, "password": {"synthetic-password"}})
	check(w, "Enter a name and an HTTPS CardDAV URL")
	check(w, `"URL":""`)
}
