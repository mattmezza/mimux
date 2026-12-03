// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"database/sql"
	"errors"

	"github.com/mattmezza/mimux/internal/store"
)

func (e Event) InvitationVersion() store.CalendarInvitationVersion {
	return store.CalendarInvitationVersion{
		Account: e.MailAccount, UID: e.UID, RecurrenceID: e.RecurrenceID, Organizer: e.Organizer,
		Attendee: e.InvitationAttendee, Sequence: e.invitationSequence, Stamp: e.invitationStamp,
	}
}

func (s *Service) SetMessageInvitationIgnored(ctx context.Context, msg *store.Message, ignored bool) error {
	inv, err := s.readInvitation(ctx, msg)
	if err != nil {
		return err
	}
	if !inv.canReply() {
		return ErrConflict
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	if err := s.ensureCurrentInvitation(ctx, inv); err != nil {
		return err
	}
	return s.store.SetCalendarInvitationIgnored(ctx, inv.version(), ignored)
}

func (s *Service) SetMailInvitationIgnored(ctx context.Context, id int64, ignored bool) error {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	var version store.CalendarInvitationVersion
	err := s.store.DB.QueryRowContext(ctx, `SELECT account,uid,recurrence_id,organizer,attendee,sequence,stamp
		FROM calendar_mail WHERE message_id=? AND state='pending' AND attendee<>''`, id).Scan(
		&version.Account, &version.UID, &version.RecurrenceID, &version.Organizer, &version.Attendee, &version.Sequence, &version.Stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return s.store.SetCalendarInvitationIgnored(ctx, version, ignored)
}

func (s *Service) SetEventInvitationIgnored(ctx context.Context, id, revision int64, ignored bool) error {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	event, err := s.Event(ctx, id)
	if err != nil {
		return err
	}
	version := event.InvitationVersion()
	if event.Revision != revision || event.Cancelled || version.Account == "" || version.Attendee == "" || version.Organizer == "" ||
		event.Response != "" && event.Response != "needs-action" {
		return ErrConflict
	}
	return s.store.SetCalendarInvitationIgnored(ctx, version, ignored)
}
