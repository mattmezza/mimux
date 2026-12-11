// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
)

type calendarDetailTarget struct {
	EditURL, RemoveURL string
	ReplyRevision      int64
}

type calendarDeclineAction struct {
	URL, Scope string
	Revision   int64
	Hidden     bool
}

func (s *Server) calendarDeclineAction(r *http.Request, q calendarQuery, event calendar.Event, scope string) calendarDeclineAction {
	if !event.CanHideDecline() {
		return calendarDeclineAction{}
	}
	hidden, err := s.store.CalendarDeclineHidden(r.Context(), event.InvitationVersion())
	if err != nil {
		return calendarDeclineAction{}
	}
	return calendarDeclineAction{
		URL: q.eventURL(event.ID, "/visibility", event.Occurrence), Scope: scope, Revision: event.Revision, Hidden: hidden,
	}
}

func calendarFirstOccurrence(event calendar.Event) string {
	if event.AllDay {
		return event.Start.Format("20060102")
	}
	return event.Start.UTC().Format("20060102T150405Z")
}

func calendarRecurrenceSummary(event calendar.Event, loc *time.Location) string {
	if !event.Recurring {
		return ""
	}
	form := calendarRepeatFor(event, loc)
	switch form.Frequency {
	case "daily", "weekly", "monthly", "yearly":
		frequency := strings.ToUpper(form.Frequency[:1]) + form.Frequency[1:]
		switch {
		case form.Frequency == "weekly" && form.Interval == "2":
			frequency = "Every two weeks"
		case form.Interval != "1":
			unit := map[string]string{"daily": "days", "weekly": "weeks", "monthly": "months", "yearly": "years"}[form.Frequency]
			frequency = "Every " + form.Interval + " " + unit
		}
		if form.EndMode == "count" {
			frequency += " · " + form.Count + " events"
		}
		return frequency
	}
	count := event.RecurrenceDateCount
	if count == 0 && !event.CustomRecurrence {
		for _, part := range strings.Split(event.RecurrenceRule, ";") {
			if key, value, ok := strings.Cut(part, "="); ok && strings.EqualFold(key, "COUNT") {
				count, _ = strconv.Atoi(value)
				break
			}
		}
	}
	if count > 0 {
		return "Custom · " + strconv.Itoa(count) + " events"
	}
	return "Custom"
}

func calendarScopeTarget(q calendarQuery, id int64, occurrence string, event calendar.Event) calendarDetailTarget {
	var target calendarDetailTarget
	if event.CanEdit {
		target.EditURL = q.eventURL(id, "/edit", occurrence)
	}
	if event.CanEdit && event.CanDelete {
		target.RemoveURL = q.eventURL(id, "/remove", occurrence)
	}
	if event.CanRespond {
		target.ReplyRevision = event.Revision
	}
	return target
}

func (s *Server) prepareCalendarDetail(r *http.Request, q calendarQuery, detail *calendarDetail) {
	event, series := detail.Event, detail.Event
	occurrence := event.Occurrence
	if event.SeriesID > 0 {
		switch {
		case occurrence != "":
			if master, err := s.calendar.Event(r.Context(), event.SeriesID); err == nil {
				series = master
			}
		default:
			occurrence = q.OccurrenceFrom
			if occurrence == "" {
				occurrence = calendarFirstOccurrence(event)
			}
			if item, err := s.calendar.EventOccurrence(r.Context(), event.SeriesID, occurrence); err == nil {
				event = item
			} else {
				occurrence = ""
			}
		}
		if occurrence != "" {
			instance, master := q, q
			instance.OccurrenceFrom, master.OccurrenceFrom = "", occurrence
			detail.ScopeOccurrence = calendarScopeTarget(instance, detail.SeriesID, occurrence, event)
			if series.Occurrence == "" {
				detail.ScopeSeries = calendarScopeTarget(master, detail.SeriesID, "", series)
			}
		}
	}
	detail.RecurrenceSummary = calendarRecurrenceSummary(series, q.displayLocation())
	if !detail.Actions && detail.CanHideDecline() {
		if series.SeriesID > 0 && series.Occurrence == "" {
			detail.SeriesDecline = s.calendarDeclineAction(r, q, series, "entire series")
		}
		if !detail.SeriesDecline.Hidden {
			switch {
			case event.Occurrence != "":
				detail.EventDecline = s.calendarDeclineAction(r, q, event, "this occurrence")
			case detail.SeriesDecline.URL == "":
				detail.EventDecline = s.calendarDeclineAction(r, q, event, "event")
			}
		}
	}
	if detail.StatusKey != "needs-action" {
		return
	}
	// A generated instance refers to the same invitation version as its master.
	invitation := detail.Event
	if invitation.ID == series.ID {
		invitation = series
	}
	version := invitation.InvitationVersion()
	if invitation.ID == 0 || version.Account == "" || version.Organizer == "" || version.Attendee == "" {
		return
	}
	if ignored, err := s.store.CalendarInvitationIgnored(r.Context(), version); err == nil && ignored {
		detail.Status, detail.StatusKey = "Ignored", "ignored"
	} else {
		detail.IgnoreURL = q.eventURL(invitation.ID, "/ignore", "")
		detail.IgnoreRevision = invitation.Revision
	}
}

func (s *Server) calendarRSVPTarget(r *http.Request, q calendarQuery, current calendar.Event, scope string) (int64, string, int64, error) {
	if scope == "" {
		return current.ID, q.Occurrence, current.Revision, nil
	}
	if current.SeriesID == 0 {
		return 0, "", 0, calendar.ErrInvalid
	}
	var occurrence string
	switch scope {
	case "occurrence":
		occurrence = current.Occurrence
		if occurrence == "" {
			occurrence = q.OccurrenceFrom
		}
		if occurrence == "" {
			occurrence = calendarFirstOccurrence(current)
		}
	case "series":
	default:
		return 0, "", 0, calendar.ErrInvalid
	}
	revision, err := strconv.ParseInt(r.PostFormValue(scope+"_revision"), 10, 64)
	if err != nil || revision <= 0 {
		return 0, "", 0, calendar.ErrInvalid
	}
	return current.SeriesID, occurrence, revision, nil
}

func (s *Server) calendarInvitationMessage(r *http.Request, event calendar.Event) int64 {
	version := event.InvitationVersion()
	if version.Account == "" || version.Attendee == "" || version.Organizer == "" {
		return 0
	}
	var id int64
	_ = s.store.DB.QueryRowContext(r.Context(), `SELECT message_id FROM calendar_mail
		WHERE account=? AND uid=? AND organizer=? AND attendee=? AND method='REQUEST'
		  AND recurrence_id IN (?, '')
		ORDER BY (recurrence_id=?) DESC, sequence DESC, stamp DESC, message_id DESC LIMIT 1`,
		version.Account, version.UID, version.Organizer, version.Attendee, version.RecurrenceID, version.RecurrenceID).Scan(&id)
	return id
}

func (s *Server) handleCalendarEventIgnore(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	event, err := s.calendarEventFor(r)
	if err == nil {
		revision, _ := strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
		err = s.calendar.SetEventInvitationIgnored(r.Context(), event.ID, revision, true)
	}
	if err != nil {
		status, problem := calendarError(err, "Couldn’t ignore this invitation.")
		s.renderCalendarPage(w, r, q, nil, nil, false, status, problem)
		return
	}
	s.finishCalendarPost(w, r, q, "/calendar", "invite-ignored")
}

func (s *Server) handleCalendarDeclineVisibility(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	event, err := s.calendarEventFor(r)
	if err != nil {
		status, problem := calendarError(err, "Couldn’t load this invitation.")
		s.renderCalendarPage(w, r, q, nil, nil, false, status, problem)
		return
	}
	value := r.PostFormValue("hidden")
	if value != "0" && value != "1" {
		s.renderCalendarPage(w, r, q, &event, nil, false, http.StatusUnprocessableEntity, "Choose whether to show this declined invitation.")
		return
	}
	revision, _ := strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
	hidden := value == "1"
	if err := s.calendar.SetEventDeclineHidden(r.Context(), event.ID, revision, q.Occurrence, hidden); err != nil {
		status, problem := calendarError(err, "Couldn’t change this invitation’s visibility.")
		s.renderCalendarPage(w, r, q, &event, nil, false, status, problem)
		return
	}
	notice := "decline-shown"
	if hidden {
		notice = "decline-hidden"
	}
	s.finishCalendarPost(w, r, q, "/calendar", notice)
}
