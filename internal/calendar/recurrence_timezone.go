// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"fmt"
	"time"

	"github.com/emersion/go-ical"
)

// A TZID keeps a recurring event at its local wall time. Include observances
// for recipients that cannot resolve an IANA identifier themselves.
func ensureRecurrenceTimezone(cal *ical.Calendar, event *ical.Component) {
	start := event.Props.Get(ical.PropDateTimeStart)
	if start == nil {
		return
	}
	tzid := start.Params.Get(ical.ParamTimezoneID)
	if tzid == "" {
		return
	}
	for _, c := range cal.Children {
		if c.Name == ical.CompTimezone && field(c.Props, ical.PropTimezoneID) == tzid {
			return
		}
	}
	loc, err := time.LoadLocation(tzid)
	if err != nil {
		return
	}
	at, err := parseTime(start, loc)
	if err != nil {
		return
	}
	zone := ical.NewComponent(ical.CompTimezone)
	zone.Props.SetText(ical.PropTimezoneID, tzid)
	from := time.Date(at.Year()-1, 1, 1, 0, 0, 0, 0, loc)
	until := from.AddDate(101, 0, 0)
	type transition struct {
		name, kind string
		from, to   int
	}
	observances := make(map[transition]*ical.Component)
	appendTransition := func(key transition, wall string) {
		c := observances[key]
		if c == nil {
			c = ical.NewComponent(key.kind)
			c.Props.Set(&ical.Prop{Name: ical.PropDateTimeStart, Value: wall})
			c.Props.Set(&ical.Prop{Name: ical.PropTimezoneOffsetFrom, Value: utcOffset(key.from)})
			c.Props.Set(&ical.Prop{Name: ical.PropTimezoneOffsetTo, Value: utcOffset(key.to)})
			c.Props.SetText(ical.PropTimezoneName, key.name)
			observances[key] = c
			zone.Children = append(zone.Children, c)
		} else {
			c.Props.Add(&ical.Prop{Name: ical.PropRecurrenceDates, Value: wall})
		}
	}
	kind := func(t time.Time) string {
		if t.IsDST() {
			return "DAYLIGHT"
		}
		return "STANDARD"
	}
	name, offset := from.Zone()
	appendTransition(transition{name, kind(from), offset, offset}, from.Format("20060102T150405"))
	cursor := from
	for cursor.Before(until) {
		_, next := cursor.ZoneBounds()
		if next.IsZero() || !next.Before(until) {
			break
		}
		if !next.After(cursor) {
			// ZoneBounds can end at the UTC year boundary of a leap year
			// without a transition in a POSIX extension.
			cursor = cursor.Add(24 * time.Hour)
			continue
		}
		next = next.In(loc)
		name, nextOffset := next.Zone()
		if nextOffset != offset {
			wall := next.UTC().Add(time.Duration(offset) * time.Second).Format("20060102T150405")
			appendTransition(transition{name, kind(next), offset, nextOffset}, wall)
			offset = nextOffset
		}
		cursor = next
	}
	cal.Children = append(cal.Children, zone)
}

func utcOffset(offset int) string {
	sign := '+'
	if offset < 0 {
		sign = '-'
		offset = -offset
	}
	if offset%60 != 0 {
		return fmt.Sprintf("%c%02d%02d%02d", sign, offset/3600, offset/60%60, offset%60)
	}
	return fmt.Sprintf("%c%02d%02d", sign, offset/3600, offset/60%60)
}
