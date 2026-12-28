// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
)

func TestCalendarViewRangesAndNavigation(t *testing.T) {
	tests := []struct {
		layout, start, end, next, previous, compactTitle string
	}{
		{"day", "2026-11-27", "2026-11-28", "2026-11-28", "2026-11-26", "Fri, 27 Nov 2026"},
		{"3-day", "2026-11-27", "2026-11-30", "2026-11-30", "2026-11-24", "27–29 Nov 2026"},
		{"workweek", "2026-11-23", "2026-11-28", "2026-12-04", "2026-11-20", "23–27 Nov 2026"},
		{"week", "2026-11-23", "2026-11-30", "2026-12-04", "2026-11-20", "23–29 Nov 2026"},
		{"weekend", "2026-11-28", "2026-11-30", "2026-12-04", "2026-11-20", "28–29 Nov 2026"},
		{"month", "2026-10-26", "2026-12-07", "2026-12-27", "2026-10-27", "Nov 2026"},
		{"year", "2026-01-01", "2027-01-01", "2027-11-27", "2025-11-27", "2026"},
		{"agenda", "2026-11-27", "2026-12-27", "2026-12-27", "2026-10-28", "27 Nov – 26 Dec 2026"},
	}
	for _, tt := range tests {
		t.Run(tt.layout, func(t *testing.T) {
			q := calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar?date=2026-11-27&view="+tt.layout+
				"&timezone=Pacific%2FAuckland&secondary_timezone=America%2FNew_York&secondary_timezone=America%2FNew_York&secondary_timezone=x&density=10&filter=1&source=3&source=3", nil), calendarDisplayPreferences{})
			layout := calendarLayoutFor(q.Layout)
			visible := layout.visible(q.Date, q.WeekStart)
			if got := visible.Start.Format(time.DateOnly); got != tt.start {
				t.Errorf("start = %s, want %s", got, tt.start)
			}
			if got := visible.End.Format(time.DateOnly); got != tt.end {
				t.Errorf("end = %s, want %s", got, tt.end)
			}
			var view calendarPageView
			q.applyView(&view, layout, visible)
			if view.CompactTitle != tt.compactTitle {
				t.Errorf("compact title = %q, want %q", view.CompactTitle, tt.compactTitle)
			}
			for _, link := range []struct{ target, date string }{{view.NextURL, tt.next}, {view.PreviousURL, tt.previous}} {
				parsed, err := url.Parse(link.target)
				if err != nil {
					t.Fatal(err)
				}
				values := parsed.Query()
				if values.Get("date") != link.date || values.Get("timezone") != "Pacific/Auckland" || values.Get("density") != "10" ||
					values.Get("filter") != "1" || !slices.Equal(values["source"], []string{"3"}) ||
					!slices.Equal(values["secondary_timezone"], []string{"America/New_York"}) {
					t.Errorf("navigation link %q lost view state, want date %s", link.target, link.date)
				}
			}
			if view.TimedGrid {
				hours, rows := calendarHours(visible, q)
				if len(hours) != 24 || len(rows) != 24 || hours[0] != "00:00" || hours[23] != "23:00" ||
					view.SlotMinutes != 10 || len(rows[0].Secondary) != 1 {
					t.Fatalf("timed layout = %v %+v", hours, rows)
				}
			}
		})
	}
	q := calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar?date=2024-01-31&view=month", nil), calendarDisplayPreferences{})
	if got := calendarLayoutFor(q.Layout).advance(q.Date, 1).Format(time.DateOnly); got != "2024-02-29" {
		t.Errorf("month navigation from the 31st = %s", got)
	}
	q = calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar?view=invalid&density=11", nil), calendarDisplayPreferences{})
	if q.Layout != "week" || q.Density != 30 {
		t.Fatalf("invalid query fell through to %+v", q)
	}
	var view calendarPageView
	q.applyView(&view, calendarWeekLayout, calendarWeekLayout.visible(q.Date, q.WeekStart))
	if view.ViewOptions[1].ID != "3-day" || view.ViewOptions[2].ID != "weekend" || view.ViewOptions[3].ID != "workweek" {
		t.Errorf("calendar view order = %+v", view.ViewOptions)
	}
}

func TestCalendarMonthAndYearRespectCivilDates(t *testing.T) {
	q := calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar?date=2024-02-29&view=year&timezone=America%2FNew_York", nil), calendarDisplayPreferences{})
	civil, _ := parseCalendarDate("2024-02-29")
	loc := q.displayLocation()
	events := []calendar.Event{
		{ID: 1, CalendarID: 1, Title: "Leap day", Start: civil, End: civil.AddDate(0, 0, 1), AllDay: true},
		{ID: 2, CalendarID: 1, Title: "Editable", Start: time.Date(2024, 2, 29, 23, 0, 0, 0, loc), End: time.Date(2024, 3, 1, 0, 0, 0, 0, loc), CanEdit: true},
		{ID: 3, CalendarID: 1, Title: "Third", Start: civil, End: civil.AddDate(0, 0, 1), AllDay: true},
		{ID: 4, CalendarID: 1, Title: "Fourth", Start: civil, End: civil.AddDate(0, 0, 1), AllDay: true},
	}
	_, byID := calendarSources([]calendar.Calendar{{ID: 1, Name: "Personal"}}, q)
	layout := calendarLayoutFor("year")
	days, hasEvents, hasAllDay := calendarDays(events, q, layout.visible(q.Date, q.WeekStart), byID, 2)
	if !hasEvents || !hasAllDay || len(days) != 366 {
		t.Fatalf("year = %d days, events %t, all-day events %t", len(days), hasEvents, hasAllDay)
	}
	feb29 := days[59]
	if feb29.DateKey != "2024-02-29" || feb29.CompactLabel != "Thu, 29 Feb" || len(feb29.Preview) != 3 || feb29.More != 1 || len(feb29.Agenda) != 4 {
		t.Fatalf("leap day = %+v", feb29)
	}
	if day := days[60]; len(day.Agenda) != 0 || day.DateKey != "2024-03-01" {
		t.Errorf("event ending at midnight spilled into the next day: %+v", day)
	}
	card := feb29.Timed[0]
	if !card.Selected || !strings.Contains(card.EditURL, "/events/2/edit?") ||
		!strings.Contains(card.DetailURL, "/events/2?") {
		t.Errorf("editable event card = %+v", card)
	}
	if readOnly := feb29.AllDay[0]; readOnly.EditURL != "" || !strings.Contains(readOnly.DetailURL, "/events/1?") {
		t.Errorf("read-only event card = %+v", readOnly)
	}
	months := calendarMonthViews(days, q, layout)
	if len(months) != 12 || months[1].CompactTitle != "Feb" || len(months[1].Weeks[0]) != 7 || len(months[1].Weeks) != 5 ||
		months[1].Weeks[0][0].DateKey != "2024-01-29" || !months[1].Weeks[0][0].OutsideMonth {
		t.Fatalf("unexpected year month layout: %+v", months[1])
	}
}

func TestCalendarSelectionsAndTimeScalesAcrossDST(t *testing.T) {
	q := calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar?date=2026-03-29&view=day&timezone=Europe%2FZurich"+
		"&secondary_timezone=Asia%2FKathmandu&density=15", nil), calendarDisplayPreferences{})
	_, hours := calendarHours(calendarLayoutFor("day").visible(q.Date, q.WeekStart), q)
	if got := hours[2].Secondary[0]; got != "" {
		t.Errorf("secondary zone should have no converted time for the skipped hour, got %q", got)
	}
	if got := hours[3].Secondary[0]; got != "06:45" {
		t.Errorf("secondary half-hour scale = %q, want 06:45", got)
	}
	structured, err := url.ParseQuery("start_date=2026-03-29&start_time=23:45&end_time=24:00")
	if err != nil {
		t.Fatal(err)
	}
	selected := calendarSelection(q, structured)
	if selected.Start.Format(time.RFC3339) != "2026-03-29T23:45:00+02:00" ||
		selected.End.Format(time.RFC3339) != "2026-03-30T00:00:00+02:00" {
		t.Fatalf("cross-midnight grid selection = %s through %s", selected.Start, selected.End)
	}
	invalid := calendarSelection(q, url.Values{"start_time": {"02:30"}, "end_time": {"03:00"}})
	if invalid.Start.Format("15:04") != "09:00" || invalid.End.Format("15:04") != "10:00" {
		t.Fatalf("gap selection fallback = %s through %s", invalid.Start, invalid.End)
	}
	pick := calendarSelection(q, url.Values{"start_time": {"14:30"}, "end_time": {"14:00"}})
	if pick.End.Sub(pick.Start) != 15*time.Minute {
		t.Errorf("reversed timed selection got length %s", pick.End.Sub(pick.Start))
	}
	allDay := calendarSelection(q, url.Values{"start_date": {"2026-03-28"}, "end_date": {"2026-03-29"}, "all_day": {"1"}})
	if !allDay.AllDay || !allDay.Start.Equal(time.Date(2026, 3, 28, 0, 0, 0, 0, time.UTC)) ||
		!allDay.End.Equal(time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("civil selection = %+v", allDay)
	}
	midnight, _ := parseCalendarDate("2019-09-08")
	santiago, ok := calendarLocation("America/Santiago")
	if !ok {
		t.Fatal("embedded calendar timezone catalog is missing Santiago")
	}
	if got := calendarDateBoundary(midnight, santiago).Format(time.RFC3339); got != "2019-09-08T01:00:00-03:00" {
		t.Fatalf("start of day that skips midnight = %s", got)
	}
	skipped, _ := parseCalendarDate("2011-12-30")
	apia, ok := calendarLocation("Pacific/Apia")
	if !ok {
		t.Fatal("embedded calendar timezone catalog is missing Apia")
	}
	if got := calendarDateBoundary(skipped, apia).Format(time.DateOnly); got != "2011-12-31" {
		t.Errorf("boundary for skipped civil date = %s", got)
	}
	fallback, _ := parseCalendarDate("2026-10-25")
	eventStart := time.Date(2026, 10, 25, 0, 45, 0, 0, time.UTC).In(q.displayLocation())
	eventEnd := eventStart.Add(30 * time.Minute)
	if start, end := calendarEventMinutes(fallback, eventStart, eventEnd); start != 2*60+45 || end != 3*60+15 {
		t.Errorf("event during the repeated hour got minutes %d through %d", start, end)
	}
	existing := calendar.Event{ID: 9, Start: eventStart, End: eventEnd, TimeZone: q.TimeZone}
	start, end, err := calendarEditorTimes(calendarEditorFor(q, existing), q.displayLocation(), existing)
	if err != nil || !start.Equal(eventStart) || !end.Equal(eventEnd) {
		t.Errorf("editing during the repeated hour got %s through %s, error %v", start, end, err)
	}
}

func TestCalendarSundayStartAndYearBoundaryNumbers(t *testing.T) {
	q := calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar?date=2021-01-03", nil),
		calendarDisplayPreferences{WeekStart: "sunday", WeekNumbers: true})
	visible := calendarWeekLayout.visible(q.Date, q.WeekStart)
	var view calendarPageView
	q.applyView(&view, calendarWeekLayout, visible)
	if !visible.Start.Equal(q.Date) || view.WeekNumber != 1 || view.Weekdays[0] != "Sun" {
		t.Fatalf("first Sunday week of the year = %v, %d, %v", visible, view.WeekNumber, view.Weekdays)
	}
	month := calendarLayoutFor("month")
	days, _, _ := calendarDays(nil, q, month.visible(q.Date, q.WeekStart), nil, 0)
	weeks := calendarMonthViews(days, q, month)[0].Weeks
	if weeks[0][0].DateKey != "2020-12-27" || weeks[0][0].WeekNumber != 53 || weeks[1][0].WeekNumber != 1 {
		t.Fatalf("January week numbers = %v, %v", weeks[0][0], weeks[1][0])
	}
}

func TestCalendarWeekNumbersAcrossLayouts(t *testing.T) {
	s := serverWith(t, nil, nil)
	tests := []struct {
		layout      string
		first, last int
		month       bool
	}{
		{"day", 53, 53, false},
		{"3-day", 53, 1, false},
		{"weekend", 53, 53, false},
		{"workweek", 53, 53, false},
		{"week", 53, 53, false},
		{"month", 53, 0, true},
		{"year", 53, 0, true},
		{"agenda", 53, 4, false},
	}
	for _, setting := range []struct {
		value   string
		enabled bool
	}{
		{`{"density":30}`, false},
		{`{"density":30,"week_numbers":true}`, true},
	} {
		if err := s.store.SetSetting(calendarDisplaySetting, setting.value); err != nil {
			t.Fatal(err)
		}
		for _, tt := range tests {
			r := httptest.NewRequest(http.MethodGet, "/calendar?date=2021-01-02&view="+tt.layout, nil)
			w := httptest.NewRecorder()
			s.handleCalendarPage(w, r)
			view := calendarTestPayload[calendarWorkspaceResponse](t, w).Calendar
			if w.Code != http.StatusOK || view.Display.WeekNumbers != setting.enabled {
				t.Errorf("%s (%d) week numbers enabled = %t, want %t", tt.layout, w.Code, view.Display.WeekNumbers, setting.enabled)
			}
			if !setting.enabled {
				if view.WeekNumber != 0 || view.EndWeekNumber != 0 {
					t.Errorf("%s shows week range with week numbers disabled", tt.layout)
				}
			} else if tt.month {
				if len(view.Months) == 0 || len(view.Months[0].Weeks) == 0 || len(view.Months[0].Weeks[0]) == 0 ||
					view.Months[0].Weeks[0][0].WeekNumber != tt.first {
					t.Errorf("%s missing first week %d", tt.layout, tt.first)
				}
			} else if view.WeekNumber != tt.first || view.EndWeekNumber != tt.last {
				t.Errorf("%s shows weeks %d–%d, want %d–%d", tt.layout, view.WeekNumber, view.EndWeekNumber, tt.first, tt.last)
			}
		}
	}
}

func TestCalendarTodayShowsDateOutsideWorkweekWithoutChangingPreference(t *testing.T) {
	q := calendarQueryFor(httptest.NewRequest(http.MethodGet, "/calendar?date=2026-11-27&timezone=Europe%2FZurich", nil),
		calendarDisplayPreferences{Layout: "workweek"})
	now := time.Date(2026, time.November, 27, 23, 30, 0, 0, time.UTC)
	today := q.todayQuery(calendarLayoutFor(q.Layout), now)
	if today.Layout != "day" || today.PreferredLayout != "workweek" || today.Date.Format(time.DateOnly) != "2026-11-28" {
		t.Fatalf("Saturday Today in workweek = %+v", today)
	}
	today = q.todayQuery(calendarLayoutFor(q.Layout), now.Add(-time.Hour))
	if today.Layout != "workweek" || today.Date.Format(time.DateOnly) != "2026-11-27" {
		t.Fatalf("Friday Today in workweek = %+v", today)
	}
}

func TestCalendarTimezoneAutocomplete(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/calendar/timezones?q=New+York", nil)
	rec := httptest.NewRecorder()
	(&Server{}).handleCalendarTimeZones(rec, req)
	var matches []calendarZoneChoice
	if err := json.Unmarshal(rec.Body.Bytes(), &matches); err != nil {
		t.Fatal(err)
	}
	if len(matches) == 0 || matches[0].ID != "America/New_York" {
		t.Fatalf("timezone suggestions = %+v", matches)
	}
	if _, ok := calendarLocation("../../etc/passwd"); ok {
		t.Fatal("unexpected timezone outside the catalog")
	}
}
