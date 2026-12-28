// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
)

func TestCalendarRendersPastEvents(t *testing.T) {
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
	for _, layoutID := range []string{"3-day", "month", "agenda", "year"} {
		t.Run(layoutID, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				time.Sleep(time.Until(now))
				r := httptest.NewRequest(http.MethodGet, "/calendar?date=2026-03-28&timezone=Europe%2FZurich&view="+layoutID, nil)
				q := calendarQueryFor(r, calendarDisplayPreferences{})
				_, byID := calendarSources([]calendar.Calendar{{ID: 1, Name: "Work"}}, q)
				layout := calendarLayoutFor(q.Layout)
				visible := layout.visible(q.Date, q.WeekStart)
				var view calendarPageView
				q.applyView(&view, layout, visible)
				view.Days, view.HasEvents, view.HasAllDay = calendarDays(events, q, visible, byID, 0)
				view.Months = calendarMonthViews(view.Days, q, layout)
				rec := httptest.NewRecorder()
				renderCalendarResponse(rec, r, http.StatusOK, view, "")
				view = calendarTestPayload[calendarWorkspaceResponse](t, rec).Calendar
				markers := make(map[int64]bool)
				add := func(ending calendarEventEndView) {
					if !ending.At.IsZero() {
						markers[ending.At.Unix()] = ending.Past
					}
				}
				for _, day := range view.Days {
					for _, cards := range [][]calendarCard{day.Agenda, day.AllDay, day.Timed} {
						for _, card := range cards {
							add(card.EndTiming)
						}
					}
				}
				for _, month := range view.Months {
					for _, week := range month.Weeks {
						for _, day := range week {
							if view.YearGrid && !day.OutsideMonth {
								add(day.LatestEnd)
							}
							for _, card := range day.Preview {
								add(card.EndTiming)
							}
						}
					}
				}
				past, current := []time.Time{yesterdayEnd, now}, []time.Time{spanEnd, ongoingEnd, upcomingEnd}
				if layoutID == "year" {
					// A day marker stays at full strength until its last visible event ends.
					past, current = []time.Time{yesterdayEnd}, []time.Time{spanEnd}
				}
				for _, end := range past {
					if !markers[end.Unix()] {
						t.Errorf("event ending at %s was not marked as past", end)
					}
				}
				for _, end := range current {
					if isPast, found := markers[end.Unix()]; !found || isPast {
						t.Errorf("event ending at %s was not shown as current", end)
					}
				}
			})
		})
	}
}
