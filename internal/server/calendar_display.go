// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattmezza/mimux/internal/store"
)

// One app_settings row keeps display changes atomic and in portable backups.
const calendarDisplaySetting = store.CalendarDisplaySetting
const calendarLayoutSetting = store.CalendarLayoutSetting
const calendarLayoutPath = "/calendar/display/layout"
const calendarDensityPath = "/calendar/display/density"

// Pinning is independent of edits to the display settings.
const calendarZoneVisibilitySetting = store.CalendarZoneVisibilitySetting
const calendarZoneVisibilityPath = "/calendar/display/zones"

const calendarViewportCookie = "mimux_calendar_viewport"

func calendarViewport(r *http.Request) string {
	switch viewport := r.Header.Get("X-Mimux-Calendar-Viewport"); viewport {
	case "mobile", "desktop":
		return viewport
	}
	if cookie, err := r.Cookie(calendarViewportCookie); err == nil {
		switch cookie.Value {
		case "mobile", "desktop":
			return cookie.Value
		}
	}
	ua := r.UserAgent()
	if r.Header.Get("Sec-CH-UA-Mobile") == "?1" || strings.Contains(ua, "Mobile") || strings.Contains(ua, "iPad") {
		return "mobile"
	}
	return "desktop"
}

func calendarViewportSetting(viewport, base string) string {
	if viewport == "mobile" {
		return base + "_mobile"
	}
	return base
}

func (s *Server) calendarSetting(viewport, base string) (string, bool) {
	if viewport == "mobile" {
		if value, ok := s.store.Setting(calendarViewportSetting(viewport, base)); ok {
			return value, true
		}
	}
	return s.store.Setting(base)
}

type calendarDisplayPreferences struct {
	Layout               string   `json:"-"`
	TimeZone             string   `json:"timezone"`
	SecondaryZones       []string `json:"secondary_timezones"`
	Density              int      `json:"density"`
	WeekStart            string   `json:"week_start,omitempty"`
	WeekNumbers          bool     `json:"week_numbers,omitempty"`
	SecondaryZonesPinned bool     `json:"-"`
}

func (s *Server) calendarQueryFor(r *http.Request) calendarQuery {
	viewport := calendarViewport(r)
	display := s.calendarDisplayFor(viewport)
	pinned, _ := s.calendarSetting(viewport, calendarZoneVisibilitySetting)
	display.SecondaryZonesPinned = pinned == "1"
	display.Layout, _ = s.calendarSetting(viewport, calendarLayoutSetting)
	q := calendarQueryFor(r, display)
	q.Viewport = viewport
	return q
}

func (s *Server) calendarDisplayPreferences() calendarDisplayPreferences {
	return s.calendarDisplayFor("desktop")
}

func (s *Server) calendarDisplayFor(viewport string) calendarDisplayPreferences {
	display := calendarDisplayPreferences{Density: calendarDefaultDensity}
	if stored, ok := s.calendarSetting(viewport, calendarDisplaySetting); ok {
		if err := json.Unmarshal([]byte(stored), &display); err != nil {
			display = calendarDisplayPreferences{Density: calendarDefaultDensity}
		}
	}
	return display
}

func (s *Server) handleCalendarLayout(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	value := r.PostFormValue("layout")
	layout := calendarLayoutFor(value)
	if layout.ID != value {
		s.renderCalendarPage(w, r, q, nil, nil, false, http.StatusUnprocessableEntity, "Choose a calendar view.")
		return
	}
	if err := s.store.SetSetting(calendarViewportSetting(q.Viewport, calendarLayoutSetting), value); err != nil {
		slog.Error("save preferred calendar layout", "err", err)
		s.renderCalendarPage(w, r, q, nil, nil, false, http.StatusInternalServerError, "Couldn’t save the calendar view.")
		return
	}
	q.PreferredLayout = value
	s.finishCalendarPost(w, r, q.forLayout(value), "/calendar", "")
}

func calendarDisplayFromValues(values url.Values, display calendarDisplayPreferences) calendarDisplayPreferences {
	if values.Has("timezone") {
		display.TimeZone = values.Get("timezone")
	}
	if values.Has("secondary_timezone") {
		display.SecondaryZones = values["secondary_timezone"]
	}
	if raw := strings.TrimSpace(values.Get("density")); raw != "" {
		display.Density, _ = strconv.Atoi(raw)
	}
	return display
}

func calendarWeekPreferences(values url.Values, display calendarDisplayPreferences) calendarDisplayPreferences {
	if values.Has("week_start") {
		display.WeekStart = values.Get("week_start")
	}
	if values.Has("week_numbers") {
		display.WeekNumbers = values.Get("week_numbers") == "1"
	}
	return display
}

// setDisplay uses known time zones and a supported density and reports whether
// every supplied preference was valid. Query links can fall back, while a save
// rejects invalid input before writing anything.
func (q *calendarQuery) setDisplay(display calendarDisplayPreferences) bool {
	q.location = time.Local
	q.TimeZone, q.SecondaryZones = "", nil
	q.Density = validCalendarDensity(display.Density)
	valid := q.Density == display.Density
	if raw := strings.TrimSpace(display.TimeZone); raw != "" {
		zone, ok := calendarLocation(raw)
		valid = valid && ok
		if ok && zone != time.Local {
			q.TimeZone, q.location = zone.String(), zone
		}
	}
	for _, raw := range display.SecondaryZones {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		zone, ok := calendarLocation(raw)
		if !ok {
			valid = false
			continue
		}
		if zone.String() == q.location.String() || slices.Contains(q.SecondaryZones, zone.String()) {
			continue
		}
		if len(q.SecondaryZones) >= calendarMaxSecondaryZones {
			valid = false
			break
		}
		q.SecondaryZones = append(q.SecondaryZones, zone.String())
	}
	return valid
}

func (s *Server) handleCalendarDisplay(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	if err := r.ParseForm(); err != nil {
		s.renderCalendarPage(w, r, q, nil, nil, false, http.StatusBadRequest, "Couldn’t read the calendar display settings.")
		return
	}
	updated := q
	display := calendarWeekPreferences(r.PostForm, calendarDisplayFromValues(r.PostForm, calendarDisplayPreferences{
		WeekStart: q.weekStartName(), WeekNumbers: q.WeekNumbers,
	}))
	if !updated.setDisplay(display) || display.WeekStart != "monday" && display.WeekStart != "sunday" {
		s.renderCalendarPage(w, r, q, nil, nil, false, http.StatusUnprocessableEntity, "Choose valid time zones, a time grid density, and a first day of the week.")
		return
	}
	updated.setWeekPreferences(display)
	encoded, err := json.Marshal(calendarDisplayPreferences{
		TimeZone: updated.TimeZone, SecondaryZones: updated.SecondaryZones, Density: updated.Density,
		WeekStart: updated.weekStartName(), WeekNumbers: updated.WeekNumbers,
	})
	if err == nil {
		err = s.store.SetSetting(calendarViewportSetting(q.Viewport, calendarDisplaySetting), string(encoded))
	}
	if err != nil {
		slog.Error("save calendar display settings", "err", err)
		s.renderCalendarPage(w, r, q, nil, nil, false, http.StatusInternalServerError, "Couldn’t save the calendar display settings.")
		return
	}
	updated.DisplayOverride = false
	s.finishCalendarPost(w, r, updated, "/calendar", "display-saved")
}

func (s *Server) handleCalendarDensity(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	density, err := strconv.Atoi(r.PostFormValue("density"))
	if err != nil || validCalendarDensity(density) != density {
		s.renderCalendarPage(w, r, q, nil, nil, false, http.StatusUnprocessableEntity, "Choose a supported time grid density.")
		return
	}
	// Patch just density so a gesture cannot overwrite simultaneous edits. A
	// mobile profile's first gesture inherits the existing display settings.
	_, err = s.store.DB.ExecContext(r.Context(), `INSERT INTO app_settings (key, value)
		VALUES (?, json_set(COALESCE((SELECT value FROM app_settings WHERE key=? AND json_valid(value)), '{}'), '$.density', ?))
		ON CONFLICT(key) DO UPDATE SET value = json_set(
			CASE WHEN json_valid(app_settings.value) THEN app_settings.value ELSE '{}' END, '$.density', ?)`,
		calendarViewportSetting(q.Viewport, calendarDisplaySetting), calendarDisplaySetting, density, density)
	if err != nil {
		slog.Error("save calendar density", "err", err)
		s.renderCalendarPage(w, r, q, nil, nil, false, http.StatusInternalServerError, "Couldn’t save calendar density. Try again.")
		return
	}
	if calendarFragment(r) == calendarBodyTemplate {
		q.Density = density
		s.finishCalendarPost(w, r, q, "/calendar", "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCalendarZoneVisibility(w http.ResponseWriter, r *http.Request) {
	pinned := r.PostFormValue("pinned")
	if pinned != "0" && pinned != "1" {
		http.Error(w, "Choose whether to pin additional time zones.", http.StatusUnprocessableEntity)
		return
	}
	if err := s.store.SetSetting(calendarViewportSetting(calendarViewport(r), calendarZoneVisibilitySetting), pinned); err != nil {
		slog.Error("save calendar time zone visibility", "err", err)
		http.Error(w, "Couldn’t save time zone visibility.", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
