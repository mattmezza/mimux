// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"strconv"
	"strings"

	"github.com/emersion/go-ical"

	"github.com/mattmezza/mimux/internal/store"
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
	matches, err := s.entries(ctx, ` WHERE e.uid=? AND (e.recurrence_id=? OR e.recurrence_id='') AND e.mail_account=?
		AND e.attendee='' AND s.writable=1 ORDER BY e.recurrence_id DESC`,
		inv.key.uid, inv.key.recurrence, inv.account)
	if err != nil {
		return err
	}
	for _, record := range matches {
		_, base, err := record.calendarData()
		if err != nil {
			return err
		}
		if inviter(base) != organizer || record.providerManaged(base, organizer) {
			continue
		}
		record, cal, c, generated, err := s.occurrenceData(ctx, record, inv.key.recurrence)
		if err == ErrNotFound {
			continue
		}
		if err != nil {
			return err
		}
		if inviter(c) != organizer || record.providerManaged(c, organizer) ||
			sequence(c) != sequence(inv.component) || eventView(c).Cancelled {
			continue
		}
		if applyGuestStatus(c, sender, response, invitationStamp(inv.component)) {
			var links map[entryKey]entryLink
			if generated {
				cal.Children = append(cal.Children, c)
				links = map[entryKey]entryLink{inv.key: {account: record.account}}
			}
			change := store.InvitationChange{Method: "REPLY", Sequence: sequence(inv.component), Response: response, MessageID: inv.messageID}
			return s.saveGuestReply(ctx, record, inv.key, cal, links, change)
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

func (s *Service) saveGuestReply(ctx context.Context, e entry, key entryKey, cal *ical.Calendar, links map[entryKey]entryLink, change store.InvitationChange) error {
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
	ids, err := persistObject(ctx, tx, src, e.href, e.etag, raw, cal, links, true, "mail")
	if err != nil {
		return err
	}
	if err := recordCalendarInvitationChange(ctx, tx, src, "calendar.invitation.reply_received", ids[key], "mail", change); err != nil {
		return err
	}
	return tx.Commit()
}
