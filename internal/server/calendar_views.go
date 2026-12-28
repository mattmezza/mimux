// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
)

const calendarDateLayout = time.DateOnly
const calendarDefaultDensity = 30
const calendarMaxSecondaryZones = 3

func calendarLocationURL(location string) string {
	location = strings.TrimSpace(location)
	u, err := url.Parse(location)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return u.String()
}

type calendarQuery struct {
	Date                 time.Time // UTC midnight represents the selected civil date.
	Viewport             string
	Layout               string
	PreferredLayout      string
	TimeZone             string
	SecondaryZones       []string
	SecondaryZonesPinned bool
	Density              int
	WeekStart            time.Weekday
	WeekNumbers          bool
	Sources              []int64
	Filtered             bool
	DisplayOverride      bool
	Occurrence           string
	OccurrenceFrom       string
	EventActions         bool
	Invitations          bool
	InvitationTab        string
	InvitationPage       int
	location             *time.Location
	canonicalURL         string
}

type calendarLayout struct {
	ID, Label, Span string
	Days, Months    int
	Timed           bool
}

var calendarWeekLayout = calendarLayout{ID: "week", Label: "Week", Span: "week", Days: 7, Timed: true}

var calendarLayouts = []calendarLayout{
	{ID: "day", Label: "Day", Span: "day", Days: 1, Timed: true},
	{ID: "3-day", Label: "3 days", Span: "3 days", Days: 3, Timed: true},
	{ID: "weekend", Label: "Weekend", Span: "weekend", Days: 2, Timed: true},
	{ID: "workweek", Label: "Workweek", Span: "workweek", Days: 5, Timed: true},
	calendarWeekLayout,
	{ID: "month", Label: "Month", Span: "month", Months: 1},
	{ID: "year", Label: "Year", Span: "year", Months: 12},
	{ID: "agenda", Label: "Agenda", Span: "30 days", Days: 30},
}

func calendarLayoutFor(value string) calendarLayout {
	for _, layout := range calendarLayouts {
		if layout.ID == value {
			return layout
		}
	}
	return calendarWeekLayout
}

func calendarQueryFor(r *http.Request, display calendarDisplayPreferences) calendarQuery {
	values := r.URL.Query()
	preferred := calendarLayoutFor(display.Layout).ID
	layout := preferred
	if values.Has("view") {
		layout = calendarLayoutFor(values.Get("view")).ID
	}
	q := calendarQuery{
		Layout: layout, PreferredLayout: preferred, Filtered: values.Get("filter") == "1",
		Invitations:          r.URL.Path == calendarInvitationsPath || values.Get("from") == calendarInvitationSource,
		InvitationTab:        calendarInvitationTabKey(values.Get("tab")),
		InvitationPage:       calendarInvitationPageNumber(values.Get("page")),
		DisplayOverride:      values.Has("timezone") || values.Has("secondary_timezone") || values.Has("density"),
		SecondaryZonesPinned: display.SecondaryZonesPinned,
	}
	q.setDisplay(calendarDisplayFromValues(values, display))
	q.setWeekPreferences(display)
	date, ok := parseCalendarDate(values.Get("date"))
	if !ok {
		date = calendarCivil(time.Now().In(q.displayLocation()))
	}
	q.Date = date
	q.Occurrence = calendarOccurrence(r)
	q.OccurrenceFrom = values.Get("occurrence_from")
	q.EventActions = strings.HasSuffix(r.URL.Path, "/actions")
	seenSources := make(map[int64]bool)
	for _, sources := range values["source"] {
		for _, raw := range strings.Split(sources, ",") {
			if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 && !seenSources[id] {
				q.Sources = append(q.Sources, id)
				seenSources[id] = true
			}
		}
	}
	return q
}

type calendarDensityOption struct {
	Minutes, HourPixels int
	Label               string
}

var defaultCalendarDensity = calendarDensityOption{calendarDefaultDensity, 64, "30 minutes"}

var calendarDensityOptions = []calendarDensityOption{
	{5, 168, "5 minutes"},
	{10, 108, "10 minutes"},
	{15, 88, "15 minutes"},
	defaultCalendarDensity,
	{60, 56, "1 hour"},
	{120, 40, "2 hours"},
}

func calendarDensity(density int) calendarDensityOption {
	for _, option := range calendarDensityOptions {
		if option.Minutes == density {
			return option
		}
	}
	return defaultCalendarDensity
}

func validCalendarDensity(density int) int {
	return calendarDensity(density).Minutes
}

func (q calendarQuery) displayLocation() *time.Location {
	if q.location != nil {
		return q.location
	}
	return q.Date.Location()
}

func (q calendarQuery) path(path string, extra ...string) string {
	values := make(url.Values)
	values.Set("date", q.Date.Format(calendarDateLayout))
	if q.Layout != "" && (q.Layout != "week" || (q.PreferredLayout != "" && q.PreferredLayout != "week")) {
		values.Set("view", q.Layout)
	}
	if q.DisplayOverride {
		values.Set("timezone", q.TimeZone)
		values.Set("density", strconv.Itoa(q.Density))
		if len(q.SecondaryZones) == 0 {
			values.Set("secondary_timezone", "")
		}
		for _, zone := range q.SecondaryZones {
			values.Add("secondary_timezone", zone)
		}
	}
	if q.Filtered {
		values.Set("filter", "1")
		if len(q.Sources) > 0 {
			values.Set("source", q.SourceParam())
		}
	}
	for i := 0; i+1 < len(extra); i += 2 {
		if extra[i+1] != "" {
			values.Set(extra[i], extra[i+1])
		}
	}
	return path + "?" + values.Encode()
}

func (q calendarQuery) SourceParam() string {
	ids := make([]string, len(q.Sources))
	for i, id := range q.Sources {
		ids[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(ids, ",")
}

func (q calendarQuery) forDate(date time.Time) calendarQuery {
	q.Date = calendarCivil(date)
	return q
}

func (q calendarQuery) forLayout(layout string) calendarQuery {
	q.Layout = layout
	return q
}

func parseCalendarDate(raw string) (time.Time, bool) {
	date, err := time.Parse(calendarDateLayout, raw)
	return date, err == nil && date.Year() >= 2 && date.Year() <= 9998 && date.Format(calendarDateLayout) == raw
}

func calendarCivil(date time.Time) time.Time {
	return time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
}

func calendarWeek(date time.Time, start time.Weekday) time.Time {
	return date.AddDate(0, 0, -(int(date.Weekday()-start)+7)%7)
}

func (q *calendarQuery) setWeekPreferences(display calendarDisplayPreferences) {
	q.WeekStart, q.WeekNumbers = time.Monday, display.WeekNumbers
	if display.WeekStart == "sunday" {
		q.WeekStart = time.Sunday
	}
}

func (q calendarQuery) weekStartName() string {
	if q.WeekStart == time.Sunday {
		return "sunday"
	}
	return "monday"
}

func (q calendarQuery) weekNumber(day time.Time) int {
	monday := calendarWeek(day, q.WeekStart)
	if q.WeekStart == time.Sunday {
		monday = monday.AddDate(0, 0, 1)
	}
	_, number := monday.ISOWeek()
	return number
}

func (q calendarQuery) todayQuery(layout calendarLayout, now time.Time) calendarQuery {
	today := q.forDate(now.In(q.displayLocation()))
	visible := layout.visible(today.Date, q.WeekStart)
	if today.Date.Before(visible.Start) || !today.Date.Before(visible.End) {
		return today.forLayout("day")
	}
	return today
}

func calendarMonth(date time.Time) time.Time {
	return time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// calendarDateBoundary finds the first instant in the local civil day. Some
// zones advance their clocks at midnight or have skipped an entire date.
func calendarDateBoundary(date time.Time, loc *time.Location) time.Time {
	boundary := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc)
	if boundary.Hour() == 0 && calendarCivil(boundary).Equal(date) &&
		calendarCivil(boundary.Add(-time.Second)).Before(date) {
		return boundary
	}
	lo, hi := date.Add(-48*time.Hour).Unix(), date.Add(48*time.Hour).Unix()
	for lo < hi {
		mid := lo + (hi-lo)/2
		if calendarCivil(time.Unix(mid, 0).In(loc)).Before(date) {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return time.Unix(lo, 0).In(loc)
}

type calendarRange struct {
	Start, End time.Time // Civil dates, with an exclusive End.
}

func (layout calendarLayout) visible(date time.Time, weekStart time.Weekday) calendarRange {
	date = calendarCivil(date)
	switch layout.ID {
	case "month":
		first := calendarMonth(date)
		last := first.AddDate(0, 1, -1)
		return calendarRange{Start: calendarWeek(first, weekStart), End: calendarWeek(last, weekStart).AddDate(0, 0, 7)}
	case "year":
		first := time.Date(date.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
		return calendarRange{Start: first, End: first.AddDate(1, 0, 0)}
	case "week":
		date = calendarWeek(date, weekStart)
	case "workweek":
		date = calendarWeek(date, time.Monday)
	case "weekend":
		date = calendarWeek(date, time.Monday).AddDate(0, 0, 5)
	}
	return calendarRange{Start: date, End: date.AddDate(0, 0, layout.Days)}
}

func (layout calendarLayout) advance(date time.Time, direction int) time.Time {
	if layout.Months > 0 {
		first := calendarMonth(date).AddDate(0, layout.Months*direction, 0)
		last := first.AddDate(0, 1, -1)
		return first.AddDate(0, 0, min(date.Day(), last.Day())-1)
	}
	step := layout.Days
	if layout.ID == "workweek" || layout.ID == "weekend" {
		step = 7
	}
	return date.AddDate(0, 0, step*direction)
}

func (layout calendarLayout) title(date time.Time, visible calendarRange, compact bool) string {
	month, weekday := "January", "Monday"
	if compact {
		month, weekday = "Jan", "Mon"
	}
	switch layout.ID {
	case "year":
		return date.Format("2006")
	case "month":
		return date.Format(month + " 2006")
	case "day":
		return date.Format(weekday + ", 2 " + month + " 2006")
	default:
		return calendarRangeTitle(visible.Start, visible.End.AddDate(0, 0, -1), month)
	}
}

func calendarRangeTitle(start, end time.Time, month string) string {
	switch {
	case start.Year() != end.Year():
		return start.Format("2 Jan 2006") + " – " + end.Format("2 Jan 2006")
	case start.Month() != end.Month():
		return start.Format("2 Jan") + " – " + end.Format("2 Jan 2006")
	default:
		return start.Format("2") + "–" + end.Format("2 "+month+" 2006")
	}
}

type calendarViewOption struct {
	ID, Label string
	Selected  bool
}

type calendarMonthView struct {
	Date                     time.Time
	Title, CompactTitle, URL string
	Weeks                    [][]calendarDayView
}

type calendarHourView struct {
	Label     string
	Secondary []string
}

func calendarHours(visible calendarRange, q calendarQuery) (hours []string, rows []calendarHourView) {
	day := q.Date
	if day.Before(visible.Start) || !day.Before(visible.End) {
		day = visible.Start
	}
	loc := q.displayLocation()
	zones := make([]*time.Location, 0, len(q.SecondaryZones))
	for _, id := range q.SecondaryZones {
		if zone, ok := calendarLocation(id); ok {
			zones = append(zones, zone)
		}
	}
	for hour := 0; hour < 24; hour++ {
		label := fmt.Sprintf("%02d:00", hour)
		row := calendarHourView{Label: label}
		instant := time.Date(day.Year(), day.Month(), day.Day(), hour, 0, 0, 0, loc)
		for _, zone := range zones {
			if !calendarCivil(instant).Equal(day) || instant.Hour() != hour {
				row.Secondary = append(row.Secondary, "")
				continue
			}
			label := instant.In(zone).Format("15:04")
			delta := calendarCivil(instant.In(zone)).Sub(day) / (24 * time.Hour)
			if delta != 0 {
				label += fmt.Sprintf(" (%+dd)", delta)
			}
			row.Secondary = append(row.Secondary, label)
		}
		hours, rows = append(hours, label), append(rows, row)
	}
	return hours, rows
}

func (q calendarQuery) applyView(view *calendarPageView, layout calendarLayout, visible calendarRange) {
	loc := q.displayLocation()
	view.ClockZone = q.TimeZone
	if view.ClockZone == "" && loc.String() != "Local" {
		view.ClockZone = loc.String()
	}
	_, view.ClockOffset = time.Now().In(loc).Zone()
	view.Title = layout.title(q.Date, visible, false)
	view.CompactTitle = layout.title(q.Date, visible, true)
	if q.WeekNumbers && (layout.Timed || layout.ID == "agenda") {
		view.WeekNumber = q.weekNumber(visible.Start)
		view.EndWeekNumber = q.weekNumber(visible.End.AddDate(0, 0, -1))
	}
	for day := range 7 {
		name := time.Weekday((int(q.WeekStart) + day) % 7).String()
		view.Weekdays = append(view.Weekdays, name[:3])
	}
	view.TimeZone = loc.String()
	view.PrimaryZoneLabel = calendarZoneShortLabel(view.TimeZone)
	if loc == time.Local {
		_, offset := calendarDateBoundary(q.Date, loc).Zone()
		view.TimeZone = time.Unix(0, 0).In(time.FixedZone("", offset)).Format("UTC-07:00")
	}
	for _, id := range q.SecondaryZones {
		view.SecondaryZones = append(view.SecondaryZones, calendarZoneChoice{ID: id, Label: calendarZoneLabel(id), ShortLabel: calendarZoneShortLabel(id)})
	}
	view.BackURL = q.path("/calendar")
	view.DisplayURL = q.path("/calendar/display")
	view.DensityURL = q.path(calendarDensityPath)
	view.LayoutURL = q.path(calendarLayoutPath)
	view.ZoneVisibilityURL = calendarZoneVisibilityPath
	view.TodayURL = q.todayQuery(layout, time.Now()).path("/calendar")
	view.PreviousURL = q.forDate(layout.advance(q.Date, -1)).path("/calendar")
	view.NextURL = q.forDate(layout.advance(q.Date, 1)).path("/calendar")
	view.PreviousLabel, view.NextLabel = "Previous "+layout.Span, "Next "+layout.Span
	view.WeekURL = q.forLayout("week").path("/calendar")
	view.AgendaURL = q.forLayout("agenda").path("/calendar")
	view.NewURL = q.path("/calendar/events/new")
	view.TimedGrid, view.MonthGrid, view.YearGrid, view.AgendaView = layout.Timed, layout.ID == "month", layout.ID == "year", layout.ID == "agenda"
	view.ColumnCount = layout.Days
	density := calendarDensity(q.Density)
	view.SlotMinutes, view.HourPixels = density.Minutes, density.HourPixels
	view.DensityOptions = calendarDensityOptions
	view.EmptyMessage = "No events in this range."
	if layout.ID == "week" {
		view.EmptyMessage = "No events this week."
	}
	for _, option := range calendarLayouts {
		view.ViewOptions = append(view.ViewOptions, calendarViewOption{
			ID: option.ID, Label: option.Label, Selected: layout.ID == option.ID,
		})
	}
}

func calendarDays(events []calendar.Event, q calendarQuery, visible calendarRange, byID map[int64]calendarSourceView, activeID int64) (days []calendarDayView, hasEvents, hasAllDay bool) {
	loc := q.displayLocation()
	now := time.Now().In(loc)
	today := calendarCivil(now)
	for day := visible.Start; day.Before(visible.End); day = day.AddDate(0, 0, 1) {
		days = append(days, calendarDayViewFor(q, day, today))
	}
	for _, event := range events {
		source, exists := byID[event.CalendarID]
		if !exists || !source.Checked || event.Cancelled {
			continue
		}
		start, end := eventDisplayTimes(event, loc)
		first, last := calendarCivil(start), calendarCivil(end)
		if end.Equal(start) || !event.AllDay && !end.Equal(calendarDateBoundary(last, loc)) {
			last = last.AddDate(0, 0, 1)
		}
		if first.Before(visible.Start) {
			first = visible.Start
		}
		if last.After(visible.End) {
			last = visible.End
		}
		if !first.Before(last) {
			continue
		}
		endsAt := end
		if event.AllDay {
			// An all-day event ends at its exclusive civil date in the display zone.
			endsAt = calendarDateBoundary(end, loc)
		}
		if event.Title == "" {
			event.Title = "Untitled event"
		}
		detail := calendarEventLink(q, event)
		mailInvitation := event.ID == 0 && event.MessageID != 0
		if mailInvitation {
			detail = q.path(invitationActivityPath(event.MessageID), "from", "calendar", "occurrence", event.Occurrence)
		}
		card := calendarCard{
			Event: event, CalendarName: source.Name, Color: source.Color,
			DetailURL: detail, Time: calendarEventTime(event, loc, false),
			Selected: event.ID != 0 && event.ID == activeID && (q.Occurrence == "" || q.Occurrence == event.Occurrence),
			Status:   calendarStatus(event), StatusKey: calendarStatusKey(event), MailActivity: mailInvitation,
			EndTiming: calendarEventEndView{At: endsAt, Past: !now.Before(endsAt)},
		}
		card.ActionURL = calendarEventAction(q, event, "/actions")
		if mailInvitation {
			card.ActionURL = detail
		}
		if event.CanEdit {
			card.EditURL = calendarEventAction(q, event, "/edit")
			if (!event.Recurring || event.Occurrence != "") && end.After(start) {
				card.GridEditURL = calendarEventAction(q, event, "/time")
				card.GridStart = start.Format(calendarGridWallLayout)
				card.GridEnd = end.Format(calendarGridWallLayout)
			}
		}
		for day := first; day.Before(last); day = day.AddDate(0, 0, 1) {
			index := int(day.Sub(visible.Start) / (24 * time.Hour))
			view := &days[index]
			view.InvitationNeedsResponse = view.InvitationNeedsResponse || card.StatusKey == "needs-action"
			if endsAt.After(view.LatestEnd.At) {
				view.LatestEnd = card.EndTiming
			}
			segment := card
			segment.ResizeStart = calendarCivil(start).Equal(day)
			if event.AllDay {
				segment.ResizeEnd = calendarCivil(end).Equal(day.AddDate(0, 0, 1))
				view.AllDay = append(view.AllDay, segment)
			} else {
				segment.ResizeEnd = !end.After(calendarDateBoundary(day.AddDate(0, 0, 1), loc))
				segment.DayStart, segment.DayEnd = calendarEventMinutes(day, start, end)
				view.Timed = append(view.Timed, segment)
			}
		}
		hasEvents, hasAllDay = true, hasAllDay || event.AllDay
	}
	for i := range days {
		view := &days[i]
		sort.SliceStable(view.Timed, func(i, j int) bool { return view.Timed[i].DayStart < view.Timed[j].DayStart })
		view.Agenda = append(view.Agenda, view.AllDay...)
		view.Agenda = append(view.Agenda, view.Timed...)
		view.EventCount = len(view.Agenda)
		visible := min(view.EventCount, 3)
		view.Preview, view.More = view.Agenda[:visible], view.EventCount-visible
	}
	return days, hasEvents, hasAllDay
}

func calendarDayViewFor(q calendarQuery, day, today time.Time) calendarDayView {
	key := day.Format(calendarDateLayout)
	return calendarDayView{
		Date: day, DateKey: key, Label: day.Format("Monday, 2 January"),
		CompactLabel: day.Format("Mon, 2 Jan"),
		WeekNumber:   q.weekNumber(day),
		Today:        day.Equal(today), DayURL: q.forDate(day).forLayout("day").path("/calendar"),
		NewURL: q.path("/calendar/events/new", "start_date", key, "end_date", key, "all_day", "1"),
	}
}

func calendarEventMinutes(day, start, end time.Time) (startMinute, endMinute int) {
	startMinute, endMinute = start.Hour()*60+start.Minute(), end.Hour()*60+end.Minute()
	if calendarCivil(start).Before(day) {
		startMinute = 0
	}
	if calendarCivil(end).After(day) {
		endMinute = 24 * 60
	}
	if endMinute <= startMinute && end.After(start) && calendarCivil(start).Equal(day) && calendarCivil(end).Equal(day) {
		// A repeated wall-clock hour needs the elapsed duration to draw its event.
		endMinute = startMinute + int(end.Sub(start)/time.Minute)
	}
	return startMinute, min(max(startMinute+1, endMinute), 24*60)
}

func calendarMonthViews(days []calendarDayView, q calendarQuery, layout calendarLayout) []calendarMonthView {
	if layout.ID != "month" && layout.ID != "year" {
		return nil
	}
	count := 1
	month := calendarMonth(q.Date)
	if layout.ID == "year" {
		count = 12
		month = time.Date(q.Date.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
	}
	today := calendarCivil(time.Now().In(q.displayLocation()))
	byDay := make(map[time.Time]calendarDayView, len(days))
	for _, day := range days {
		byDay[day.Date] = day
	}
	months := make([]calendarMonthView, 0, count)
	for i := 0; i < count; i++ {
		view := calendarMonthView{
			Date: month, Title: month.Format("January"), CompactTitle: month.Format("Jan"),
			URL: q.forDate(month).forLayout("month").path("/calendar"),
		}
		last := month.AddDate(0, 1, -1)
		for week := calendarWeek(month, q.WeekStart); !week.After(last); week = week.AddDate(0, 0, 7) {
			days := make([]calendarDayView, 0, 7)
			for i := 0; i < 7; i++ {
				day := week.AddDate(0, 0, i)
				outside := day.Month() != month.Month()
				cell, exists := byDay[day]
				if !exists || layout.ID == "year" && outside {
					cell = calendarDayViewFor(q, day, today)
				}
				cell.OutsideMonth = outside
				days = append(days, cell)
			}
			view.Weeks = append(view.Weeks, days)
		}
		months = append(months, view)
		month = month.AddDate(0, 1, 0)
	}
	return months
}

func calendarSelection(q calendarQuery, values url.Values) calendar.Event {
	loc := q.displayLocation()
	date, ok := parseCalendarDate(values.Get("start_date"))
	if !ok {
		date = q.Date
	}
	endDate, ok := parseCalendarDate(values.Get("end_date"))
	if !ok || endDate.Before(date) {
		endDate = date
	}
	if values.Get("all_day") == "1" {
		return calendar.Event{Start: date, End: endDate.AddDate(0, 0, 1), AllDay: true}
	}
	parse := func(day time.Time, wall string) (time.Time, bool) {
		if len(wall) != len("15:04") {
			return time.Time{}, false
		}
		text := day.Format(calendarDateLayout) + " " + wall
		layout := calendarDateLayout + " 15:04"
		value, err := time.ParseInLocation(layout, text, loc)
		return value, err == nil && value.Format(layout) == text
	}
	start, picked := parse(date, values.Get("start_time"))
	if !picked {
		start, ok = parse(date, "09:00")
		if !ok {
			start = calendarDateBoundary(date, loc).Add(9 * time.Hour)
		}
	}
	if strings.TrimSpace(values.Get("end_time")) == "24:00" && picked {
		endDate = endDate.AddDate(0, 0, 1)
		boundary := calendarDateBoundary(endDate, loc)
		if boundary.After(start) {
			return calendar.Event{Start: start, End: boundary, TimeZone: q.TimeZone}
		}
	}
	end, ok := parse(endDate, values.Get("end_time"))
	if !picked {
		end = start.Add(time.Hour)
	} else if !ok || !end.After(start) {
		end = start.Add(time.Duration(validCalendarDensity(q.Density)) * time.Minute)
	}
	return calendar.Event{Start: start, End: end, TimeZone: q.TimeZone}
}
