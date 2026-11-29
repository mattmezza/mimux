// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"cmp"
	"slices"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
)

const (
	calendarInvitationsPath  = "/calendar/invitations"
	calendarInvitationSource = "calendar-invitations"
)

type calendarInvitationRow struct {
	calendar.Event
	URL, When, Month, Day, Status, StatusKey string
	MailActivity                             bool
}

type calendarInvitationList struct {
	Pending, Responded []calendarInvitationRow
}

type invitationIdentity struct {
	uid, occurrence, organizer, account, attendee string
}

type pendingCalendarInvitation struct {
	request *calendar.Event
}

func calendarInvitationIdentity(event calendar.Event) invitationIdentity {
	return invitationIdentity{event.UID, event.RecurrenceID, event.Organizer, event.MailAccount, event.InvitationAttendee}
}

// The pending mail index is authoritative for an update the user has yet to
// answer. Match the saved event by organizer, mailbox, attendee and occurrence
// so an update doesn't show up as both an answered and an unanswered invitation.
func calendarWorkspaceInvitations(view *calendarPageView, schedule calendar.Schedule, mail []calendar.PendingInvitation, visible calendarRange) []calendar.Event {
	byIdentity := make(map[invitationIdentity]pendingCalendarInvitation, len(mail))
	for i := range mail {
		byIdentity[calendarInvitationIdentity(mail[i].Event)] = pendingCalendarInvitation{request: &mail[i].Event}
	}
	view.PendingInvitationCount = len(mail)
	for _, event := range schedule.Invitations {
		key := calendarInvitationIdentity(event)
		if pending, ok := byIdentity[key]; ok && !event.Cancelled {
			pending.request.CalendarID = event.CalendarID
			byIdentity[key] = pending
			continue
		}
		pending := calendarStatusKey(event) == "needs-action"
		if pending {
			view.PendingInvitationCount++
		}
		if view.Invitations != nil {
			view.Invitations.add(event, view.Query)
		}
	}
	if view.Invitations != nil {
		for _, request := range mail {
			view.Invitations.add(request.Event, view.Query)
		}
		view.Invitations.sort(time.Now())
		return nil
	}
	if len(mail) == 0 {
		return schedule.Events
	}
	loc := view.Query.displayLocation()
	from, to := calendarDateBoundary(visible.Start, loc), calendarDateBoundary(visible.End, loc)
	requests := make(map[invitationIdentity]calendar.Event)
	specific := make(map[invitationIdentity]bool)
	var order []invitationIdentity
	for _, request := range mail {
		for _, event := range request.Occurrences(from, to) {
			key := calendarInvitationIdentity(event)
			if event.Occurrence != "" {
				key.occurrence = event.Occurrence
			}
			specific[key] = specific[key] || request.RecurrenceID != ""
			if _, already := requests[key]; !already {
				order = append(order, key)
				requests[key] = event
			} else if request.RecurrenceID != "" {
				// A separately delivered instance update takes precedence
				// over the same slot projected from a pending series.
				requests[key] = event
			}
		}
	}
	events := schedule.Events[:0]
	for _, event := range schedule.Events {
		key := calendarInvitationIdentity(event)
		if event.Occurrence != "" {
			key.occurrence = event.Occurrence
		}
		request, pending := requests[key]
		if pending && (event.RecurrenceID == "" || specific[key] && request.MessageID != event.MessageID || calendarStatusKey(event) == "needs-action") {
			continue
		}
		if pending {
			delete(requests, key)
		}
		if !pending && event.Recurring && event.RecurrenceID == "" {
			key.occurrence = ""
			if _, updatedSeries := byIdentity[key]; updatedSeries {
				continue
			}
		}
		events = append(events, event)
	}
	for _, key := range order {
		if event, ok := requests[key]; ok {
			events = append(events, event)
		}
	}
	slices.SortStableFunc(events, func(a, b calendar.Event) int { return a.Start.Compare(b.Start) })
	return events
}

func (list *calendarInvitationList) add(event calendar.Event, q calendarQuery) {
	status := calendarStatus(event)
	if status == "" {
		return
	}
	if event.Title == "" {
		event.Title = "Untitled invitation"
	}
	start, _ := eventDisplayTimes(event, q.displayLocation())
	row := calendarInvitationRow{Event: event, Status: status, StatusKey: calendarStatusKey(event),
		Month: start.Format("Jan"), Day: start.Format("2"), When: invitationEventTime(event, q.displayLocation()),
		MailActivity: event.ID == 0,
	}
	if row.MailActivity {
		row.URL = q.path(invitationActivityPath(event.MessageID), "from", calendarInvitationSource)
	} else {
		row.URL = q.path(calendarEventPath(event.ID), "from", calendarInvitationSource)
	}
	if row.StatusKey == "needs-action" {
		list.Pending = append(list.Pending, row)
	} else {
		list.Responded = append(list.Responded, row)
	}
}

func (list *calendarInvitationList) sort(now time.Time) {
	order := func(a, b calendarInvitationRow) int {
		aPast, bPast := a.End.Before(now), b.End.Before(now)
		if aPast && bPast {
			return b.Start.Compare(a.Start)
		}
		if aPast != bPast {
			return cmp.Compare(b.End.Unix(), a.End.Unix())
		}
		return a.Start.Compare(b.Start)
	}
	slices.SortStableFunc(list.Pending, order)
	slices.SortStableFunc(list.Responded, order)
}
