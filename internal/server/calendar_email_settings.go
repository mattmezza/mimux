// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/mattmezza/mimux/internal/calendar"
)

type calendarEmailSettingsView struct {
	Reminder    calendar.EmailClock
	Agenda      calendar.AgendaSettings
	MainAddress string
	DefaultZone string
	Zones       []string
	Calendars   []calendarAgendaChoice
	PushReady   bool
}

type calendarAgendaChoice struct {
	ID       int64
	Name     string
	Selected bool
}

func (s *Server) calendarEmailSettings(r *http.Request, sources []calendar.Calendar) calendarEmailSettingsView {
	view := calendarEmailSettingsView{
		Reminder: s.calendar.ReminderClock(), Zones: calendarZones, DefaultZone: calendarZoneLabel("Local"),
		PushReady: s.store.HasPushSubs(r.Context()),
	}
	if loc, ok := calendarLocation(s.calendarDisplayPreferences().TimeZone); ok {
		view.DefaultZone = calendarZoneLabel(loc.String())
	}
	if accounts := s.accounts(); len(accounts) > 0 {
		view.MainAddress = accounts[0].Email
	}
	agenda, ids, err := s.calendar.DailyAgendaSettings(r.Context())
	if err != nil {
		slog.Warn("load daily calendar agenda settings", "err", err)
	}
	view.Agenda = agenda
	for _, source := range sources {
		view.Calendars = append(view.Calendars, calendarAgendaChoice{source.ID, source.Name, slices.Contains(ids, source.ID)})
	}
	return view
}

func readCalendarEmailClock(r *http.Request) (calendar.EmailClock, bool) {
	clock := calendar.EmailClock{
		Time: strings.TrimSpace(r.PostFormValue("time")), TimeZone: strings.TrimSpace(r.PostFormValue("timezone")),
	}
	if clock.TimeZone != "" {
		_, valid := calendarLocation(clock.TimeZone)
		if !valid {
			return clock, false
		}
	}
	return clock, true
}

func (s *Server) finishCalendarEmailSettings(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, calendar.ErrInvalid) {
		s.finishCalendarSettings(w, r, nil, "email-invalid", true)
		return
	}
	if err != nil {
		slog.Warn("save calendar email settings", "err", err)
		s.finishCalendarSettings(w, r, nil, "error", true)
		return
	}
	s.finishCalendarSettings(w, r, nil, "saved", true)
}

func (s *Server) handleCalendarReminderClock(w http.ResponseWriter, r *http.Request) {
	clock, valid := readCalendarEmailClock(r)
	if !valid {
		s.finishCalendarEmailSettings(w, r, calendar.ErrInvalid)
		return
	}
	s.finishCalendarEmailSettings(w, r, s.calendar.SetReminderClock(clock))
}

func (s *Server) handleCalendarAgendaSettings(w http.ResponseWriter, r *http.Request) {
	clock, valid := readCalendarEmailClock(r)
	if !valid {
		s.finishCalendarEmailSettings(w, r, calendar.ErrInvalid)
		return
	}
	pref := calendar.AgendaSettings{
		EmailClock: clock, Enabled: r.PostFormValue("enabled") == "1", Selected: r.PostFormValue("scope") == "selected",
		Sender: strings.TrimSpace(r.PostFormValue("sender")), Recipient: strings.TrimSpace(r.PostFormValue("recipient")),
		NoEmail: r.PostFormValue("delivery_channels") == "1" && r.PostFormValue("email") != "1",
		Push:    r.PostFormValue("push") == "1",
	}
	var ids []int64
	if pref.Selected {
		for _, raw := range r.PostForm["calendar"] {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				s.finishCalendarEmailSettings(w, r, calendar.ErrInvalid)
				return
			}
			ids = append(ids, id)
		}
	}
	s.finishCalendarEmailSettings(w, r, s.calendar.SetDailyAgendaSettings(r.Context(), pref, ids))
}
