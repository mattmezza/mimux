// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import "context"

func (e Event) CanHideDecline() bool {
	return !e.Cancelled && e.Response == "declined" && e.MailAccount != "" && e.Organizer != "" && e.InvitationAttendee != ""
}

// SetEventDeclineHidden keeps the RSVP, scheduling queue and provider copy
// intact. The choice applies to the invitation version visible at the time.
func (s *Service) SetEventDeclineHidden(ctx context.Context, id, revision int64, occurrence string, hidden bool) error {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	event, err := s.EventOccurrence(ctx, id, occurrence)
	if err != nil {
		return err
	}
	if event.Revision != revision || !event.CanHideDecline() {
		return ErrConflict
	}
	return s.store.SetCalendarDeclineHidden(ctx, event.InvitationVersion(), hidden)
}
