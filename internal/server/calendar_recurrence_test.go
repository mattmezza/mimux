// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/dav/davtest"
)

func TestCalendarRepeatFormPreservesImportedRules(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 30, 10, 0, 0, 0, loc)
	for _, test := range []struct{ rule, frequency string }{
		{"FREQ=WEEKLY;BYDAY=FR,MO;UNTIL=20261204T120000Z", "weekly"},
		{"FREQ=MONTHLY;INTERVAL=2;BYDAY=-1FR;COUNT=3", "monthly"},
		{"FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1", "custom"},
		{"FREQ=YEARLY;BYMONTH=11;BYMONTHDAY=30", "custom"},
		{"", "custom"},
	} {
		form := calendarRepeatFor(calendar.Event{Start: start, Recurring: true, RecurrenceRule: test.rule}, loc)
		if form.Frequency != test.frequency {
			t.Errorf("%q loaded as %q, want %q", test.rule, form.Frequency, test.frequency)
		}
		if got, err := calendarRepeatRule(form, form, test.rule, start, loc, false); err != nil || got != test.rule {
			t.Errorf("unchanged %q saved as %q, error %v", test.rule, got, err)
		}
	}
	original := calendarRepeatForm{}
	for _, test := range []struct {
		form calendarRepeatForm
		want string
	}{
		{calendarRepeatForm{Frequency: "daily", Interval: "1", EndMode: "date", Until: "2026-12-03"}, "FREQ=DAILY;UNTIL=20261203T225959Z"},
		{calendarRepeatForm{Frequency: "weekly", Interval: "2", Weekdays: []string{"FR", "MO"}, EndMode: "count", Count: "4"}, "FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,FR;COUNT=4"},
		{calendarRepeatForm{Frequency: "monthly", Interval: "1", MonthMode: "date", MonthDate: "30", EndMode: "never"}, "FREQ=MONTHLY;BYMONTHDAY=30"},
		{calendarRepeatForm{Frequency: "monthly", Interval: "1", MonthMode: "weekday", Ordinal: "2", MonthWeekday: "TU", EndMode: "never"}, "FREQ=MONTHLY;BYDAY=2TU"},
		{calendarRepeatForm{Frequency: "yearly", Interval: "2", EndMode: "never"}, "FREQ=YEARLY;INTERVAL=2"},
	} {
		if got, err := calendarRepeatRule(test.form, original, "", start, loc, false); err != nil || got != test.want {
			t.Errorf("repeat form %+v saved as %q, want %q, error %v", test.form, got, test.want, err)
		}
	}
}

func TestCalendarRecurringEditorAndActions(t *testing.T) {
	s := serverWith(t, nil, nil)
	davtest.Calendar(t, s.store.DB, 1)
	router := chi.NewRouter()
	s.mountCalendarRoutes(router)
	request := func(method, path string, form url.Values, overlay bool, status int, snippets ...string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if overlay {
			r.Header.Set("X-Mimux-Calendar-Overlay", "1")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, status)
		}
		for _, snippet := range snippets {
			if !strings.Contains(w.Body.String(), snippet) {
				t.Errorf("%s %s missing %q", method, path, snippet)
			}
		}
		return w
	}
	const date = "2026-11-30"
	const occurrence = "20261203T100000Z"
	form := url.Values{
		"calendar": {strconv.FormatInt(calendar.LocalID, 10)}, "title": {"Weekly project review"},
		"start_date": {date}, "end_date": {date}, "start_time": {"10:00"}, "end_time": {"11:00"}, "timezone": {"UTC"},
		"repeat_frequency": {"weekly"}, "repeat_interval": {"1"}, "repeat_weekday": {"MO", "TH"}, "repeat_end": {"count"}, "repeat_count": {"4"},
	}
	created := request(http.MethodPost, "/calendar/events?date="+date, form, false, http.StatusSeeOther)
	path, err := url.Parse(created.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(path.Path, "/calendar/events/"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	const selection = "?date=" + date + "&timezone=UTC&occurrence=" + occurrence
	grid := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, "/calendar?date="+date+"&timezone=UTC&view=week", nil, false, http.StatusOK)).Calendar
	found := false
	for _, day := range grid.Days {
		for _, card := range day.Timed {
			if card.ID != id {
				continue
			}
			found = true
			if !strings.HasPrefix(card.DetailURL, path.Path+"?") || !strings.HasPrefix(card.GridEditURL, path.Path+"/time?") {
				t.Errorf("occurrence card URLs = %q, %q", card.DetailURL, card.GridEditURL)
			}
		}
	}
	if !found {
		t.Fatal("recurring event did not appear on the schedule")
	}
	detail := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, path.Path+selection, nil, true, http.StatusOK)).Calendar.Event
	if detail == nil || detail.Actions || detail.RecurrenceSummary != "Weekly · 4 events" ||
		detail.ScopeOccurrence.EditURL == "" || detail.ScopeSeries.EditURL == "" ||
		detail.ScopeOccurrence.RemoveURL == "" || detail.ScopeSeries.RemoveURL == "" {
		t.Fatalf("recurring event detail = %+v", detail)
	}
	actions := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, path.Path+"/actions"+selection, nil, true, http.StatusOK)).Calendar.Event
	if actions == nil || !actions.Actions || !actions.Scope.Single || actions.Scope.SeriesURL == "" || actions.Scope.OccurrenceURL == "" || !actions.CanEdit || !actions.CanDelete {
		t.Fatalf("occurrence actions = %+v", actions)
	}
	seriesEditor := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, path.Path+"/edit?date="+date+"&occurrence_from="+occurrence, nil, true, http.StatusOK)).Calendar.Editor
	if seriesEditor == nil || seriesEditor.Scope.Single || seriesEditor.Repeat.Frequency != "weekly" || seriesEditor.RemoveURL == "" {
		t.Fatalf("series editor = %+v", seriesEditor)
	}
	opened := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, path.Path+"/edit"+selection, nil, true, http.StatusOK)).Calendar.Editor
	if opened == nil || !opened.Scope.Single || opened.StartDate != "2026-12-03" || opened.RemoveURL == "" {
		t.Fatalf("occurrence editor = %+v", opened)
	}
	event, err := s.calendar.EventOccurrence(t.Context(), id, occurrence)
	if err != nil {
		t.Fatal(err)
	}
	form.Set("revision", strconv.FormatInt(event.Revision, 10))
	form.Set("title", "Extended Thursday review")
	form.Set("start_date", "2026-12-03")
	form.Set("end_date", "2026-12-03")
	form.Set("start_time", "10:30")
	request(http.MethodPost, path.Path+selection, form, false, http.StatusSeeOther)
	request(http.MethodGet, path.Path+selection, nil, true, http.StatusOK, "Extended Thursday review", "10:30")
	request(http.MethodGet, path.Path+"?date="+date, nil, true, http.StatusOK, "Weekly project review")
	dialog := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, path.Path+"/remove"+selection, nil, true, http.StatusOK)).Calendar
	if dialog.Event == nil || !dialog.Event.ConfirmRemove || !dialog.Event.Scope.Single || len(dialog.Days) != 0 {
		t.Fatalf("unexpected removal confirmation: %+v", dialog.Event)
	}
	event, err = s.calendar.EventOccurrence(t.Context(), id, occurrence)
	if err != nil {
		t.Fatal(err)
	}
	request(http.MethodPost, path.Path+"/time?date="+date, url.Values{
		"occurrence": {occurrence}, "revision": {strconv.FormatInt(event.Revision, 10)},
		"zone": {"UTC"}, "operation": {"move"}, "value": {"15"},
	}, false, http.StatusSeeOther)
	request(http.MethodGet, path.Path+selection, nil, true, http.StatusOK, "10:45")
	event, err = s.calendar.EventOccurrence(t.Context(), id, occurrence)
	if err != nil {
		t.Fatal(err)
	}
	request(http.MethodPost, path.Path+"/remove"+selection, url.Values{"revision": {strconv.FormatInt(event.Revision, 10)}}, false, http.StatusSeeOther)
	master, err := s.calendar.Event(t.Context(), id)
	if err != nil || master.Title != "Weekly project review" || !master.Recurring {
		t.Fatalf("occurrence actions affected the series: %+v, %v", master, err)
	}
}

func TestCalendarSeriesEditorMovesAndReschedules(t *testing.T) {
	s := serverWith(t, nil, nil)
	davtest.Calendar(t, s.store.DB, 1)
	davtest.Calendar(t, s.store.DB, 2)
	ctx := t.Context()
	start := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	series, err := s.calendar.SaveEvent(ctx, calendar.Event{
		CalendarID: 1, Title: "Lunch", Start: start, End: start.Add(30 * time.Minute), TimeZone: "UTC",
		RecurrenceRule: "FREQ=WEEKLY;BYDAY=FR;COUNT=3",
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	s.mountCalendarRoutes(router)
	path := calendarEventPath(series.ID)
	query := "?date=2026-12-04&filter=1&source=1"
	open := httptest.NewRecorder()
	router.ServeHTTP(open, httptest.NewRequest(http.MethodGet, path+"/edit"+query, nil))
	if view := calendarTestPayload[calendarWorkspaceResponse](t, open).Calendar; open.Code != http.StatusOK || view.Editor == nil || !slices.ContainsFunc(view.Sources, func(source calendarSourceView) bool { return source.ID == 2 && source.CanAdd }) {
		t.Fatalf("destination calendar unavailable (HTTP %d)", open.Code)
	}

	form := url.Values{
		"calendar": {"2"}, "revision": {strconv.FormatInt(series.Revision, 10)}, "title": {"Lunch"},
		"start_date": {"2026-12-07"}, "end_date": {"2026-12-07"}, "start_time": {"13:00"}, "end_time": {"13:30"}, "timezone": {"UTC"},
		"repeat_frequency": {"weekly"}, "repeat_interval": {"1"}, "repeat_weekday": {"FR"}, "repeat_end": {"count"}, "repeat_count": {"3"},
	}
	req := httptest.NewRequest(http.MethodPost, path+query, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	saved := httptest.NewRecorder()
	router.ServeHTTP(saved, req)
	redirect, err := url.Parse(saved.Header().Get("Location"))
	if err != nil || saved.Code != http.StatusSeeOther || redirect.Path != path ||
		redirect.Query().Get("source") != "1,2" || redirect.Query().Get("date") != "2026-12-07" {
		t.Fatalf("move redirect = %d %s (%v)", saved.Code, redirect, err)
	}
	event, err := s.calendar.Event(ctx, series.ID)
	if err != nil || event.CalendarID != 2 || event.RecurrenceRule != "FREQ=WEEKLY;BYDAY=MO;COUNT=3" {
		t.Fatalf("series after editing = %+v, %v", event, err)
	}
	legacy := httptest.NewRequest(http.MethodGet, "/calendar?date=2026-12-07&filter=1&source=1&source=2", nil)
	legacy.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, legacy)
	if w.Code != http.StatusOK || calendarTestPayload[calendarWorkspaceResponse](t, w).URL != "/calendar?date=2026-12-07&filter=1&source=1%2C2" ||
		strings.Count(w.Body.String(), "Lunch") == 0 {
		t.Fatalf("calendar source state = %d %s", w.Code, w.Body.String())
	}
}
