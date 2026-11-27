// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/mail"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/calendar"
)

func (s *Server) mountCalendarRoutes(r chi.Router) {
	r.Get("/calendar", s.handleCalendarPage)
	r.Get("/calendar/events/new", s.handleCalendarNew)
	r.Post("/calendar/events", s.handleCalendarSave)
	r.Get("/calendar/events/{id}", s.handleCalendarEvent)
	r.Post("/calendar/events/{id}", s.handleCalendarSave)
	r.Get("/calendar/events/{id}/edit", s.handleCalendarEdit)
	r.Get("/calendar/events/{id}/remove", s.handleCalendarRemove)
	r.Post("/calendar/events/{id}/remove", s.handleCalendarDelete)
	r.Post("/calendar/events/{id}/respond", s.handleCalendarRespond)
	r.Post("/calendar/events/{id}/notify", s.handleCalendarNotify)
	r.Post("/calendar/invitations/{id}/respond", s.handleCalendarPendingResponse)
	r.Get("/messages/{id}/invite", s.handleInvite)
	r.Post("/messages/{id}/rsvp", s.handleRSVP)
	r.Post("/messages/{id}/calendar-copy", s.handleCalendarCopy)
}

const calendarDateLayout = "2006-01-02"

type calendarQuery struct {
	Date       time.Time
	Layout     string
	Sources    []int64
	Filtered   bool
	Occurrence string
}

func calendarQueryFor(r *http.Request) calendarQuery {
	query := r.URL.Query()
	loc := time.Local
	date, err := time.ParseInLocation(calendarDateLayout, query.Get("date"), loc)
	if err != nil || date.Year() < 2 || date.Year() > 9998 {
		date = calendarDay(time.Now().In(loc), loc)
	}
	q := calendarQuery{Date: date, Layout: "week", Filtered: query.Get("filter") == "1"}
	if query.Get("view") == "agenda" {
		q.Layout = "agenda"
	}
	if occurrence, err := strconv.ParseInt(query.Get("occurrence"), 10, 64); err == nil {
		q.Occurrence = strconv.FormatInt(occurrence, 10)
	}
	for _, raw := range query["source"] {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			q.Sources = append(q.Sources, id)
		}
	}
	return q
}

func (q calendarQuery) path(path string, extra ...string) string {
	values := make(url.Values)
	values.Set("date", q.Date.Format(calendarDateLayout))
	if q.Layout != "week" {
		values.Set("view", q.Layout)
	}
	if q.Filtered {
		values.Set("filter", "1")
		for _, id := range q.Sources {
			values.Add("source", strconv.FormatInt(id, 10))
		}
	}
	for i := 0; i+1 < len(extra); i += 2 {
		if extra[i+1] != "" {
			values.Set(extra[i], extra[i+1])
		}
	}
	return path + "?" + values.Encode()
}

func (q calendarQuery) forDate(date time.Time) calendarQuery {
	q.Date = date
	return q
}

func (q calendarQuery) forLayout(layout string) calendarQuery {
	q.Layout = layout
	return q
}

func calendarDay(t time.Time, loc *time.Location) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

func calendarWeek(date time.Time) time.Time {
	return date.AddDate(0, 0, -(int(date.Weekday())+6)%7)
}

func eventDisplayTimes(event calendar.Event, loc *time.Location) (time.Time, time.Time) {
	if event.AllDay {
		// DATE values represent civil dates, independent of the display zone.
		return calendarDay(event.Start, loc), calendarDay(event.End, loc)
	}
	return event.Start.In(loc), event.End.In(loc)
}

func calendarEventPath(id int64) string {
	return "/calendar/events/" + strconv.FormatInt(id, 10)
}

func calendarEventLink(q calendarQuery, ev calendar.Event) string {
	occurrence := ""
	if ev.Recurring {
		occurrence = strconv.FormatInt(ev.Start.Unix(), 10)
	}
	return q.path(calendarEventPath(ev.ID), "occurrence", occurrence)
}

type calendarSourceView struct {
	calendar.Calendar
	Checked bool
	Color   int
}

type calendarCard struct {
	calendar.Event
	CalendarName string
	URL          string
	Time         string
	Status       string
	Color        int
	Selected     bool
	DayStart     int
	DayEnd       int
	Style        template.CSS
}

type calendarDayView struct {
	Date   time.Time
	Label  string
	Today  bool
	Agenda []calendarCard
	AllDay []calendarCard
	Timed  []calendarCard
}

type calendarIdentityView struct {
	Address string
	Label   string
}

type calendarEditor struct {
	Title, Description, Location, TimeZone, Attendees string
	StartDate, EndDate, StartTime, EndTime            string
	Identity, Action, CancelURL                       string
	CalendarID, Revision                              int64
	AllDay, Recurring, Editing                        bool
	HasExistingGuests                                 bool
	ProviderSchedules                                 bool
}

type calendarDetail struct {
	calendar.Event
	CalendarName, Time, Status  string
	EditURL, RemoveURL, MailURL string
	RespondURL, NotifyURL       string
	Guests                      []attendeeView
	ConfirmRemove               bool
	ReadOnly                    bool
}

type calendarPendingCard struct {
	Title, When, Organizer, RespondURL, MailURL string
}

type calendarPageView struct {
	Query                                                       calendarQuery
	Days                                                        []calendarDayView
	Sources                                                     []calendarSourceView
	Identities                                                  []calendarIdentityView
	Invitations                                                 []calendarPendingCard
	Event                                                       *calendarDetail
	Editor                                                      *calendarEditor
	Title, TimeZone, Error, Notice                              string
	BackURL, TodayURL, PreviousURL, NextURL, WeekURL, AgendaURL string
	NewURL                                                      string
	Hours                                                       []string
	WeekHeight                                                  int
	HasEvents, HasAllDay, CanCreate                             bool
	MoreInvitations                                             bool
}

func calendarStatus(event calendar.Event) string {
	if event.Cancelled {
		return "Cancelled"
	}
	switch event.Response {
	case "accepted", "tentative", "declined":
		return partStatHuman(event.Response)
	case "needs-action":
		return "Needs response"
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

func calendarWeekTitle(start time.Time) string {
	end := start.AddDate(0, 0, 6)
	switch {
	case start.Year() != end.Year():
		return start.Format("2 Jan 2006") + " – " + end.Format("2 Jan 2006")
	case start.Month() != end.Month():
		return start.Format("2 Jan") + " – " + end.Format("2 Jan 2006")
	default:
		return start.Format("2") + "–" + end.Format("2 January 2006")
	}
}

func calendarSources(cals []calendar.Calendar, q calendarQuery) (views []calendarSourceView, byID map[int64]calendarSourceView) {
	checked := make(map[int64]bool, len(q.Sources))
	for _, id := range q.Sources {
		checked[id] = true
	}
	byID = make(map[int64]calendarSourceView, len(cals))
	for i, source := range cals {
		view := calendarSourceView{Calendar: source, Color: i % 6, Checked: !q.Filtered || checked[source.ID]}
		views = append(views, view)
		byID[source.ID] = view
	}
	return views, byID
}

func calendarCards(events []calendar.Event, q calendarQuery, week time.Time, byID map[int64]calendarSourceView, activeID int64) (days []calendarDayView, hours []string, height int, hasEvents, hasAllDay bool) {
	now := time.Now().In(week.Location()).Format(calendarDateLayout)
	firstHour, lastHour := 8, 18
	for day := week; day.Before(week.AddDate(0, 0, 7)); day = day.AddDate(0, 0, 1) {
		next := day.AddDate(0, 0, 1)
		view := calendarDayView{
			Date: day, Label: day.Format("Monday, 2 January"),
			Today: day.Format(calendarDateLayout) == now,
		}
		for _, ev := range events {
			source, exists := byID[ev.CalendarID]
			if !exists || !source.Checked || ev.Cancelled || ev.Response == "declined" {
				continue
			}
			start, end := eventDisplayTimes(ev, day.Location())
			if !start.Before(next) || (start.Before(day) && !end.After(day)) {
				continue
			}
			if ev.Title == "" {
				ev.Title = "Untitled event"
			}
			card := calendarCard{
				Event: ev, CalendarName: source.Name, Color: source.Color,
				URL: calendarEventLink(q, ev), Time: calendarEventTime(ev, q.Date.Location(), false),
				Selected: ev.ID == activeID && (q.Occurrence == "" || q.Occurrence == strconv.FormatInt(ev.Start.Unix(), 10)),
				Status:   calendarStatus(ev),
			}
			if ev.AllDay {
				hasAllDay = true
				view.AllDay = append(view.AllDay, card)
			} else {
				card.DayStart = start.Hour()*60 + start.Minute()
				if start.Before(day) {
					card.DayStart = 0
				}
				card.DayEnd = end.Hour()*60 + end.Minute()
				if !end.Before(next) {
					card.DayEnd = 24 * 60
				}
				card.DayEnd = min(max(card.DayStart+1, card.DayEnd), 24*60)
				firstHour = min(firstHour, card.DayStart/60)
				lastHour = max(lastHour, (card.DayEnd+59)/60)
				view.Timed = append(view.Timed, card)
			}
			hasEvents = true
		}
		sort.SliceStable(view.Timed, func(i, j int) bool { return view.Timed[i].DayStart < view.Timed[j].DayStart })
		view.Agenda = append(view.Agenda, view.AllDay...)
		view.Agenda = append(view.Agenda, view.Timed...)
		days = append(days, view)
	}
	for hour := firstHour; hour < lastHour; hour++ {
		hours = append(hours, fmt.Sprintf("%02d:00", hour))
	}
	const hourPixels = 49
	for i := range days {
		layoutCalendarDay(days[i].Timed, firstHour, hourPixels)
	}
	return days, hours, len(hours) * hourPixels, hasEvents, hasAllDay
}

// Lay out each group of overlapping events independently. Adjacent events can
// use the same column, and a busy morning never narrows the afternoon.
func layoutCalendarDay(cards []calendarCard, firstHour, hourPixels int) {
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
			top := float64((card.DayStart-firstHour*60)*hourPixels) / 60
			height := float64((card.DayEnd-card.DayStart)*hourPixels) / 60
			// All interpolated values are calculated numbers, never CSS from an event.
			card.Style = template.CSS(fmt.Sprintf("--event-top:%.2fpx;--event-height:%.2fpx;--event-left:%.3f%%;--event-width:%.3f%%", top, height, float64(lane)*width, width)) //nolint:gosec
		}
		first = next
	}
}

func (s *Server) renderCalendarPage(w http.ResponseWriter, r *http.Request, q calendarQuery, ev *calendar.Event, editor *calendarEditor, confirmRemove bool, status int, problem string) {
	week := calendarWeek(calendarDay(q.Date, q.Date.Location()))
	view := calendarPageView{
		Query: q, Editor: editor, Error: problem, Title: calendarWeekTitle(week),
		TimeZone: q.Date.Location().String(), BackURL: q.path("/calendar"),
		TodayURL:    q.forDate(time.Now().In(q.Date.Location())).path("/calendar"),
		PreviousURL: q.forDate(q.Date.AddDate(0, 0, -7)).path("/calendar"),
		NextURL:     q.forDate(q.Date.AddDate(0, 0, 7)).path("/calendar"),
		WeekURL:     q.forLayout("week").path("/calendar"),
		AgendaURL:   q.forLayout("agenda").path("/calendar"),
		NewURL:      q.path("/calendar/events/new"),
	}
	if view.TimeZone == "Local" {
		view.TimeZone, _ = q.Date.Zone()
	}
	view.Notice = calendarNotice(r.URL.Query().Get("notice"))
	cals, calErr := s.calendar.Calendars(r.Context())
	events, eventErr := s.calendar.Events(r.Context(), week, week.AddDate(0, 0, 7))
	if problem == "" && (calErr != nil || eventErr != nil) {
		view.Error = "Couldn’t load the calendar. Try refreshing."
		status = http.StatusInternalServerError
	}
	var byID map[int64]calendarSourceView
	view.Sources, byID = calendarSources(cals, q)
	for _, source := range view.Sources {
		view.CanCreate = view.CanCreate || source.Writable
	}
	if ev == nil && editor == nil {
		pending, err := s.calendar.PendingInvitations(r.Context())
		if err == nil {
			const limit = 25
			view.MoreInvitations = len(pending) > limit
			for _, invitation := range pending[:min(len(pending), limit)] {
				title := invitation.Title
				if title == "" {
					title = "Untitled invitation"
				}
				view.Invitations = append(view.Invitations, calendarPendingCard{
					Title: title, When: calendarEventTime(invitation.Event, q.Date.Location(), true),
					Organizer:  invitation.Organizer,
					RespondURL: q.path(fmt.Sprintf("/calendar/invitations/%d/respond", invitation.MessageID)),
					MailURL:    fmt.Sprintf("/?t=%d&src=%d", invitation.MessageID, invitation.FolderID),
				})
			}
		}
	}
	for _, id := range identities(s.accounts()) {
		if id.Address != "" {
			view.Identities = append(view.Identities, calendarIdentityView{Address: id.Address, Label: id.Name})
		}
	}
	var activeID int64
	if ev != nil {
		activeID = ev.ID
		detail := *ev
		if q.Occurrence != "" {
			for _, event := range events {
				if event.ID == ev.ID && strconv.FormatInt(event.Start.Unix(), 10) == q.Occurrence {
					detail = event
					break
				}
			}
		}
		if detail.Title == "" {
			detail.Title = "Untitled event"
		}
		path := calendarEventPath(ev.ID)
		view.Event = &calendarDetail{
			Event: detail, CalendarName: byID[ev.CalendarID].Name, ConfirmRemove: confirmRemove,
			ReadOnly: !byID[ev.CalendarID].Writable,
			Time:     calendarEventTime(detail, q.Date.Location(), true), Status: calendarStatus(detail),
			EditURL: q.path(path + "/edit"), RemoveURL: q.path(path + "/remove"),
			RespondURL: q.path(path+"/respond", "occurrence", q.Occurrence),
			NotifyURL:  q.path(path + "/notify"),
		}
		for _, guest := range detail.GuestResponses {
			view.Event.Guests = append(view.Event.Guests, attendeeView{Name: guest.Name, Email: guest.Address, Status: partStatHuman(guest.Response)})
		}
		if ev.MessageID > 0 {
			if msg, err := s.store.MessageByID(ev.MessageID); err == nil && msg != nil {
				view.Event.MailURL = fmt.Sprintf("/?t=%d&src=%d", msg.ID, msg.FolderID)
			}
		}
	}
	view.Days, view.Hours, view.WeekHeight, view.HasEvents, view.HasAllDay = calendarCards(events, q, week, byID, activeID)
	csrf := auth.EnsureCSRF(w, r, s.secure)
	if status != http.StatusOK {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
	}
	s.renderRequest(w, r, "calendar", map[string]any{"CSRF": csrf, "Workspace": "calendar", "Calendar": view})
}

func calendarNotice(notice string) string {
	switch notice {
	case "saved":
		return "Event saved."
	case "sent":
		return "Event saved and invitations sent."
	case "scheduled":
		return "Event saved. Invitation delivery is pending."
	case "removed":
		return "Event removed."
	case "cancelled":
		return "Event removed. Cancellation requested."
	case "accepted", "tentative", "declined":
		return "Response saved."
	case "response-pending":
		return "Response saved. Delivery is pending."
	case "schedule-failed":
		return "Event saved. Guests could not be notified."
	case "response-failed":
		return "The response is saved on the calendar. Delivery is incomplete."
	case "schedule-uncertain", "response-uncertain":
		return "The mail server may have accepted the message. Delivery could not be confirmed."
	}
	return ""
}

func calendarError(err error, fallback string) (int, string) {
	switch {
	case errors.Is(err, calendar.ErrNotFound):
		return http.StatusNotFound, "This event is no longer available."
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
	s.renderCalendarPage(w, r, calendarQueryFor(r), nil, nil, false, http.StatusOK, "")
}

func (s *Server) calendarEventFor(r *http.Request) (calendar.Event, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		return calendar.Event{}, calendar.ErrNotFound
	}
	return s.calendar.Event(r.Context(), id)
}

func (s *Server) showCalendarEvent(w http.ResponseWriter, r *http.Request, confirmRemove bool) {
	q := calendarQueryFor(r)
	ev, err := s.calendarEventFor(r)
	if err != nil {
		status, problem := calendarError(err, "Couldn’t load this event.")
		s.renderCalendarPage(w, r, q, nil, nil, false, status, problem)
		return
	}
	if r.URL.Query().Get("date") == "" {
		start, _ := eventDisplayTimes(ev, q.Date.Location())
		q.Date = start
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

func (s *Server) handleCalendarRemove(w http.ResponseWriter, r *http.Request) {
	s.showCalendarEvent(w, r, true)
}

func (s *Server) handleCalendarNew(w http.ResponseWriter, r *http.Request) {
	q := calendarQueryFor(r)
	now := time.Date(q.Date.Year(), q.Date.Month(), q.Date.Day(), 9, 0, 0, 0, q.Date.Location())
	ev := calendar.Event{Start: now, End: now.Add(time.Hour)}
	if source, err := s.calendar.DefaultCalendar(r.Context(), ""); err == nil && source.Writable {
		ev.CalendarID = source.ID
	}
	editor := calendarEditorFor(q, ev)
	s.renderCalendarPage(w, r, q, nil, &editor, false, http.StatusOK, "")
}

func (s *Server) handleCalendarEdit(w http.ResponseWriter, r *http.Request) {
	q := calendarQueryFor(r)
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
	zone := q.Date.Location()
	if ev.TimeZone != "" {
		if loc, err := time.LoadLocation(ev.TimeZone); err == nil {
			zone = loc
		}
	}
	start, end := eventDisplayTimes(ev, zone)
	if ev.AllDay {
		end = end.AddDate(0, 0, -1)
	}
	path := "/calendar/events"
	cancel := q.path("/calendar")
	if ev.ID != 0 {
		path = calendarEventPath(ev.ID)
		cancel = calendarEventLink(q, ev)
	}
	return calendarEditor{
		Title: ev.Title, Description: ev.Description, Location: ev.Location,
		TimeZone: ev.TimeZone, Attendees: strings.Join(ev.Attendees, ", "), Identity: ev.Organizer,
		StartDate: start.Format(calendarDateLayout), EndDate: end.Format(calendarDateLayout),
		StartTime: start.Format("15:04"), EndTime: end.Format("15:04"),
		Revision: ev.Revision, CalendarID: ev.CalendarID, AllDay: ev.AllDay, Recurring: ev.Recurring, Editing: ev.ID != 0,
		Action: q.path(path), CancelURL: cancel, HasExistingGuests: len(ev.Attendees) > 0, ProviderSchedules: ev.ProviderSchedules,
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
	if !editor.Editing {
		editor.CalendarID, _ = strconv.ParseInt(r.PostFormValue("calendar"), 10, 64)
	} else {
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
	zone := q.Date.Location()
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
	start, end, err := calendarEditorTimes(editor, zone)
	if err != nil {
		return ev, err
	}
	addresses, err := calendarGuestAddresses(editor.Attendees)
	if err != nil {
		return ev, err
	}
	if ev.Organizer == "" && editor.Identity != "" {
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
	return ev, nil
}

func calendarEditorTimes(editor calendarEditor, zone *time.Location) (time.Time, time.Time, error) {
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
	q := calendarQueryFor(r)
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
	notify := r.PostFormValue("notify") == "1"
	if notify && ((len(ev.Attendees) == 0 && !editor.HasExistingGuests) || ev.MailAccount == "") {
		s.renderCalendarPage(w, r, q, nil, &editor, false, http.StatusUnprocessableEntity, "Choose a sending address and add at least one guest.")
		return
	}
	saved, err := s.calendar.SaveEvent(r.Context(), ev, notify)
	switch {
	case err != nil && saved.ID != 0 && notify && (saved.ScheduleStatus == "failed" || saved.ScheduleStatus == "pending"):
		s.redirectCalendarEvent(w, r, q, saved, "schedule-failed")
	case err != nil:
		status, problem := calendarError(err, "Couldn’t save this event.")
		s.renderCalendarPage(w, r, q, nil, &editor, false, status, problem)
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
	start, _ := eventDisplayTimes(ev, q.Date.Location())
	if !start.IsZero() {
		q = q.forDate(start)
	}
	http.Redirect(w, r, q.path(calendarEventPath(ev.ID), "notice", notice), http.StatusSeeOther)
}

func (s *Server) handleCalendarDelete(w http.ResponseWriter, r *http.Request) {
	q := calendarQueryFor(r)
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
	if err := s.calendar.DeleteEventRevision(r.Context(), ev.ID, ev.Revision, notify); err != nil {
		status, problem := calendarError(err, "Couldn’t remove this event or notify its guests.")
		s.renderCalendarPage(w, r, q, &ev, nil, ev.CanDelete, status, problem)
		return
	}
	notice := "removed"
	if notify {
		notice = "cancelled"
	}
	http.Redirect(w, r, q.path("/calendar", "notice", notice), http.StatusSeeOther)
}

func (s *Server) handleCalendarNotify(w http.ResponseWriter, r *http.Request) {
	q := calendarQueryFor(r)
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
	if !ev.CanEdit || ev.Cancelled || len(ev.Attendees) == 0 || ev.MailAccount == "" {
		s.renderCalendarPage(w, r, q, &ev, nil, false, http.StatusUnprocessableEntity, "Add guests and a sending address to an active event.")
		return
	}
	if ev.ScheduleStatus == "pending" || ev.ScheduleStatus == "uncertain" {
		s.redirectCalendarEvent(w, r, q, ev, calendarDeliveryNotice(ev))
		return
	}
	var saved calendar.Event
	if ev.ScheduleStatus == "failed" {
		saved, err = s.calendar.RetryScheduling(r.Context(), ev.ID, ev.Revision)
	} else {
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
	q := calendarQueryFor(r)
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
	response := calendarResponse(r.PostFormValue("response"))
	if response == "" {
		s.renderCalendarPage(w, r, q, &ev, nil, false, http.StatusUnprocessableEntity, "Choose Accept, Maybe, or Decline.")
		return
	}
	saved, err := s.calendar.Respond(r.Context(), ev.ID, response)
	if err != nil {
		if saved.ID != 0 && saved.Response == response {
			s.redirectCalendarEvent(w, r, q, saved, "response-failed")
			return
		}
		status, problem := calendarError(err, "Couldn’t send this response.")
		s.renderCalendarPage(w, r, q, &ev, nil, false, status, problem)
		return
	}
	s.redirectCalendarEvent(w, r, q, saved, calendarResponseNotice(saved, response))
}

func (s *Server) handleCalendarPendingResponse(w http.ResponseWriter, r *http.Request) {
	q := calendarQueryFor(r)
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
		saved, err = s.calendar.RespondToMessage(r.Context(), msg, response)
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
