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
	generated bool
}

func (inv invitation) version() store.CalendarInvitationVersion {
	return store.CalendarInvitationVersion{
		Account: inv.account, UID: inv.key.uid, RecurrenceID: inv.key.recurrence, Organizer: inviter(inv.component),
		Attendee: inv.attendee, Sequence: sequence(inv.component), Stamp: invitationStamp(inv.component),
	}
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
	r, err := s.findInvitation(ctx, inv.key, inv.account, inv.attendee, inviter(inv.component), inv.method == "CANCEL")
	if errors.Is(err, ErrNotFound) && inv.key.recurrence == "" && (inv.method == "CANCEL" || inv.attendee != "" && eventView(inv.component).Recurring) {
		return s.findSeriesMember(ctx, inv.key.uid, inv.account, inv.attendee, inviter(inv.component))
	}
	return r, err
}

func (s *Service) findSeriesMember(ctx context.Context, uid, account, attendee, organizer string) (entry, error) {
	if organizer == "" {
		return entry{}, ErrNotFound
	}
	rows, err := s.entries(ctx, ` WHERE e.uid=? AND e.recurrence_id<>'' AND e.mail_account=? AND e.attendee<>''
		AND (e.attendee=? OR ?='') ORDER BY e.id`, uid, account, attendee, attendee)
	if err != nil {
		return entry{}, err
	}
	for _, r := range rows {
		if _, c, err := r.calendarData(); err == nil && inviter(c) == organizer {
			return r, nil
		}
	}
	return entry{}, ErrNotFound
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
	return s.InvitationOccurrenceCalendar(ctx, msg, "")
}

func (s *Service) InvitationOccurrenceCalendar(ctx context.Context, msg *store.Message, occurrence string) (Calendar, error) {
	inv, err := s.readInvitation(ctx, msg)
	if err != nil {
		return Calendar{}, err
	}
	if occurrence != "" {
		inv, err = invitationOccurrence(inv, occurrence)
		if err != nil {
			return Calendar{}, err
		}
	}
	_, dst, err := s.resolveInvitationCalendar(ctx, inv)
	return dst, err
}

func (s *Service) resolveInvitationCalendar(ctx context.Context, inv invitation) (entry, Calendar, error) {
	r, err := s.locateInvitation(ctx, inv)
	if err == nil {
		dst, err := s.Calendar(ctx, r.calendarID)
		return r, dst, err
	}
	if !errors.Is(err, ErrNotFound) {
		return entry{}, Calendar{}, err
	}
	dst, err := s.DefaultCalendar(ctx, inv.account)
	return entry{}, dst, err
}

func (s *Service) invitationDestination(ctx context.Context, item PendingInvitation) (Calendar, error) {
	r, err := s.findInvitation(ctx, item.key, item.account, item.attendee, item.Organizer, false)
	if errors.Is(err, ErrNotFound) && item.key.recurrence == "" && item.Recurring {
		r, err = s.findSeriesMember(ctx, item.key.uid, item.account, item.attendee, item.Organizer)
	}
	if err == nil {
		return s.Calendar(ctx, r.calendarID)
	}
	if !errors.Is(err, ErrNotFound) {
		return Calendar{}, err
	}
	return s.DefaultCalendar(ctx, item.account)
}

func (s *Service) InviteEvent(ctx context.Context, msg *store.Message) (Event, error) {
	return s.InviteEventOccurrence(ctx, msg, "")
}

func (s *Service) InviteEventOccurrence(ctx context.Context, msg *store.Message, occurrence string) (Event, error) {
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
			return s.EventOccurrence(ctx, id, occurrence)
		}
	}
	return s.EventOccurrence(ctx, r.id, occurrence)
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
	links := make(map[entryKey]entryLink)
	if inv.method == "REQUEST" {
		if prior != nil && inv.key.recurrence == "" {
			removeObsoleteInstances(cal, incoming, eventView(prior), recurrenceDatesChanged(prior, incoming))
		}
		mergeInvitationSeries(cal, inv, links, false)
	}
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
	links[inv.key] = link
	ids, err := persistObject(ctx, tx, src, r.href, r.etag, raw, cal, links, true, "mail")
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

func mergeInvitationSeries(cal *ical.Calendar, inv invitation, links map[entryKey]entryLink, clientScheduling bool) {
	for _, c := range inv.cal.Children {
		if c.Name != ical.CompEvent || field(c.Props, ical.PropUID) != inv.key.uid ||
			inviter(c) != inviter(inv.component) || attendeeProp(c, inv.attendee) == nil {
			continue
		}
		key := entryKey{inv.key.uid, recurrenceKey(c.Props.Get(ical.PropRecurrenceID))}
		if key == inv.key {
			continue
		}
		prior := eventComponent(cal, key.uid, key.recurrence)
		if prior != nil && (inv.key.recurrence != "" || !newerInvitation(c, prior)) {
			continue
		}
		clone := ical.NewComponent(ical.CompEvent)
		clone.Props, clone.Children = cloneProps(c.Props), c.Children
		if clientScheduling {
			disableProviderScheduling(clone)
		}
		cal.Children = replaceComponent(cal.Children, prior, clone)
		links[key] = entryLink{account: inv.account, attendee: inv.attendee, messageID: inv.messageID}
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

// ResponseOptions controls placement of a new invitation and the mail identity
// used to deliver the reply. From does not replace the invited attendee.
type ResponseOptions struct {
	CalendarID, ExpectedRevision int64
	From, Note                   string
}

func (s *Service) RespondToMessage(ctx context.Context, msg *store.Message, response string) (Event, error) {
	return s.RespondToMessageWithNote(ctx, msg, response, "")
}

// RespondToMessageWithNote includes an optional iTIP COMMENT addressed to the
// organizer. It travels in the reply, not in the saved event.
func (s *Service) RespondToMessageWithNote(ctx context.Context, msg *store.Message, response, note string) (Event, error) {
	return s.RespondToMessageOccurrence(ctx, msg, "", response, note)
}

func (s *Service) RespondToMessageOccurrence(ctx context.Context, msg *store.Message, occurrence, response, note string) (Event, error) {
	return s.RespondToMessageWithOptions(ctx, msg, occurrence, response, ResponseOptions{Note: note})
}

func (s *Service) RespondToMessageWithOptions(ctx context.Context, msg *store.Message, occurrence, response string, options ResponseOptions) (Event, error) {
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
	if err := s.ensureCurrentInvitation(ctx, inv); err != nil {
		return Event{}, err
	}
	if occurrence != "" {
		inv, err = invitationOccurrence(inv, occurrence)
		if err != nil {
			return Event{}, err
		}
		if err := s.ensureCurrentInvitation(ctx, inv); err != nil {
			return Event{}, err
		}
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
		version := compareInvitationToSaved(inv.component, c, r.kind)
		if (inv.key.recurrence == r.recurrence && version < 0) ||
			(eventView(c).Cancelled && (r.recurrence == "" || version <= 0)) {
			return Event{}, ErrConflict
		}
	}
	return s.respondInvitation(ctx, inv, r, response, options)
}

func (s *Service) ensureCurrentInvitation(ctx context.Context, inv invitation) error {
	if cancelled, err := s.cancellationReceived(ctx, inv); err != nil {
		return err
	} else if cancelled {
		return ErrConflict
	}
	if newerID, _, err := s.newerRequestReceived(ctx, inv); err != nil {
		return err
	} else if newerID != 0 {
		return ErrConflict
	}
	return nil
}

func (s *Service) Respond(ctx context.Context, id int64, response string) (Event, error) {
	return s.RespondWithNote(ctx, id, response, "")
}

func (s *Service) RespondWithNote(ctx context.Context, id int64, response, note string) (Event, error) {
	return s.RespondOccurrenceWithNote(ctx, id, "", response, note)
}

func (s *Service) RespondOccurrenceWithNote(ctx context.Context, id int64, occurrence, response, note string) (Event, error) {
	return s.RespondWithOptions(ctx, id, occurrence, response, ResponseOptions{Note: note})
}

func (s *Service) RespondWithOptions(ctx context.Context, id int64, occurrence, response string, options ResponseOptions) (Event, error) {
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
	r, cal, c, generated, err := s.occurrenceData(ctx, r, occurrence)
	if err != nil {
		return Event{}, err
	}
	if options.ExpectedRevision > 0 && r.revision != options.ExpectedRevision {
		return Event{}, ErrConflict
	}
	accounts, err := s.store.ListAccounts()
	if err != nil {
		return Event{}, err
	}
	view := r.view(c, accounts)
	if !view.CanRespond {
		return Event{}, ErrReadOnly
	}
	if master := eventComponent(cal, r.uid, ""); master != nil && eventView(master).Cancelled {
		return Event{}, ErrReadOnly
	}
	if r.attendee == "" {
		account, err := s.account(view.MailAccount)
		if err != nil {
			return Event{}, err
		}
		r.attendee = matchedAttendee(c, account)
	}
	inv := invitation{cal: cal, component: c, key: entryKey{r.uid, view.RecurrenceID}, account: view.MailAccount,
		attendee: r.attendee, messageID: r.messageID, generated: generated}
	if inv.messageID != 0 {
		inv.message, _ = s.store.MessageByID(inv.messageID)
	}
	return s.respondInvitation(ctx, inv, r, response, options)
}

func invitationOccurrence(inv invitation, key string) (invitation, error) {
	master := eventView(inv.component)
	at, err := occurrenceTime(key, master)
	if err != nil {
		return invitation{}, err
	}
	key = occurrenceKey(at, master.AllDay)
	if inv.key.recurrence != "" && inv.key.recurrence != key {
		return invitation{}, ErrNotFound
	}
	if c := eventComponent(inv.cal, inv.key.uid, key); c != nil {
		if eventView(c).Cancelled || inviter(c) != master.Organizer || attendeeProp(c, inv.attendee) == nil {
			return invitation{}, ErrNotFound
		}
		inv.component = c
	} else {
		item, err := generatedOccurrence(inv.component, master, at)
		if err != nil {
			return invitation{}, err
		}
		inv.component, inv.generated = instanceComponent(inv.component, item), true
	}
	inv.key.recurrence = key
	return inv, nil
}

// InvitationOccurrence previews the email invitation or a specific occurrence
// before the series or any response has been saved to a calendar.
func (s *Service) InvitationOccurrence(ctx context.Context, msg *store.Message, key string) (Event, error) {
	inv, err := s.readInvitation(ctx, msg)
	if err != nil {
		return Event{}, err
	}
	if key != "" {
		inv, err = invitationOccurrence(inv, key)
		if err != nil {
			return Event{}, err
		}
	}
	item := eventView(inv.component)
	item.CanRespond, item.Occurrence = inv.canReply(), inv.key.recurrence
	item.MessageID, item.MailAccount, item.InvitationAttendee = inv.messageID, inv.account, inv.attendee
	item.invitationSequence, item.invitationStamp = sequence(inv.component), invitationStamp(inv.component)
	if item.CustomRecurrence && item.RecurrenceRule == "" {
		dates, _ := recurrenceSet(inv.component, item)
		item.RecurrenceDateCount = len(dates.All())
	}
	return item, nil
}

func (s *Service) FirstInvitationOccurrence(ctx context.Context, msg *store.Message) string {
	inv, err := s.readInvitation(ctx, msg)
	if err != nil || inv.key.recurrence != "" {
		return ""
	}
	event := eventView(inv.component)
	if !event.Recurring || event.Start.IsZero() {
		return ""
	}
	dates, _ := recurrenceSet(inv.component, event)
	next := dates.Iterator()
	for range 10000 {
		start, ok := next()
		if !ok {
			break
		}
		key := occurrenceKey(start, event.AllDay)
		if override := eventComponent(inv.cal, inv.key.uid, key); override == nil || !eventView(override).Cancelled {
			return key
		}
	}
	return ""
}

func (s *Service) InvitationOccurrenceData(ctx context.Context, msg *store.Message, key string) ([]byte, error) {
	inv, err := s.readInvitation(ctx, msg)
	if err != nil {
		return nil, err
	}
	inv, err = invitationOccurrence(inv, key)
	if err != nil {
		return nil, err
	}
	out := newCalendar()
	setText(out.Props, ical.PropMethod, inv.method)
	mergeTimezones(out, inv.cal)
	out.Children = append(out.Children, inv.component)
	raw, err := encodeCalendar(out)
	return []byte(raw), err
}

func (s *Service) SeriesInvitationMessage(ctx context.Context, msg *store.Message) (int64, error) {
	inv, err := s.readInvitation(ctx, msg)
	if err != nil {
		return 0, err
	}
	if inv.key.recurrence == "" {
		return inv.messageID, nil
	}
	var id int64
	err = s.store.DB.QueryRowContext(ctx, `SELECT message_id FROM calendar_mail
		WHERE account=? AND uid=? AND organizer=? AND attendee=? AND recurrence_id='' AND method='REQUEST'
		ORDER BY sequence DESC, stamp DESC, message_id DESC LIMIT 1`,
		inv.account, inv.key.uid, inviter(inv.component), inv.attendee).Scan(&id)
	return id, err
}

func (s *Service) respondInvitation(ctx context.Context, inv invitation, r entry, response string, options ResponseOptions) (Event, error) {
	note := strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(options.Note))
	if utf8.RuneCountInString(note) > 2000 || strings.ContainsRune(note, 0) {
		return Event{}, fmt.Errorf("%w: use a message of up to 2,000 characters", ErrInvalid)
	}
	account, err := s.account(inv.account)
	if err != nil || identity(account, inv.attendee) == "" {
		return Event{}, fmt.Errorf("%w: the attendee must match a mailbox identity", ErrInvalid)
	}
	sendAccount, sender := inv.account, identity(account, inv.attendee)
	if wanted := strings.TrimSpace(options.From); wanted != "" {
		if sender = identity(account, wanted); sender == "" {
			accounts, err := s.store.ListAccounts()
			if err != nil {
				return Event{}, err
			}
			for _, candidate := range accounts {
				if addr := identity(candidate, wanted); addr != "" {
					sendAccount, sender = candidate.Name, addr
					break
				}
			}
		}
		if sender == "" {
			return Event{}, fmt.Errorf("%w: choose a configured reply address", ErrInvalid)
		}
	}
	alternateSender := !strings.EqualFold(sender, inv.attendee)

	calendarID := options.CalendarID
	var src source
	if r.id != 0 {
		if response != "declined" && calendarID != 0 && calendarID != r.calendarID {
			return Event{}, fmt.Errorf("%w: this invitation is already on another calendar", ErrInvalid)
		}
		src, err = s.source(ctx, r.calendarID)
	} else {
		src, err = s.eventDestination(ctx, calendarID, inv.account)
		if errors.Is(err, ErrNotFound) {
			return Event{}, fmt.Errorf("%w: choose an available calendar", ErrInvalid)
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
	if component == nil && r.id != 0 && r.recurrence == "" {
		master := eventComponent(cal, r.uid, "")
		version := compareInvitationToSaved(inv.component, master, r.kind)
		if inv.generated && version < 0 {
			return Event{}, ErrConflict
		}
		if r.providerManaged(master, inv.attendee) {
			if !inv.generated || version > 0 {
				return Event{}, fmt.Errorf("%w: refresh the provider calendar before replying to this update", ErrConflict)
			}
			component, native = inv.component, true
			cal.Children = append(cal.Children, component)
		}
	}
	sameSequence := component != nil && sequence(component) == sequence(inv.component) && compareInvitationToSaved(inv.component, component, r.kind) <= 0
	var existingResponse string
	if component != nil {
		if p := attendeeProp(component, inv.attendee); p != nil {
			existingResponse = strings.ToLower(p.Params.Get(ical.ParamParticipationStatus))
		}
	}
	sameReply := sameSequence && r.entryKey == inv.key && (r.response == response || native && existingResponse == response)
	if sameReply && (note != "" || options.From != "") {
		lastNote, lastSender, err := s.latestReply(ctx, r.id, inv.key)
		if err != nil {
			return Event{}, err
		}
		if note != "" {
			sameReply = lastNote == note
		}
		if options.From != "" {
			if lastSender == "" {
				lastSender = inv.attendee
			}
			sameReply = sameReply && strings.EqualFold(lastSender, sender)
		}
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
		if component != nil && inv.key.recurrence == "" {
			removeObsoleteInstances(cal, replacement, eventView(component), recurrenceDatesChanged(component, replacement))
		}
		component = replacement
		mergeTimezones(cal, inv.cal)
	}
	links := make(map[entryKey]entryLink)
	if !native {
		mergeInvitationSeries(cal, inv, links, src.Kind == "caldav")
	}
	for i := range component.Props[ical.PropAttendee] {
		p := &component.Props[ical.PropAttendee][i]
		if mailbox(p.Value) == inv.attendee {
			p.Params.Set(ical.ParamParticipationStatus, strings.ToUpper(response))
			p.Params.Del(ical.ParamRSVP)
		}
	}
	if native && (note != "" || alternateSender) {
		// CalDAV automatic replies use the provider's identity and have no
		// note field. Opt out before letting Mimux deliver the single reply.
		native = false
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
	links[inv.key] = link
	ids, err := persistObject(ctx, tx, src, href, etag, raw, cal, links, true, "mimux")
	if err != nil {
		return Event{}, err
	}
	id := ids[inv.key]
	if native {
		if _, err := tx.ExecContext(ctx, `UPDATE calendar_entries SET provider_responded_at=unixepoch() WHERE id=?`, id); err != nil {
			return Event{}, err
		}
		change := store.InvitationChange{Method: "REPLY", Sequence: sequence(component), Response: response}
		if err := recordCalendarInvitationChange(ctx, tx, src, "calendar.invitation.responded", id, "mimux", change); err != nil {
			return Event{}, err
		}
	} else {
		reply := replyComponent(component, inv.attendee, response)
		if alternateSender {
			reply.Props.Get(ical.PropAttendee).Params.Set("SENT-BY", "mailto:"+sender)
		}
		if note != "" {
			reply.Props.SetText(ical.PropComment, note)
		}
		event := eventView(component)
		event.MailAccount, event.Organizer = sendAccount, sender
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
		if note != "" || alternateSender || inv.key.recurrence != "" || r.id != 0 || !recorded ||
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

func (s *Service) latestReply(ctx context.Context, id int64, key entryKey) (note, sender string, err error) {
	var data string
	err = s.store.DB.QueryRowContext(ctx, `SELECT data,sender FROM calendar_scheduling
		WHERE event_id=? AND occurrence=? AND method='REPLY' ORDER BY id DESC LIMIT 1`, id, key.recurrence).Scan(&data, &sender)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	cal, err := parseCalendar([]byte(data))
	if err != nil {
		return "", "", err
	}
	if reply := eventComponent(cal, key.uid, key.recurrence); reply != nil {
		note = field(reply.Props, ical.PropComment)
	}
	return note, sender, nil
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
			p.Params.Del("SCHEDULE-STATUS")
			p.Params.Del("SCHEDULE-FORCE-SEND")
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
	src, err := s.eventDestination(ctx, calendarID, inv.account)
	if err != nil {
		return Event{}, err
	}
	if existing, err := s.messageCopy(ctx, msg.ID, src.ID); !errors.Is(err, ErrNotFound) {
		return existing, err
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
