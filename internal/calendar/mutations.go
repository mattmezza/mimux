// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/google/uuid"
)

func normalizeEvent(event *Event) error {
	event.Title = strings.TrimSpace(event.Title)
	event.Location = strings.TrimSpace(event.Location)
	if event.Title == "" || len(event.Title) > 512 || len(event.Description) > 100000 || len(event.Location) > 4096 {
		return fmt.Errorf("%w: enter a title and keep event fields within their limits", ErrInvalid)
	}
	if event.Start.IsZero() || event.End.IsZero() || !event.End.After(event.Start) {
		return fmt.Errorf("%w: the end must be after the start", ErrInvalid)
	}
	if event.AllDay {
		civil := func(t time.Time) time.Time {
			return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		}
		event.Start, event.End = civil(event.Start), civil(event.End)
		if !event.End.After(event.Start) {
			return fmt.Errorf("%w: select at least one all-day date", ErrInvalid)
		}
	}
	if event.TimeZone != "" {
		if _, err := time.LoadLocation(event.TimeZone); err != nil {
			return fmt.Errorf("%w: enter a time zone such as Europe/Zurich", ErrInvalid)
		}
	}
	seen := make(map[string]bool)
	attendees := make([]string, 0, len(event.Attendees))
	if len(event.Attendees) > 200 {
		return fmt.Errorf("%w: too many attendees", ErrInvalid)
	}
	for _, value := range event.Attendees {
		addr := mailbox(value)
		if addr == "" {
			return fmt.Errorf("%w: every attendee must have an email address", ErrInvalid)
		}
		if !seen[addr] {
			seen[addr] = true
			attendees = append(attendees, addr)
		}
	}
	event.Attendees = attendees
	return nil
}

func (s *Service) SaveEvent(ctx context.Context, event Event, notify bool) (Event, error) {
	return s.saveEvent(ctx, event, notify, nil)
}

// SaveEventWithReminder saves event changes and one personal reminder.
func (s *Service) SaveEventWithReminder(ctx context.Context, event Event, notify bool, reminder EmailReminder) (Event, error) {
	update := EmailReminderUpdate{Inherit: reminder.Days == -1}
	if reminder.Days != 0 && reminder.Days != -1 {
		update.Reminders = []EmailReminder{reminder}
	}
	return s.SaveEventWithReminders(ctx, event, notify, update)
}

// SaveEventWithReminders saves event changes and personal reminders together.
func (s *Service) SaveEventWithReminders(ctx context.Context, event Event, notify bool, reminder EmailReminderUpdate) (Event, error) {
	return s.saveEvent(ctx, event, notify, &reminder)
}

func (s *Service) saveEvent(ctx context.Context, event Event, notify bool, reminder *EmailReminderUpdate) (Event, error) {
	if err := normalizeEvent(&event); err != nil {
		return Event{}, err
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()

	if reminder != nil {
		if err := s.validateEmailReminders(reminder); err != nil {
			return Event{}, err
		}
	}
	var previous Event
	var old entry
	var cal *ical.Calendar
	var component *ical.Component
	var generated bool
	if event.ID == 0 {
		if event.Occurrence != "" || event.ClearRecurrence {
			return Event{}, fmt.Errorf("%w: the recurrence operation needs an existing event", ErrInvalid)
		}
		event.UID = uuid.NewString() + "@mimux"
		event.RecurrenceID = ""
		cal = newCalendar()
		component = ical.NewComponent(ical.CompEvent)
		cal.Children = append(cal.Children, component)
	} else {
		var err error
		old, err = s.entry(ctx, event.ID)
		if err != nil {
			return Event{}, err
		}
		old, cal, component, generated, err = s.occurrenceData(ctx, old, event.Occurrence)
		if err != nil {
			return Event{}, err
		}
		if event.Revision != 0 && event.Revision != old.revision {
			return Event{}, ErrConflict
		}
		accounts, err := s.store.ListAccounts()
		if err != nil {
			return Event{}, err
		}
		previous = old.view(component, accounts)
		if !previous.CanEdit {
			return Event{}, ErrReadOnly
		}
		if previous.Cancelled {
			return Event{}, ErrReadOnly
		}
		if event.CalendarID == 0 {
			event.CalendarID = old.calendarID
		}
		event.UID, event.RecurrenceID = old.uid, previous.RecurrenceID
		if previous.Organizer != "" {
			event.Organizer, event.MailAccount = previous.Organizer, previous.MailAccount
		}
		event.Recurring = previous.Recurring
	}
	moving := old.id != 0 && event.CalendarID != old.calendarID
	if moving {
		if previous.RecurrenceID != "" {
			return Event{}, fmt.Errorf("%w: open Entire series to change calendars", ErrInvalid)
		}
		if !previous.canChangeCalendar(cancellationRecipients(cal, previous)) {
			return Event{}, fmt.Errorf("%w: the calendar provider manages this meeting’s invitations", ErrInvalid)
		}
		for _, c := range cal.Children {
			if c.Name == ical.CompEvent && field(c.Props, ical.PropUID) != previous.UID {
				return Event{}, fmt.Errorf("%w: this calendar resource contains more than one event", ErrInvalid)
			}
		}
	}
	if moving && previous.SharedOrganizer {
		event.Organizer, event.MailAccount = "", ""
	}
	master := eventComponent(cal, event.UID, "")
	if reminder != nil && reminder.Inherit && (event.RecurrenceID == "" || master == nil) {
		return Event{}, fmt.Errorf("%w: this event has no series reminder to inherit", ErrInvalid)
	}
	if event.RecurrenceID != "" {
		if event.ClearRecurrence || event.RecurrenceRule != "" &&
			(master == nil || event.RecurrenceRule != propValue(master.Props, ical.PropRecurrenceRule)) {
			return Event{}, fmt.Errorf("%w: edit the whole series to change its recurrence", ErrInvalid)
		}
		event.RecurrenceRule = ""
	}
	if event.ClearRecurrence && event.RecurrenceRule != "" {
		return Event{}, fmt.Errorf("%w: choose either a recurrence rule or a single event", ErrInvalid)
	}
	if event.RecurrenceRule != previous.RecurrenceRule ||
		event.RecurrenceRule != "" && !previous.CustomRecurrence &&
			(!event.Start.Equal(previous.Start) || event.AllDay != previous.AllDay || event.TimeZone != previous.TimeZone) {
		if err := normalizeRecurrence(&event); err != nil {
			return Event{}, err
		}
	}
	if event.ClearRecurrence && previous.Recurring {
		clearRecurrence(component)
		event.Recurring = false
	}
	var src source
	var err error
	if event.ID == 0 || moving {
		src, err = s.eventDestination(ctx, event.CalendarID, "")
	} else {
		src, err = s.source(ctx, event.CalendarID)
	}
	if err != nil {
		return Event{}, err
	}
	event.CalendarID = src.ID
	if !src.Writable {
		return Event{}, ErrReadOnly
	}

	native := !moving && src.Kind == "caldav" && src.managesScheduling(component, event.Organizer)
	if event.MailAccount != "" {
		account, err := s.account(event.MailAccount)
		if err != nil {
			return Event{}, err
		}
		event.Organizer = identity(account, event.Organizer)
		if event.Organizer == "" {
			return Event{}, fmt.Errorf("%w: the organizer must be an address on the selected account", ErrInvalid)
		}
	} else if !native && ((!previous.SharedOrganizer && event.Organizer != "") ||
		notify && (len(event.Attendees) > 0 || len(previous.Attendees) > 0)) {
		return Event{}, fmt.Errorf("%w: choose a sender for the invitation", ErrInvalid)
	}

	datesChanged := previous.Recurring && event.RecurrenceID == "" && !event.ClearRecurrence &&
		updateRecurrenceDates(component, previous, event)
	if err := updateContent(component, event); err != nil {
		return Event{}, err
	}
	if generated {
		cal.Children = append(cal.Children, component)
	}
	setSequence(component, nextMeetingSequence(cal, component))
	if previous.Recurring && event.RecurrenceID == "" {
		removeObsoleteInstances(cal, component, previous, datesChanged)
		updateSeriesAttendees(cal, previous, event, component)
	}
	ensureRecurrenceTimezone(cal, component)
	now := time.Now().UTC()
	component.Props.SetDateTime(ical.PropDateTimeStamp, now)
	component.Props.SetDateTime(ical.PropLastModified, now)
	href := old.href
	if href == "" {
		href = event.UID + ".ics"
	}
	native = !moving && src.Kind == "caldav" && src.managesScheduling(component, event.Organizer)
	if native && !notify && (len(event.Attendees) > 0 || len(previous.Attendees) > 0) {
		return Event{}, fmt.Errorf("%w: this provider sends updates for meetings with guests", ErrInvalid)
	}
	if src.Kind == "caldav" && !native {
		disableProviderScheduling(component)
		if moving {
			for _, c := range cal.Children {
				if c.Name == ical.CompEvent {
					disableProviderScheduling(c)
				}
			}
		}
	}
	raw, err := encodeCalendar(cal)
	if err != nil {
		return Event{}, err
	}
	etag := old.etag
	storedCalendar := cal
	var move completedCalendarMove
	if moving {
		original, err := s.source(ctx, old.calendarID)
		if err != nil {
			return Event{}, err
		}
		move, err = s.moveRemoteEvent(ctx, original, src, old, raw)
		if err != nil {
			return Event{}, err
		}
		href, etag = move.href, move.etag
		defer move.restoreUnlessCommitted(ctx)
	} else if src.Kind != "local" {
		if event.ID != 0 && etag == "" {
			// An older cached event can recover a missing ETag if its
			// normalized iCalendar data still matches the provider's copy.
			if current, err := readRemoteCalendar(ctx, src, href); err == nil && current.raw == old.data {
				etag = current.etag
			}
		}
		previousETag := etag
		href, etag, err = putRemote(ctx, src, href, etag, raw, event.ID == 0)
		if err != nil {
			return Event{}, err
		}
		if etag == "" {
			// A provider may normalize an event and omit the ETag on PUT.
			// Cache its representation with its ETag before the next edit.
			readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			confirmed, err := readRemoteCalendar(readCtx, src, href)
			cancel()
			if err == nil && (confirmed.etag != previousETag || confirmed.raw == raw) &&
				eventComponent(confirmed.cal, event.UID, event.RecurrenceID) != nil {
				etag, raw, storedCalendar = confirmed.etag, confirmed.raw, confirmed.cal
			}
		}
	}
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return Event{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if moving {
		if err := move.relocate(ctx, tx); err != nil {
			return Event{}, err
		}
	}
	key := entryKey{event.UID, event.RecurrenceID}
	ids, err := persistObject(ctx, tx, src, href, etag, raw, storedCalendar,
		map[entryKey]entryLink{key: {account: event.MailAccount}}, true, "mimux")
	if err != nil {
		return Event{}, err
	}
	id := ids[key]
	if reminder != nil {
		reminderKey := emailReminderKey{eventID: id}
		if event.RecurrenceID != "" {
			if series := ids[entryKey{uid: event.UID}]; series != 0 {
				reminderKey = emailReminderKey{series, event.RecurrenceID}
			}
		}
		if err := writeEmailReminders(ctx, tx, reminderKey, *reminder, now); err != nil {
			return Event{}, err
		}
	}
	if notify && native && (len(event.Attendees) > 0 || len(previous.Attendees) > 0) {
		method := "REQUEST"
		if len(event.Attendees) == 0 {
			method = "CANCEL"
		}
		if err := recordCalendarInvitationChange(ctx, tx, src, "calendar.invitation.sent", id, "mimux", schedulingChange(method, component)); err != nil {
			return Event{}, err
		}
	}
	if notify && !native {
		if err := queueMeetingUpdates(ctx, tx, id, src, event, previous, cal, component); err != nil {
			return Event{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Event{}, err
	}
	move.committed = true
	s.wakeScheduler()
	s.wakeEmailReminders()
	return s.Event(ctx, id)
}

func (s *Service) DeleteEvent(ctx context.Context, id int64, notify bool) error {
	return s.DeleteEventRevision(ctx, id, 0, notify)
}

func (s *Service) DeleteEventRevision(ctx context.Context, id, revision int64, notify bool) error {
	return s.DeleteEventOccurrence(ctx, id, revision, "", notify)
}

func (s *Service) DeleteEventOccurrence(ctx context.Context, id, revision int64, occurrence string, notify bool) error {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	r, err := s.entry(ctx, id)
	if err != nil {
		return err
	}
	r, cal, component, _, err := s.occurrenceData(ctx, r, occurrence)
	if err != nil {
		return err
	}
	if revision != 0 && revision != r.revision {
		return ErrConflict
	}
	accounts, err := s.store.ListAccounts()
	if err != nil {
		return err
	}
	event := r.view(component, accounts)
	if event.Cancelled || !event.CanEdit && (r.kind != "local" || r.attendee == "" || notify) {
		return ErrReadOnly
	}
	src, err := s.source(ctx, r.calendarID)
	if err != nil {
		return err
	}
	removeWhole := event.RecurrenceID == ""
	if removeWhole {
		event.Attendees = cancellationRecipients(cal, event)
	}
	native := r.providerManaged(component, event.Organizer)
	if native && !notify && len(event.Attendees) > 0 {
		return fmt.Errorf("%w: this provider sends cancellations to guests", ErrInvalid)
	}
	if notify && !native && len(event.Attendees) > 0 && (event.MailAccount == "" || event.Organizer == "") {
		return fmt.Errorf("%w: choose a sender for the cancellation", ErrInvalid)
	}
	cancel := ical.NewComponent(ical.CompEvent)
	cancel.Props = cloneProps(component.Props)
	setSequence(cancel, nextMeetingSequence(cal, component))
	cancel.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	cancel.Props.SetText(ical.PropStatus, "CANCELLED")
	for _, addr := range event.Attendees {
		if attendeeProp(cancel, addr) == nil {
			cancel.Props.Add(&ical.Prop{Name: ical.PropAttendee, Value: "mailto:" + addr})
		}
	}
	var raw string
	if !removeWhole {
		if src.Kind == "caldav" && !native {
			disableProviderScheduling(cancel)
		}
		// Retain a cancelled override so the master doesn't re-create it.
		cal.Children = replaceComponent(cal.Children, component, cancel)
		raw, err = encodeCalendar(cal)
		if err != nil {
			return err
		}
	}
	if src.Kind != "local" {
		if removeWhole {
			if err := deleteRemote(ctx, src, r.href, r.etag, notify && native); err != nil {
				return err
			}
		} else {
			_, r.etag, err = putRemote(ctx, src, r.href, r.etag, raw, false)
			if err != nil {
				return err
			}
		}
	}
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	id = r.id
	if !removeWhole {
		ids, err := persistObject(ctx, tx, src, r.href, r.etag, raw, cal, nil, true, "mimux")
		if err != nil {
			return err
		}
		id = ids[entryKey{r.uid, event.RecurrenceID}]
	}
	if notify && !native && len(event.Attendees) > 0 {
		job := meetingJob(id, src, event, "CANCEL", event.Attendees)
		job.operation = fmt.Sprintf("cancel:%d:%d", id, r.revision)
		if err := prepareJob(ctx, tx, job, cal, cancel); err != nil {
			return err
		}
	}
	if notify && native && len(event.Attendees) > 0 {
		if err := recordCalendarInvitationChange(ctx, tx, src, "calendar.invitation.sent", id, "mimux", schedulingChange("CANCEL", cancel)); err != nil {
			return err
		}
	}
	if removeWhole {
		if err := removeObject(ctx, tx, src, r.href, "mimux", true); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.wakeScheduler()
	s.wakeEmailReminders()
	return nil
}

func nextMeetingSequence(cal *ical.Calendar, component *ical.Component) int {
	uid := field(component.Props, ical.PropUID)
	highest := sequence(component)
	single := component.Props.Get(ical.PropRecurrenceID) != nil
	for _, c := range cal.Children {
		if c.Name == ical.CompEvent && field(c.Props, ical.PropUID) == uid &&
			(!single || c.Props.Get(ical.PropRecurrenceID) == nil) {
			highest = max(highest, sequence(c))
		}
	}
	return highest + 1
}

func cancellationRecipients(cal *ical.Calendar, event Event) []string {
	seen := make(map[string]bool)
	var recipients []string
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent || field(c.Props, ical.PropUID) != event.UID ||
			strings.EqualFold(propValue(c.Props, ical.PropStatus), "CANCELLED") {
			continue
		}
		for _, p := range c.Props.Values(ical.PropAttendee) {
			if address := mailbox(p.Value); address != "" && !seen[address] {
				seen[address] = true
				recipients = append(recipients, address)
			}
		}
	}
	return recipients
}

func updateSeriesAttendees(cal *ical.Calendar, previous, event Event, master *ical.Component) {
	old, current := make(map[string]bool), make(map[string]bool)
	for _, addr := range previous.Attendees {
		old[addr] = true
	}
	for _, addr := range event.Attendees {
		current[addr] = true
	}
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent || c == master || field(c.Props, ical.PropUID) != event.UID || eventView(c).Cancelled {
			continue
		}
		props := c.Props.Values(ical.PropAttendee)
		c.Props.Del(ical.PropAttendee)
		present := make(map[string]bool)
		for _, p := range props {
			addr := mailbox(p.Value)
			if !old[addr] || current[addr] {
				present[addr] = true
				c.Props.Add(&p)
			}
		}
		for _, addr := range event.Attendees {
			if !old[addr] && !present[addr] {
				if prop := attendeeProp(master, addr); prop != nil {
					c.Props.Add(prop)
				}
			}
		}
	}
}

func queueMeetingUpdates(ctx context.Context, tx *sql.Tx, id int64, src source, event, previous Event, cal *ical.Calendar, component *ical.Component) error {
	rev := sequence(component)
	if len(event.Attendees) > 0 {
		job := meetingJob(id, src, event, "REQUEST", event.Attendees)
		job.operation = fmt.Sprintf("request:%d:%d", id, rev)
		if err := prepareJob(ctx, tx, job, cal, component); err != nil {
			return err
		}
	}
	current := make(map[string]bool, len(event.Attendees))
	for _, addr := range event.Attendees {
		current[addr] = true
	}
	var removed []string
	for _, addr := range previous.Attendees {
		if !current[addr] {
			removed = append(removed, addr)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	cancel := ical.NewComponent(ical.CompEvent)
	cancel.Props = cloneProps(component.Props)
	cancel.Props.SetText(ical.PropStatus, "CANCELLED")
	cancel.Props.Del(ical.PropAttendee)
	for _, addr := range removed {
		p := ical.NewProp(ical.PropAttendee)
		p.Value = "mailto:" + addr
		cancel.Props.Add(p)
	}
	job := meetingJob(id, src, event, "CANCEL", removed)
	job.operation = fmt.Sprintf("remove-attendee:%d:%d", id, rev)
	return prepareJob(ctx, tx, job, cal, cancel)
}
