// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-ical"
	"github.com/google/uuid"

	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

type invitation struct {
	cal       *ical.Calendar
	component *ical.Component
	key       entryKey
	method    string
	account   string
	attendee  string
	messageID int64
	message   *store.Message
}

func (s *Service) readInvitation(ctx context.Context, msg *store.Message) (invitation, error) {
	if msg == nil || s.mail == nil {
		return invitation{}, ErrNotFound
	}
	data, err := s.mail.CalendarData(ctx, msg)
	if err != nil {
		return invitation{}, err
	}
	return s.parseInvitation(msg, data)
}

func (s *Service) parseInvitation(msg *store.Message, data []byte) (invitation, error) {
	if len(data) == 0 {
		return invitation{}, ErrNotFound
	}
	cal, err := parseCalendar(data)
	if err != nil {
		return invitation{}, err
	}
	account, err := s.account(msg.Account)
	if err != nil {
		return invitation{}, err
	}
	inv := invitation{cal: cal, method: strings.ToUpper(field(cal.Props, ical.PropMethod)), account: msg.Account, messageID: msg.ID, message: msg}
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent || field(c.Props, ical.PropUID) == "" {
			continue
		}
		addr := matchedAttendee(c, account)
		master := c.Props.Get(ical.PropRecurrenceID) == nil
		if inv.component == nil || addr != "" && (inv.attendee == "" || master) {
			inv.component, inv.attendee = c, addr
		}
		if addr != "" && master {
			break
		}
	}
	if inv.component == nil {
		return invitation{}, ErrNotFound
	}
	inv.key = entryKey{field(inv.component.Props, ical.PropUID), recurrenceKey(inv.component.Props.Get(ical.PropRecurrenceID))}
	return inv, nil
}

func inviter(c *ical.Component) string {
	return mailbox(propValue(c.Props, ical.PropOrganizer))
}

func (inv invitation) canReply() bool {
	if inv.method != "REQUEST" || inv.attendee == "" || inviter(inv.component) == "" {
		return false
	}
	return !strings.EqualFold(propValue(inv.component.Props, ical.PropStatus), "CANCELLED")
}

// locateInvitation reconciles the email with a provider-owned event or a
// previously saved invitation. UID alone is insufficient for a shared calendar.
func (s *Service) locateInvitation(ctx context.Context, inv invitation) (entry, error) {
	return s.findInvitation(ctx, inv.key, inv.account, inv.attendee, inviter(inv.component), inv.method == "CANCEL")
}

func (s *Service) findInvitation(ctx context.Context, key entryKey, account, attendee, organizer string, cancellation bool) (entry, error) {
	if organizer == "" {
		return entry{}, ErrNotFound
	}
	rows, err := s.entries(ctx, ` WHERE e.uid=? AND (e.recurrence_id=? OR e.recurrence_id='')
		ORDER BY e.recurrence_id DESC, CASE WHEN s.auto_schedule=1 THEN 0 WHEN e.mail_account<>'' THEN 1 ELSE 2 END, e.id`, key.uid, key.recurrence)
	if err != nil {
		return entry{}, err
	}
	for _, r := range rows {
		_, c, err := r.calendarData()
		if err != nil || inviter(c) != organizer {
			continue
		}
		if r.account == account && r.attendee != "" && (attendee == r.attendee || attendee == "" && cancellation) {
			return r, nil
		}
		if attendee != "" && r.providerManaged(c, attendee) && attendeeProp(c, attendee) != nil {
			return r, nil
		}
	}
	return entry{}, ErrNotFound
}

// InvitationCalendar resolves the source an RSVP would affect. Automation uses
// it to check the source's permission before performing any side effects.
func (s *Service) InvitationCalendar(ctx context.Context, msg *store.Message) (Calendar, error) {
	inv, err := s.readInvitation(ctx, msg)
	if err != nil {
		return Calendar{}, err
	}
	return s.invitationDestination(ctx, inv.key, inv.account, inv.attendee, inviter(inv.component))
}

func (s *Service) invitationDestination(ctx context.Context, key entryKey, account, attendee, organizer string) (Calendar, error) {
	r, err := s.findInvitation(ctx, key, account, attendee, organizer, false)
	if err == nil {
		return s.Calendar(ctx, r.calendarID)
	}
	if !errors.Is(err, ErrNotFound) {
		return Calendar{}, err
	}
	return s.DefaultCalendar(ctx, account)
}

func (s *Service) InviteEvent(ctx context.Context, msg *store.Message) (Event, error) {
	inv, err := s.readInvitation(ctx, msg)
	if err != nil {
		return Event{}, err
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	r, err := s.locateInvitation(ctx, inv)
	if err != nil {
		return Event{}, err
	}
	if r.kind == "local" && r.attendee != "" && (inv.method == "CANCEL" || inv.method == "REQUEST") &&
		mailbox(msg.FromAddress) == inviter(inv.component) {
		if id, err := s.refreshInvitation(ctx, r, inv); err != nil {
			return Event{}, err
		} else if id != 0 {
			return s.Event(ctx, id)
		}
	}
	return s.Event(ctx, r.id)
}

func (s *Service) refreshInvitation(ctx context.Context, r entry, inv invitation) (int64, error) {
	cal, old, err := r.calendarData()
	if err != nil {
		return 0, err
	}
	prior := eventComponent(cal, inv.key.uid, inv.key.recurrence)
	if prior != nil {
		if newerInvitation(prior, inv.component) || !newerInvitation(inv.component, prior) &&
			(inv.method == "REQUEST" || eventView(prior).Cancelled) {
			return 0, nil
		}
	}
	if prior == nil && sequence(old) > sequence(inv.component) {
		return 0, nil
	}
	incoming := ical.NewComponent(ical.CompEvent)
	incoming.Props = cloneProps(inv.component.Props)
	incoming.Children = inv.component.Children
	if inv.method == "CANCEL" {
		original := prior
		if original == nil {
			original = old
		}
		for _, name := range []string{ical.PropSummary, ical.PropDateTimeStart, ical.PropDateTimeEnd,
			ical.PropDuration, ical.PropOrganizer, ical.PropAttendee} {
			if incoming.Props.Get(name) == nil {
				for _, prop := range original.Props.Values(name) {
					incoming.Props.Add(&prop)
				}
			}
		}
		incoming.Props.SetText(ical.PropStatus, "CANCELLED")
	}
	cal.Children = replaceComponent(cal.Children, prior, incoming)
	mergeTimezones(cal, inv.cal)
	src, err := s.source(ctx, r.calendarID)
	if err != nil {
		return 0, err
	}
	raw, err := encodeCalendar(cal)
	if err != nil {
		return 0, err
	}
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	link := entryLink{account: inv.account, attendee: r.attendee, messageID: inv.messageID}
	ids, err := persistObject(ctx, tx, src, r.href, r.etag, raw, cal, map[entryKey]entryLink{inv.key: link}, true, "mail")
	if err != nil {
		return 0, err
	}
	return ids[inv.key], tx.Commit()
}

func mergeTimezones(dst, src *ical.Calendar) {
	zones := make(map[string]bool)
	for _, c := range dst.Children {
		if c.Name == ical.CompTimezone {
			zones[field(c.Props, ical.PropTimezoneID)] = true
		}
	}
	for _, c := range src.Children {
		if c.Name == ical.CompTimezone && !zones[field(c.Props, ical.PropTimezoneID)] {
			dst.Children = append(dst.Children, c)
		}
	}
}

func normalizeResponse(response string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(response)) {
	case "accepted", "accept":
		return "accepted", nil
	case "tentative", "maybe":
		return "tentative", nil
	case "declined", "decline", "reject":
		return "declined", nil
	default:
		return "", fmt.Errorf("%w: choose Accept, Maybe or Decline", ErrInvalid)
	}
}

func (s *Service) RespondToMessage(ctx context.Context, msg *store.Message, response string) (Event, error) {
	return s.RespondToMessageWithNote(ctx, msg, response, "")
}

// RespondToMessageWithNote includes an optional iTIP COMMENT addressed to the
// organizer. It travels in the reply, not in the saved event.
func (s *Service) RespondToMessageWithNote(ctx context.Context, msg *store.Message, response, note string) (Event, error) {
	response, err := normalizeResponse(response)
	if err != nil {
		return Event{}, err
	}
	inv, err := s.readInvitation(ctx, msg)
	if err != nil {
		return Event{}, err
	}
	if !inv.canReply() {
		return Event{}, fmt.Errorf("%w: this invitation does not name a mailbox identity as an attendee", ErrInvalid)
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	if cancelled, err := s.cancellationReceived(ctx, inv); err != nil {
		return Event{}, err
	} else if cancelled {
		return Event{}, ErrConflict
	}
	if newerID, _, err := s.newerRequestReceived(ctx, inv); err != nil {
		return Event{}, err
	} else if newerID != 0 {
		return Event{}, ErrConflict
	}
	r, err := s.locateInvitation(ctx, inv)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Event{}, err
	}
	if r.id != 0 {
		_, c, err := r.calendarData()
		if err != nil {
			return Event{}, err
		}
		if inv.key.recurrence == r.recurrence && (newerInvitation(c, inv.component) ||
			eventView(c).Cancelled && !newerInvitation(inv.component, c)) {
			return Event{}, ErrConflict
		}
	}
	return s.respondInvitation(ctx, inv, r, response, note)
}

func (s *Service) Respond(ctx context.Context, id int64, response string) (Event, error) {
	return s.RespondWithNote(ctx, id, response, "")
}

func (s *Service) RespondWithNote(ctx context.Context, id int64, response, note string) (Event, error) {
	response, err := normalizeResponse(response)
	if err != nil {
		return Event{}, err
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	r, err := s.entry(ctx, id)
	if err != nil {
		return Event{}, err
	}
	cal, c, err := r.calendarData()
	if err != nil {
		return Event{}, err
	}
	accounts, err := s.store.ListAccounts()
	if err != nil {
		return Event{}, err
	}
	view := r.view(c, accounts)
	if !view.CanRespond {
		return Event{}, ErrReadOnly
	}
	if r.attendee == "" {
		account, err := s.account(view.MailAccount)
		if err != nil {
			return Event{}, err
		}
		r.attendee = matchedAttendee(c, account)
	}
	inv := invitation{cal: cal, component: c, key: r.entryKey, account: view.MailAccount, attendee: r.attendee, messageID: r.messageID}
	if inv.messageID != 0 {
		inv.message, _ = s.store.MessageByID(inv.messageID)
	}
	return s.respondInvitation(ctx, inv, r, response, note)
}

func (s *Service) respondInvitation(ctx context.Context, inv invitation, r entry, response, note string) (Event, error) {
	note = strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(note))
	if utf8.RuneCountInString(note) > 2000 || strings.ContainsRune(note, 0) {
		return Event{}, fmt.Errorf("%w: use a message of up to 2,000 characters", ErrInvalid)
	}
	account, err := s.account(inv.account)
	if err != nil || identity(account, inv.attendee) == "" {
		return Event{}, fmt.Errorf("%w: the attendee must match a mailbox identity", ErrInvalid)
	}
	var src source
	switch {
	case r.id != 0:
		src, err = s.source(ctx, r.calendarID)
	default:
		var dst Calendar
		dst, err = s.DefaultCalendar(ctx, inv.account)
		if err == nil {
			src, err = s.source(ctx, dst.ID)
		}
	}
	if err != nil {
		return Event{}, err
	}
	if !src.Writable {
		return Event{}, ErrReadOnly
	}

	var cal *ical.Calendar
	var component *ical.Component
	if r.id != 0 {
		cal, _, err = r.calendarData()
		if err != nil {
			return Event{}, err
		}
		component = eventComponent(cal, inv.key.uid, inv.key.recurrence)
	} else {
		cal = newCalendar()
	}
	native := component != nil && r.providerManaged(component, inv.attendee)
	if native && note != "" {
		return Event{}, fmt.Errorf("%w: reply by email to send a message for a provider-managed invitation", ErrInvalid)
	}
	sameSequence := component != nil && sequence(component) == sequence(inv.component) && !newerInvitation(inv.component, component)
	var existingResponse string
	if component != nil {
		if p := attendeeProp(component, inv.attendee); p != nil {
			existingResponse = strings.ToLower(p.Params.Get(ical.ParamParticipationStatus))
		}
	}
	sameReply := sameSequence && (r.response == response || native && existingResponse == response)
	if sameReply && note != "" {
		lastNote, err := s.latestReplyNote(ctx, r.id, inv.key)
		if err != nil {
			return Event{}, err
		}
		sameReply = lastNote == note
	}
	if sameReply {
		if r.scheduleStatus == "failed" {
			if err := s.retryLatestScheduling(ctx, r.id); err != nil {
				return Event{}, err
			}
		}
		if err := clearPendingInvitation(ctx, s.store.DB, inv); err != nil {
			return Event{}, err
		}
		return s.Event(ctx, r.id)
	}
	if native && !sameSequence {
		return Event{}, fmt.Errorf("%w: refresh the provider calendar before replying to this update", ErrConflict)
	}
	if !native && !sameSequence {
		replacement := ical.NewComponent(ical.CompEvent)
		replacement.Props = cloneProps(inv.component.Props)
		replacement.Children = inv.component.Children
		cal.Children = replaceComponent(cal.Children, component, replacement)
		component = replacement
		mergeTimezones(cal, inv.cal)
	}
	for i := range component.Props[ical.PropAttendee] {
		p := &component.Props[ical.PropAttendee][i]
		if mailbox(p.Value) == inv.attendee {
			p.Params.Set(ical.ParamParticipationStatus, strings.ToUpper(response))
			p.Params.Del(ical.ParamRSVP)
		}
	}
	if src.Kind == "caldav" && !native {
		disableProviderScheduling(component)
	}
	raw, err := encodeCalendar(cal)
	if err != nil {
		return Event{}, err
	}
	href, etag := r.href, r.etag
	if href == "" {
		href = uuid.NewString() + ".ics"
	}
	if src.Kind != "local" {
		href, etag, err = putRemote(ctx, src, href, etag, raw, r.id == 0)
		if err != nil {
			return Event{}, err
		}
	}
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return Event{}, err
	}
	defer func() { _ = tx.Rollback() }()
	link := entryLink{inv.account, inv.attendee, response, inv.messageID}
	ids, err := persistObject(ctx, tx, src, href, etag, raw, cal, map[entryKey]entryLink{inv.key: link}, true, "mimux")
	if err != nil {
		return Event{}, err
	}
	id := ids[inv.key]
	if native {
		if _, err := tx.ExecContext(ctx, `UPDATE calendar_entries SET provider_responded_at=unixepoch() WHERE id=?`, id); err != nil {
			return Event{}, err
		}
		if err := recordChange(ctx, tx, src, "calendar.invitation.responded", id, "mimux"); err != nil {
			return Event{}, err
		}
	} else {
		reply := replyComponent(component, inv.attendee, response)
		if note != "" {
			reply.Props.SetText(ical.PropComment, note)
		}
		event := eventView(component)
		event.MailAccount, event.Organizer = inv.account, inv.attendee
		organizer := inviter(component)
		job := meetingJob(id, src, event, "REPLY", []string{organizer})
		if inv.message != nil {
			job.replySubject = inv.message.Subject
			job.inReplyTo = inv.message.MessageID
			if job.inReplyTo != "" {
				job.references = mail.ComputeReferences(inv.message.Refs, job.inReplyTo)
			}
		}
		job.operation = fmt.Sprintf("reply:%d:%d:%d:%s", id, r.revision, sequence(component), response)
		// If the legacy mail handler already delivered this identical reply,
		// save the event without sending it again.
		legacy, recorded, legacyErr := legacyRSVP(ctx, tx, inv.account, inv.key.uid)
		if legacyErr != nil {
			return Event{}, legacyErr
		}
		if note != "" || inv.key.recurrence != "" || r.id != 0 || !recorded ||
			legacy.Sequence != sequence(component) || !strings.EqualFold(legacy.PartStat, response) {
			if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_scheduling WHERE event_id=? AND method='REPLY' AND state='pending'`, id); err != nil {
				return Event{}, err
			}
			if err := prepareJob(ctx, tx, job, cal, reply); err != nil {
				return Event{}, err
			}
		}
	}
	if err := clearPendingInvitation(ctx, tx, inv); err != nil {
		return Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Event{}, err
	}
	s.wakeScheduler()
	return s.Event(ctx, id)
}

func (s *Service) latestReplyNote(ctx context.Context, id int64, key entryKey) (string, error) {
	var data string
	err := s.store.DB.QueryRowContext(ctx, `SELECT data FROM calendar_scheduling
		WHERE event_id=? AND method='REPLY' ORDER BY id DESC LIMIT 1`, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	cal, err := parseCalendar([]byte(data))
	if err != nil {
		return "", err
	}
	if reply := eventComponent(cal, key.uid, key.recurrence); reply != nil {
		return field(reply.Props, ical.PropComment), nil
	}
	return "", nil
}

func legacyRSVP(ctx context.Context, tx *sql.Tx, account, uid string) (store.RSVP, bool, error) {
	var old store.RSVP
	err := tx.QueryRowContext(ctx, "SELECT partstat,sequence FROM calendar_rsvps WHERE account=? AND uid=?",
		account, uid).Scan(&old.PartStat, &old.Sequence)
	if errors.Is(err, sql.ErrNoRows) {
		return old, false, nil
	}
	return old, err == nil, err
}

func replyComponent(original *ical.Component, attendee, response string) *ical.Component {
	out := ical.NewComponent(ical.CompEvent)
	copyProps := cloneProps(original.Props)
	for _, name := range []string{ical.PropUID, ical.PropSummary, ical.PropOrganizer,
		ical.PropRecurrenceID, ical.PropDateTimeStart, ical.PropSequence} {
		if prop := copyProps.Get(name); prop != nil {
			p := *prop
			p.Params.Del("SCHEDULE-AGENT")
			out.Props.Set(&p)
		}
	}
	out.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	p := ical.NewProp(ical.PropAttendee)
	p.Value = "mailto:" + attendee
	p.Params.Set(ical.ParamParticipationStatus, strings.ToUpper(response))
	out.Props.Set(p)
	return out
}

func (s *Service) MessageCopy(ctx context.Context, messageID int64) (Event, error) {
	return s.messageCopy(ctx, messageID, 0)
}

func (s *Service) messageCopy(ctx context.Context, messageID, calendarID int64) (Event, error) {
	var id int64
	err := s.store.DB.QueryRowContext(ctx, `SELECT e.id FROM calendar_entries e JOIN calendar_objects o ON o.id=e.object_id
		WHERE e.message_id=? AND e.attendee='' AND e.mail_account='' AND (?=0 OR o.calendar_id=?) ORDER BY e.id DESC LIMIT 1`,
		messageID, calendarID, calendarID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, err
	}
	return s.Event(ctx, id)
}

func (s *Service) AddMessageCopy(ctx context.Context, msg *store.Message, calendarID int64) (Event, error) {
	inv, err := s.readInvitation(ctx, msg)
	if err != nil {
		return Event{}, err
	}
	if inv.method == "CANCEL" || inv.method == "REPLY" || eventView(inv.component).Cancelled {
		return Event{}, fmt.Errorf("%w: select an active calendar event to copy", ErrInvalid)
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	if calendarID == 0 {
		dst, err := s.DefaultCalendar(ctx, inv.account)
		if err != nil {
			return Event{}, err
		}
		calendarID = dst.ID
	}
	if existing, err := s.messageCopy(ctx, msg.ID, calendarID); !errors.Is(err, ErrNotFound) {
		return existing, err
	}
	src, err := s.source(ctx, calendarID)
	if err != nil {
		return Event{}, err
	}
	if !src.Writable {
		return Event{}, ErrReadOnly
	}
	cal := newCalendar()
	uid := uuid.NewString() + "@mimux"
	mergeTimezones(cal, inv.cal)
	// A copied series retains its recurrence overrides and time zones. A
	// forwarded occurrence on its own becomes a single personal event.
	for _, original := range inv.cal.Children {
		if original.Name != ical.CompEvent || field(original.Props, ical.PropUID) != inv.key.uid {
			continue
		}
		c := ical.NewComponent(ical.CompEvent)
		c.Props = cloneProps(original.Props)
		c.Children = original.Children
		c.Props.SetText(ical.PropUID, uid)
		c.Props.Del(ical.PropAttendee)
		c.Props.Del(ical.PropOrganizer)
		c.Props.Del(ical.PropSequence)
		if inv.key.recurrence != "" && eventComponent(inv.cal, inv.key.uid, "") == nil {
			c.Props.Del(ical.PropRecurrenceID)
		}
		cal.Children = append(cal.Children, c)
	}
	raw, err := encodeCalendar(cal)
	if err != nil {
		return Event{}, err
	}
	href, etag := uid+".ics", ""
	if src.Kind != "local" {
		href, etag, err = putRemote(ctx, src, href, etag, raw, true)
		if err != nil {
			return Event{}, err
		}
	}
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return Event{}, err
	}
	defer func() { _ = tx.Rollback() }()
	key := entryKey{uid, inv.key.recurrence}
	if eventComponent(cal, uid, "") != nil {
		key.recurrence = ""
	}
	ids, err := persistObject(ctx, tx, src, href, etag, raw, cal,
		map[entryKey]entryLink{key: {messageID: msg.ID}}, true, "mimux")
	if err != nil {
		return Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Event{}, err
	}
	return s.Event(ctx, ids[key])
}
