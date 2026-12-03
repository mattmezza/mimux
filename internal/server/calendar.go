// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

// attendeeView is one entry in the invitation's invitee list.
type attendeeView struct {
	Name, Email, Response string
}

func (a attendeeView) Status() string {
	return invitePreviewRSVP(a.Response).Label
}

type inviteConflict struct {
	Title, When, Location, Calendar, Description, Organizer, URL string
	Color                                                        int
}

type calendarReplyDelivery struct {
	State, Text, PollURL, DateTime, Time string
}

func calendarReplyState(q calendarQuery, ev calendar.Event) calendarReplyDelivery {
	state := calendarReplyDelivery{}
	response := calendarResponse(ev.Response)
	if response == "" || ev.Cancelled {
		return state
	}
	var timestamp time.Time
	switch {
	case !ev.ProviderRespondedAt.IsZero():
		state.State, state.Text = "sent", "Response submitted to your calendar provider"
		timestamp = ev.ProviderRespondedAt
	case ev.ScheduleStatus == "sent":
		state.State = "sent"
		state.Text = map[string]string{"accepted": "Acceptance sent", "tentative": "Tentative reply sent", "declined": "Decline sent"}[response]
		timestamp = ev.ScheduleSentAt
	case ev.ScheduleStatus == "pending":
		state.State, state.Text = "pending", "Sending response…"
		state.PollURL = q.path(calendarEventPath(ev.ID) + "/reply-delivery")
	case ev.ScheduleStatus == "failed":
		state.State, state.Text = "failed", "Couldn’t send your response."
		if ev.CanRespond {
			state.Text += " Choose it again to retry."
		}
	case ev.ScheduleStatus == "uncertain":
		state.State, state.Text = "uncertain", "The mail server may have accepted your response. Delivery is unconfirmed."
	default:
		state.State, state.Text = "recorded", "Response recorded"
	}
	if !timestamp.IsZero() {
		state.DateTime = timestamp.UTC().Format(time.RFC3339)
		state.Time = timestamp.In(q.displayLocation()).Format("2 Jan 2006, 15:04 MST")
	}
	return state
}

// inviteView is the fully-formatted event card model — all date/time/timezone
// formatting is done server-side so the template stays declarative.
type inviteView struct {
	MsgID   int64
	CSRF    string
	HasCard bool

	Title           string
	When            string // "Wed, 5 Aug 2026"
	PreviousWhen    string
	OrigTZ          string // original TZID when it differs from the local zone, else ""
	Location        string
	Description     string
	LongDescription bool

	OrganizerName  string
	OrganizerEmail string
	Attendees      []attendeeView
	MoreAttendees  []attendeeView
	AttendeeCount  int

	Recurrence string
	MoreCount  int // extra VEVENTs beyond the first ("+N more")

	StatusStrip       string // "This event was cancelled" | "Updated invitation" | ""
	Cancelled         bool
	MyStatus          string // "accepted" | "tentative" | "declined" | "" (for button highlight)
	ShowButtons       bool
	NeedsCalendar     bool
	ProviderSchedules bool
	ForwardFrom       string
	ForwardAction     string
	ForwardRecipients string
	ForwardNote       string
	ForwardError      string
	NewerURL          string
	ActivityURL       string
	BackURL           string
	BackLabel         string
	RSVPAction        string
	IgnoreAction      string
	Ignored           bool
	CopyAction        string
	OpenURL           string
	CopyURL           string
	ReplyOptions      calendarReplyOptions
	calendarInviteeActions
	Calendar            string
	CalendarColor       int
	Conflicts           []inviteConflict
	Delivery            string
	ReplyDelivery       calendarReplyDelivery
	IncomingReply       invitePreviewStatus
	InitialCalendar     bool
	Notice              string
	Error               string
	Copies              []calendarSourceView
	CopyDefault         int64
	CopyError           string
	ResponseNote        string
	ResponseNoteEnabled bool
	EmailOrganizerURL   string
	MailURL             string
	Occurrence          string
	MissingOccurrence   bool
	ReplyOccurrence     string
	ReplySeries         bool
	Scope               string
	Reminder            *calendarEventReminderView
	ReminderRevision    int64
}

func invitationActivityPath(id int64) string {
	return fmt.Sprintf("/messages/%d/invite/activity", id)
}

func invitationOriginPath(q calendarQuery, origin, path string) string {
	switch origin {
	case calendarInvitationSource:
		return q.invitationPath(path, "from", origin)
	case "calendar":
		return q.path(path, "from", origin)
	}
	return path
}

type invitePreviewStatus struct {
	Label, Response string
}

func invitePreviewRSVP(response string) invitePreviewStatus {
	label := partStatHuman(response)
	if response == "tentative" {
		label = "Maybe"
	}
	return invitePreviewStatus{Label: label, Response: response}
}

func (v inviteView) PreviewStatus() invitePreviewStatus {
	switch {
	case v.Cancelled:
		return invitePreviewStatus{Label: "Cancelled"}
	case v.NewerURL != "":
		return invitePreviewStatus{Label: "Newer version available"}
	case v.IncomingReply.Label != "":
		return v.IncomingReply
	case v.Delivery == "failed":
		return invitePreviewStatus{Label: "Reply delivery failed"}
	case v.Delivery == "pending":
		return invitePreviewStatus{Label: "Sending response…"}
	case v.Delivery == "uncertain":
		return invitePreviewStatus{Label: "Reply delivery unconfirmed"}
	case v.MyStatus != "":
		return invitePreviewRSVP(calendarResponse(v.MyStatus))
	case v.Ignored:
		return invitePreviewStatus{Label: "Ignored"}
	case v.StatusStrip != "":
		return invitePreviewStatus{Label: v.StatusStrip}
	default:
		return invitePreviewStatus{Label: "Calendar invitation"}
	}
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
func (s *Server) buildInviteView(r *http.Request, msg *store.Message, csrf string, inv *mail.Invite, preview bool) inviteView {
	q := s.calendarQueryFor(r)
	origin := r.URL.Query().Get("from")
	messagePath := fmt.Sprintf("/messages/%d", msg.ID)
	v := inviteView{
		MsgID: msg.ID, CSRF: csrf, ActivityURL: invitationOriginPath(q, origin, invitationActivityPath(msg.ID)),
		BackURL: fmt.Sprintf("/?m=%d&src=%d", msg.ID, msg.FolderID), BackLabel: "Back to email",
		RSVPAction:    invitationOriginPath(q, origin, messagePath+"/rsvp"),
		CopyAction:    invitationOriginPath(q, origin, messagePath+"/calendar-copy"),
		ForwardAction: invitationOriginPath(q, origin, messagePath+"/invite/forward"),
		MailURL:       fmt.Sprintf("/?m=%d&src=%d", msg.ID, msg.FolderID),
	}
	switch origin {
	case calendarInvitationSource:
		v.BackURL, v.BackLabel = q.invitationPath(calendarInvitationsPath), "Back to invitations"
	case "calendar":
		v.BackURL, v.BackLabel = q.path("/calendar"), "Back to Calendar"
	}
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
	occurrence := r.URL.Query().Get("occurrence")
	if occurrence != "" && !preview {
		if instance, err := s.calendar.InvitationOccurrence(ctx, msg, occurrence); err == nil {
			v.Occurrence = instance.Occurrence
			ev.Start, ev.End, ev.AllDay, ev.TZID = instance.Start, instance.End, instance.AllDay, instance.TimeZone
			ev.Summary, ev.Description, ev.Location, ev.Cancelled = instance.Title, instance.Description, instance.Location, instance.Cancelled
			ev.Attendees = nil
			for _, guest := range instance.GuestResponses {
				ev.Attendees = append(ev.Attendees, mail.CalAttendee{CalPerson: mail.CalPerson{Name: guest.Name, Email: guest.Address}, PartStat: guest.Response})
			}
			v.ActivityURL = inviteScopeURL(v.ActivityURL, v.Occurrence)
			v.RSVPAction = inviteScopeURL(v.RSVPAction, v.Occurrence)
			v.ForwardAction = inviteScopeURL(v.ForwardAction, v.Occurrence)
		} else {
			v.Error = "This occurrence is no longer available. Open the series to choose a current date."
			v.MissingOccurrence = true
		}
	}
	v.HasCard = true
	v.MoreCount = len(inv.Events) - 1
	v.Title = ev.Summary
	if v.Title == "" {
		v.Title = "(no title)"
	}
	v.Location = ev.Location
	v.Description = strings.TrimSpace(ev.Description)
	v.LongDescription = len(v.Description) > 480 || strings.Count(v.Description, "\n") > 5
	v.Recurrence = ev.Recurrence
	v.OrganizerName = ev.Organizer.Name
	v.OrganizerEmail = ev.Organizer.Email
	if v.OrganizerName == "" {
		v.OrganizerName = v.OrganizerEmail
	}
	if inv.Method == "REPLY" {
		v.IncomingReply = invitePreviewStatus{Label: "Invitation response"}
		if len(ev.Attendees) == 1 {
			if response := calendarResponse(ev.Attendees[0].PartStat); response != "" {
				v.IncomingReply = invitePreviewRSVP(response)
			}
		}
	}

	loc := q.displayLocation()
	schedule := calendar.Event{Start: ev.Start, End: ev.End, AllDay: ev.AllDay}
	if !ev.Start.IsZero() {
		v.When = invitationEventTime(schedule, loc)
		if !ev.AllDay && ev.TZID != loc.String() {
			v.OrigTZ = ev.TZID
		}
	}

	// The user's own attendee entry + any recorded response.
	attendee, matched := ev.MatchAttendee(addresses)
	rsvp, hasRSVP, _ := s.store.GetRSVP(msg.Account, ev.UID)

	history, _ := s.calendar.MessageInvitationHistory(ctx, msg)
	v.Cancelled = inv.Method == "CANCEL" || ev.Cancelled
	switch {
	case v.Cancelled:
		v.StatusStrip = "This event was cancelled"
	case history.NewerID != 0:
		v.StatusStrip = "A newer invitation is available"
		v.NewerURL = invitationOriginPath(q, origin, invitationActivityPath(history.NewerID))
	case !history.Previous.Start.IsZero():
		v.StatusStrip = "Updated invitation"
	}
	if v.Occurrence == "" && !history.Previous.Start.IsZero() && !schedule.Start.IsZero() {
		previous := invitationEventTime(history.Previous, loc)
		if previous != v.When {
			v.PreviousWhen = previous
		}
	}

	// Show the recorded response only when it applies to this (or a newer)
	// version of the event; an older response is stale after an update.
	if inv.Method == "REQUEST" && hasRSVP && rsvp.Sequence >= ev.Sequence {
		v.MyStatus = strings.ToLower(rsvp.PartStat)
	}
	v.ShowButtons = inv.Method == "REQUEST" && ev.UID != "" && matched && ev.Organizer.Email != "" && !v.Cancelled
	if occurrence != "" && v.Occurrence == "" {
		v.ShowButtons = false
	}
	matching, _ := s.calendar.InviteEventOccurrence(ctx, msg, v.Occurrence)
	if matching.ID != 0 {
		v.OpenURL = invitationCalendarURL(q, matching)
		if inv.Method == "REQUEST" {
			v.MyStatus = calendarResponse(matching.Response)
			v.Delivery = matching.ScheduleStatus
			v.ReplyDelivery = calendarReplyState(q, matching)
		}
		v.ProviderSchedules = matching.ProviderSchedules
		v.ShowButtons = v.ShowButtons && matching.CanRespond
		if matching.Cancelled {
			v.Cancelled, v.ShowButtons = true, false
			v.StatusStrip = "This event was cancelled"
		}
	}
	if history.NewerID != 0 {
		v.ShowButtons = false
		v.MyStatus, v.Delivery = "", ""
		v.ReplyDelivery = calendarReplyDelivery{}
	}
	var invitation calendar.Event
	if v.ShowButtons || !preview {
		invitation, _ = s.calendar.InvitationOccurrence(ctx, msg, "")
	}
	if v.ShowButtons && v.MyStatus == "" && invitation.CanRespond {
		v.Ignored, _ = s.store.CalendarInvitationIgnored(ctx, invitation.InvitationVersion())
		v.IgnoreAction = inviteScopeURL(invitationOriginPath(q, origin, messagePath+"/invite/ignore"), v.Occurrence)
	}
	if preview {
		return v
	}
	if summary := calendarRecurrenceSummary(invitation, loc); summary != "" {
		v.Recurrence = summary
	}
	if inv.Method == "REQUEST" {
		s.decorateInviteScope(r, msg, invitation, &v)
	}
	const visibleInvitees = 3
	for i, a := range ev.Attendees {
		entry := attendeeView{Name: a.Name, Email: a.Email, Response: calendarResponse(a.PartStat)}
		if matched && v.MyStatus != "" && strings.EqualFold(a.Email, attendee.Email) {
			entry.Response = calendarResponse(v.MyStatus)
		}
		if i < visibleInvitees {
			v.Attendees = append(v.Attendees, entry)
		} else {
			v.MoreAttendees = append(v.MoreAttendees, entry)
		}
	}
	v.AttendeeCount = len(ev.Attendees)
	guests := make([]string, 0, len(ev.Attendees))
	for _, attendee := range ev.Attendees {
		guests = append(guests, attendee.Email)
	}
	v.calendarInviteeActions = s.inviteeActions(ev.Organizer.Email, guests, inviteScopeURL(messagePath+"/invite/email-invitees", v.Occurrence))
	if copy, err := s.calendar.MessageCopy(ctx, msg.ID); err == nil {
		v.CopyURL = invitationCalendarURL(q, copy)
	}
	calendars, _ := s.calendar.Calendars(ctx)
	sources, sourcesByID := calendarSources(calendars, calendarQuery{})
	source := sourcesByID[matching.CalendarID]
	if matching.ID != 0 && history.NewerID == 0 && !v.Cancelled {
		reminderQuery := q
		reminderQuery.Occurrence = matching.Occurrence
		if reminder := s.calendarEventReminder(r, reminderQuery, matching); reminder != nil {
			reminder.FormID = calendarMailReminderForm
			v.Reminder, v.ReminderRevision = reminder, matching.Revision
		}
	}
	if inv.Method == "REQUEST" && ev.UID != "" && !v.Cancelled && history.NewerID == 0 && (occurrence == "" || v.Occurrence != "") {
		v.Conflicts = s.invitationConflicts(r, q, ev, msg.ID, sourcesByID)
		if account, ok := s.accountByName(msg.Account); ok {
			v.ForwardFrom = account.Email
			if matched {
				v.ForwardFrom = attendee.Email
			} else if alias := receivedAlias(account.Name, msg.ToAddresses, msg.CcAddresses); alias != "" {
				v.ForwardFrom = bareEmail(alias)
			}
		}
	}
	if v.ShowButtons {
		if v.ProviderSchedules {
			// Keep the receiving mailbox and mail thread, but direct the note
			// to the organizer rather than the provider's notification address.
			subject := url.Values{"subject": {mail.PrefixSubject("reply", msg.Subject)}}.Encode()
			mailto := url.URL{Scheme: "mailto", Opaque: url.PathEscape(ev.Organizer.Email), RawQuery: strings.ReplaceAll(subject, "+", "%20")}
			v.EmailOrganizerURL = "/compose?" + url.Values{
				"reply": {strconv.FormatInt(msg.ID, 10)}, "mailto": {mailto.String()},
			}.Encode()
		}
		if source.ID == 0 {
			if dst, err := s.calendar.InvitationOccurrenceCalendar(ctx, msg, v.Occurrence); err == nil {
				source = sourcesByID[dst.ID]
			}
		}
		var destinations []calendarSourceView
		if matching.ID == 0 {
			destinations = sources
		}
		v.ReplyOptions = s.calendarReplyOptions(r, msg, attendee.Email, destinations, source.ID,
			r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/rsvp"))
		v.NeedsCalendar = matching.ID == 0 && len(v.ReplyOptions.Calendars) == 0
	}
	v.Calendar, v.CalendarColor = source.Name, source.Color
	if occurrence == "" && v.CopyURL == "" && v.OpenURL == "" && !v.Cancelled && history.NewerID == 0 && (inv.Method == "REQUEST" || inv.Method == "PUBLISH" || inv.Method == "") {
		for _, source := range sources {
			if source.CanAddEvents() {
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

func inviteScopeURL(path, occurrence string) string {
	if occurrence == "" {
		return path
	}
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + "occurrence=" + url.QueryEscape(occurrence)
}

func (s *Server) decorateInviteScope(r *http.Request, msg *store.Message, event calendar.Event, v *inviteView) {
	switch {
	case event.RecurrenceID != "":
		v.Scope = "This occurrence"
		if id, err := s.calendar.SeriesInvitationMessage(r.Context(), msg); err == nil && id != msg.ID {
			v.ReplySeries = true
			if master, err := s.store.MessageByID(id); err == nil && master != nil {
				if series, err := s.calendar.InvitationOccurrence(r.Context(), master, ""); err == nil {
					v.Recurrence = calendarRecurrenceSummary(series, s.calendarQueryFor(r).displayLocation())
				}
			}
		}
		v.ReplyOccurrence = event.RecurrenceID
	case v.Occurrence != "":
		v.Scope, v.ReplyOccurrence, v.ReplySeries = "This occurrence", v.Occurrence, true
	case event.Recurring:
		v.Scope = "Entire series"
		v.ReplyOccurrence = s.calendar.FirstInvitationOccurrence(r.Context(), msg)
		v.ReplySeries = true
	}
}

func invitationEventTime(event calendar.Event, loc *time.Location) string {
	if !event.AllDay && !event.End.After(event.Start) {
		return event.Start.In(loc).Format("Mon, 2 Jan 2006 · 15:04 MST")
	}
	return calendarEventTime(event, loc, true)
}

func invitationCalendarURL(q calendarQuery, event calendar.Event) string {
	q.Date, _ = eventDisplayTimes(event, q.displayLocation())
	return calendarEventLink(q, event)
}

func (s *Server) invitationConflicts(r *http.Request, q calendarQuery, invite mail.CalEvent, messageID int64, sources map[int64]calendarSourceView) []inviteConflict {
	start, end := invite.Start, invite.End
	if start.IsZero() || !end.After(start) {
		return nil
	}
	loc := q.displayLocation()
	if invite.AllDay {
		start = calendarDateBoundary(calendarCivil(start), loc)
		end = calendarDateBoundary(calendarCivil(end), loc)
	}
	if !end.After(start) || end.Sub(start) > 370*24*time.Hour {
		return nil
	}
	events, err := s.calendar.Events(r.Context(), start, end)
	if err != nil {
		return nil
	}
	var conflicts []inviteConflict
	for _, event := range events {
		if event.MessageID != messageID && event.UID != invite.UID && !event.Cancelled && event.Response != "declined" {
			source := sources[event.CalendarID]
			title := strings.TrimSpace(event.Title)
			if title == "" {
				title = "Untitled event"
			}
			conflicts = append(conflicts, inviteConflict{Title: title, When: invitationEventTime(event, loc),
				Location: event.Location, Calendar: source.Name, Description: event.Description,
				Organizer: event.Organizer, URL: invitationCalendarURL(q, event), Color: source.Color})
		}
	}
	return conflicts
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
	s.renderPartial(w, "calendar_invite_preview", s.buildInviteView(r, msg, "", inv, true))
}

func (s *Server) handleInviteActivity(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	inv, err := s.mail.CalendarInvite(r.Context(), msg)
	if err != nil || inv == nil || len(inv.Events) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Add("Vary", "HX-Request, HX-History-Restore-Request")
	s.renderInvite(w, r, msg, inv, "", "")
}

func (s *Server) renderInvite(w http.ResponseWriter, r *http.Request, msg *store.Message, inv *mail.Invite, notice, problem string) {
	hx := r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true"
	origin := r.URL.Query().Get("from")
	if !hx && r.Method == http.MethodPost && problem == "" {
		path := inviteScopeURL(invitationOriginPath(s.calendarQueryFor(r), origin, invitationActivityPath(msg.ID)), r.URL.Query().Get("occurrence"))
		// #nosec G710 -- the invitation route uses a numeric message ID and all request values are query-encoded.
		http.Redirect(w, r, path, http.StatusSeeOther)
		return
	}
	view := s.buildInviteView(r, msg, auth.EnsureCSRF(w, r, s.secure), inv, false)
	view.Notice = notice
	if problem != "" {
		view.Error = problem
	}
	if problem != "" && strings.HasSuffix(r.URL.Path, "/rsvp") {
		view.ResponseNoteEnabled = r.PostFormValue("note_enabled") == "1" ||
			(r.PostFormValue("note_toggle") == "" && r.PostFormValue("note") != "")
		if view.ResponseNoteEnabled {
			view.ResponseNote = r.PostFormValue("note")
		}
	}
	if problem != "" && strings.HasSuffix(r.URL.Path, "/calendar-copy") {
		if len(view.Copies) > 0 {
			view.CopyError, view.Error = problem, ""
		}
		selected, _ := strconv.ParseInt(r.PostFormValue("calendar"), 10, 64)
		for _, source := range view.Copies {
			if source.ID == selected {
				view.CopyDefault = selected
				break
			}
		}
	}
	switch {
	case !hx && (origin == "calendar" || origin == calendarInvitationSource):
		q := s.calendarQueryFor(r)
		q.Invitations = origin == calendarInvitationSource
		view.InitialCalendar = true
		s.renderCalendarWorkspace(w, r, q, nil, nil, false, http.StatusOK, "", &view)
	case !hx:
		s.renderRequest(w, r, "invitation", map[string]any{"CSRF": view.CSRF, "Invitation": view})
	case r.Method == http.MethodGet:
		w.Header().Set("HX-Push-Url", "false")
		s.renderPartial(w, "calendar_invite_dialog", view)
	default:
		if notice != "" || problem == "" && strings.HasSuffix(r.URL.Path, "/rsvp") {
			w.Header().Set("HX-Trigger-After-Swap", fmt.Sprintf("mimux:invite-%d", msg.ID))
			w.Header().Set("X-Invite-Updated", "true")
		}
		s.renderPartial(w, "calendar_invite_content", view)
	}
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
	rawResponse, scope, _ := strings.Cut(r.PostFormValue("response"), ":")
	response := calendarResponse(rawResponse)
	if response == "" {
		s.renderInvite(w, r, msg, inv, "", "Choose Accept, Maybe, or Decline.")
		return
	}
	var event calendar.Event
	options, err := calendarResponseOptions(r)
	target, occurrence := msg, r.URL.Query().Get("occurrence")
	targetInvite := inv
	if err == nil {
		switch scope {
		case "":
		case "occurrence":
			occurrence = r.PostFormValue("reply_occurrence")
			if occurrence == "" {
				err = calendar.ErrInvalid
			}
		case "series":
			occurrence = ""
			var id int64
			id, err = s.calendar.SeriesInvitationMessage(r.Context(), msg)
			if err == nil && id != msg.ID {
				target, err = s.store.MessageByID(id)
				if err == nil && target == nil {
					err = calendar.ErrNotFound
				}
				if err == nil {
					targetInvite, err = s.mail.CalendarInvite(r.Context(), target)
					if err == nil && targetInvite == nil {
						err = calendar.ErrNotFound
					}
				}
			}
		default:
			err = calendar.ErrInvalid
		}
	}
	if err == nil {
		event, err = s.calendar.RespondToMessageWithOptions(r.Context(), target, occurrence, response, options)
	}
	if err != nil && (event.ID == 0 || event.Response != response) {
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
	if scope != "" {
		r = r.Clone(r.Context())
		query := r.URL.Query()
		query.Del("occurrence")
		if occurrence != "" {
			query.Set("occurrence", event.Occurrence)
		}
		r.URL.RawQuery = query.Encode()
		path := invitationOriginPath(s.calendarQueryFor(r), query.Get("from"), invitationActivityPath(target.ID))
		w.Header().Set("X-Invite-Activity", inviteScopeURL(path, query.Get("occurrence")))
	}
	s.renderInvite(w, r, target, targetInvite, "", "")
}

func (s *Server) handleMailInvitationIgnore(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	inv, err := s.mail.CalendarInvite(r.Context(), msg)
	if err != nil || inv == nil || len(inv.Events) == 0 {
		http.NotFound(w, r)
		return
	}
	ignored := r.PostFormValue("ignored") == "1"
	if err := s.calendar.SetMessageInvitationIgnored(r.Context(), msg, ignored); err != nil {
		_, problem := calendarError(err, "Couldn’t update this invitation. Try again.")
		s.renderInvite(w, r, msg, inv, "", problem)
		return
	}
	notice := "Invitation restored."
	if ignored {
		notice = "Invitation ignored."
	}
	s.renderInvite(w, r, msg, inv, notice, "")
}

func (s *Server) handleCalendarReplyDelivery(w http.ResponseWriter, r *http.Request) {
	ev, err := s.calendarEventFor(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	state := calendarReplyState(s.calendarQueryFor(r), ev)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("HX-Push-Url", "false")
	if state.State == "pending" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if ev.MessageID != 0 {
		w.Header().Set("HX-Trigger-After-Swap", fmt.Sprintf("mimux:invite-%d", ev.MessageID))
	}
	s.renderPartial(w, "calendar_invite_reply_state", state)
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
	_, err = s.calendar.AddMessageCopy(r.Context(), msg, calendarID)
	if err != nil {
		_, problem := calendarError(err, "Couldn’t add a copy to the calendar.")
		s.renderInvite(w, r, msg, inv, "", problem)
		return
	}
	s.renderInvite(w, r, msg, inv, "Saved to your calendar without sending a response.", "")
}
