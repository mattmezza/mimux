// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/emersion/go-ical"

	"github.com/mattmezza/mimux/internal/store"
)

type MessageInvitation struct {
	MessageID int64  `json:"message_id"`
	FolderID  int64  `json:"folder_id"`
	Method    string `json:"method"`
	Sequence  int    `json:"sequence"`
	Current   bool   `json:"current"`
	Event     Event  `json:"event"`
}

// AutomationMessageInvitation reads the version in a message, including an
// unsaved invitation or cancellation, subject to calendar automation access.
func (s *Service) AutomationMessageInvitation(ctx context.Context, msg *store.Message, occurrence string) (MessageInvitation, error) {
	inv, err := s.readInvitation(ctx, msg)
	if err != nil {
		return MessageInvitation{}, err
	}
	if inv.method != "REQUEST" && inv.method != "CANCEL" || inviteIndexOrganizer(inv, msg) == "" {
		return MessageInvitation{}, ErrNotFound
	}
	base := inv
	if occurrence != "" {
		inv, err = invitationOccurrence(inv, occurrence)
		if err != nil {
			return MessageInvitation{}, err
		}
	}
	match, dst, err := s.resolveInvitationCalendar(ctx, inv)
	if err != nil {
		return MessageInvitation{}, err
	}
	if !dst.Automation {
		return MessageInvitation{}, ErrNotFound
	}
	item := eventView(inv.component)
	item.CalendarID, item.MailAccount, item.MessageID = dst.ID, inv.account, msg.ID
	item.Occurrence = inv.key.recurrence
	item.Cancelled = item.Cancelled || inv.method == "CANCEL"
	var freshness error
	if inv.method == "REQUEST" {
		freshness = s.ensureCurrentInvitation(ctx, base)
		if freshness == nil && base.key != inv.key {
			freshness = s.ensureCurrentInvitation(ctx, inv)
		}
	} else {
		// A cancellation may have no ATTENDEE, DTSTART or SUMMARY. It still
		// supersedes the earlier request, and can itself be superseded.
		var newer bool
		newer, freshness = supersedingInvitation(ctx, s.store.DB, inv, item.Organizer, false)
		if freshness == nil && newer {
			freshness = ErrConflict
		}
	}
	if freshness != nil && !errors.Is(freshness, ErrConflict) {
		return MessageInvitation{}, freshness
	}
	current := freshness == nil
	if match.id != 0 && match.recurrence == inv.key.recurrence {
		_, component, err := match.calendarData()
		if err != nil {
			return MessageInvitation{}, err
		}
		version := compareInvitationToSaved(inv.component, component, match.kind)
		current = current && version >= 0
		if current {
			item.ID, item.Revision = match.id, match.revision
			if version == 0 {
				saved, err := s.Event(ctx, match.id)
				if err != nil {
					return MessageInvitation{}, err
				}
				if saved.Revision != match.revision {
					return MessageInvitation{}, ErrConflict
				}
				item.SeriesID, item.Recurring, item.ProviderSchedules = saved.SeriesID, saved.Recurring, saved.ProviderSchedules
				item.Response, _ = normalizeResponse(saved.Response)
				if item.Response != "" {
					item.ScheduleStatus = saved.ScheduleStatus
					item.ScheduleSentAt, item.ProviderRespondedAt = saved.ScheduleSentAt, saved.ProviderRespondedAt
				}
				if item.Cancelled && item.Start.IsZero() {
					item.Start, item.End, item.AllDay = saved.Start, saved.End, saved.AllDay
				}
				if item.Title == "" {
					item.Title = saved.Title
				}
				if attendee := attendeeProp(component, inv.attendee); item.Response == "" && attendee != nil {
					item.Response, _ = normalizeResponse(attendee.Params.Get(ical.ParamParticipationStatus))
				}
			}
		}
	}
	if inv.method == "CANCEL" && (item.Start.IsZero() || item.Title == "") {
		if err := s.fillCancelledInvitation(ctx, inv, &item); err != nil {
			return MessageInvitation{}, err
		}
	}
	item.CanRespond = current && dst.Writable && inv.canReply() && !item.Cancelled
	if item.CanRespond && item.Response == "" {
		item.Response = "needs-action"
	}
	return MessageInvitation{MessageID: msg.ID, FolderID: msg.FolderID, Method: inv.method,
		Sequence: sequence(inv.component), Current: current, Event: item}, nil
}

func (s *Service) fillCancelledInvitation(ctx context.Context, inv invitation, item *Event) error {
	var title string
	var start, end int64
	var allDay bool
	err := s.store.DB.QueryRowContext(ctx, `SELECT title,starts,ends,all_day FROM calendar_mail
		WHERE account=? AND uid=? AND organizer=? AND recurrence_id=? AND method='REQUEST' AND attendee<>''
		AND (sequence,stamp)<=(?,?) AND ends>=starts AND starts<>?
		ORDER BY sequence DESC,stamp DESC,message_id DESC LIMIT 1`, inv.account, inv.key.uid, item.Organizer,
		inv.key.recurrence, sequence(inv.component), invitationStamp(inv.component), time.Time{}.Unix()).Scan(&title, &start, &end, &allDay)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if item.Start.IsZero() {
		item.Start, item.End, item.AllDay = time.Unix(start, 0).UTC(), time.Unix(end, 0).UTC(), allDay
	}
	if item.Title == "" {
		item.Title = title
	}
	return nil
}
