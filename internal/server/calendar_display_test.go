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
	const otherSession = "calendar-other-session"
	const mobileSession = "calendar-mobile-session"
	const csrf = "calendar-test-csrf"
	for _, token := range []string{session, otherSession, mobileSession} {
		if err := s.store.CreateSession(token, user.ID, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	handler := s.Handler()
	const query = "?date=2026-11-27&filter=1&source=1&view=workweek"
	post := func(path string, form url.Values, token string, ajax bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if token != "" {
			r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
		}
		if ajax {
			r.Header.Set("HX-Request", "true")
			r.Header.Set("HX-Target", "calendar-body")
		}
		if token == mobileSession {
			r.Header.Set("X-Mimux-Calendar-Viewport", "mobile")
		}
		r.AddCookie(&http.Cookie{Name: auth.CSRFCookie, Value: csrf})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	form := url.Values{
		"timezone": {"America/New_York"}, "secondary_timezone": {"Europe/Zurich", "America/Argentina/Buenos_Aires"}, "density": {"15"},
		"week_start": {"sunday"}, "week_numbers": {"1"},
	}
	const displayPath = "/calendar/display" + query
	if got := post(displayPath, form, session, false).Code; got != http.StatusForbidden {
		t.Fatalf("POST without CSRF returned %d", got)
	}
	form.Set(auth.CSRFField, csrf)
	if w := post(displayPath, form, "", false); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
		t.Fatalf("POST without session returned %d and %q", w.Code, w.Header().Get("Location"))
	}
	if _, exists := s.store.Setting(calendarDisplaySetting); exists {
		t.Fatal("an unauthorized request persisted settings")
	}
	const layoutPath = calendarLayoutPath + query
	layout := url.Values{"layout": {"day"}}
	if got := post(layoutPath, layout, session, true).Code; got != http.StatusForbidden {
		t.Fatalf("layout without CSRF returned %d", got)
	}
	layout.Set(auth.CSRFField, csrf)
	if w := post(layoutPath, layout, session, true); w.Code != http.StatusOK ||
		w.Header().Get("HX-Replace-Url") != "/calendar?date=2026-11-27&filter=1&source=1&view=day" {
		t.Fatalf("layout save returned %d and %v", w.Code, w.Header())
	}
	other := httptest.NewRequest(http.MethodGet, "/calendar", nil)
	other.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: otherSession})
	page := httptest.NewRecorder()
	handler.ServeHTTP(page, other)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `data-calendar-view="day"`) {
		t.Fatalf("separate session did not load preferred day view (status %d)", page.Code)
	}
	q := s.calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar?date=2026-11-27&view=week", nil))
	if q.Layout != "week" || q.path("/calendar") != "/calendar?date=2026-11-27&view=week" {
		t.Fatalf("explicit week link = %+v", q)
	}
	saved := post(displayPath, form, session, true)
	if saved.Code != http.StatusOK || saved.Header().Get("HX-Retarget") != "#calendar-body" ||
		saved.Header().Get("HX-Replace-Url") != "/calendar"+query || !strings.Contains(saved.Body.String(), `data-action-toast="Display settings saved."`) {
		t.Fatalf("display save returned %d, %v", saved.Code, saved.Header())
	}
	density := url.Values{"density": {"10"}, auth.CSRFField: {csrf}}
	if w := post(calendarDensityPath+query, density, otherSession, true); w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), `data-calendar-density="10"`) {
		t.Fatalf("density gesture save returned %d, %v", w.Code, w.Header())
	}
	density.Set("density", "16")
	if got := post(calendarDensityPath+query, density, otherSession, true).Code; got != http.StatusUnprocessableEntity {
		t.Fatalf("invalid density gesture returned %d", got)
	}
	if q := s.calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar?pinned=1", nil)); q.SecondaryZonesPinned {
		t.Fatal("time zone scales should start unpinned")
	}
	pin := url.Values{"pinned": {"1"}}
	if got := post(calendarZoneVisibilityPath, pin, session, false).Code; got != http.StatusForbidden {
		t.Fatalf("pin without CSRF returned %d", got)
	}
	pin.Set(auth.CSRFField, csrf)
	if got := post(calendarZoneVisibilityPath, pin, "", false).Code; got != http.StatusSeeOther {
		t.Fatalf("pin without session returned %d", got)
	}
	if _, exists := s.store.Setting(calendarZoneVisibilitySetting); exists {
		t.Fatal("an unauthorized request persisted time zone visibility")
	}
	if w := post(calendarZoneVisibilityPath, pin, otherSession, false); w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("pin returned %d and %q", w.Code, w.Body.String())
	}
	pin.Set("pinned", "true")
	if got := post(calendarZoneVisibilityPath, pin, session, false).Code; got != http.StatusUnprocessableEntity {
		t.Fatalf("pin with invalid value returned %d", got)
	}
	form.Set("density", "16")
	form.Set("timezone", "Europe/London")
	if invalid := post(displayPath, form, session, true); invalid.Code != http.StatusUnprocessableEntity || invalid.Header().Get("X-Workspace-Swap") != "true" ||
		!strings.Contains(invalid.Body.String(), `name="timezone" value="Europe/London"`) || !strings.Contains(invalid.Body.String(), "data-calendar-display-error") {
		t.Fatalf("invalid display save returned %d and %v", invalid.Code, invalid.Header())
	}
	wantZones := []string{"Europe/Zurich", "America/Argentina/Buenos_Aires"}
	assertPreferences := func(s *Server) {
		t.Helper()
		q := s.calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar?date=2026-11-27&pinned=0", nil))
		if q.TimeZone != "America/New_York" || q.Density != 10 || !q.SecondaryZonesPinned || q.WeekStart != time.Sunday || !q.WeekNumbers ||
			!slices.Equal(q.SecondaryZones, wantZones) || q.Layout != "day" || q.DisplayOverride {
			t.Fatalf("plain calendar request loaded %+v", q)
		}
		layout := calendarLayoutFor(q.Layout)
		var page calendarPageView
		q.applyView(&page, layout, layout.visible(q.Date, q.WeekStart))
		if page.TimeZone != "America/New_York" || page.PrimaryZoneLabel != "New York" ||
			len(page.SecondaryZones) != 2 || page.SecondaryZones[0].ShortLabel != "Zurich" || page.SecondaryZones[1].ShortLabel != "Buenos Aires" {
			t.Fatalf("timeline zones = %q (%q), %+v", page.PrimaryZoneLabel, page.TimeZone, page.SecondaryZones)
		}
	}
	assertPreferences(s)
	mobileRequest := httptest.NewRequest(http.MethodGet, "/calendar?date=2026-11-27", nil)
	mobileRequest.AddCookie(&http.Cookie{Name: calendarViewportCookie, Value: "mobile"})
	mobileRequest.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: otherSession})
	if inherited := s.calendarQueryFor(mobileRequest); inherited.Density != 10 || inherited.Layout != "day" {
		t.Fatalf("mobile should inherit the existing display and layout: %+v", inherited)
	}
	density.Set("density", "5")
	if w := post(calendarDensityPath+query, density, mobileSession, true); w.Code != http.StatusOK {
		t.Fatalf("mobile density save returned %d", w.Code)
	}
	if inherited := s.calendarQueryFor(mobileRequest); inherited.Density != 5 || inherited.TimeZone != "America/New_York" ||
		inherited.WeekStart != time.Sunday || !inherited.WeekNumbers || !slices.Equal(inherited.SecondaryZones, wantZones) {
		t.Fatalf("mobile density gesture changed other display preferences: %+v", inherited)
	}
	mobileForm := url.Values{
		auth.CSRFField: {csrf}, "timezone": {"Europe/Zurich"}, "secondary_timezone": {"Asia/Tokyo"}, "density": {"60"},
		"week_start": {"monday"}, "week_numbers": {"0"},
	}
	if w := post(displayPath, mobileForm, mobileSession, true); w.Code != http.StatusOK {
		t.Fatalf("mobile display save returned %d", w.Code)
	}
	layout.Set("layout", "3-day")
	if w := post(layoutPath, layout, mobileSession, true); w.Code != http.StatusOK {
		t.Fatalf("mobile layout save returned %d", w.Code)
	}
	pin.Set("pinned", "0")
	if w := post(calendarZoneVisibilityPath, pin, mobileSession, false); w.Code != http.StatusNoContent {
		t.Fatalf("mobile zone visibility save returned %d", w.Code)
	}
	assertMobilePreferences := func(s *Server) {
		t.Helper()
		q := s.calendarQueryFor(mobileRequest)
		if q.Viewport != "mobile" || q.TimeZone != "Europe/Zurich" || q.Density != 60 || q.SecondaryZonesPinned ||
			q.WeekStart != time.Monday || q.WeekNumbers || !slices.Equal(q.SecondaryZones, []string{"Asia/Tokyo"}) || q.Layout != "3-day" {
			t.Fatalf("mobile display profile = %+v", q)
		}
	}
	assertMobilePreferences(s)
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
	assertMobilePreferences(restored)
	q = s.calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar?date=2026-11-27&density=30&timezone=&secondary_timezone=", nil))
	if q.displayLocation() != time.Local || len(q.SecondaryZones) != 0 || q.Density != 30 ||
		q.path("/calendar") != "/calendar?date=2026-11-27&density=30&secondary_timezone=&timezone=&view=day" {
		t.Fatalf("temporary reset overrides = %+v", q)
	}
	assertPreferences(s)
	reset := post(displayPath, url.Values{auth.CSRFField: {csrf}, "timezone": {"Local"}, "density": {"30"}}, session, false)
	if reset.Code != http.StatusSeeOther || reset.Header().Get("Location") != "/calendar?date=2026-11-27&filter=1&notice=display-saved&source=1&view=workweek" {
		t.Fatalf("no-script reset returned %d and %q", reset.Code, reset.Header().Get("Location"))
	}
	q = s.calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar", nil))
	if q.displayLocation() != time.Local || len(q.SecondaryZones) != 0 || q.Density != 30 || q.DisplayOverride || !q.SecondaryZonesPinned {
		t.Fatalf("saved defaults = %+v", q)
	}
	pin.Set("pinned", "0")
	if got := post(calendarZoneVisibilityPath, pin, session, false).Code; got != http.StatusNoContent {
		t.Fatalf("unpin returned %d", got)
	}
	if q := s.calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar", nil)); q.SecondaryZonesPinned {
		t.Fatal("time zone scales remained pinned")
	}
}
