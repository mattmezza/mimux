// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
)

type calendarRepeatForm struct {
	Frequency, Interval, MonthMode, MonthDate, Ordinal, MonthWeekday, EndMode, Until, Count string
	Weekdays                                                                                []string
	CustomAvailable                                                                         bool
}

const calendarRepeatMaxInterval = 999
const calendarRepeatMaxCount = 10000

var calendarWeekdayChoices = []struct{ ID, Label, Short string }{
	{"MO", "Monday", "Mon"}, {"TU", "Tuesday", "Tue"}, {"WE", "Wednesday", "Wed"},
	{"TH", "Thursday", "Thu"}, {"FR", "Friday", "Fri"}, {"SA", "Saturday", "Sat"}, {"SU", "Sunday", "Sun"},
}

func calendarWeekdayCode(day time.Weekday) string {
	return calendarWeekdayChoices[(int(day)+6)%7].ID
}

func (f calendarRepeatForm) WeekdayChoices() []struct{ ID, Label, Short string } {
	return calendarWeekdayChoices
}

func (f calendarRepeatForm) IncludesWeekday(day string) bool {
	return slices.Contains(f.Weekdays, day)
}

func calendarRepeatFor(ev calendar.Event, loc *time.Location) calendarRepeatForm {
	form := calendarRepeatForm{Frequency: "none", Interval: "1", MonthMode: "date", EndMode: "never", Count: "10"}
	if !ev.Start.IsZero() {
		start := ev.Start.In(loc)
		if ev.AllDay {
			start = ev.Start.UTC()
		}
		form.MonthDate = strconv.Itoa(start.Day())
		form.Ordinal = strconv.Itoa((start.Day() + 6) / 7)
		form.MonthWeekday = calendarWeekdayCode(start.Weekday())
	}
	if ev.RecurrenceRule == "" && !ev.Recurring {
		return form
	}
	if parsed, ok := parseCalendarRepeat(ev.RecurrenceRule, loc, form); ok && !ev.CustomRecurrence {
		return parsed
	}
	form.Frequency, form.CustomAvailable = "custom", true
	return form
}

func parseCalendarRepeat(rule string, loc *time.Location, form calendarRepeatForm) (calendarRepeatForm, bool) {
	parts := make(map[string]string)
	for _, item := range strings.Split(strings.ToUpper(rule), ";") {
		key, value, ok := strings.Cut(item, "=")
		if !ok || value == "" || parts[key] != "" {
			return form, false
		}
		switch key {
		case "FREQ", "INTERVAL", "BYDAY", "BYMONTHDAY", "COUNT", "UNTIL":
			parts[key] = value
		default:
			return form, false
		}
	}
	form.Frequency = strings.ToLower(parts["FREQ"])
	switch form.Frequency {
	case "daily", "weekly", "monthly", "yearly":
	default:
		return form, false
	}
	if interval := parts["INTERVAL"]; interval != "" {
		if !calendarRepeatNumber(interval, calendarRepeatMaxInterval) {
			return form, false
		}
		form.Interval = interval
	}
	byDay, byDate := parts["BYDAY"], parts["BYMONTHDAY"]
	switch {
	case form.Frequency == "weekly" && byDay != "" && byDate == "":
		days := strings.Split(byDay, ",")
		for _, day := range calendarWeekdayChoices {
			if slices.Contains(days, day.ID) {
				form.Weekdays = append(form.Weekdays, day.ID)
			}
		}
		if len(days) != len(form.Weekdays) {
			return form, false
		}
	case form.Frequency == "monthly" && byDate != "" && byDay == "":
		date, err := strconv.Atoi(byDate)
		if err != nil || date < 1 || date > 31 {
			return form, false
		}
		form.MonthDate = byDate
	case form.Frequency == "monthly" && byDay != "" && byDate == "":
		if len(byDay) < 3 {
			return form, false
		}
		form.Ordinal, form.MonthWeekday = byDay[:len(byDay)-2], byDay[len(byDay)-2:]
		if !calendarRepeatOrdinal(form.Ordinal) || !calendarRepeatWeekday(form.MonthWeekday) {
			return form, false
		}
		form.MonthMode = "weekday"
	case byDay != "" || byDate != "":
		return form, false
	}
	if count := parts["COUNT"]; count != "" {
		if parts["UNTIL"] != "" || !calendarRepeatNumber(count, calendarRepeatMaxCount) {
			return form, false
		}
		form.EndMode, form.Count = "count", count
	}
	if until := parts["UNTIL"]; until != "" {
		date, err := time.Parse("20060102", until)
		if err != nil {
			date, err = time.Parse("20060102T150405Z", until)
			if err != nil {
				return form, false
			}
			date = date.In(loc)
		}
		form.EndMode, form.Until = "date", date.Format(time.DateOnly)
	}
	return form, true
}

func readCalendarRepeat(r *http.Request, form calendarRepeatForm) calendarRepeatForm {
	if frequency := r.PostFormValue("repeat_frequency"); frequency != "" {
		form.Frequency = frequency
		if frequency == "weekly" {
			form.Weekdays = r.PostForm["repeat_weekday"]
		}
		for name, target := range map[string]*string{
			"repeat_interval": &form.Interval, "repeat_month_mode": &form.MonthMode,
			"repeat_month_date": &form.MonthDate, "repeat_ordinal": &form.Ordinal,
			"repeat_month_weekday": &form.MonthWeekday, "repeat_end": &form.EndMode,
			"repeat_until": &form.Until, "repeat_count": &form.Count,
		} {
			if r.PostForm.Has(name) {
				*target = r.PostForm.Get(name)
			}
		}
	}
	return form
}

// The default weekly or monthly pattern follows the start date when the
// editor still contains the original start's weekday or day of the month.
func calendarRepeatAtNewStart(form, original calendarRepeatForm, event calendar.Event, start time.Time, loc *time.Location) calendarRepeatForm {
	if !event.Recurring || event.Start.IsZero() || form.Frequency != original.Frequency {
		return form
	}
	oldStart := event.Start
	if !event.AllDay {
		oldStart = oldStart.In(loc)
	}
	switch form.Frequency {
	case "weekly":
		if len(form.Weekdays) == 1 && slices.Equal(form.Weekdays, original.Weekdays) &&
			form.Weekdays[0] == calendarWeekdayCode(oldStart.Weekday()) {
			form.Weekdays = []string{calendarWeekdayCode(start.Weekday())}
		}
	case "monthly":
		if form.MonthMode == "date" && form.MonthDate == original.MonthDate && form.MonthDate == strconv.Itoa(oldStart.Day()) {
			form.MonthDate = strconv.Itoa(start.Day())
		}
	}
	return form
}

func calendarRepeatRule(form, original calendarRepeatForm, raw string, start time.Time, loc *time.Location, allDay bool) (string, error) {
	if form.Frequency == "" || form.Frequency == "none" {
		return "", nil
	}
	if form.Frequency == "custom" {
		if original.CustomAvailable {
			return raw, nil
		}
		return "", errors.New("choose a repeat frequency")
	}
	switch form.Frequency {
	case "daily", "weekly", "monthly", "yearly":
	default:
		return "", errors.New("choose a repeat frequency")
	}
	if !calendarRepeatNumber(form.Interval, calendarRepeatMaxInterval) {
		return "", errors.New("enter a repeat interval between 1 and 999")
	}
	parts := []string{"FREQ=" + strings.ToUpper(form.Frequency)}
	if form.Interval != "1" {
		parts = append(parts, "INTERVAL="+form.Interval)
	}
	same := form.Frequency == original.Frequency && form.Interval == original.Interval && form.EndMode == original.EndMode
	switch form.Frequency {
	case "weekly":
		var days []string
		for _, day := range calendarWeekdayChoices {
			if form.IncludesWeekday(day.ID) {
				days = append(days, day.ID)
			}
		}
		if len(days) != len(form.Weekdays) {
			return "", errors.New("choose valid repeat weekdays")
		}
		if len(days) > 0 {
			parts = append(parts, "BYDAY="+strings.Join(days, ","))
		}
		same = same && slices.Equal(days, original.Weekdays)
	case "monthly":
		same = same && form.MonthMode == original.MonthMode
		switch form.MonthMode {
		case "date":
			day, err := strconv.Atoi(form.MonthDate)
			if err != nil || day < 1 || day > 31 {
				return "", errors.New("choose a day of the month from 1 to 31")
			}
			parts = append(parts, "BYMONTHDAY="+form.MonthDate)
			same = same && form.MonthDate == original.MonthDate
		case "weekday":
			if !calendarRepeatOrdinal(form.Ordinal) || !calendarRepeatWeekday(form.MonthWeekday) {
				return "", errors.New("choose a valid week of the month and weekday")
			}
			parts = append(parts, "BYDAY="+form.Ordinal+form.MonthWeekday)
			same = same && form.Ordinal == original.Ordinal && form.MonthWeekday == original.MonthWeekday
		default:
			return "", errors.New("choose how the event repeats each month")
		}
	}
	switch form.EndMode {
	case "never":
	case "date":
		date, ok := parseCalendarDate(form.Until)
		if !ok || date.Before(calendarCivil(start.In(loc))) {
			return "", errors.New("choose a repeat end date on or after the event starts")
		}
		if allDay {
			parts = append(parts, "UNTIL="+date.Format("20060102"))
		} else {
			until := calendarDateBoundary(date.AddDate(0, 0, 1), loc).Add(-time.Second)
			parts = append(parts, "UNTIL="+until.UTC().Format("20060102T150405Z"))
		}
		same = same && form.Until == original.Until
	case "count":
		if !calendarRepeatNumber(form.Count, calendarRepeatMaxCount) {
			return "", errors.New("enter a number of occurrences between 1 and 10,000")
		}
		parts = append(parts, "COUNT="+form.Count)
		same = same && form.Count == original.Count
	default:
		return "", errors.New("choose when the event stops repeating")
	}
	if same && raw != "" {
		return raw, nil
	}
	return strings.Join(parts, ";"), nil
}

func calendarRepeatNumber(raw string, max int) bool {
	value, err := strconv.Atoi(raw)
	return err == nil && value > 0 && value <= max && strconv.Itoa(value) == raw
}

func calendarRepeatOrdinal(raw string) bool {
	return slices.Contains([]string{"1", "2", "3", "4", "5", "-1"}, raw)
}

func calendarRepeatWeekday(raw string) bool {
	return slices.ContainsFunc(calendarWeekdayChoices, func(day struct{ ID, Label, Short string }) bool { return day.ID == raw })
}
