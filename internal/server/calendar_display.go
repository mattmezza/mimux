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
)

// One app_settings row keeps display changes atomic and in portable backups.
const calendarDisplaySetting = "calendar_display"

type calendarDisplayPreferences struct {
	TimeZone       string   `json:"timezone"`
	SecondaryZones []string `json:"secondary_timezones"`
	Density        int      `json:"density"`
}

func (s *Server) calendarQueryFor(r *http.Request) calendarQuery {
	display := calendarDisplayPreferences{Density: calendarDefaultDensity}
	if stored, ok := s.store.Setting(calendarDisplaySetting); ok {
		if err := json.Unmarshal([]byte(stored), &display); err != nil {
			display = calendarDisplayPreferences{Density: calendarDefaultDensity}
		}
	}
	return calendarQueryFor(r, display)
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
	display := calendarDisplayFromValues(r.PostForm, calendarDisplayPreferences{})
	if !updated.setDisplay(display) {
		s.renderCalendarPage(w, r, q, nil, nil, false, http.StatusUnprocessableEntity, "Choose valid time zones and a supported time grid density.")
		return
	}
	encoded, err := json.Marshal(calendarDisplayPreferences{TimeZone: updated.TimeZone, SecondaryZones: updated.SecondaryZones, Density: updated.Density})
	if err == nil {
		err = s.store.SetSetting(calendarDisplaySetting, string(encoded))
	}
	if err != nil {
		slog.Error("save calendar display settings", "err", err)
		s.renderCalendarPage(w, r, q, nil, nil, false, http.StatusInternalServerError, "Couldn’t save the calendar display settings.")
		return
	}
	updated.DisplayOverride = false
	s.finishCalendarPost(w, r, updated, "/calendar", "display-saved")
}
