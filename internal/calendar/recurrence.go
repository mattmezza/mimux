// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
)

const (
	recurrenceDate = "20060102"
	recurrenceUTC  = "20060102T150405Z"
)

func occurrenceKey(at time.Time, allDay bool) string {
	if allDay {
		return at.Format(recurrenceDate)
	}
	return at.UTC().Format(recurrenceUTC)
}

func occurrenceTime(key string, event Event) (time.Time, error) {
	layout := recurrenceUTC
	if event.AllDay {
		layout = recurrenceDate
	}
	at, err := time.Parse(layout, key)
	if err == nil && at.Year() >= 1 {
		return at, nil
	}
	// Older calendar links used Unix seconds for generated occurrences.
	n, err := strconv.ParseInt(key, 10, 64)
	if err == nil && len(key) != len(recurrenceDate) {
		at = time.Unix(n, 0).UTC()
		if at.Year() >= 1 && at.Year() <= 9999 && (!event.AllDay || at.Equal(at.Truncate(24*time.Hour))) {
			return at, nil
		}
	}
	return time.Time{}, fmt.Errorf("%w: invalid occurrence date", ErrInvalid)
}

func recurrenceSet(c *ical.Component, event Event) (*rrule.Set, map[string]time.Time) {
	set := &rrule.Set{}
	set.DTStart(event.Start)
	if event.RecurrenceRule != "" {
		o, err := rrule.StrToROptionInLocation(event.RecurrenceRule, event.Start.Location())
		if err == nil && o.Freq <= rrule.DAILY {
			o.Dtstart = event.Start
			if rule, err := rrule.NewRRule(*o); err == nil {
				set.RRule(rule)
			}
		}
	}
	set.RDate(event.Start)
	periods := make(map[string]time.Time)
	for _, name := range []string{ical.PropExceptionDates, ical.PropRecurrenceDates} {
		for _, original := range c.Props.Values(name) {
			for _, value := range strings.Split(original.Value, ",") {
				prop := original
				prop.Value, value, _ = strings.Cut(value, "/")
				if original.ValueType() == ical.ValuePeriod {
					prop.SetValueType(ical.ValueDateTime)
				}
				at, err := parseTime(&prop, event.Start.Location())
				if err != nil {
					continue
				}
				if name == ical.PropExceptionDates {
					set.ExDate(at)
					continue
				}
				set.RDate(at)
				if value != "" {
					if end := periodEnd(value, prop, at); end.After(at) {
						periods[occurrenceKey(at, event.AllDay)] = end
					}
				}
			}
		}
	}
	return set, periods
}

func periodEnd(value string, prop ical.Prop, at time.Time) time.Time {
	prop.Value = value
	if strings.HasPrefix(value, "P") || strings.HasPrefix(value, "+P") {
		prop.SetValueType(ical.ValueDuration)
		d, _ := prop.Duration()
		return at.Add(d)
	}
	end, _ := parseTime(&prop, at.Location())
	return end
}

func occurrenceView(series Event, at time.Time, periods map[string]time.Time) Event {
	occurrence := series
	occurrence.Start, occurrence.End = at, at.Add(series.End.Sub(series.Start))
	occurrence.Occurrence = occurrenceKey(at, series.AllDay)
	if end, ok := periods[occurrence.Occurrence]; ok {
		occurrence.End = end
	}
	return occurrence
}

func generatedOccurrence(c *ical.Component, event Event, at time.Time) (Event, error) {
	if !event.Recurring || event.Cancelled || event.Start.IsZero() {
		return Event{}, ErrNotFound
	}
	set, periods := recurrenceSet(c, event)
	next := set.Iterator()
	for range 100000 {
		start, ok := next()
		if !ok || start.After(at) {
			break
		}
		if start.Equal(at) {
			return occurrenceView(event, start, periods), nil
		}
	}
	return Event{}, ErrNotFound
}

func instanceComponent(master *ical.Component, occurrence Event) *ical.Component {
	c := ical.NewComponent(ical.CompEvent)
	c.Props = cloneProps(master.Props)
	c.Children = master.Children
	clearRecurrence(c)
	if occurrence.AllDay {
		c.Props.SetDate(ical.PropRecurrenceID, occurrence.Start)
		c.Props.SetDate(ical.PropDateTimeStart, occurrence.Start)
		c.Props.SetDate(ical.PropDateTimeEnd, occurrence.End)
	} else {
		c.Props.SetDateTime(ical.PropRecurrenceID, occurrence.Start)
		c.Props.SetDateTime(ical.PropDateTimeStart, occurrence.Start)
		c.Props.SetDateTime(ical.PropDateTimeEnd, occurrence.End)
	}
	c.Props.Del(ical.PropDuration)
	return c
}

func clearRecurrence(c *ical.Component) {
	for _, name := range []string{ical.PropRecurrenceRule, ical.PropRecurrenceDates, ical.PropExceptionDates} {
		c.Props.Del(name)
	}
}

func recurrenceDatesChanged(previous, current *ical.Component) bool {
	for _, name := range []string{ical.PropExceptionDates, ical.PropRecurrenceDates} {
		if !reflect.DeepEqual(previous.Props.Values(name), current.Props.Values(name)) {
			return true
		}
	}
	return false
}

// Explicit dates belong to the schedule they were created with. Keep them
// relative to the start when rescheduling a custom series, and remove them
// when the user replaces that pattern with a different repeat rule.
func updateRecurrenceDates(master *ical.Component, previous, event Event) bool {
	if previous.RecurrenceRule != event.RecurrenceRule {
		changed := master.Props.Get(ical.PropRecurrenceDates) != nil
		master.Props.Del(ical.PropRecurrenceDates)
		return changed
	}
	if previous.Start.Equal(event.Start) && previous.AllDay == event.AllDay && previous.TimeZone == event.TimeZone {
		return false
	}
	start := event.Start.UTC()
	if !event.AllDay && event.TimeZone != "" {
		loc, _ := time.LoadLocation(event.TimeZone) // validated by normalizeEvent
		start = event.Start.In(loc)
	}
	look := func(t time.Time) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
	}
	civilDelta := look(start).Unix() - look(previous.Start).Unix()
	shift := func(at time.Time) string {
		wall := time.Unix(look(at.In(previous.Start.Location())).Unix()+civilDelta, 0).UTC()
		if event.AllDay {
			return wall.Format(recurrenceDate)
		}
		local := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), wall.Second(), 0, start.Location())
		return local.UTC().Format(recurrenceUTC)
	}

	changed := false
	for _, name := range []string{ical.PropRecurrenceDates, ical.PropExceptionDates} {
		props := master.Props.Values(name)
		master.Props.Del(name)
		for _, original := range props {
			changed = true
			for _, value := range strings.Split(original.Value, ",") {
				prop := original
				var end string
				prop.Value, end, _ = strings.Cut(value, "/")
				if original.ValueType() == ical.ValuePeriod {
					prop.Params = ical.Params{}
					if zone := original.Params.Get(ical.ParamTimezoneID); zone != "" {
						prop.Params.Set(ical.ParamTimezoneID, zone)
					}
				}
				at, err := parseTime(&prop, previous.Start.Location())
				if err != nil {
					continue
				}
				updated := ical.NewProp(name)
				updated.Value = shift(at)
				if event.AllDay {
					updated.SetValueType(ical.ValueDate)
				} else if end != "" {
					if until := periodEnd(end, prop, at); until.After(at) {
						updated.SetValueType(ical.ValuePeriod)
						updated.Value += "/" + shift(until)
					}
				}
				master.Props.Add(updated)
			}
		}
	}
	return changed
}

func removeObsoleteInstances(cal *ical.Calendar, master *ical.Component, previous Event, datesChanged bool) {
	series := eventView(master)
	if !datesChanged && series.Recurring && series.AllDay == previous.AllDay && series.RecurrenceRule == previous.RecurrenceRule &&
		series.Start.Equal(previous.Start) && series.TimeZone == previous.TimeZone {
		return
	}
	valid := make(map[string]bool)
	if series.Recurring {
		var last time.Time
		for _, c := range cal.Children {
			if c.Name == ical.CompEvent && field(c.Props, ical.PropUID) == series.UID {
				key := recurrenceKey(c.Props.Get(ical.PropRecurrenceID))
				if at, err := occurrenceTime(key, series); err == nil && at.After(last) {
					last = at
				}
			}
		}
		if !last.IsZero() {
			set, _ := recurrenceSet(master, series)
			next := set.Iterator()
			for range 100000 {
				at, ok := next()
				if !ok || at.After(last) {
					break
				}
				valid[occurrenceKey(at, series.AllDay)] = true
			}
		}
	}
	children := cal.Children[:0]
	for _, c := range cal.Children {
		if c.Name == ical.CompEvent && field(c.Props, ical.PropUID) == series.UID {
			if key := recurrenceKey(c.Props.Get(ical.PropRecurrenceID)); key != "" && !valid[key] {
				continue
			}
		}
		children = append(children, c)
	}
	cal.Children = children
}

func normalizeRecurrence(event *Event) error {
	if event.RecurrenceRule == "" {
		return nil
	}
	rule := event.RecurrenceRule
	if len(rule) > 2048 || strings.ContainsAny(rule, "\r\n") {
		return fmt.Errorf("%w: invalid recurrence rule", ErrInvalid)
	}
	parts := make(map[string]string)
	for _, part := range strings.Split(rule, ";") {
		key, value, ok := strings.Cut(part, "=")
		if !ok || value == "" || parts[key] != "" {
			return fmt.Errorf("%w: invalid recurrence rule", ErrInvalid)
		}
		parts[key] = value
	}
	switch parts["FREQ"] {
	case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
	default:
		return fmt.Errorf("%w: choose a daily, weekly, monthly or yearly recurrence", ErrInvalid)
	}
	if interval, err := strconv.Atoi(parts["INTERVAL"]); parts["INTERVAL"] != "" && (err != nil || interval < 1 || interval > 999) {
		return fmt.Errorf("%w: the recurrence interval must be between 1 and 999", ErrInvalid)
	}
	if count, err := strconv.Atoi(parts["COUNT"]); parts["COUNT"] != "" && (err != nil || count < 1 || count > 10000 || parts["UNTIL"] != "") {
		return fmt.Errorf("%w: choose one end condition and a count between 1 and 10,000", ErrInvalid)
	}
	if until := parts["UNTIL"]; until != "" {
		layout := recurrenceUTC
		if event.AllDay {
			layout = recurrenceDate
		}
		end, err := time.Parse(layout, until)
		if err != nil || end.Before(event.Start.Truncate(time.Second)) {
			return fmt.Errorf("%w: the recurrence end must be on or after the first occurrence", ErrInvalid)
		}
	}
	start := event.Start.UTC().Truncate(time.Second)
	if !event.AllDay && event.TimeZone != "" {
		loc, _ := time.LoadLocation(event.TimeZone) // normalizeEvent already validated this.
		start = start.In(loc)
	}
	option, err := rrule.StrToROptionInLocation(rule, start.Location())
	if err != nil {
		return fmt.Errorf("%w: invalid recurrence rule", ErrInvalid)
	}
	option.Dtstart = start
	recurrence, err := rrule.NewRRule(*option)
	if err != nil {
		return fmt.Errorf("%w: invalid recurrence rule", ErrInvalid)
	}
	first, ok := recurrence.Iterator()()
	if !ok {
		return fmt.Errorf("%w: the recurrence has no dates before its end", ErrInvalid)
	}
	if !first.Equal(start) {
		duration := event.End.Sub(event.Start)
		event.Start, event.End = first, first.Add(duration)
	}
	return nil
}

func (s *Service) relatedEntry(ctx context.Context, r entry, occurrence string) (entry, error) {
	return scanEntry(s.store.DB.QueryRowContext(ctx, entrySelect+
		" WHERE o.calendar_id=? AND o.href=? AND e.uid=? AND e.recurrence_id=?", r.calendarID, r.href, r.uid, occurrence))
}

// occurrenceData resolves an original start, even when an override moved to
// a different time. The calendar and component are safe to modify locally.
// generated reports whether the component has no database entry yet.
func (s *Service) occurrenceData(ctx context.Context, r entry, key string) (record entry, cal *ical.Calendar, c *ical.Component, generated bool, err error) {
	cal, c, err = r.calendarData()
	if err != nil || key == "" {
		return r, cal, c, false, err
	}
	master := eventComponent(cal, r.uid, "")
	base := c
	if master != nil {
		base = master
		if eventView(master).Cancelled {
			return r, nil, nil, false, ErrNotFound
		}
	}
	event := eventView(base)
	at, err := occurrenceTime(key, event)
	if err != nil {
		return r, nil, nil, false, err
	}
	key = occurrenceKey(at, event.AllDay)
	if override := eventComponent(cal, r.uid, key); override != nil {
		if key != r.recurrence {
			r, err = s.relatedEntry(ctx, r, key)
		}
		return r, cal, override, false, err
	}
	occurrence, err := generatedOccurrence(eventComponent(cal, r.uid, ""), event, at)
	if err != nil {
		return r, nil, nil, false, err
	}
	if r.recurrence != "" {
		r, err = s.relatedEntry(ctx, r, "")
		if err != nil {
			return r, nil, nil, false, err
		}
	}
	return r, cal, instanceComponent(base, occurrence), true, nil
}
