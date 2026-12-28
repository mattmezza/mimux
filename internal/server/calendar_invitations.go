// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/store"
)

const (
	calendarInvitationsPath    = "/calendar/invitations"
	calendarInvitationSource   = "calendar-invitations"
	calendarInvitationPageSize = 50
)

type calendarInvitationRow struct {
	calendar.Event
	URL, When, Month, Day, Status, StatusKey string
	ToggleURL                                string
	Calendar                                 calendarSourceView
	Origin                                   workspaceMailOrigin
	MailActivity, Ignored                    bool
}

type calendarInvitationList struct {
	Pending, Responded, Ignored []calendarInvitationRow `json:"-"`
	Tabs                        []calendarInvitationTab
	Rows                        []calendarInvitationRow
	ActiveLabel                 string
	Page, Pages                 int
	PreviousURL, NextURL        string
}

type calendarInvitationTab struct {
	Key, Label, URL string
	Count           int
	Selected        bool
}

type invitationIdentity struct {
	uid, occurrence, organizer, account, attendee string
}

type pendingCalendarInvitation struct {
	calendar.Event
	ignored bool
}

func calendarInvitationTabKey(raw string) string {
	if raw == "responded" || raw == "ignored" {
		return raw
	}
	return "pending"
}

func calendarInvitationPageNumber(raw string) int {
	page, err := strconv.Atoi(raw)
	if err != nil || page < 1 {
		return 1
	}
	return page
}

func (q calendarQuery) invitationPath(path string, extra ...string) string {
	tab := ""
	if q.InvitationTab == "responded" || q.InvitationTab == "ignored" {
		tab = q.InvitationTab
	}
	page := ""
	if q.InvitationPage > 1 {
		page = strconv.Itoa(q.InvitationPage)
	}
	return q.path(path, append([]string{"tab", tab, "page", page}, extra...)...)
}

func calendarInvitationIdentity(event calendar.Event) invitationIdentity {
	return invitationIdentity{event.UID, event.RecurrenceID, event.Organizer, event.MailAccount, event.InvitationAttendee}
}

// The pending mail index is authoritative for an update the user has yet to
// answer. Match the saved event by organizer, mailbox, attendee and occurrence
// so an update doesn't show up as both an answered and an unanswered invitation.
func calendarWorkspaceInvitations(view *calendarPageView, schedule calendar.Schedule, mail []calendar.PendingInvitation,
	visible calendarRange, sources map[int64]calendarSourceView, origins workspaceOrigins, ignored map[store.CalendarInvitationVersion]bool,
) []calendar.Event {
	byIdentity := make(map[invitationIdentity]bool, len(mail))
	for _, request := range mail {
		item := request.Event
		isIgnored := ignored[item.InvitationVersion()]
		byIdentity[calendarInvitationIdentity(item)] = isIgnored
		view.addInvitation(item, sources[item.CalendarID], origins, isIgnored)
	}
	for _, event := range schedule.Invitations {
		key := calendarInvitationIdentity(event)
		if _, ok := byIdentity[key]; ok && !event.Cancelled {
			continue
		}
		view.addInvitation(event, sources[event.CalendarID], origins, ignored[event.InvitationVersion()])
	}
	if view.Invitations != nil {
		view.Invitations.selectPage(&view.Query, time.Now())
		return nil
	}
	if len(mail) == 0 && len(ignored) == 0 {
		return schedule.Events
	}
	loc := view.Query.displayLocation()
	from, to := calendarDateBoundary(visible.Start, loc), calendarDateBoundary(visible.End, loc)
	requests := make(map[invitationIdentity]pendingCalendarInvitation)
	specific := make(map[invitationIdentity]bool)
	var order []invitationIdentity
	for _, request := range mail {
		isIgnored := byIdentity[calendarInvitationIdentity(request.Event)]
		for _, event := range request.Occurrences(from, to) {
			key := calendarInvitationIdentity(event)
			if event.Occurrence != "" {
				key.occurrence = event.Occurrence
			}
			specific[key] = specific[key] || request.RecurrenceID != ""
			if _, already := requests[key]; !already {
				order = append(order, key)
				requests[key] = pendingCalendarInvitation{event, isIgnored}
			} else if request.RecurrenceID != "" {
				// A separately delivered instance update takes precedence
				// over the same slot projected from a pending series.
				requests[key] = pendingCalendarInvitation{event, isIgnored}
			}
		}
	}
	events := schedule.Events[:0]
	for _, event := range schedule.Events {
		key := calendarInvitationIdentity(event)
		if calendarStatusKey(event) == "needs-action" && ignored[event.InvitationVersion()] {
			// A provider entry or previously saved local event remains on
			// the calendar. Only its pending-invitation treatment changed.
			event.Response = "ignored"
		}
		if event.Occurrence != "" {
			key.occurrence = event.Occurrence
		}
		request, pending := requests[key]
		if pending && request.ignored {
			events = append(events, event)
			continue
		}
		if pending && (event.RecurrenceID == "" || specific[key] && request.MessageID != event.MessageID || calendarStatusKey(event) == "needs-action") {
			continue
		}
		if pending {
			delete(requests, key)
		}
		if !pending && event.Recurring && event.RecurrenceID == "" {
			key.occurrence = ""
			if dismissed, updatedSeries := byIdentity[key]; updatedSeries && !dismissed {
				continue
			}
		}
		events = append(events, event)
	}
	for _, key := range order {
		if request, ok := requests[key]; ok && !request.ignored {
			events = append(events, request.Event)
		}
	}
	slices.SortStableFunc(events, func(a, b calendar.Event) int { return a.Start.Compare(b.Start) })
	return events
}

func (view *calendarPageView) addInvitation(event calendar.Event, source calendarSourceView, origins workspaceOrigins, ignored bool) {
	if !source.Checked {
		return
	}
	key := calendarStatusKey(event)
	if key == "needs-action" && !ignored {
		view.PendingInvitationCount++
	}
	list := view.Invitations
	if list == nil {
		return
	}
	status := calendarStatus(event)
	if status == "" {
		return
	}
	if event.Title == "" {
		event.Title = "Untitled invitation"
	}
	row := calendarInvitationRow{Event: event, Status: status, StatusKey: key,
		MailActivity: event.ID == 0, Calendar: source, Origin: origins.accounts[event.MailAccount],
	}
	if row.Origin.Account == "" {
		row.Origin = source.Origin
	}
	if key == "needs-action" {
		if ignored {
			row.Ignored, row.Status, row.StatusKey = true, "Ignored", "ignored"
			list.Ignored = append(list.Ignored, row)
			return
		}
		list.Pending = append(list.Pending, row)
	} else {
		list.Responded = append(list.Responded, row)
	}
}

func (row *calendarInvitationRow) prepare(q calendarQuery) {
	loc := q.displayLocation()
	start, _ := eventDisplayTimes(row.Event, loc)
	row.Month, row.Day = start.Format("Jan"), start.Format("2")
	row.When = invitationEventTime(row.Event, loc)

	kind, id := "event", row.ID
	if row.MailActivity {
		kind, id = "mail", row.MessageID
		row.URL = q.invitationPath(invitationActivityPath(id), "from", calendarInvitationSource)
	} else {
		row.URL = q.eventURL(id, "", "")
	}
	if row.StatusKey == "needs-action" || row.Ignored {
		row.ToggleURL = q.invitationPath(calendarInvitationsPath + "/" + kind + "/" + strconv.FormatInt(id, 10) + "/ignore")
	}
}

func (list *calendarInvitationList) selectPage(q *calendarQuery, now time.Time) {
	var rows []calendarInvitationRow
	for _, group := range []struct {
		key, label string
		rows       []calendarInvitationRow
	}{
		{"pending", "Needs a response", list.Pending},
		{"responded", "Responded", list.Responded},
		{"ignored", "Ignored", list.Ignored},
	} {
		selected := q.InvitationTab == group.key
		link := *q
		link.InvitationTab = group.key
		link.InvitationPage = 1
		count := 0
		if group.key == "pending" {
			count = len(group.rows)
		}
		list.Tabs = append(list.Tabs, calendarInvitationTab{group.key, group.label, link.invitationPath(calendarInvitationsPath), count, selected})
		if selected {
			rows = group.rows
			list.ActiveLabel = group.label
		}
	}
	list.Pages = max(1, (len(rows)+calendarInvitationPageSize-1)/calendarInvitationPageSize)
	list.Page = min(max(1, q.InvitationPage), list.Pages)
	q.InvitationPage = list.Page
	if list.Page > 1 {
		link := *q
		link.InvitationPage--
		list.PreviousURL = link.invitationPath(calendarInvitationsPath)
	}
	if list.Page < list.Pages {
		link := *q
		link.InvitationPage++
		list.NextURL = link.invitationPath(calendarInvitationsPath)
	}
	slices.SortStableFunc(rows, func(a, b calendarInvitationRow) int {
		aPast, bPast := a.End.Before(now), b.End.Before(now)
		if aPast && bPast {
			return b.Start.Compare(a.Start)
		}
		if aPast != bPast {
			return b.End.Compare(a.End)
		}
		return a.Start.Compare(b.Start)
	})
	start := (list.Page - 1) * calendarInvitationPageSize
	list.Rows = rows[start:min(start+calendarInvitationPageSize, len(rows))]
	for i := range list.Rows {
		list.Rows[i].prepare(*q)
	}
}

func (s *Server) handleCalendarInvitationIgnore(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	q.Invitations = true
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	desired := r.PostFormValue("ignored")
	if err != nil || id <= 0 || (desired != "0" && desired != "1") {
		http.Error(w, "Invalid invitation", http.StatusBadRequest)
		return
	}
	ignored := desired == "1"
	switch chi.URLParam(r, "kind") {
	case "mail":
		err = s.calendar.SetMailInvitationIgnored(r.Context(), id, ignored)
	case "event":
		revision, _ := strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
		err = s.calendar.SetEventInvitationIgnored(r.Context(), id, revision, ignored)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		status, problem := calendarError(err, "Couldn’t update this invitation.")
		if status == http.StatusConflict {
			problem = "This invitation changed. Review the latest version before updating it."
		}
		s.renderCalendarPage(w, r, q, nil, nil, false, status, problem)
		return
	}
	notice := "invite-restored"
	if ignored {
		notice = "invite-ignored"
	}
	s.finishCalendarPost(w, r, q, calendarInvitationsPath, notice)
}
