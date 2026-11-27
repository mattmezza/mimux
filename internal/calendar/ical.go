// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
)

func parseCalendar(data []byte) (*ical.Calendar, error) {
	cal, err := ical.NewDecoder(bytes.NewReader(data)).Decode()
	if err != nil || cal == nil {
		return nil, fmt.Errorf("%w: invalid iCalendar data", ErrInvalid)
	}
	return cal, nil
}

func encodeCalendar(cal *ical.Calendar) (string, error) {
	var out bytes.Buffer
	if err := ical.NewEncoder(&out).Encode(cal); err != nil {
		return "", fmt.Errorf("encode iCalendar: %w", err)
	}
	return out.String(), nil
}

func newCalendar() *ical.Calendar {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//mimux//Calendar//EN")
	return cal
}

func field(props ical.Props, name string) string {
	value, _ := props.Text(name)
	return value
}

func propValue(props ical.Props, name string) string {
	if prop := props.Get(name); prop != nil {
		return prop.Value
	}
	return ""
}

func parseTime(prop *ical.Prop, fallback *time.Location) (time.Time, error) {
	if prop == nil {
		return time.Time{}, errors.New("missing date")
	}
	if len(prop.Value) == 8 {
		return time.Parse("20060102", prop.Value)
	}
	value, err := prop.DateTime(fallback)
	if err == nil {
		return value, nil
	}
	// Some providers use Windows names or supply a floating date. Guess a
	// location only for projection; keep the original property on disk.
	tzid := prop.Params.Get(ical.ParamTimezoneID)
	aliases := map[string]string{
		"Romance Standard Time":        "Europe/Paris",
		"W. Europe Standard Time":      "Europe/Berlin",
		"Central Europe Standard Time": "Europe/Budapest",
		"GMT Standard Time":            "Europe/London",
		"Eastern Standard Time":        "America/New_York",
		"Central Standard Time":        "America/Chicago",
		"Pacific Standard Time":        "America/Los_Angeles",
	}
	if alias := aliases[tzid]; alias != "" {
		if loc, err := time.LoadLocation(alias); err == nil {
			fallback = loc
		}
	}
	return time.ParseInLocation("20060102T150405", prop.Value, fallback)
}

func recurrenceKey(p *ical.Prop) string {
	if p == nil {
		return ""
	}
	t, err := parseTime(p, time.Local)
	if err != nil {
		return p.Value
	}
	if len(p.Value) == 8 {
		return t.Format("20060102")
	}
	return t.UTC().Format("20060102T150405Z")
}

func eventComponent(cal *ical.Calendar, uid, recurrenceID string) *ical.Component {
	for _, component := range cal.Children {
		if component.Name == ical.CompEvent && field(component.Props, ical.PropUID) == uid &&
			recurrenceKey(component.Props.Get(ical.PropRecurrenceID)) == recurrenceID {
			return component
		}
	}
	return nil
}

func eventView(component *ical.Component) Event {
	props := component.Props
	event := Event{
		UID: field(props, ical.PropUID), Title: field(props, ical.PropSummary),
		Description: field(props, ical.PropDescription), Location: field(props, ical.PropLocation),
		Organizer:      mailbox(propValue(props, ical.PropOrganizer)),
		Cancelled:      strings.EqualFold(propValue(props, ical.PropStatus), "CANCELLED"),
		RecurrenceID:   recurrenceKey(props.Get(ical.PropRecurrenceID)),
		RecurrenceRule: propValue(props, ical.PropRecurrenceRule),
	}
	event.Recurring = event.RecurrenceRule != "" || props.Get(ical.PropRecurrenceDates) != nil
	if start := props.Get(ical.PropDateTimeStart); start != nil {
		event.Start, _ = parseTime(start, time.Local)
		event.AllDay = len(start.Value) == 8
		event.TimeZone = start.Params.Get(ical.ParamTimezoneID)
		if event.TimeZone == "" {
			event.TimeZone = field(props, "X-MIMUX-TIMEZONE")
		}
	}
	event.End, _ = parseTime(props.Get(ical.PropDateTimeEnd), event.Start.Location())
	if event.End.IsZero() && !event.Start.IsZero() {
		event.End = event.Start
		if p := props.Get(ical.PropDuration); p != nil {
			if duration, err := p.Duration(); err == nil {
				event.End = event.Start.Add(duration)
			}
		} else if event.AllDay {
			event.End = event.Start.AddDate(0, 0, 1)
		}
	}
	for _, p := range props.Values(ical.PropAttendee) {
		if address := mailbox(p.Value); address != "" {
			event.Attendees = append(event.Attendees, address)
			status := strings.ToLower(p.Params.Get(ical.ParamParticipationStatus))
			if status == "" {
				status = "needs-action"
			}
			event.GuestResponses = append(event.GuestResponses, GuestResponse{
				Address: address, Name: p.Params.Get(ical.ParamCommonName), Response: status,
			})
		}
	}
	return event
}

func setText(props ical.Props, name, value string) {
	if value == "" {
		props.Del(name)
	} else {
		props.SetText(name, value)
	}
}

func updateContent(component *ical.Component, event Event) error {
	props := component.Props
	props.SetText(ical.PropUID, event.UID)
	setText(props, ical.PropSummary, event.Title)
	setText(props, ical.PropDescription, event.Description)
	setText(props, ical.PropLocation, event.Location)
	props.Del(ical.PropDuration)
	switch {
	case event.AllDay:
		props.SetDate(ical.PropDateTimeStart, event.Start)
		props.SetDate(ical.PropDateTimeEnd, event.End)
		props.Del("X-MIMUX-TIMEZONE")
	case event.TimeZone != "" && (event.Recurring || event.RecurrenceRule != ""):
		loc, err := time.LoadLocation(event.TimeZone)
		if err != nil {
			return fmt.Errorf("%w: unknown time zone", ErrInvalid)
		}
		props.SetDateTime(ical.PropDateTimeStart, event.Start.In(loc))
		props.SetDateTime(ical.PropDateTimeEnd, event.End.In(loc))
	default:
		props.SetDateTime(ical.PropDateTimeStart, event.Start.UTC())
		props.SetDateTime(ical.PropDateTimeEnd, event.End.UTC())
		setText(props, "X-MIMUX-TIMEZONE", event.TimeZone)
	}
	if event.RecurrenceRule != "" {
		if _, err := rrule.StrToROption(event.RecurrenceRule); err != nil {
			return fmt.Errorf("%w: invalid recurrence rule", ErrInvalid)
		}
		p := ical.NewProp(ical.PropRecurrenceRule)
		p.Value = event.RecurrenceRule
		props.Set(p)
	}
	if event.Organizer == "" {
		props.Del(ical.PropOrganizer)
	} else if mailbox(propValue(props, ical.PropOrganizer)) != mailbox(event.Organizer) {
		p := ical.NewProp(ical.PropOrganizer)
		p.Value = "mailto:" + event.Organizer
		props.Set(p)
	}
	prior := make(map[string]ical.Prop)
	for _, prop := range props.Values(ical.PropAttendee) {
		prior[mailbox(prop.Value)] = prop
	}
	props.Del(ical.PropAttendee)
	for _, addr := range event.Attendees {
		if p, ok := prior[addr]; ok {
			props.Add(&p)
		} else {
			p := ical.NewProp(ical.PropAttendee)
			p.Value = "mailto:" + addr
			p.Params.Set(ical.ParamParticipationStatus, "NEEDS-ACTION")
			p.Params.Set(ical.ParamRSVP, "TRUE")
			props.Add(p)
		}
	}
	return nil
}

func overlaps(event Event, from, to time.Time) bool {
	// All-day dates are calendar dates. Treat the request's civil bounds as
	// such even when the displayed time zone differs from UTC.
	if event.AllDay {
		from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
		startOfEnd := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, to.Location())
		partial := !startOfEnd.Equal(to)
		to = time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, time.UTC)
		if partial {
			to = to.AddDate(0, 0, 1)
		}
	}
	return !event.Start.IsZero() && event.Start.Before(to) &&
		(event.End.After(from) || (event.Start.Equal(event.End) && !event.Start.Before(from)))
}

func occurrences(component *ical.Component, event Event, from, to time.Time, exceptions map[string]bool) []Event {
	if !event.Recurring || event.RecurrenceID != "" {
		if overlaps(event, from, to) {
			return []Event{event}
		}
		return nil
	}
	set := &rrule.Set{}
	set.DTStart(event.Start)
	if event.RecurrenceRule != "" {
		o, err := rrule.StrToROptionInLocation(event.RecurrenceRule, event.Start.Location())
		if err == nil {
			o.Dtstart = event.Start
			// Limit high-frequency recurrence rules before iterating.
			if o.Freq <= rrule.DAILY {
				rule, err := rrule.NewRRule(*o)
				if err == nil {
					set.RRule(rule)
				}
			}
		}
	}
	set.RDate(event.Start)
	for _, name := range []string{ical.PropExceptionDates, ical.PropRecurrenceDates} {
		for _, original := range component.Props.Values(name) {
			for _, value := range strings.Split(original.Value, ",") {
				prop := original
				prop.Value = strings.SplitN(value, "/", 2)[0]
				if at, err := parseTime(&prop, event.Start.Location()); err == nil {
					if name == ical.PropExceptionDates {
						set.ExDate(at)
					} else {
						set.RDate(at)
					}
				}
			}
		}
	}
	var result []Event
	next := set.Iterator()
	duration := event.End.Sub(event.Start)
	for n := 0; n < 100000; n++ {
		start, ok := next()
		if !ok || start.After(to.Add(24*time.Hour)) {
			break
		}
		key := start.UTC().Format("20060102T150405Z")
		if event.AllDay {
			key = start.Format("20060102")
		}
		if exceptions[key] {
			continue
		}
		occurrence := event
		occurrence.Start, occurrence.End = start, start.Add(duration)
		if overlaps(occurrence, from, to) {
			result = append(result, occurrence)
			if len(result) == 512 {
				break
			}
		}
	}
	return result
}
