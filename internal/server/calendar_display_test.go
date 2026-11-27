// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/auth"
)

func TestCalendarDisplayPreferencesRoundTrip(t *testing.T) {
	s := serverWith(t, nil, nil)
	if err := s.store.CreateUser("calendar", "unused"); err != nil {
		t.Fatal(err)
	}
	user, err := s.store.UserByName("calendar")
	if err != nil {
		t.Fatal(err)
	}
	const session = "calendar-test-session"
	const csrf = "calendar-test-csrf"
	if err := s.store.CreateSession(session, user.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	const query = "?date=2026-11-27&filter=1&source=1&view=workweek"
	post := func(form url.Values, authenticated, ajax bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/calendar/display"+query, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if authenticated {
			r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
		}
		if ajax {
			r.Header.Set("HX-Request", "true")
			r.Header.Set("HX-Target", "calendar-body")
		}
		r.AddCookie(&http.Cookie{Name: auth.CSRFCookie, Value: csrf})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	form := url.Values{
		"timezone": {"America/New_York"}, "secondary_timezone": {"Europe/Zurich", "America/Argentina/Buenos_Aires"}, "density": {"15"},
	}
	if got := post(form, true, false).Code; got != http.StatusForbidden {
		t.Fatalf("POST without CSRF returned %d", got)
	}
	form.Set(auth.CSRFField, csrf)
	if w := post(form, false, false); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
		t.Fatalf("POST without session returned %d and %q", w.Code, w.Header().Get("Location"))
	}
	if _, exists := s.store.Setting(calendarDisplaySetting); exists {
		t.Fatal("an unauthorized request persisted settings")
	}
	saved := post(form, true, true)
	if saved.Code != http.StatusOK || saved.Header().Get("HX-Retarget") != "#calendar-body" ||
		saved.Header().Get("HX-Replace-Url") != "/calendar"+query || !strings.Contains(saved.Body.String(), "Display settings saved.") {
		t.Fatalf("display save returned %d, %v", saved.Code, saved.Header())
	}
	form.Set("density", "16")
	form.Set("timezone", "Europe/London")
	if invalid := post(form, true, true); invalid.Code != http.StatusUnprocessableEntity || invalid.Header().Get("X-Workspace-Swap") != "true" ||
		!strings.Contains(invalid.Body.String(), `name="timezone" value="Europe/London"`) || !strings.Contains(invalid.Body.String(), "data-calendar-display-error") {
		t.Fatalf("invalid display save returned %d and %v", invalid.Code, invalid.Header())
	}
	wantZones := []string{"Europe/Zurich", "America/Argentina/Buenos_Aires"}
	assertPreferences := func(s *Server) {
		t.Helper()
		q := s.calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar?date=2026-11-27", nil))
		if q.TimeZone != "America/New_York" || q.Density != 15 || !slices.Equal(q.SecondaryZones, wantZones) || q.Layout != "week" || q.DisplayOverride {
			t.Fatalf("plain calendar request loaded %+v", q)
		}
		layout := calendarLayoutFor(q.Layout)
		var page calendarPageView
		q.applyView(&page, layout, layout.visible(q.Date))
		if page.TimeZone != "America/New_York" || page.PrimaryZoneLabel != "New York" ||
			len(page.SecondaryZones) != 2 || page.SecondaryZones[0].ShortLabel != "Zurich" || page.SecondaryZones[1].ShortLabel != "Buenos Aires" {
			t.Fatalf("timeline zones = %q (%q), %+v", page.PrimaryZoneLabel, page.TimeZone, page.SecondaryZones)
		}
	}
	assertPreferences(s)
	backup, err := s.store.Export()
	if err != nil {
		t.Fatal(err)
	}
	restored := serverWith(t, nil, nil)
	if _, err := restored.store.Import(backup); err != nil {
		t.Fatal(err)
	}
	assertPreferences(restored)
	q := s.calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar?date=2026-11-27&density=30&timezone=&secondary_timezone=", nil))
	if q.displayLocation() != time.Local || len(q.SecondaryZones) != 0 || q.Density != 30 ||
		q.path("/calendar") != "/calendar?date=2026-11-27&density=30&secondary_timezone=&timezone=" {
		t.Fatalf("temporary reset overrides = %+v", q)
	}
	assertPreferences(s)
	reset := post(url.Values{auth.CSRFField: {csrf}, "timezone": {"Local"}, "density": {"30"}}, true, false)
	if reset.Code != http.StatusSeeOther || reset.Header().Get("Location") != "/calendar?date=2026-11-27&filter=1&notice=display-saved&source=1&view=workweek" {
		t.Fatalf("no-script reset returned %d and %q", reset.Code, reset.Header().Get("Location"))
	}
	q = s.calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar", nil))
	if q.displayLocation() != time.Local || len(q.SecondaryZones) != 0 || q.Density != 30 || q.DisplayOverride {
		t.Fatalf("saved defaults = %+v", q)
	}
}
