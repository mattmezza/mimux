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

func TestWorkspaceSettingsHTMX(t *testing.T) {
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

	request := func(method, path, target string, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("HX-Request", "true")
		r.Header.Set("HX-Target", target)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s returned %d, want 200", method, path, w.Code)
		}
		return w
	}
	fragment := func(w *httptest.ResponseRecorder, want, avoid string) {
		t.Helper()
		body := w.Body.String()
		if !strings.Contains(body, want) || strings.Contains(body, avoid) {
			t.Fatalf("expected %q and no %q in response, got %.380s", want, avoid, body)
		}
	}

	w := request(http.MethodGet, calendarSettingsPath, "settings-shell", nil)
	fragment(w, `id="settings-shell"`, `action="/settings/calendar/discover"`)
	w = request(http.MethodGet, calendarSettingsPath+"?manage=1", "workspace-settings", nil)
	fragment(w, `action="/settings/calendar/1/rename"`, `<!DOCTYPE html>`)

	w = request(http.MethodPost, calendarSettingsPath+"/1/rename", "workspace-settings", url.Values{"name": {"Renamed calendar"}})
	fragment(w, `value="Renamed calendar"`, `<!DOCTYPE html>`)
	if got := w.Header().Get("HX-Replace-Url"); got != calendarSettingsPath+"?manage=1" {
		t.Errorf("rename should retain the open calendar editor, got %q", got)
	}

	w = request(http.MethodPost, peopleSettingsPath+"/display", "workspace-settings", url.Values{"name_format": {"last-first"}})
	fragment(w, `data-action-toast="Name display updated."`, `id="workspace-settings"`)
	if w.Header().Get("HX-Retarget") != "#workspace-settings-feedback" || w.Header().Get("HX-Push-Url") != "false" {
		t.Error("saving display should replace only feedback and keep the current URL")
	}
	w = request(http.MethodGet, peopleSettingsPath, "workspace-settings", nil)
	fragment(w, `value="last-first" selected`, `<!DOCTYPE html>`)

	w = request(http.MethodPost, peopleSettingsPath+"/connect", "workspace-settings",
		url.Values{"url": {"http://example.test/dav/"}, "password": {"synthetic-password"}})
	fragment(w, "Enter a name and an HTTPS CardDAV URL", "synthetic-password")
	if w.Header().Get("HX-Retarget") != "#workspace-settings-feedback" || w.Header().Get("HX-Push-Url") != "false" {
		t.Error("a rejected connection should leave the open form and URL in place")
	}
}
