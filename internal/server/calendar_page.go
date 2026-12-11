// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/store"
)

func (s *Server) mountCalendarRoutes(r chi.Router) {
	r.Get("/calendar", s.handleCalendarPage)
	r.Get(calendarInvitationsPath, s.handleCalendarPage)
	r.Post(calendarInvitationsPath+"/{kind}/{id}/ignore", s.handleCalendarInvitationIgnore)
	r.Get("/calendar/timezones", s.handleCalendarTimeZones)
	r.Post("/calendar/display", s.handleCalendarDisplay)
	r.Post(calendarLayoutPath, s.handleCalendarLayout)
	r.Post(calendarDensityPath, s.handleCalendarDensity)
	r.Post(calendarZoneVisibilityPath, s.handleCalendarZoneVisibility)
	r.Get("/calendar/events/new", s.handleCalendarNew)
	r.Post("/calendar/events", s.handleCalendarSave)
	r.Get("/calendar/events/{id}", s.handleCalendarEvent)
	r.Get("/calendar/events/{id}/actions", s.handleCalendarActions)
	r.Post("/calendar/events/{id}", s.handleCalendarSave)
	r.Post("/calendar/events/{id}/time", s.handleCalendarGridEdit)
	r.Get("/calendar/events/{id}/edit", s.handleCalendarEdit)
	r.Get("/calendar/events/{id}/remove", s.handleCalendarRemove)
	r.Post("/calendar/events/{id}/remove", s.handleCalendarDelete)
	r.Post("/calendar/events/{id}/respond", s.handleCalendarRespond)
	r.Post("/calendar/events/{id}/ignore", s.handleCalendarEventIgnore)
	r.Post("/calendar/events/{id}/visibility", s.handleCalendarDeclineVisibility)
	r.Get("/calendar/events/{id}/reply-delivery", s.handleCalendarReplyDelivery)
	r.Get("/calendar/events/{id}/email-invitees", s.handleCalendarEmailInvitees)
	r.Post("/calendar/events/{id}/notify", s.handleCalendarNotify)
	r.Post("/calendar/events/{id}/reminder", s.handleCalendarReminder)
	r.Post("/calendar/invitations/{id}/respond", s.handleCalendarPendingResponse)
	r.Get("/messages/{id}/invite", s.handleInvite)
	r.Get("/messages/{id}/invite/activity", s.handleInviteActivity)
	r.Get("/messages/{id}/invite/email-invitees", s.handleMailEmailInvitees)
	r.Post("/messages/{id}/invite/forward", s.handleInviteForward)
	r.Post("/messages/{id}/rsvp", s.handleRSVP)
	r.Post("/messages/{id}/invite/ignore", s.handleMailInvitationIgnore)
	r.Post("/messages/{id}/calendar-copy", s.handleCalendarCopy)
}

func eventDisplayTimes(event calendar.Event, loc *time.Location) (time.Time, time.Time) {
	if event.AllDay {
		// DATE values represent civil dates, independent of the display zone.
		return calendarCivil(event.Start), calendarCivil(event.End)
	}
	return event.Start.In(loc), event.End.In(loc)
}

func calendarEventPath(id int64) string {
	return "/calendar/events/" + strconv.FormatInt(id, 10)
}

func calendarEventLink(q calendarQuery, ev calendar.Event) string {
	return calendarEventAction(q, ev, "")
}

func calendarEventAction(q calendarQuery, ev calendar.Event, action string) string {
	q.OccurrenceFrom = ""
	return q.eventURL(ev.ID, action, ev.Occurrence)
}

type calendarSourceView struct {
	calendar.Calendar
	Checked bool
	Color   int
	Origin  workspaceMailOrigin
}

type calendarEventEndView struct {
	At   time.Time
	Past bool
}

type calendarCard struct {
	calendar.Event
	CalendarName string
	DetailURL    string
	EditURL      string
	ActionURL    string
	GridEditURL  string
	GridStart    string
	GridEnd      string
	Time         string
	Status       string
	StatusKey    string
	MailActivity bool
	Color        int
	Selected     bool
	EndTiming    calendarEventEndView
	ResizeStart  bool
	ResizeEnd    bool
	DayStart     int
	DayEnd       int
	Style        template.CSS
}

type calendarDayView struct {
	Date                         time.Time
	DateKey, Label, CompactLabel string
	DayURL, NewURL               string
	Today, OutsideMonth          bool
	Agenda, AllDay, Timed        []calendarCard
	Preview                      []calendarCard
	More, EventCount             int
	LatestEnd                    calendarEventEndView
	WeekNumber                   int
	InvitationNeedsResponse      bool
}

type calendarIdentityView struct {
	Address string
	Label   string
	Account string
	Color   string
}

type calendarEditor struct {
	Title, Description, Location, TimeZone, Attendees string
	StartDate, EndDate, StartTime, EndTime            string
	Identity, Action                                  string
	OrganizerLabel                                    string
	RemoveURL                                         string
	CalendarID, Revision, OriginalCalendarID          int64
	AllDay, Recurring, Editing                        bool
	IdentityLocked, CanMove, CanNotifyCancellation    bool
	HasExistingGuests                                 bool
	ProviderSchedules                                 bool
	Reminder                                          calendarEditorReminderView
	Repeat                                            calendarRepeatForm
	Scope                                             calendarEventScope
}

type calendarDetail struct {
	calendar.Event
	calendarInviteeActions
	ReplyOptions                           calendarReplyOptions
	CalendarName, Time, Status, StatusKey  string
	RecurrenceSummary, IgnoreURL           string
	OrganizerLabel                         string
	Origin                                 workspaceMailOrigin
	DetailURL, EditURL, RemoveURL, MailURL string
	RespondURL, NotifyURL                  string
	Guests                                 []attendeeView
	Color                                  int
	ResponseNote                           string
	ResponseNoteEnabled                    bool
	IgnoreRevision                         int64
	ScopeOccurrence, ScopeSeries           calendarDetailTarget
	EventDecline, SeriesDecline            calendarDeclineAction
	ReplyDelivery                          calendarReplyDelivery
	Reminder                               *calendarEventReminderView
	ConfirmRemove                          bool
	Actions                                bool
	ReadOnly                               bool
	Scope                                  calendarEventScope
}

type calendarPageView struct {
	Query                                                                  calendarQuery
	Display                                                                calendarDisplayPreferences
	Days                                                                   []calendarDayView
	Months                                                                 []calendarMonthView
	ViewOptions                                                            []calendarViewOption
	Sources                                                                []calendarSourceView
	SourceGroups                                                           []calendarSourceGroup
	SecondaryZones                                                         []calendarZoneChoice
	Identities                                                             []calendarIdentityView
	Event                                                                  *calendarDetail
	Editor                                                                 *calendarEditor
	Invitation                                                             *inviteView
	Title, CompactTitle, TimeZone, Error, Notice, EmptyMessage             string
	DeliveryNotice                                                         string
	BackURL, TodayURL, PreviousURL, NextURL, WeekURL, AgendaURL            string
	PreviousLabel, NextLabel, NewURL                                       string
	DisplayURL, DensityURL, LayoutURL, ZoneVisibilityURL, PrimaryZoneLabel string
	DensityOptions                                                         []calendarDensityOption
	ClockZone                                                              string
	ClockOffset                                                            int
	Hours                                                                  []string
	HourRows                                                               []calendarHourView
	WeekHeight, SlotMinutes, HourPixels, ColumnCount                       int
	WeekNumber, EndWeekNumber                                              int
	Weekdays                                                               []string
	HasEvents, HasAllDay, CanCreate                                        bool
	TimedGrid, MonthGrid, YearGrid, AgendaView                             bool
	OverlayError, DisplayError                                             bool

	Invitations                 *calendarInvitationList
	InvitationsURL, ScheduleURL string
	PendingInvitationCount      int
}

func calendarStatus(event calendar.Event) string {
	switch calendarStatusKey(event) {
	case "cancelled":
		return "Cancelled"
	case "accepted":
		return "Accepted"
	case "tentative":
		return "Maybe"
	case "declined":
		return "Declined"
	case "needs-action":
		return "Needs response"
	case "ignored":
		return "Ignored"
	case "delegated":
		return "Delegated"
	case "saved-copy":
		return "Saved without replying"
	case "pending":
		return "Invitations queued"
	case "failed":
		return "Invitations failed"
	case "uncertain":
		return "Delivery unconfirmed"
	}
	return ""
}

func calendarStatusKey(event calendar.Event) string {
	if event.Cancelled {
		return "cancelled"
	}
	switch event.Response {
	case "accepted", "tentative", "declined", "needs-action", "delegated", "ignored":
		return event.Response
	}
	if event.CanRespond || event.InvitationAttendee != "" {
		return "needs-action"
	}
	if event.MessageID != 0 && event.MailAccount == "" {
		return "saved-copy"
	}
	switch event.ScheduleStatus {
	case "pending", "failed", "uncertain":
		return event.ScheduleStatus
	}
	return ""
}

func calendarEventTime(event calendar.Event, loc *time.Location, date bool) string {
	start, end := eventDisplayTimes(event, loc)
	if event.AllDay {
		if !date {
			return "All day"
		}
		last := end.AddDate(0, 0, -1)
		if last.After(start) {
			return start.Format("Mon, 2 Jan") + " – " + last.Format("Mon, 2 Jan 2006") + " · All day"
		}
		return start.Format("Mon, 2 Jan 2006") + " · All day"
	}
	if date {
		if start.Format(calendarDateLayout) != end.Format(calendarDateLayout) {
			return start.Format("Mon, 2 Jan, 15:04") + " – " + end.Format("Mon, 2 Jan, 15:04 MST")
		}
		return start.Format("Mon, 2 Jan 2006 · 15:04") + "–" + end.Format("15:04 MST")
	}
	if start.Format(calendarDateLayout) != end.Format(calendarDateLayout) {
		return start.Format("2 Jan, 15:04") + " – " + end.Format("2 Jan, 15:04")
	}
	return start.Format("15:04") + "–" + end.Format("15:04")
}

func calendarSources(cals []calendar.Calendar, q calendarQuery) (views []calendarSourceView, byID map[int64]calendarSourceView) {
	checked := make(map[int64]bool, len(q.Sources))
	for _, id := range q.Sources {
		checked[id] = true
	}
	byID = make(map[int64]calendarSourceView, len(cals))
	for i, source := range cals {
		view := calendarSourceView{Calendar: source, Color: source.ColorIndex(i), Checked: !q.Filtered || checked[source.ID]}
		views = append(views, view)
		byID[source.ID] = view
	}
	return views, byID
}

// Lay out each group of overlapping events independently. Adjacent events can
// use the same column, and a busy morning never narrows the afternoon.
func layoutCalendarDay(cards []calendarCard) {
	for first := 0; first < len(cards); {
		lanes := []int{cards[first].DayEnd}
		cardLanes := []int{0}
		groupEnd := cards[first].DayEnd
		next := first + 1
		for ; next < len(cards) && cards[next].DayStart < groupEnd; next++ {
			card := cards[next]
			lane := 0
			for lane < len(lanes) && card.DayStart < lanes[lane] {
				lane++
			}
			if lane == len(lanes) {
				lanes = append(lanes, card.DayEnd)
			} else {
				lanes[lane] = card.DayEnd
			}
			cardLanes = append(cardLanes, lane)
			groupEnd = max(groupEnd, card.DayEnd)
		}
		width := 100.0 / float64(len(lanes))
		for i, lane := range cardLanes {
			card := &cards[first+i]
			top := float64(card.DayStart) * 100 / (24 * 60)
			height := float64(card.DayEnd-card.DayStart) * 100 / (24 * 60)
			// All interpolated values are calculated numbers, never CSS from an event.
			card.Style = template.CSS(fmt.Sprintf("--event-top:%.4f%%;--event-height:%.4f%%;--event-left:%.3f%%;--event-width:%.3f%%", top, height, float64(lane)*width, width)) //nolint:gosec
		}
		first = next
	}
}

func (s *Server) renderCalendarPage(w http.ResponseWriter, r *http.Request, q calendarQuery, ev *calendar.Event, editor *calendarEditor, confirmRemove bool, status int, problem string) {
	s.renderCalendarWorkspace(w, r, q, ev, editor, confirmRemove, status, problem, nil)
}

func (s *Server) renderCalendarWorkspace(w http.ResponseWriter, r *http.Request, q calendarQuery, ev *calendar.Event, editor *calendarEditor, confirmRemove bool, status int, problem string, invitation *inviteView) {
	layout := calendarLayoutFor(q.Layout)
	visible := layout.visible(q.Date, q.WeekStart)
	view := calendarPageView{Query: q, Editor: editor, Invitation: invitation, Error: problem}
	view.Display = calendarDisplayPreferences{
		TimeZone: q.TimeZone, SecondaryZones: q.SecondaryZones, Density: q.Density,
		SecondaryZonesPinned: q.SecondaryZonesPinned,
		WeekStart:            q.weekStartName(), WeekNumbers: q.WeekNumbers,
	}
	if problem != "" && r.Method == http.MethodPost && r.URL.Path == "/calendar/display" {
		view.Display = calendarWeekPreferences(r.PostForm, calendarDisplayFromValues(r.PostForm, view.Display))
		view.Display.Density = validCalendarDensity(view.Display.Density)
		view.Display.SecondaryZones = view.Display.SecondaryZones[:min(len(view.Display.SecondaryZones), calendarMaxSecondaryZones)]
		view.DisplayError = true
	}
	q.applyView(&view, layout, visible)
	view.ScheduleURL = view.BackURL
	if q.Invitations {
		view.Invitations = &calendarInvitationList{}
	}
	notice := r.URL.Query().Get("notice")
	switch notice {
	case "response-pending", "schedule-failed", "response-failed", "schedule-uncertain", "response-uncertain":
		view.DeliveryNotice = calendarNotice(notice)
	default:
		view.Notice = calendarNotice(notice)
	}
	cals, calErr := s.calendar.Calendars(r.Context())
	fragment := calendarFragment(r)
	overlay := fragment == calendarOverlayTemplate || fragment == calendarRemovalTemplate
	var byID map[int64]calendarSourceView
	view.Sources, byID = calendarSources(cals, q)
	origins := s.workspaceOrigins("calendar")
	for i := range view.Sources {
		source := &view.Sources[i]
		source.Origin = origins.find(source.ConnectionAccount, source.ConnectionHost, source.ConnectionLogin)
		byID[source.ID] = *source
		view.CanCreate = view.CanCreate || source.CanAddEvents()
	}
	var events []calendar.Event
	var eventErr error
	if !overlay {
		var schedule calendar.Schedule
		var mailInvitations []calendar.PendingInvitation
		if q.Invitations {
			schedule, eventErr = s.calendar.CalendarSchedule(r.Context(), time.Time{}, time.Time{})
		} else {
			schedule, eventErr = s.calendarEventsForRange(r, visible, q)
		}
		if eventErr == nil {
			mailInvitations, eventErr = s.calendar.CalendarMailInvitations(r.Context())
		}
		ignored, err := s.store.IgnoredCalendarInvitations(r.Context())
		eventErr = errors.Join(eventErr, err)
		events = calendarWorkspaceInvitations(&view, schedule, mailInvitations, visible, byID, origins, ignored)
		view.SourceGroups = calendarSourceGroups(view.Sources, s.accounts(), origins)
	}
	if problem == "" && (calErr != nil || eventErr != nil) {
		view.Error = "Couldn’t load the calendar. Try refreshing."
		if q.Invitations {
			view.Error = "Couldn’t load invitations. Try refreshing."
		}
		status = http.StatusInternalServerError
	}
	requestedPage := q.InvitationPage
	q = view.Query
	view.InvitationsURL = q.invitationPath(calendarInvitationsPath)
	if q.Invitations {
		view.BackURL = view.InvitationsURL
		if status == http.StatusOK && q.InvitationPage != requestedPage {
			// An action can empty the last page. Keep the address and the
			// rendered page in sync while still showing the action's notice.
			if calendarFragment(r) == calendarBodyTemplate {
				w.Header().Set("HX-Replace-Url", view.InvitationsURL)
			} else if r.Method == http.MethodGet && r.URL.Path == calendarInvitationsPath {
				// #nosec G710 -- the path is a fixed same-origin route and invitationPath encodes all query values.
				http.Redirect(w, r, q.invitationPath(calendarInvitationsPath, "notice", r.URL.Query().Get("notice")), http.StatusFound)
				return
			}
		}
	}
	if editor != nil {
		view.Identities = s.calendarIdentities()
		if ev != nil {
			editor.OrganizerLabel = calendarOrganizerLabel(*ev, byID[ev.CalendarID].Name)
		}
		s.prepareCalendarEditorReminder(r, editor, ev)
		if r.Method == http.MethodGet {
			defaults := s.calendarEventDefaults(cals, view.Identities)
			if !editor.Editing {
				editor.CalendarID = defaults.CalendarID
			}
			if editor.Identity == "" {
				editor.Identity = defaults.Identity
			}
		}
	}
	var activeID int64
	if ev != nil {
		activeID = ev.ID
		detail := *ev
		detail.Description = strings.TrimSpace(detail.Description)
		if detail.Title == "" {
			detail.Title = "Untitled event"
		}
		action := ""
		if confirmRemove {
			action = "/remove"
		} else if q.EventActions {
			action = "/actions"
		}
		view.Event = &calendarDetail{
			Event: detail, CalendarName: byID[ev.CalendarID].Name, Origin: byID[ev.CalendarID].Origin, ConfirmRemove: confirmRemove,
			OrganizerLabel: calendarOrganizerLabel(detail, byID[ev.CalendarID].Name),
			ReadOnly:       !byID[ev.CalendarID].Writable, Color: byID[ev.CalendarID].Color,
			Time: calendarEventTime(detail, q.displayLocation(), true), Status: calendarStatus(detail), StatusKey: calendarStatusKey(detail),
			ReplyDelivery: calendarReplyState(q, detail),
			DetailURL:     q.eventURL(ev.ID, "", q.Occurrence), EditURL: q.eventURL(ev.ID, "/edit", q.Occurrence),
			RemoveURL: q.eventURL(ev.ID, "/remove", q.Occurrence), RespondURL: q.eventURL(ev.ID, "/respond", q.Occurrence),
			NotifyURL: q.eventURL(ev.ID, "/notify", q.Occurrence), Scope: q.eventScope(detail, action), Actions: q.EventActions,
		}
		if editor == nil && !confirmRemove {
			s.prepareCalendarDetail(r, q, view.Event)
		}
		if editor == nil && !confirmRemove && !q.EventActions {
			view.Event.Reminder = s.calendarEventReminder(r, q, detail)
		}
		retry := problem != "" && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/respond")
		if retry {
			view.Event.ResponseNoteEnabled = r.PostFormValue("note_enabled") == "1" ||
				(r.PostFormValue("note_toggle") == "" && r.PostFormValue("note") != "")
			if view.Event.ResponseNoteEnabled {
				view.Event.ResponseNote = r.PostFormValue("note")
			}
		}
		view.Event.calendarInviteeActions = s.inviteeActions(detail.Organizer, detail.Attendees, q.eventURL(ev.ID, "/email-invitees", q.Occurrence))
		var msg *store.Message
		for _, guest := range detail.GuestResponses {
			view.Event.Guests = append(view.Event.Guests, attendeeView{Name: guest.Name, Email: guest.Address, Response: calendarResponse(guest.Response)})
		}
		messageID := ev.MessageID
		if messageID == 0 && detail.CanRespond && editor == nil && !confirmRemove {
			messageID = s.calendarInvitationMessage(r, detail)
		}
		if messageID > 0 {
			if view.Event.Origin.Account == "" {
				view.Event.Origin = origins.accounts[ev.MailAccount]
			}
			msg, _ = s.store.MessageByID(messageID)
			if msg != nil {
				view.Event.MailURL = fmt.Sprintf("/?m=%d&src=%d", msg.ID, msg.FolderID)
			}
		}
		if detail.CanRespond {
			view.Event.ReplyOptions = s.calendarReplyOptions(r, msg, detail.InvitationAttendee, nil, 0, retry)
		}
	}
	if !overlay && !q.Invitations {
		view.Days, view.HasEvents, view.HasAllDay = calendarDays(events, q, visible, byID, activeID)
		view.Months = calendarMonthViews(view.Days, q, layout)
		if view.TimedGrid {
			view.Hours, view.HourRows = calendarHours(visible, q)
			view.WeekHeight = len(view.Hours) * view.HourPixels
			for i := range view.Days {
				layoutCalendarDay(view.Days[i].Timed)
			}
		}
	}
	view.OverlayError = overlay && status >= http.StatusBadRequest && view.Event == nil && view.Editor == nil
	csrf := ""
	if invitation == nil {
		csrf = auth.EnsureCSRF(w, r, s.secure)
	} else {
		csrf = invitation.CSRF
	}
	s.renderCalendarResponse(w, r, status, view, csrf)
}

func (s *Server) calendarEventsForRange(r *http.Request, visible calendarRange, q calendarQuery) (calendar.Schedule, error) {
	loc := q.displayLocation()
	// Include adjacent dates for all-day events near an offset transition.
	// Calendar cards still show only events in the requested civil range.
	return s.calendar.CalendarSchedule(r.Context(),
		calendarDateBoundary(visible.Start.AddDate(0, 0, -1), loc),
		calendarDateBoundary(visible.End.AddDate(0, 0, 1), loc))
}

func calendarOrganizerLabel(event calendar.Event, calendarName string) string {
	switch {
	case event.SharedOrganizer && calendarName != "":
		return calendarName + " calendar"
	case event.OrganizerName != "":
		return event.OrganizerName
	default:
		return event.Organizer
	}
}

func calendarNotice(notice string) string {
	switch notice {
	case "display-saved":
		return "Display settings saved."
	case "saved":
		return "Event saved."
	case "moved":
		return "Event moved to the selected calendar."
	case "time-updated":
		return "Event time updated."
	case "time-updated-quietly":
		return "Event time updated without notifying guests."
	case "sent":
		return "Event saved and invitations sent."
	case "scheduled":
		return "Event saved. Invitation delivery is pending."
	case "removed":
		return "Event removed."
	case "cancelled":
		return "Event cancelled. Invitees will be notified."
	case "accepted", "tentative", "declined":
		return "Response recorded."
	case "decline-hidden":
		return "Hidden from your calendar. Your decline is still recorded."
	case "decline-shown":
		return "Declined invitation shown on your calendar."
	case "invite-ignored":
		return "Invitation ignored. No response sent."
	case "invite-restored":
		return "Invitation moved back to Needs a response."
	case "response-pending":
		return "Sending response…"
	case "schedule-failed":
		return "Event saved. Guests could not be notified."
	case "response-failed":
		return "Couldn’t send your response."
	case "schedule-uncertain", "response-uncertain":
		return "The mail server may have accepted the message. Delivery could not be confirmed."
	}
	return ""
}

func calendarError(err error, fallback string) (int, string) {
	switch {
	case errors.Is(err, calendar.ErrNotFound):
		return http.StatusNotFound, "This event is no longer available."
	case errors.Is(err, calendar.ErrNoWritableCalendar):
		return http.StatusForbidden, "Connect a writable calendar to add events."
	case errors.Is(err, calendar.ErrReadOnly):
		return http.StatusForbidden, "You don’t have permission to change this event."
	case errors.Is(err, calendar.ErrConflict):
		return http.StatusConflict, "This event changed elsewhere. Reload it before trying again."
	case errors.Is(err, calendar.ErrInvalid):
		if message, ok := strings.CutPrefix(err.Error(), calendar.ErrInvalid.Error()+": "); ok {
			return http.StatusUnprocessableEntity, message
		}
		return http.StatusUnprocessableEntity, fallback
	default:
		return http.StatusBadGateway, fallback
	}
}

func (s *Server) handleCalendarPage(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	if calendarFragment(r) == calendarBodyTemplate && len(r.URL.Query()["source"]) > 1 {
		path := q.path(r.URL.Path)
		if q.Invitations {
			path = q.invitationPath(calendarInvitationsPath)
		}
		w.Header().Set("HX-Replace-Url", path)
	}
	s.renderCalendarPage(w, r, q, nil, nil, false, http.StatusOK, "")
}

func (s *Server) calendarEventFor(r *http.Request) (calendar.Event, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		return calendar.Event{}, calendar.ErrNotFound
	}
	if occurrence := calendarOccurrence(r); occurrence != "" {
		return s.calendar.EventOccurrence(r.Context(), id, occurrence)
	}
	return s.calendar.Event(r.Context(), id)
}

func (s *Server) showCalendarEvent(w http.ResponseWriter, r *http.Request, confirmRemove bool) {
	q := s.calendarQueryFor(r)
	ev, err := s.calendarEventFor(r)
	if err != nil {
		status, problem := calendarError(err, "Couldn’t load this event.")
		s.renderCalendarPage(w, r, q, nil, nil, false, status, problem)
		return
	}
	if !q.Invitations && r.URL.Query().Get("date") == "" {
		start, _ := eventDisplayTimes(ev, q.displayLocation())
		q = q.forDate(start)
	}
	if confirmRemove && !ev.CanDelete {
		s.renderCalendarPage(w, r, q, &ev, nil, false, http.StatusForbidden, "You don’t have permission to remove this event.")
		return
	}
	s.renderCalendarPage(w, r, q, &ev, nil, confirmRemove, http.StatusOK, "")
}

func (s *Server) handleCalendarEvent(w http.ResponseWriter, r *http.Request) {
	s.showCalendarEvent(w, r, false)
}

func (s *Server) handleCalendarActions(w http.ResponseWriter, r *http.Request) {
	if calendarFragment(r) != "" {
		w.Header().Set("HX-Push-Url", "false")
	}
	s.showCalendarEvent(w, r, false)
}

func (s *Server) handleCalendarRemove(w http.ResponseWriter, r *http.Request) {
	s.showCalendarEvent(w, r, true)
}

func (s *Server) handleCalendarNew(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	ev := calendarSelection(q, r.URL.Query())
	editor := calendarEditorFor(q, ev)
	s.renderCalendarPage(w, r, q, nil, &editor, false, http.StatusOK, "")
}

func (s *Server) handleCalendarEdit(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	ev, err := s.calendarEventFor(r)
	if err != nil {
		status, problem := calendarError(err, "Couldn’t open this event for editing.")
		s.renderCalendarPage(w, r, q, nil, nil, false, status, problem)
		return
	}
	if !ev.CanEdit {
		s.renderCalendarPage(w, r, q, &ev, nil, false, http.StatusForbidden, "You don’t have permission to edit this event.")
		return
	}
	editor := calendarEditorFor(q, ev)
	s.renderCalendarPage(w, r, q, &ev, &editor, false, http.StatusOK, "")
}

func calendarEditorFor(q calendarQuery, ev calendar.Event) calendarEditor {
	zone := q.displayLocation()
	if ev.TimeZone != "" {
		if loc, err := time.LoadLocation(ev.TimeZone); err == nil {
			zone = loc
		} else if loc := ev.Start.Location(); loc != time.Local {
			zone = loc
			ev.TimeZone = loc.String()
		} else {
			ev.TimeZone = ""
		}
	}
	start, end := eventDisplayTimes(ev, zone)
	if ev.AllDay {
		end = end.AddDate(0, 0, -1)
	}
	action := q.path("/calendar/events")
	removeURL, reminderURL := "", ""
	var scope calendarEventScope
	if ev.ID != 0 {
		action = q.eventURL(ev.ID, "", q.Occurrence)
		reminderURL = q.eventURL(ev.ID, "/reminder", q.Occurrence)
		if ev.CanDelete {
			removeURL = q.eventURL(ev.ID, "/remove", q.Occurrence)
		}
		scope = q.eventScope(ev, "/edit")
	}
	return calendarEditor{
		Title: ev.Title, Description: ev.Description, Location: ev.Location,
		TimeZone: ev.TimeZone, Attendees: strings.Join(ev.Attendees, ", "), Identity: ev.Organizer,
		StartDate: start.Format(calendarDateLayout), EndDate: end.Format(calendarDateLayout),
		StartTime: start.Format("15:04"), EndTime: end.Format("15:04"),
		Revision: ev.Revision, CalendarID: ev.CalendarID, OriginalCalendarID: ev.CalendarID,
		AllDay: ev.AllDay, Recurring: ev.Recurring, Editing: ev.ID != 0, CanMove: ev.CanMove,
		CanNotifyCancellation: ev.CanNotifyCancellation,
		Action:                action, RemoveURL: removeURL,
		HasExistingGuests: len(ev.Attendees) > 0, ProviderSchedules: ev.ProviderSchedules, IdentityLocked: ev.Organizer != "",
		Repeat: calendarRepeatFor(ev, zone), Scope: scope,
		Reminder: calendarEditorReminderView{
			calendarReminderView: calendarReminderView{CanInherit: ev.SeriesID != 0 && ev.Occurrence != ""},
			Original:             "[]",
			Action:               reminderURL,
		},
	}
}

func readCalendarEditor(r *http.Request, editor calendarEditor) calendarEditor {
	editor.Title = r.PostFormValue("title")
	editor.Description = r.PostFormValue("description")
	editor.Location = r.PostFormValue("location")
	editor.TimeZone = strings.TrimSpace(r.PostFormValue("timezone"))
	editor.Attendees = r.PostFormValue("attendees")
	editor.Identity = r.PostFormValue("identity")
	editor.StartDate = r.PostFormValue("start_date")
	editor.EndDate = r.PostFormValue("end_date")
	editor.StartTime = r.PostFormValue("start_time")
	editor.EndTime = r.PostFormValue("end_time")
	editor.AllDay = r.PostFormValue("all_day") == "1"
	editor.Repeat = readCalendarRepeat(r, editor.Repeat)
	readCalendarEditorReminder(r, &editor.Reminder)
	if value := r.PostFormValue("calendar"); !editor.Editing || value != "" {
		editor.CalendarID, _ = strconv.ParseInt(value, 10, 64)
	}
	if editor.Editing {
		editor.Revision, _ = strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
	}
	return editor
}

func (s *Server) calendarEditorEvent(q calendarQuery, editor calendarEditor, ev calendar.Event) (calendar.Event, error) {
	if strings.TrimSpace(editor.Title) == "" {
		return ev, errors.New("enter a title")
	}
	if editor.CalendarID <= 0 {
		return ev, errors.New("choose a calendar")
	}
	zone := q.displayLocation()
	if editor.TimeZone != "" {
		var err error
		zone, err = time.LoadLocation(editor.TimeZone)
		if err != nil {
			return ev, errors.New("enter a time zone such as Europe/Zurich")
		}
	}
	if editor.AllDay {
		zone = time.UTC
	}
	start, end, err := calendarEditorTimes(editor, zone, ev)
	if err != nil {
		return ev, err
	}
	addresses, err := calendarGuestAddresses(editor.Attendees)
	if err != nil {
		return ev, err
	}
	if !editor.Scope.Single {
		raw := ev.RecurrenceRule
		if editor.AllDay != ev.AllDay && editor.Repeat.Frequency != "custom" {
			raw = ""
		}
		original := calendarRepeatFor(ev, zone)
		repeat := calendarRepeatAtNewStart(editor.Repeat, original, ev, start, zone)
		rule, err := calendarRepeatRule(repeat, original, raw, start, zone, editor.AllDay)
		if err != nil {
			return ev, err
		}
		ev.ClearRecurrence = editor.Repeat.Frequency == "none" && ev.Recurring
		ev.RecurrenceRule = rule
	} else {
		ev.RecurrenceRule = ""
	}
	if ev.Organizer == "" && len(addresses) > 0 && editor.Identity != "" {
		account, ok := s.accountForAddress(editor.Identity)
		if !ok {
			return ev, errors.New("choose one of your mail addresses to send as")
		}
		ev.MailAccount = account.Name
		ev.Organizer = editor.Identity
	}
	ev.CalendarID = editor.CalendarID
	ev.Revision = editor.Revision
	ev.Title, ev.Description, ev.Location = strings.TrimSpace(editor.Title), editor.Description, editor.Location
	ev.Start, ev.End, ev.TimeZone, ev.AllDay = start, end, editor.TimeZone, editor.AllDay
	ev.Attendees = addresses
	if !ev.AllDay && ev.TimeZone == "" && ev.ID == 0 && ev.RecurrenceRule != "" {
		ev.TimeZone = zone.String()
	}
	return ev, nil
}

func calendarEditorTimes(editor calendarEditor, zone *time.Location, existing calendar.Event) (time.Time, time.Time, error) {
	layout := calendarDateLayout
	startText, endText := editor.StartDate, editor.EndDate
	if !editor.AllDay {
		layout += " 15:04"
		startText += " " + editor.StartTime
		endText += " " + editor.EndTime
	}
	start, startErr := time.ParseInLocation(layout, startText, zone)
	end, endErr := time.ParseInLocation(layout, endText, zone)
	if startErr != nil || endErr != nil || start.Format(layout) != startText || end.Format(layout) != endText ||
		start.Year() < 2 || end.Year() > 9998 {
		return time.Time{}, time.Time{}, errors.New("enter valid start and end dates and times")
	}
	if editor.AllDay {
		end = end.AddDate(0, 0, 1)
	} else if existing.ID > 0 && !existing.AllDay {
		// Keep each unchanged instant, including its offset when an hour repeats.
		if old := existing.Start.In(zone); old.Format(layout) == startText {
			start = old
		}
		if old := existing.End.In(zone); old.Format(layout) == endText {
			end = old
		}
	}
	if !end.After(start) {
		return time.Time{}, time.Time{}, errors.New("the end must be after the start")
	}
	return start, end, nil
}

func calendarGuestAddresses(raw string) ([]string, error) {
	raw = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(raw), ","))
	if raw == "" {
		return nil, nil
	}
	addresses, err := mail.ParseAddressList(raw)
	if err != nil {
		return nil, errors.New("enter guest email addresses separated by commas")
	}
	seen := make(map[string]bool, len(addresses))
	result := make([]string, 0, len(addresses))
	for _, addr := range addresses {
		key := strings.ToLower(addr.Address)
		if !seen[key] {
			seen[key] = true
			result = append(result, addr.Address)
		}
	}
	return result, nil
}

func (s *Server) handleCalendarSave(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	var existing calendar.Event
	if chi.URLParam(r, "id") != "" {
		var err error
		existing, err = s.calendarEventFor(r)
		if err != nil {
			status, problem := calendarError(err, "Couldn’t load this event.")
			s.renderCalendarPage(w, r, q, nil, nil, false, status, problem)
			return
		}
		if !existing.CanEdit {
			s.renderCalendarPage(w, r, q, &existing, nil, false, http.StatusForbidden, "You don’t have permission to edit this event.")
			return
		}
	}
	editor := readCalendarEditor(r, calendarEditorFor(q, existing))
	if editor.Editing && staleCalendarForm(r, existing) {
		s.renderCalendarPage(w, r, q, nil, &editor, false, http.StatusConflict, "This event changed. Reopen the editor before saving.")
		return
	}
	ev, err := s.calendarEditorEvent(q, editor, existing)
	if err != nil {
		reason := err.Error()
		s.renderCalendarPage(w, r, q, nil, &editor, false, http.StatusUnprocessableEntity, strings.ToUpper(reason[:1])+reason[1:]+".")
		return
	}
	notify := r.PostFormValue("notify") == "1" && (len(ev.Attendees) > 0 || editor.HasExistingGuests)
	if notify && ev.MailAccount == "" && !ev.ProviderSchedules {
		s.renderCalendarPage(w, r, q, nil, &editor, false, http.StatusUnprocessableEntity, "Choose a sending address for your invitations.")
		return
	}
	reminder, err := calendarEditorReminder(r, editor, q.displayLocation().String())
	if err != nil {
		status, problem := calendarError(err, "Couldn’t save this email reminder.")
		s.renderCalendarPage(w, r, q, nil, &editor, false, status, problem)
		return
	}
	var saved calendar.Event
	if reminder != nil {
		saved, err = s.calendar.SaveEventWithReminders(r.Context(), ev, notify, *reminder)
	} else {
		saved, err = s.calendar.SaveEvent(r.Context(), ev, notify)
	}
	switch {
	case err != nil && saved.ID != 0 && notify && (saved.ScheduleStatus == "failed" || saved.ScheduleStatus == "pending"):
		s.redirectCalendarEvent(w, r, q, saved, "schedule-failed")
	case err != nil:
		status, problem := calendarError(err, "Couldn’t save this event.")
		s.renderCalendarPage(w, r, q, nil, &editor, false, status, problem)
	case existing.ID != 0 && existing.CalendarID != saved.CalendarID:
		if q.Filtered && !slices.Contains(q.Sources, saved.CalendarID) {
			q.Sources = append(q.Sources, saved.CalendarID)
		}
		notice := "moved"
		if notify {
			notice = calendarDeliveryNotice(saved)
		}
		s.redirectCalendarEvent(w, r, q, saved, notice)
	case notify:
		s.redirectCalendarEvent(w, r, q, saved, calendarDeliveryNotice(saved))
	default:
		s.redirectCalendarEvent(w, r, q, saved, "saved")
	}
}

func calendarDeliveryNotice(ev calendar.Event) string {
	switch ev.ScheduleStatus {
	case "pending":
		return "scheduled"
	case "failed":
		return "schedule-failed"
	case "uncertain":
		return "schedule-uncertain"
	default:
		return "sent"
	}
}

func (s *Server) redirectCalendarEvent(w http.ResponseWriter, r *http.Request, q calendarQuery, ev calendar.Event, notice string) {
	start, _ := eventDisplayTimes(ev, q.displayLocation())
	if !q.Invitations && !start.IsZero() {
		q = q.forDate(start)
	}
	s.finishCalendarPost(w, r, q, calendarEventPath(ev.ID), notice)
}

func (s *Server) handleCalendarDelete(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	ev, err := s.calendarEventFor(r)
	if err != nil {
		status, problem := calendarError(err, "Couldn’t load this event.")
		s.renderCalendarPage(w, r, q, nil, nil, false, status, problem)
		return
	}
	if staleCalendarForm(r, ev) {
		s.renderCalendarPage(w, r, q, &ev, nil, ev.CanDelete, http.StatusConflict, "This event changed. Review it before removing it.")
		return
	}
	notify := r.PostFormValue("notify") == "1"
	if err := s.calendar.DeleteEventOccurrence(r.Context(), ev.ID, ev.Revision, q.Occurrence, notify); err != nil {
		status, problem := calendarError(err, "Couldn’t remove this event or notify its guests.")
		s.renderCalendarPage(w, r, q, &ev, nil, ev.CanDelete, status, problem)
		return
	}
	notice := "removed"
	if notify {
		notice = "cancelled"
	}
	s.finishCalendarPost(w, r, q, "/calendar", notice)
}

func (s *Server) handleCalendarNotify(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	ev, err := s.calendarEventFor(r)
	if err != nil {
		status, problem := calendarError(err, "Couldn’t load this event.")
		s.renderCalendarPage(w, r, q, nil, nil, false, status, problem)
		return
	}
	if staleCalendarForm(r, ev) {
		s.renderCalendarPage(w, r, q, &ev, nil, false, http.StatusConflict, "This event changed. Review it before notifying guests.")
		return
	}
	if !ev.CanEdit || ev.Cancelled || len(ev.Attendees) == 0 || (ev.MailAccount == "" && !ev.ProviderSchedules) {
		s.renderCalendarPage(w, r, q, &ev, nil, false, http.StatusUnprocessableEntity, "Add guests and a sending address to an active event.")
		return
	}
	if ev.ScheduleStatus == "pending" || ev.ScheduleStatus == "uncertain" {
		s.redirectCalendarEvent(w, r, q, ev, calendarDeliveryNotice(ev))
		return
	}
	var saved calendar.Event
	if ev.ScheduleStatus == "failed" && (q.Occurrence == "" || ev.RecurrenceID != "") {
		saved, err = s.calendar.RetryScheduling(r.Context(), ev.ID, ev.Revision)
	} else {
		if q.Occurrence != "" {
			ev.RecurrenceRule = ""
		}
		saved, err = s.calendar.SaveEvent(r.Context(), ev, true)
	}
	if err != nil {
		if saved.ID != 0 && (saved.ScheduleStatus == "failed" || saved.ScheduleStatus == "pending") {
			s.redirectCalendarEvent(w, r, q, saved, "schedule-failed")
			return
		}
		status, problem := calendarError(err, "Couldn’t notify the guests.")
		s.renderCalendarPage(w, r, q, &ev, nil, false, status, problem)
		return
	}
	s.redirectCalendarEvent(w, r, q, saved, calendarDeliveryNotice(saved))
}

func (s *Server) handleCalendarRespond(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	ev, err := s.calendarEventFor(r)
	if err != nil {
		status, problem := calendarError(err, "Couldn’t load this event.")
		s.renderCalendarPage(w, r, q, nil, nil, false, status, problem)
		return
	}
	if staleCalendarForm(r, ev) {
		s.renderCalendarPage(w, r, q, &ev, nil, false, http.StatusConflict, "This event changed. Review it before responding.")
		return
	}
	rawResponse, scope, _ := strings.Cut(r.PostFormValue("response"), ":")
	response := calendarResponse(rawResponse)
	if response == "" {
		s.renderCalendarPage(w, r, q, &ev, nil, false, http.StatusUnprocessableEntity, "Choose Accept, Maybe, or Decline.")
		return
	}
	options, err := calendarResponseOptions(r)
	targetID, targetOccurrence, revision, targetErr := s.calendarRSVPTarget(r, q, ev, scope)
	if err == nil {
		err = targetErr
	}
	var saved calendar.Event
	if err == nil {
		options.ExpectedRevision = revision
		saved, err = s.calendar.RespondWithOptions(r.Context(), targetID, targetOccurrence, response, options)
	}
	if err != nil && (saved.ID == 0 || saved.Response != response) {
		status, problem := calendarError(err, "Couldn’t send this response.")
		s.renderCalendarPage(w, r, q, &ev, nil, false, status, problem)
		return
	}
	if scope != "" {
		if scope == "series" && ev.Occurrence != "" {
			q.OccurrenceFrom = ev.Occurrence
		}
		q.Occurrence = targetOccurrence
	}
	if calendarFragment(r) == calendarOverlayTemplate {
		if scope != "" {
			w.Header().Set("HX-Replace-Url", q.eventURL(saved.ID, "", q.Occurrence))
		} else {
			w.Header().Set("HX-Push-Url", "false")
		}
		if q.Invitations {
			// Refresh the list and its badge while keeping the response in view.
			w.Header().Set("HX-Retarget", "#calendar-body")
			w.Header().Set("HX-Reswap", "outerHTML show:none")
			r = r.Clone(r.Context())
			r.Header.Set("HX-Target", "calendar-body")
		}
		s.renderCalendarPage(w, r, q, &saved, nil, false, http.StatusOK, "")
		return
	}
	http.Redirect(w, r, q.eventURL(saved.ID, "", q.Occurrence), http.StatusSeeOther)
}

func (s *Server) handleCalendarPendingResponse(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	q.Invitations = true
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	msg, err := s.store.MessageByID(id)
	if err == nil && msg == nil {
		err = calendar.ErrNotFound
	}
	response := calendarResponse(r.PostFormValue("response"))
	if response == "" {
		s.renderCalendarPage(w, r, q, nil, nil, false, http.StatusUnprocessableEntity, "Choose Accept, Maybe, or Decline.")
		return
	}
	var saved calendar.Event
	if err == nil {
		var options calendar.ResponseOptions
		options, err = calendarResponseOptions(r)
		if err == nil {
			saved, err = s.calendar.RespondToMessageWithOptions(r.Context(), msg, q.Occurrence, response, options)
		}
	}
	if err != nil {
		status, problem := calendarError(err, "Couldn’t respond to this invitation.")
		s.renderCalendarPage(w, r, q, nil, nil, false, status, problem)
		return
	}
	s.redirectCalendarEvent(w, r, q, saved, calendarResponseNotice(saved, response))
}

func calendarResponseNotice(event calendar.Event, response string) string {
	switch event.ScheduleStatus {
	case "pending":
		return "response-pending"
	case "failed":
		return "response-failed"
	case "uncertain":
		return "response-uncertain"
	}
	return response
}

func staleCalendarForm(r *http.Request, event calendar.Event) bool {
	revision, err := strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
	return err != nil || revision != event.Revision
}

func calendarResponse(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "accept", "accepted":
		return "accepted"
	case "maybe", "tentative":
		return "tentative"
	case "decline", "declined":
		return "declined"
	}
	return ""
}
