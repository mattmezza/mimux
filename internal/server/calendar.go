// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

// attendeeView is one row in the card's expandable attendee list.
type attendeeView struct {
	Name   string
	Email  string
	Status string // human PARTSTAT: "Accepted" | "Declined" | "Tentative" | "No response"
}

// inviteView is the fully-formatted event card model — all date/time/timezone
// formatting is done server-side so the template stays declarative.
type inviteView struct {
	MsgID   int64
	CSRF    string
	HasCard bool

	DateMonth   string // "AUG"
	DateDay     string // "5"
	Title       string
	When        string // "Wed, 5 Aug 2026"
	TimeRange   string // "16:00 – 17:00 CEST" or "All day"
	OrigTZ      string // original TZID when it differs from the local zone, else ""
	Location    string
	Description string

	OrganizerName  string
	OrganizerEmail string
	Attendees      []attendeeView
	AttendeeCount  int

	Recurrence string
	MoreCount  int // extra VEVENTs beyond the first ("+N more")

	StatusStrip   string // "This event was cancelled" | "Updated invitation" | ""
	Cancelled     bool
	MyStatus      string // "accepted" | "tentative" | "declined" | "" (for button highlight)
	ShowButtons   bool
	OpenURL       string
	CopyURL       string
	ReplyAs       string
	Calendar      string
	CalendarColor int
	Overlap       string
	Delivery      string
	Notice        string
	Error         string
	Copies        []calendarSourceView
	CopyDefault   int64
	CopyOpen      bool
}

// accountEmails returns an account's identity addresses: its primary plus every
// configured alias. Used to match the user's own attendee entry on an invite.
func (s *Server) accountEmails(name string) []string {
	a, ok := s.accountByName(name)
	if !ok {
		return nil
	}
	out := []string{a.Email}
	for _, al := range a.Aliases {
		if al.Email != "" {
			out = append(out, al.Email)
		}
	}
	return out
}

func partStatHuman(ps string) string {
	switch strings.ToUpper(ps) {
	case "ACCEPTED":
		return "Accepted"
	case "DECLINED":
		return "Declined"
	case "TENTATIVE":
		return "Tentative"
	default:
		return "No response"
	}
}

// buildInviteView turns a parsed event into the card model, applying the local
// account identities (for the user's own attendee entry) and any recorded RSVP.
func (s *Server) buildInviteView(r *http.Request, msg *store.Message, csrf string, inv *mail.Invite) inviteView {
	v := inviteView{MsgID: msg.ID, CSRF: csrf}
	if inv == nil || len(inv.Events) == 0 {
		return v
	}
	ev := inv.Events[0]
	addresses := s.accountEmails(msg.Account)
	for _, candidate := range inv.Events {
		if candidate.UID == "" {
			continue
		}
		_, matched := candidate.MatchAttendee(addresses)
		if _, previousMatched := ev.MatchAttendee(addresses); ev.UID == "" || matched && (!previousMatched || !candidate.Exception) {
			ev = candidate
		}
		if matched && !candidate.Exception {
			break
		}
	}
	ctx := r.Context()
	v.HasCard = true
	v.MoreCount = len(inv.Events) - 1
	v.Title = ev.Summary
	if v.Title == "" {
		v.Title = "(no title)"
	}
	v.Location = ev.Location
	v.Description = ev.Description
	v.Recurrence = ev.Recurrence
	v.OrganizerName = ev.Organizer.Name
	v.OrganizerEmail = ev.Organizer.Email

	// Date/time: render in server-local time, noting the original zone when it
	// differs from local.
	start := ev.Start
	if !start.IsZero() {
		local := start.Local()
		if ev.AllDay {
			local = start
		}
		v.DateMonth = strings.ToUpper(local.Format("Jan"))
		v.DateDay = local.Format("2")
		v.When = local.Format("Mon, 2 Jan 2006")
		if ev.AllDay {
			v.TimeRange = "All day"
		} else {
			end := ev.End
			tr := local.Format("15:04")
			if !end.IsZero() {
				tr += " – " + end.Local().Format("15:04")
			}
			tr += " " + local.Format("MST")
			v.TimeRange = tr
			if ev.TZID != "" && ev.TZID != local.Location().String() {
				v.OrigTZ = ev.TZID
			}
		}
	}

	for _, a := range ev.Attendees {
		v.Attendees = append(v.Attendees, attendeeView{Name: a.Name, Email: a.Email, Status: partStatHuman(a.PartStat)})
	}
	v.AttendeeCount = len(v.Attendees)

	// The user's own attendee entry + any recorded response.
	attendee, matched := ev.MatchAttendee(addresses)
	rsvp, hasRSVP, _ := s.store.GetRSVP(msg.Account, ev.UID)

	v.Cancelled = inv.Method == "CANCEL" || ev.Cancelled
	switch {
	case v.Cancelled:
		v.StatusStrip = "This event was cancelled"
	case ev.Sequence > 0 && (!hasRSVP || rsvp.Sequence < ev.Sequence):
		v.StatusStrip = "Updated invitation"
	}

	// Show the recorded response only when it applies to this (or a newer)
	// version of the event; an older response is stale after an update.
	if hasRSVP && rsvp.Sequence >= ev.Sequence {
		v.MyStatus = strings.ToLower(rsvp.PartStat)
	}
	v.ShowButtons = inv.Method == "REQUEST" && ev.UID != "" && matched && ev.Organizer.Email != "" && !v.Cancelled
	matching, _ := s.calendar.InviteEvent(ctx, msg)
	if matching.ID != 0 {
		v.OpenURL = invitationCalendarURL(matching)
		v.MyStatus = calendarResponse(matching.Response)
		v.Delivery = matching.ScheduleStatus
		v.ShowButtons = v.ShowButtons && matching.CanRespond
		if matching.Cancelled {
			v.Cancelled, v.ShowButtons = true, false
			v.StatusStrip = "This event was cancelled"
		}
	}
	if copy, err := s.calendar.MessageCopy(ctx, msg.ID); err == nil {
		v.CopyURL = invitationCalendarURL(copy)
	}
	calendars, _ := s.calendar.Calendars(ctx)
	sources, sourcesByID := calendarSources(calendars, calendarQuery{})
	if v.ShowButtons {
		v.ReplyAs = attendee.Email
		source := sourcesByID[matching.CalendarID]
		if source.ID == 0 {
			if dst, err := s.calendar.DefaultCalendar(ctx, msg.Account); err == nil {
				source = sourcesByID[dst.ID]
			}
		}
		v.Calendar, v.CalendarColor = source.Name, source.Color
		v.Overlap = s.invitationOverlap(r, ev, matching.ID)
	}
	if v.CopyURL == "" && !v.Cancelled && (inv.Method == "REQUEST" || inv.Method == "PUBLISH" || inv.Method == "") {
		for _, source := range sources {
			if source.Writable {
				v.Copies = append(v.Copies, source)
			}
		}
		if len(v.Copies) > 0 {
			if source, err := s.calendar.DefaultCalendar(ctx, msg.Account); err == nil {
				v.CopyDefault = source.ID
			}
		}
	}
	return v
}

func invitationCalendarURL(event calendar.Event) string {
	date, _ := eventDisplayTimes(event, time.Local)
	return calendarEventLink(calendarQuery{Date: date, Layout: "week"}, event)
}

func (s *Server) invitationOverlap(r *http.Request, invite mail.CalEvent, existingID int64) string {
	start, end := invite.Start, invite.End
	if start.IsZero() || !end.After(start) || end.Sub(start) > 31*24*time.Hour {
		return ""
	}
	events, err := s.calendar.Events(r.Context(), start, end)
	if err != nil {
		return ""
	}
	count := 0
	for _, event := range events {
		if event.ID != existingID && event.UID != invite.UID && !event.Cancelled && event.Response != "declined" {
			count++
		}
	}
	switch count {
	case 0:
		return ""
	case 1:
		return "Overlaps with one event on your calendars."
	default:
		return fmt.Sprintf("Overlaps with %d events on your calendars.", count)
	}
}

// handleInvite is loaded on demand with the message attachments.
func (s *Server) handleInvite(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	inv, err := s.mail.CalendarInvite(r.Context(), msg)
	if err != nil || inv == nil {
		return
	}
	s.renderInvite(w, r, msg, inv, "", "")
}

func (s *Server) renderInvite(w http.ResponseWriter, r *http.Request, msg *store.Message, inv *mail.Invite, notice, problem string) {
	if r.Method == http.MethodPost && r.Header.Get("HX-Request") != "true" {
		if notice != "" {
			s.mail.Toast(notice)
		}
		if problem != "" {
			s.mail.Toast(problem)
		}
		http.Redirect(w, r, fmt.Sprintf("/?t=%d&src=%d", msg.ID, msg.FolderID), http.StatusSeeOther)
		return
	}
	view := s.buildInviteView(r, msg, auth.EnsureCSRF(w, r, s.secure), inv)
	view.Notice = notice
	view.Error = problem
	if problem != "" && strings.HasSuffix(r.URL.Path, "/calendar-copy") {
		view.CopyOpen = true
		selected, _ := strconv.ParseInt(r.PostFormValue("calendar"), 10, 64)
		for _, source := range view.Copies {
			if source.ID == selected {
				view.CopyDefault = selected
				break
			}
		}
	}
	s.renderPartial(w, "calendar_invite", view)
}

func (s *Server) handleRSVP(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	inv, err := s.mail.CalendarInvite(r.Context(), msg)
	if err != nil || inv == nil || len(inv.Events) == 0 {
		http.NotFound(w, r)
		return
	}
	response := calendarResponse(r.PostFormValue("response"))
	if response == "" {
		s.renderInvite(w, r, msg, inv, "", "Choose Accept, Maybe, or Decline.")
		return
	}
	event, err := s.calendar.RespondToMessage(r.Context(), msg, response)
	if err != nil {
		if event.ID != 0 && event.Response == response {
			s.renderInvite(w, r, msg, inv, "Response saved on the calendar.", "Delivery is incomplete.")
			return
		}
		status, problem := calendarError(err, "Couldn’t save your response to the calendar. Try again.")
		if status >= http.StatusInternalServerError {
			slog.Error("respond to mail invitation", "message", msg.ID, "err", err)
		}
		if status == http.StatusConflict {
			problem = "This invitation has changed. Open the latest invitation before responding."
		}
		s.renderInvite(w, r, msg, inv, "", problem)
		return
	}
	s.renderInvite(w, r, msg, inv, "Response saved.", "")
}

func (s *Server) handleCalendarCopy(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	inv, err := s.mail.CalendarInvite(r.Context(), msg)
	if err != nil || inv == nil || len(inv.Events) == 0 {
		http.NotFound(w, r)
		return
	}
	calendarID, err := strconv.ParseInt(r.PostFormValue("calendar"), 10, 64)
	if err != nil || calendarID <= 0 {
		s.renderInvite(w, r, msg, inv, "", "Choose a writable calendar.")
		return
	}
	event, err := s.calendar.AddMessageCopy(r.Context(), msg, calendarID)
	if err != nil {
		_, problem := calendarError(err, "Couldn’t add a copy to the calendar.")
		s.renderInvite(w, r, msg, inv, "", problem)
		return
	}
	if r.Header.Get("HX-Request") != "true" {
		http.Redirect(w, r, invitationCalendarURL(event), http.StatusSeeOther)
		return
	}
	s.renderInvite(w, r, msg, inv, "Personal copy added.", "")
}
