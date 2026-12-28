// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
)

// calendarZoneNames lists the identifiers in Go's lib/time/zoneinfo.zip.
// The matching time/tzdata import keeps these zones usable on minimal images.
//
//go:embed calendar_zone_names.txt
var calendarZoneNames string

var calendarZones = strings.Fields(calendarZoneNames)
var calendarZonePunctuation = strings.NewReplacer("_", " ", "/", " ")

type calendarZoneChoice struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	ShortLabel string `json:"short_label,omitempty"`
}

func calendarLocation(id string) (*time.Location, bool) {
	id = strings.TrimSpace(id)
	if id == "Local" {
		return time.Local, true
	}
	if _, ok := slices.BinarySearch(calendarZones, id); !ok {
		return nil, false
	}
	loc, err := time.LoadLocation(id)
	return loc, err == nil
}

func calendarZoneLabel(id string) string {
	if id == "Local" {
		return "Server time"
	}
	return strings.ReplaceAll(id, "_", " ")
}

func calendarZoneShortLabel(id string) string {
	return strings.ReplaceAll(id[strings.LastIndex(id, "/")+1:], "_", " ")
}

func calendarZoneSearchText(input string) string {
	return strings.ToLower(strings.Join(strings.Fields(calendarZonePunctuation.Replace(input)), " "))
}

func calendarSearchZones(query string) []calendarZoneChoice {
	input := calendarZoneSearchText(query)
	matches := make([]calendarZoneChoice, 0, 20)
	if input == "" {
		return []calendarZoneChoice{
			{ID: "Local", Label: calendarZoneLabel("Local")},
			{ID: "UTC", Label: "UTC"},
			{ID: "America/New_York", Label: "America/New York"},
			{ID: "Europe/London", Label: "Europe/London"},
			{ID: "Asia/Tokyo", Label: "Asia/Tokyo"},
		}
	}
	for _, id := range calendarZones {
		zone := calendarZoneSearchText(id)
		if zone == input {
			matches = append(matches, calendarZoneChoice{ID: id, Label: calendarZoneLabel(id)})
		}
	}
	if strings.Contains("server time", input) || input == "local" {
		matches = append(matches, calendarZoneChoice{ID: "Local", Label: calendarZoneLabel("Local")})
	}
	for _, id := range calendarZones {
		zone := calendarZoneSearchText(id)
		if zone != input && strings.Contains(zone, input) {
			matches = append(matches, calendarZoneChoice{ID: id, Label: calendarZoneLabel(id)})
		}
		if len(matches) >= 20 {
			break
		}
	}
	return matches
}

func (s *Server) handleCalendarTimeZones(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(calendarSearchZones(query))
}
