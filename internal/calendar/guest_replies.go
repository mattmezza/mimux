// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"strconv"
	"strings"

	"github.com/emersion/go-ical"
)

const guestReplyStamp = "X-MIMUX-REPLY-STAMP"

func (s *Service) applyGuestReply(ctx context.Context, inv invitation, sender string) error {
	organizer := inviter(inv.component)
	if sender == "" || organizer == "" || sender == organizer {
		return nil
	}
	account, err := s.account(inv.account)
	if err != nil || identity(account, organizer) == "" {
		return err
	}
	reply := attendeeProp(inv.component, sender)
	if reply == nil {
		return nil
	}
	response, err := normalizeResponse(reply.Params.Get(ical.ParamParticipationStatus))
	if err != nil {
		return nil
	}
	matches, err := s.entries(ctx, ` WHERE e.uid=? AND e.recurrence_id=? AND e.mail_account=? AND e.attendee='' AND s.writable=1`,
		inv.key.uid, inv.key.recurrence, inv.account)
	if err != nil {
		return err
	}
	for _, record := range matches {
		cal, c, err := record.calendarData()
		if err != nil {
			return err
		}
		if inviter(c) != organizer || record.providerManaged(c, organizer) ||
			sequence(c) != sequence(inv.component) || eventView(c).Cancelled {
			continue
		}
		if applyGuestStatus(c, sender, response, invitationStamp(inv.component)) {
			return s.saveGuestReply(ctx, record, cal)
		}
	}
	return nil
}

func applyGuestStatus(c *ical.Component, sender, response string, stamp int64) bool {
	for i := range c.Props[ical.PropAttendee] {
		guest := &c.Props[ical.PropAttendee][i]
		if mailbox(guest.Value) != sender {
			continue
		}
		n, prior, _ := strings.Cut(guest.Params.Get(guestReplyStamp), "/")
		oldStamp, _ := strconv.ParseInt(prior, 10, 64)
		currentSequence := strconv.Itoa(sequence(c))
		if n == currentSequence && oldStamp >= stamp {
			return false
		}
		guest.Params.Set(ical.ParamParticipationStatus, strings.ToUpper(response))
		guest.Params.Del(ical.ParamRSVP)
		guest.Params.Set(guestReplyStamp, currentSequence+"/"+strconv.FormatInt(stamp, 10))
		return true
	}
	return false
}

func (s *Service) saveGuestReply(ctx context.Context, e entry, cal *ical.Calendar) error {
	src, err := s.source(ctx, e.calendarID)
	if err != nil {
		return err
	}
	raw, err := encodeCalendar(cal)
	if err != nil {
		return err
	}
	if src.Kind != "local" {
		e.href, e.etag, err = putRemote(ctx, src, e.href, e.etag, raw, false)
		if err != nil {
			return err
		}
	}
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := persistObject(ctx, tx, src, e.href, e.etag, raw, cal, nil, true, "mail"); err != nil {
		return err
	}
	return tx.Commit()
}
