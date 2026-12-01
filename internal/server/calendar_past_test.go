// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
)

func TestCalendarRendersPastEvents(t *testing.T) {
	s := serverWith(t, nil, nil)
	// It is 23:30 in Zurich, just before the end of the DST transition day.
	now := time.Date(2026, time.March, 29, 21, 30, 0, 0, time.UTC)
	civil := calendarCivil(now)
	yesterdayEnd := civil.Add(-time.Hour)                 // 00:00 CET
	spanEnd := civil.AddDate(0, 0, 2).Add(-2 * time.Hour) // 00:00 CEST
	ongoingEnd := now.Add(15 * time.Minute)
	upcomingEnd := now.Add(2 * time.Hour)
	events := []calendar.Event{
		{ID: 1, CalendarID: 1, Title: "Previous all-day", Start: civil.AddDate(0, 0, -1), End: civil, AllDay: true},
		{ID: 2, CalendarID: 1, Title: "Multi-day", Start: civil, End: civil.AddDate(0, 0, 2), AllDay: true},
		{ID: 3, CalendarID: 1, Title: "Just ended", Start: now.Add(-time.Hour), End: now},
		{ID: 4, CalendarID: 1, Title: "Still going", Start: now.Add(-time.Hour), End: ongoingEnd},
		{ID: 5, CalendarID: 1, Title: "Upcoming", Start: now.Add(time.Hour), End: upcomingEnd},
	}
	for _, tt := range []struct{ layout, fragment string }{
		{"3-day", "calendar_timeline"},
		{"month", "calendar_months"},
		{"agenda", "calendar_agenda"},
		{"year", "calendar_months"},
	} {
		t.Run(tt.layout, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				time.Sleep(time.Until(now))
				r := httptest.NewRequest(http.MethodGet, "/calendar?date=2026-03-28&timezone=Europe%2FZurich&view="+tt.layout, nil)
				q := calendarQueryFor(r, calendarDisplayPreferences{})
				_, byID := calendarSources([]calendar.Calendar{{ID: 1, Name: "Work"}}, q)
				layout := calendarLayoutFor(q.Layout)
				visible := layout.visible(q.Date, q.WeekStart)
				var view calendarPageView
				q.applyView(&view, layout, visible)
				view.Days, view.HasEvents, view.HasAllDay = calendarDays(events, q, visible, byID, 0)
				view.Months = calendarMonthViews(view.Days, q, layout)
				var html strings.Builder
				if err := s.tmpl["calendar"].ExecuteTemplate(&html, tt.fragment, map[string]any{"Calendar": view}); err != nil {
					t.Fatal(err)
				}
				body := html.String()
				past, current := []time.Time{yesterdayEnd, now}, []time.Time{spanEnd, ongoingEnd, upcomingEnd}
				if tt.layout == "year" {
					// A day marker stays at full strength until its last visible event ends.
					past, current = []time.Time{yesterdayEnd}, []time.Time{spanEnd}
				}
				for _, end := range past {
					marker := fmt.Sprintf(`data-calendar-ends-at="%d" data-calendar-past`, end.UnixMilli())
					if !strings.Contains(body, marker) {
						t.Errorf("event ending at %s was not marked as past", end)
					}
				}
				for _, end := range current {
					marker := fmt.Sprintf(`data-calendar-ends-at="%d"`, end.UnixMilli())
					if !strings.Contains(body, marker) || strings.Contains(body, marker+" data-calendar-past") {
						t.Errorf("event ending at %s was not shown as current", end)
					}
				}
			})
		})
	}
}
