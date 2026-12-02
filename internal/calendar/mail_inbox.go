// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"github.com/mattmezza/mimux/internal/store"
)

type PendingInvitation struct {
	MessageID, FolderID int64
	Sequence            int
	Event
	key               entryKey
	account, attendee string
	recurrenceData    string
	legacyRecurrence  bool
	cancelled         map[string]bool
}

func (s *Service) PendingInvitations(ctx context.Context) ([]PendingInvitation, error) {
	items, err := s.pendingInvitations(ctx, 26)
	if err != nil {
		return nil, err
	}
	for i := range items {
		inv := &items[i]
		if r, err := s.findInvitation(ctx, inv.key, inv.account, inv.attendee, inv.Organizer, false); err == nil && r.autoSchedule {
			if _, c, err := r.calendarData(); err == nil {
				inv.ProviderSchedules = r.providerManaged(c, inv.attendee)
			}
		}
	}
	return items, nil
}

func (s *Service) PendingAutomationInvitations(ctx context.Context) ([]PendingInvitation, error) {
	items, err := s.MailInvitations(ctx)
	if err != nil {
		return nil, err
	}
	visible := make([]PendingInvitation, 0)
	for _, item := range items {
		if item.attendee == "" {
			continue
		}
		src, err := s.invitationDestination(ctx, item)
		if err != nil {
			return nil, err
		}
		if src.Automation {
			item.CalendarID = src.ID
			visible = append(visible, item)
		}
	}
	return visible, nil
}

func (s *Service) pendingInvitations(ctx context.Context, limit int) ([]PendingInvitation, error) {
	return s.queryPendingInvitations(ctx, true, limit)
}

// MailInvitations returns all indexed requests that still need a reply. The
// workspace uses the index so viewing the list does not download mail bodies.
func (s *Service) MailInvitations(ctx context.Context) ([]PendingInvitation, error) {
	return s.queryPendingInvitations(ctx, false, -1)
}

// CalendarMailInvitations resolves an existing provider or local entry before
// falling back to the same mailbox default an RSVP uses.
func (s *Service) CalendarMailInvitations(ctx context.Context) ([]PendingInvitation, error) {
	items, err := s.MailInvitations(ctx)
	if err != nil {
		return nil, err
	}
	for i := range items {
		item := &items[i]
		r, err := s.findInvitation(ctx, item.key, item.account, item.attendee, item.Organizer, false)
		if err == nil {
			item.CalendarID = r.calendarID
		} else if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	return items, nil
}

func (s *Service) queryPendingInvitations(ctx context.Context, recentOnly bool, limit int) ([]PendingInvitation, error) {
	rows, err := s.store.DB.QueryContext(ctx, `SELECT m.id,COALESCE(m.pending_folder_id,m.folder_id),i.title,i.organizer,i.starts,i.ends,i.all_day,i.sequence,i.stamp,
		i.account,i.attendee,i.uid,i.recurrence_id,COALESCE(i.recurrence_data,''),i.recurrence_data IS NULL,
		COALESCE((SELECT group_concat(DISTINCT c.recurrence_id) FROM calendar_mail c WHERE c.account=i.account
			AND c.uid=i.uid AND c.organizer=i.organizer AND c.method='CANCEL' AND c.recurrence_id<>''
			AND (c.sequence,c.stamp)>=(i.sequence,i.stamp) AND NOT EXISTS
			(SELECT 1 FROM calendar_mail u WHERE u.account=c.account AND u.uid=c.uid AND u.organizer=c.organizer
			AND u.recurrence_id=c.recurrence_id AND u.method='REQUEST' AND u.attendee=i.attendee
			AND (u.sequence,u.stamp)>(c.sequence,c.stamp))), '')
		FROM calendar_mail i JOIN messages m ON m.id=i.message_id
		WHERE i.state='pending' AND (NOT ? OR i.ends >= unixepoch()-86400 OR i.recurrence_data<>'')
		ORDER BY i.starts,i.message_id LIMIT ?`, recentOnly, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var invitations []PendingInvitation
	for rows.Next() {
		var inv PendingInvitation
		var start, end int64
		var cancelled string
		if err := rows.Scan(&inv.MessageID, &inv.FolderID, &inv.Title, &inv.Organizer, &start, &end, &inv.AllDay, &inv.Sequence, &inv.invitationStamp,
			&inv.account, &inv.attendee, &inv.key.uid, &inv.key.recurrence, &inv.recurrenceData, &inv.legacyRecurrence, &cancelled); err != nil {
			return nil, err
		}
		inv.Start, inv.End = time.Unix(start, 0).UTC(), time.Unix(end, 0).UTC()
		inv.Event.MessageID, inv.MailAccount, inv.InvitationAttendee = inv.MessageID, inv.account, inv.attendee
		inv.invitationSequence = inv.Sequence
		inv.UID, inv.RecurrenceID, inv.Response = inv.key.uid, inv.key.recurrence, "needs-action"
		inv.Occurrence = inv.RecurrenceID
		if cancelled != "" && inv.key.recurrence == "" {
			inv.cancelled = make(map[string]bool)
			for key := range strings.SplitSeq(cancelled, ",") {
				inv.cancelled[key] = true
			}
		}
		invitations = append(invitations, inv)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()
	defaults := make(map[string]int64)
	for i := range invitations {
		item := &invitations[i]
		id, loaded := defaults[item.account]
		if !loaded {
			dst, err := s.DefaultCalendar(ctx, item.account)
			if err != nil {
				return nil, err
			}
			id = dst.ID
			defaults[item.account] = id
		}
		item.CalendarID = id
		if item.key.recurrence == "" && item.legacyRecurrence && s.mail != nil {
			// Older pending rows predate the indexed series payload.
			item.recurrenceData = string(s.mail.CachedCalendarData(item.MessageID))
		}
		if item.recurrenceData == "" {
			continue
		}
		if cal, err := parseCalendar([]byte(item.recurrenceData)); err == nil {
			if master := eventComponent(cal, item.UID, ""); master != nil {
				series := eventView(master)
				item.Recurring, item.RecurrenceRule, item.CustomRecurrence = series.Recurring, series.RecurrenceRule, series.CustomRecurrence
			}
		}
	}
	return invitations, nil
}

func (inv PendingInvitation) Occurrences(from, to time.Time) []Event {
	if !inv.Recurring || inv.RecurrenceID != "" {
		if overlaps(inv.Event, from, to) {
			return []Event{inv.Event}
		}
		return nil
	}
	cal, err := parseCalendar([]byte(inv.recurrenceData))
	if err != nil {
		return nil
	}
	master := eventComponent(cal, inv.UID, "")
	if master == nil {
		return nil
	}
	exceptions := make(map[string]bool)
	for key := range inv.cancelled {
		exceptions[key] = true
	}
	var result []Event
	decorate := func(event Event) Event {
		event.MessageID, event.CalendarID, event.MailAccount = inv.MessageID, inv.CalendarID, inv.MailAccount
		event.Response, event.InvitationAttendee = inv.Response, inv.InvitationAttendee
		return event
	}
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent || field(c.Props, ical.PropUID) != inv.UID || inviter(c) != inv.Organizer {
			continue
		}
		item := eventView(c)
		if item.RecurrenceID == "" {
			continue
		}
		if !item.Cancelled && !exceptions[item.RecurrenceID] && attendeeProp(c, inv.attendee) != nil && overlaps(item, from, to) {
			item.Occurrence, item.Recurring = item.RecurrenceID, true
			result = append(result, decorate(item))
		}
		exceptions[item.RecurrenceID] = true
	}
	return append(result, occurrences(master, decorate(eventView(master)), from, to, exceptions)...)
}

func (s *Service) startCalendarMail(ctx context.Context) {
	if s.mail == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for ctx.Err() == nil {
			s.pollCalendarMail(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (s *Service) pollCalendarMail(ctx context.Context) {
	rows, err := s.store.DB.QueryContext(ctx, `SELECT message_id FROM calendar_mail
		WHERE state='queued' AND next_attempt <= unixepoch() ORDER BY next_attempt,message_id LIMIT 16`)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("calendar mail queue", "err", err)
		}
		return
	}
	var pending []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			break
		}
		pending = append(pending, id)
	}
	if err == nil {
		err = rows.Err()
	}
	_ = rows.Close()
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("read calendar mail queue", "err", err)
		}
		return
	}
	for _, id := range pending {
		if ctx.Err() != nil {
			return
		}
		messageCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := s.processCalendarMail(messageCtx, id)
		cancel()
		if err != nil && ctx.Err() == nil {
			_, retryErr := s.store.DB.ExecContext(ctx, `UPDATE calendar_mail
				SET attempts=attempts+1,next_attempt=unixepoch()+60*(1 << min(attempts,6)),
				    state=CASE WHEN attempts >= 5 THEN 'done' ELSE 'queued' END
				WHERE message_id=? AND state='queued'`, id)
			if retryErr != nil {
				slog.Warn("reschedule calendar mail", "message", id, "err", retryErr)
			}
		}
	}
}

func (s *Service) processCalendarMail(ctx context.Context, id int64) error {
	msg, err := s.store.MessageByID(id)
	if err != nil || msg == nil {
		return err
	}
	if msg.Date.Before(time.Now().Add(-45 * 24 * time.Hour)) {
		return s.recoverCachedInvite(ctx, msg)
	}
	inv, err := s.readInvitation(ctx, msg)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
		return s.completeCalendarMail(ctx, id)
	}
	if err != nil {
		return err
	}
	if inv.method == "REPLY" {
		s.mutations.Lock()
		err := s.applyGuestReply(ctx, inv, mailbox(msg.FromAddress))
		s.mutations.Unlock()
		if err != nil {
			return err
		}
		return s.completeCalendarMail(ctx, id)
	}
	organizer := inviteIndexOrganizer(inv, msg)
	if organizer == "" {
		return s.completeCalendarMail(ctx, id)
	}
	if !inv.canReply() && inv.method == "REQUEST" {
		return s.indexCalendarMail(ctx, inv, organizer, "done", entry{})
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	state := "done"
	match, err := s.locateInvitation(ctx, inv)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if inv.canReply() {
		switch match.id {
		case 0:
			state = "pending"
		default:
			_, c, err := match.calendarData()
			if err != nil {
				return err
			}
			reply := attendeeProp(c, inv.attendee)
			var response string
			if reply != nil {
				response, _ = normalizeResponse(reply.Params.Get(ical.ParamParticipationStatus))
			}
			version := compareInvitationToSaved(inv.component, c, match.kind)
			if version > 0 || version == 0 &&
				(match.recurrence != inv.key.recurrence || match.response == "" && response == "" && !eventView(c).Cancelled) {
				state = "pending"
			}
		}
	}
	if match.kind == "local" && organizer == mailbox(msg.FromAddress) {
		if _, err := s.refreshInvitation(ctx, match, inv); err != nil {
			return err
		}
	}
	return s.indexCalendarMail(ctx, inv, organizer, state, match)
}

func inviteIndexOrganizer(inv invitation, msg *store.Message) string {
	organizer := inviter(inv.component)
	if inv.method == "REQUEST" || inv.method == "CANCEL" && organizer == mailbox(msg.FromAddress) {
		return organizer
	}
	return ""
}

func (s *Service) recoverCachedInvite(ctx context.Context, msg *store.Message) error {
	if s.mail == nil {
		return s.completeCalendarMail(ctx, msg.ID)
	}
	inv, err := s.parseInvitation(msg, s.mail.CachedCalendarData(msg.ID))
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
		return s.completeCalendarMail(ctx, msg.ID)
	}
	if err != nil {
		return err
	}
	organizer := inviteIndexOrganizer(inv, msg)
	if organizer == "" {
		return s.completeCalendarMail(ctx, msg.ID)
	}
	_, err = writeCalendarMail(ctx, s.store.DB, inv, organizer, "done", false)
	return err
}

func (s *Service) completeCalendarMail(ctx context.Context, id int64) error {
	_, err := s.store.DB.ExecContext(ctx, "UPDATE calendar_mail SET state='done' WHERE message_id=?", id)
	return err
}

func invitationStamp(c *ical.Component) int64 {
	t, err := parseTime(c.Props.Get(ical.PropDateTimeStamp), time.UTC)
	if err != nil {
		return 0
	}
	return t.Unix()
}

func newerInvitation(a, b *ical.Component) bool {
	return sequence(a) > sequence(b) || sequence(a) == sequence(b) && invitationStamp(a) > invitationStamp(b)
}

func compareInvitationToSaved(request, saved *ical.Component, calendarKind string) int {
	version := cmp.Compare(sequence(request), sequence(saved))
	if version != 0 || calendarKind == "caldav" {
		// A CalDAV resource's DTSTAMP can change when the provider rewrites
		// the event. SEQUENCE is shared with the organizer's email request.
		return version
	}
	return cmp.Compare(invitationStamp(request), invitationStamp(saved))
}

func (s *Service) indexCalendarMail(ctx context.Context, inv invitation, organizer, state string, match entry) error {
	ev := eventView(inv.component)
	if state == "pending" && (ev.Start.IsZero() || ev.End.IsZero()) {
		return s.completeCalendarMail(ctx, inv.messageID)
	}
	isCancel := inv.method == "CANCEL"
	var dst Calendar
	var err error
	switch {
	case (state == "pending" || isCancel) && match.id != 0:
		dst, err = s.Calendar(ctx, match.calendarID)
	case state == "pending" || isCancel:
		dst, err = s.DefaultCalendar(ctx, inv.account)
	}
	if err != nil {
		return err
	}
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	alreadySeen, err := supersedingInvitation(ctx, tx, inv, organizer, true)
	if err != nil {
		return err
	}
	if alreadySeen {
		// Retain older versions even when the worker sees the update first.
		// They still belong to the same mail thread and supply its old time.
		state = "done"
	} else if inv.canReply() || isCancel {
		// An organizer can omit attendees in a cancellation. Only announce
		// it when the calendar or a previously indexed request identifies us.
		if isCancel && match.id == 0 && inv.attendee == "" {
			var addressed bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM calendar_mail WHERE account=? AND uid=?
				AND organizer=? AND method='REQUEST' AND attendee<>'' AND (recurrence_id=? OR recurrence_id='' OR ?))`,
				inv.account, inv.key.uid, organizer, inv.key.recurrence, inv.key.recurrence == "").Scan(&addressed); err != nil {
				return err
			}
			if !addressed {
				dst.Automation = false
			}
		}
		if err := clearPendingInvitation(ctx, tx, inv); err != nil {
			return err
		}
	}
	var indexed bool
	if dst.Automation && !alreadySeen {
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM calendar_mail WHERE message_id=? AND uid<>'')`, inv.messageID).Scan(&indexed); err != nil {
			return err
		}
	}
	_, err = writeCalendarMail(ctx, tx, inv, organizer, state, false)
	if err != nil {
		return err
	}
	if dst.Automation && !indexed && !alreadySeen && (state == "pending" || isCancel) {
		event := "calendar.invitation.received"
		if isCancel {
			event = "calendar.invitation.cancelled"
		}
		change := store.InvitationChange{Method: inv.method, Sequence: sequence(inv.component), MessageID: inv.messageID}
		if err := store.RecordInvitationChange(ctx, tx, event, dst.ID, inv.messageID, "mail", 0, inv.key.recurrence, change); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type calendarMailQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func supersedingInvitation(ctx context.Context, db calendarMailQuerier, inv invitation, organizer string, includeSameVersion bool) (bool, error) {
	var superseded bool
	// CANCEL wins over REQUEST at the same version. A final tie counts only
	// when deduplicating newly received mail.
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM calendar_mail WHERE message_id<>? AND account=? AND uid=?
		AND (recurrence_id=? OR method='CANCEL' AND recurrence_id='') AND organizer=?
		AND (method='CANCEL' OR method='REQUEST' AND (attendee=? OR ?))
		AND (sequence, stamp, method='CANCEL', ?) > (?,?,?,0))`, inv.messageID, inv.account, inv.key.uid, inv.key.recurrence,
		organizer, inv.attendee, inv.method == "CANCEL", includeSameVersion, sequence(inv.component), invitationStamp(inv.component), inv.method == "CANCEL").Scan(&superseded)
	return superseded, err
}

type calendarMailUpdater interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func writeCalendarMail(ctx context.Context, db calendarMailUpdater, inv invitation, organizer, state string, onlyMissing bool) (sql.Result, error) {
	ev := eventView(inv.component)
	var recurrenceData string
	if state == "pending" && ev.Recurring {
		recurrenceData, _ = encodeCalendar(inv.cal)
	}
	return db.ExecContext(ctx, `INSERT INTO calendar_mail
		(message_id,state,account,uid,recurrence_id,organizer,method,attendee,sequence,stamp,title,starts,ends,all_day,recurrence_data)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(message_id) DO UPDATE SET state=excluded.state, account=excluded.account,
		uid=excluded.uid, recurrence_id=excluded.recurrence_id, organizer=excluded.organizer, method=excluded.method,
		attendee=excluded.attendee, sequence=excluded.sequence, stamp=excluded.stamp, title=excluded.title,
		starts=excluded.starts, ends=excluded.ends, all_day=excluded.all_day, recurrence_data=excluded.recurrence_data
		WHERE NOT ? OR (calendar_mail.state='done' AND calendar_mail.uid='')`,
		inv.messageID, state, inv.account, inv.key.uid, inv.key.recurrence, organizer, inv.method, inv.attendee,
		sequence(inv.component), invitationStamp(inv.component), ev.Title, ev.Start.Unix(), ev.End.Unix(), ev.AllDay, recurrenceData, onlyMissing)
}

func clearPendingInvitation(ctx context.Context, db calendarMailUpdater, inv invitation) error {
	n := sequence(inv.component)
	_, err := db.ExecContext(ctx, `UPDATE calendar_mail SET state='done',recurrence_data=''
		WHERE state='pending' AND account=? AND uid=? AND (recurrence_id=? OR ?)
		AND organizer=? AND (attendee=? OR ?) AND (sequence<? OR (sequence=? AND stamp<=?))`,
		inv.account, inv.key.uid, inv.key.recurrence, inv.method == "CANCEL" && inv.key.recurrence == "",
		inviter(inv.component), inv.attendee, inv.method == "CANCEL", n, n, invitationStamp(inv.component))
	return err
}

func (s *Service) cancellationReceived(ctx context.Context, inv invitation) (bool, error) {
	var cancelled bool
	n := sequence(inv.component)
	err := s.store.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM calendar_mail WHERE account=? AND uid=?
		AND (recurrence_id=? OR recurrence_id='') AND organizer=? AND method='CANCEL'
		AND (sequence>? OR (sequence=? AND stamp>=?)))`,
		inv.account, inv.key.uid, inv.key.recurrence, inviter(inv.component), n, n, invitationStamp(inv.component)).Scan(&cancelled)
	return cancelled, err
}

// InvitationHistory holds the adjacent prior request and newest superseding
// message for the event and occurrence. The latest version may still be in the
// mail queue the first time its predecessor is opened.
type InvitationHistory struct {
	Previous               Event
	NewerID, NewerFolderID int64
}

func (s *Service) MessageInvitationHistory(ctx context.Context, msg *store.Message) (InvitationHistory, error) {
	inv, err := s.readInvitation(ctx, msg)
	if err != nil {
		return InvitationHistory{}, err
	}
	organizer := inviteIndexOrganizer(inv, msg)
	if organizer != "" {
		// Browsing a loaded invitation can fill an old or missing index row
		// without generating pending work, changing a response, or sending mail.
		if _, err := writeCalendarMail(ctx, s.store.DB, inv, organizer, "done", true); err != nil {
			return InvitationHistory{}, err
		}
	}
	if inv.method != "REQUEST" {
		return InvitationHistory{}, nil
	}
	var info InvitationHistory
	var start, end int64
	n, stamp := sequence(inv.component), invitationStamp(inv.component)
	err = s.store.DB.QueryRowContext(ctx, `SELECT starts,ends,all_day FROM calendar_mail
		WHERE account=? AND uid=? AND recurrence_id=? AND organizer=? AND method='REQUEST'
		AND (sequence,stamp) < (?,?) AND ends > starts ORDER BY sequence DESC,stamp DESC,message_id DESC LIMIT 1`,
		inv.account, inv.key.uid, inv.key.recurrence, organizer, n, stamp).
		Scan(&start, &end, &info.Previous.AllDay)
	switch {
	case err == nil:
		info.Previous.Start, info.Previous.End = time.Unix(start, 0).UTC(), time.Unix(end, 0).UTC()
	case !errors.Is(err, sql.ErrNoRows):
		return info, err
	case inv.canReply():
		r, err := s.locateInvitation(ctx, inv)
		if err == nil {
			if _, previous, err := r.calendarData(); err == nil && r.recurrence == inv.key.recurrence && compareInvitationToSaved(inv.component, previous, r.kind) > 0 {
				info.Previous = eventView(previous)
			}
		}
	}
	info.NewerID, info.NewerFolderID, err = s.newerRequestReceived(ctx, inv)
	return info, err
}

func (s *Service) newerRequestReceived(ctx context.Context, inv invitation) (id, folder int64, err error) {
	err = s.store.DB.QueryRowContext(ctx, `SELECT cm.message_id,COALESCE(m.pending_folder_id,m.folder_id) FROM calendar_mail cm JOIN messages m ON m.id=cm.message_id
		WHERE cm.account=? AND cm.uid=? AND cm.recurrence_id=? AND cm.organizer=? AND cm.method='REQUEST'
		AND cm.attendee=? AND (cm.sequence,cm.stamp) > (?,?) ORDER BY cm.sequence DESC,cm.stamp DESC,cm.message_id DESC LIMIT 1`,
		inv.account, inv.key.uid, inv.key.recurrence, inviter(inv.component), inv.attendee, sequence(inv.component), invitationStamp(inv.component)).
		Scan(&id, &folder)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return id, folder, err
}
