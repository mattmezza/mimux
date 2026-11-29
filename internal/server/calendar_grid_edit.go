// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
)

const calendarGridWallLayout = "2006-01-02T15:04"

func (s *Server) handleCalendarGridEdit(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	problem := func(err error) {
		status, message := calendarError(err, "Couldn’t update the event time. Check the calendar before retrying.")
		s.renderCalendarPage(w, r, q, nil, nil, false, status, message)
	}
	ev, err := s.calendarEventFor(r)
	if err != nil {
		problem(err)
		return
	}
	switch {
	case !ev.CanEdit || ev.Cancelled:
		err = calendar.ErrReadOnly
	case ev.Recurring && q.Occurrence == "":
		err = fmt.Errorf("%w: Open the event editor to change a recurring series", calendar.ErrInvalid)
	case staleCalendarForm(r, ev):
		err = calendar.ErrConflict
	}
	if err != nil {
		problem(err)
		return
	}
	zone, ok := calendarLocation(r.PostFormValue("zone"))
	if !ok {
		problem(fmt.Errorf("%w: The calendar time zone is unavailable", calendar.ErrInvalid))
		return
	}
	if ev.AllDay {
		zone = time.UTC
	}
	operation := r.PostFormValue("operation")
	start, end, err := calendarGridTimes(ev, zone, operation, r.PostFormValue("value"))
	if err != nil {
		problem(err)
		return
	}
	notify := ev.ProviderSchedules && len(ev.Attendees) > 0 && r.PostFormValue("notify") == "1"
	if start.Equal(ev.Start) && end.Equal(ev.End) {
		s.finishCalendarPost(w, r, q, "/calendar", "")
		return
	}
	ev.Start, ev.End = start, end
	if q.Occurrence != "" {
		ev.RecurrenceRule = ""
	}
	saved, err := s.calendar.SaveEvent(r.Context(), ev, notify)
	if err != nil {
		problem(err)
		return
	}
	notice := "time-updated"
	if notify {
		notice = calendarDeliveryNotice(saved)
	} else if len(ev.Attendees) > 0 {
		notice = "time-updated-quietly"
	}
	s.finishCalendarPost(w, r, q, "/calendar", notice)
}

func calendarGridTimes(ev calendar.Event, zone *time.Location, operation, value string) (time.Time, time.Time, error) {
	start, end := ev.Start, ev.End
	invalid := fmt.Errorf("%w: Choose a valid start and end time", calendar.ErrInvalid)
	if operation == "move" {
		minutes, err := strconv.Atoi(value)
		const maxMinutes = 90 * 24 * 60 // A month grid spans at most six weeks.
		if err != nil || minutes < -maxMinutes || minutes > maxMinutes || ev.AllDay && minutes%(24*60) != 0 {
			return start, end, invalid
		}
		local := start.In(zone)
		civil := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), local.Second(), local.Nanosecond(), time.UTC)
		civil = civil.Add(time.Duration(minutes) * time.Minute)
		if minutes != 0 {
			newStart, ok := calendarGridWallTime(civil.Format(calendarGridWallLayout), zone, start)
			if !ok {
				return start, end, invalid
			}
			start = newStart.Add(time.Duration(civil.Second())*time.Second + time.Duration(civil.Nanosecond()))
			end = start.Add(ev.End.Sub(ev.Start))
		}
	} else {
		var edge *time.Time
		switch operation {
		case "start":
			edge = &start
		case "end":
			edge = &end
		default:
			return start, end, invalid
		}
		target, ok := calendarGridWallTime(value, zone, *edge)
		if !ok || ev.AllDay && (target.Hour() != 0 || target.Minute() != 0) {
			return start, end, invalid
		}
		if edge.In(zone).Format(calendarGridWallLayout) != value {
			*edge = target
		}
	}
	if !end.After(start) || start.In(zone).Year() < 2 || end.In(zone).Year() > 9998 {
		return start, end, invalid
	}
	return start, end, nil
}

// If a wall time occurs twice, keep the previous offset when possible. A time
// skipped by a clock change is rejected so a drop never saves at another hour.
func calendarGridWallTime(value string, loc *time.Location, previous time.Time) (time.Time, bool) {
	civil, err := time.Parse(calendarGridWallLayout, value)
	if err != nil || civil.Year() < 2 || civil.Year() > 9998 || civil.Format(calendarGridWallLayout) != value {
		return time.Time{}, false
	}
	_, offset := previous.In(loc).Zone()
	if candidate := civil.Add(-time.Duration(offset) * time.Second).In(loc); candidate.Format(calendarGridWallLayout) == value {
		return candidate, true
	}
	local, err := time.ParseInLocation(calendarGridWallLayout, value, loc)
	return local, err == nil && local.Format(calendarGridWallLayout) == value
}
