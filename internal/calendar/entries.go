// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

type entryKey struct {
	uid, recurrence string
}

type entryLink struct {
	account, attendee, response string
	messageID                   int64
}

type entry struct {
	entryKey
	entryLink
	id, calendarID, revision         int64
	href, etag, data, scheduleStatus string
	kind, schedulingAddresses        string
	googleAccount, collection        string
	writable, autoSchedule           bool
	scheduleSentAt, providerReplyAt  int64
}

const entrySelectHead = `SELECT e.id, o.calendar_id, e.uid, e.recurrence_id, e.mail_account,
	e.attendee, e.message_id, e.response, e.revision, o.href, o.etag, `
const entrySelectTail = `, s.kind, s.writable,
	s.auto_schedule, s.scheduling_addresses, s.google_account, s.collection,
	COALESCE((SELECT CASE state WHEN 'sending' THEN 'pending' ELSE state END
		FROM calendar_scheduling j WHERE j.event_id = e.id ORDER BY j.id DESC LIMIT 1), ''),
	COALESCE((SELECT sent_at FROM calendar_scheduling j WHERE j.event_id = e.id ORDER BY j.id DESC LIMIT 1), 0),
	e.provider_responded_at
	FROM calendar_entries e JOIN calendar_objects o ON o.id = e.object_id
	JOIN calendar_sources s ON s.id = o.calendar_id `
const entrySelect = entrySelectHead + "o.data" + entrySelectTail
const projectionEntries = entrySelectHead + `CASE WHEN e.id=(SELECT first.id FROM calendar_entries first
	WHERE first.object_id=o.id ORDER BY first.id LIMIT 1) THEN o.data ELSE '' END` + entrySelectTail

func scanEntry(row scanner) (entry, error) {
	var r entry
	err := row.Scan(&r.id, &r.calendarID, &r.uid, &r.recurrence, &r.account, &r.attendee,
		&r.messageID, &r.response, &r.revision, &r.href, &r.etag, &r.data, &r.kind, &r.writable,
		&r.autoSchedule, &r.schedulingAddresses, &r.googleAccount, &r.collection, &r.scheduleStatus, &r.scheduleSentAt, &r.providerReplyAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return r, err
}

func (s *Service) entry(ctx context.Context, id int64) (entry, error) {
	return scanEntry(s.store.DB.QueryRowContext(ctx, entrySelect+" WHERE e.id = ?", id))
}

func (s *Service) entries(ctx context.Context, where string, params ...any) ([]entry, error) {
	return s.queryEntries(ctx, entrySelect+where, params...)
}

func (s *Service) queryEntries(ctx context.Context, query string, params ...any) ([]entry, error) {
	rows, err := s.store.DB.QueryContext(ctx, query, params...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var entries []entry
	for rows.Next() {
		r, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, r)
	}
	return entries, rows.Err()
}

func (r entry) calendarData() (*ical.Calendar, *ical.Component, error) {
	cal, err := parseCalendar([]byte(r.data))
	if err != nil {
		return nil, nil, err
	}
	c := eventComponent(cal, r.uid, r.recurrence)
	if c == nil {
		return nil, nil, ErrNotFound
	}
	return cal, c, nil
}

func attendeeProp(c *ical.Component, address string) *ical.Prop {
	for _, p := range c.Props.Values(ical.PropAttendee) {
		if mailbox(p.Value) == mailbox(address) {
			return &p
		}
	}
	return nil
}

func matchedAttendee(c *ical.Component, account config.Account) string {
	for _, p := range c.Props.Values(ical.PropAttendee) {
		if address := mailbox(p.Value); address != "" && identity(account, address) != "" {
			return address
		}
	}
	return ""
}

func (r entry) view(c *ical.Component, accounts []config.Account) Event {
	item := eventView(c)
	item.invitationSequence, item.invitationStamp = sequence(c), invitationStamp(c)
	item.ID, item.CalendarID, item.Revision = r.id, r.calendarID, r.revision
	item.MessageID, item.MailAccount = r.messageID, r.account
	item.Response, item.ScheduleStatus = r.response, r.scheduleStatus
	if r.scheduleSentAt > 0 {
		item.ScheduleSentAt = time.Unix(r.scheduleSentAt, 0).UTC()
	}
	if r.providerReplyAt > 0 {
		item.ProviderRespondedAt = time.Unix(r.providerReplyAt, 0).UTC()
	}
	item.InvitationAttendee = r.attendee
	item.CanEdit = r.writable && r.attendee == "" && item.Organizer == ""
	item.SharedOrganizer = r.googleAccount != "" && googleCalendarOrganizer(r.collection, item.Organizer)
	if r.googleAccount != "" && r.writable && r.attendee == "" &&
		(item.SharedOrganizer || r.canSchedule(item.Organizer)) {
		item.CanEdit = true
		item.ProviderSchedules = r.providerManaged(c, item.Organizer)
	}
	item.CanRespond = r.writable && !item.Cancelled && r.attendee != "" && item.Organizer != ""
	for _, account := range accounts {
		if r.account != "" && account.Name != r.account {
			continue
		}
		if item.Organizer != "" && identity(account, item.Organizer) != "" {
			item.MailAccount = account.Name
			item.CanEdit = r.writable && r.attendee == ""
			item.ProviderSchedules = r.providerManaged(c, item.Organizer)
			break
		}
		if !item.CanEdit && r.autoSchedule && r.writable && !item.Cancelled && item.Organizer != "" {
			address := matchedAttendee(c, account)
			if r.canSchedule(address) {
				item.CanRespond = true
				item.MailAccount = account.Name
				item.InvitationAttendee = address
				item.ProviderSchedules = r.providerManaged(c, address)
				if item.Response == "" {
					item.Response = strings.ToLower(attendeeProp(c, address).Params.Get(ical.ParamParticipationStatus))
				}
				break
			}
		}
	}
	item.CanEdit = item.CanEdit && !item.Cancelled
	item.CanDelete = !item.Cancelled && (item.CanEdit || r.kind == "local" && r.attendee != "")
	return item
}

func (r entry) canSchedule(address string) bool {
	if !r.autoSchedule || !r.writable || address == "" {
		return false
	}
	for _, candidate := range strings.Fields(r.schedulingAddresses) {
		if strings.EqualFold(address, candidate) {
			return true
		}
	}
	return false
}

// Google uses the calendar's address as ORGANIZER for events it owns on a
// shared calendar. Match its collection before treating it as a local organizer.
func googleCalendarOrganizer(collection, address string) bool {
	if !strings.HasSuffix(address, "@group.calendar.google.com") {
		return false
	}
	path, err := url.Parse(collection)
	if err != nil {
		return false
	}
	resource, ok := strings.CutPrefix(path.Path, "/caldav/v2/")
	calendarID, _, _ := strings.Cut(resource, "/")
	return ok && strings.EqualFold(calendarID, address)
}

func (r entry) providerManaged(c *ical.Component, address string) bool {
	p := c.Props.Get(ical.PropOrganizer)
	return p != nil && (r.canSchedule(address) ||
		r.autoSchedule && r.writable && r.googleAccount != "" && googleCalendarOrganizer(r.collection, address)) &&
		!strings.EqualFold(p.Params.Get("SCHEDULE-AGENT"), "CLIENT")
}

func (src source) managesScheduling(component *ical.Component, organizer string) bool {
	return (entry{autoSchedule: src.autoSchedule, writable: src.Writable, schedulingAddresses: src.schedulingAddresses,
		googleAccount: src.googleAccount, collection: src.collection}).providerManaged(component, organizer)
}

func (e Event) canChangeCalendar(guests []string) bool {
	return e.CanEdit && e.RecurrenceID == "" && (len(guests) == 0 || !e.ProviderSchedules && !e.SharedOrganizer)
}

func (s *Service) Event(ctx context.Context, id int64) (Event, error) {
	return s.EventOccurrence(ctx, id, "")
}

func (s *Service) EventOccurrence(ctx context.Context, id int64, occurrence string) (Event, error) {
	r, err := s.entry(ctx, id)
	if err != nil {
		return Event{}, err
	}
	r, cal, component, generated, err := s.occurrenceData(ctx, r, occurrence)
	if err != nil {
		return Event{}, err
	}
	accounts, err := s.store.ListAccounts()
	if err != nil {
		return Event{}, err
	}
	item := r.view(component, accounts)
	if item.CustomRecurrence && item.RecurrenceRule == "" && item.RecurrenceID == "" {
		dates, _ := recurrenceSet(component, item)
		item.RecurrenceDateCount = len(dates.All())
	}
	if master := eventComponent(cal, r.uid, ""); master != nil {
		if r.recurrence == "" {
			if item.Recurring || generated {
				item.SeriesID = r.id
			}
		} else {
			series, err := s.relatedEntry(ctx, r, "")
			if err != nil {
				return Event{}, err
			}
			item.SeriesID = series.id
		}
		item.Cancelled = item.Cancelled || eventView(master).Cancelled
	}
	item.Occurrence = item.RecurrenceID
	item.Recurring = item.Recurring || item.SeriesID != 0
	if generated {
		item.ScheduleStatus, item.ScheduleSentAt, item.ProviderRespondedAt = "", time.Time{}, time.Time{}
	}
	if item.Cancelled {
		item.CanRespond, item.CanEdit, item.CanDelete = false, false, false
	}
	guests := item.Attendees
	if item.SeriesID == item.ID && item.Occurrence == "" {
		guests = cancellationRecipients(cal, item)
	}
	item.CanMove = item.canChangeCalendar(guests)
	item.CanNotifyCancellation = item.CanEdit && len(guests) > 0 && (item.ProviderSchedules || item.MailAccount != "")
	return item, nil
}

func (s *Service) Events(ctx context.Context, from, to time.Time) ([]Event, error) {
	items, err := s.projectEvents(ctx, from, to, false)
	return items.Events, err
}

// Schedule includes declined invitations for display in the web calendar.
// Events keeps the existing active-event projection for automation and conflicts.
type Schedule struct {
	Events      []Event
	Invitations []Event
}

// CalendarSchedule also returns the saved invitations for the invitation list.
// An empty range loads the list without expanding recurring events.
func (s *Service) CalendarSchedule(ctx context.Context, from, to time.Time) (Schedule, error) {
	return s.projectEvents(ctx, from, to, true)
}

func (s *Service) projectEvents(ctx context.Context, from, to time.Time, includeInvitations bool) (Schedule, error) {
	return s.projectEventEntries(ctx, projectionEntries, from, to, includeInvitations)
}

func (s *Service) projectEventEntries(ctx context.Context, query string, from, to time.Time, includeInvitations bool) (Schedule, error) {
	listOnly := includeInvitations && from.IsZero() && to.IsZero()
	if !listOnly && (from.IsZero() || !to.After(from) || to.Sub(from) > 370*24*time.Hour) {
		return Schedule{}, fmt.Errorf("%w: choose a date range of up to one year", ErrInvalid)
	}
	entries, err := s.queryEntries(ctx, query)
	if err != nil {
		return Schedule{}, err
	}
	accounts, err := s.store.ListAccounts()
	if err != nil {
		return Schedule{}, err
	}
	type seriesKey struct {
		calendarID int64
		uid, href  string
	}
	type objectKey struct {
		calendarID int64
		href       string
	}
	objects := make(map[objectKey]map[entryKey]*ical.Component)
	exceptions := make(map[seriesKey]map[string]bool)
	cancelled := make(map[seriesKey]bool)
	masters := make(map[seriesKey]int64)
	for _, r := range entries {
		if err := ctx.Err(); err != nil {
			return Schedule{}, err
		}
		if r.data != "" {
			cal, err := parseCalendar([]byte(r.data))
			if err != nil {
				return Schedule{}, err
			}
			components := make(map[entryKey]*ical.Component)
			for _, c := range cal.Children {
				if c.Name == ical.CompEvent {
					key := entryKey{field(c.Props, ical.PropUID), recurrenceKey(c.Props.Get(ical.PropRecurrenceID))}
					components[key] = c
					if key.recurrence == "" && strings.EqualFold(propValue(c.Props, ical.PropStatus), "CANCELLED") {
						cancelled[seriesKey{r.calendarID, key.uid, r.href}] = true
					}
				}
			}
			objects[objectKey{r.calendarID, r.href}] = components
		}
		key := seriesKey{r.calendarID, r.uid, r.href}
		if r.recurrence != "" {
			if exceptions[key] == nil {
				exceptions[key] = make(map[string]bool)
			}
			exceptions[key][r.recurrence] = true
		} else {
			masters[key] = r.id
		}
	}
	result := Schedule{Events: make([]Event, 0)}
	hiddenSeries := make(map[int64]bool)
	var hidden map[store.CalendarInvitationVersion]bool
	if includeInvitations && !listOnly {
		hidden, err = s.store.HiddenCalendarDeclines(ctx)
		if err != nil {
			return Schedule{}, err
		}
	}
	for _, r := range entries {
		if err := ctx.Err(); err != nil {
			return Schedule{}, err
		}
		component := objects[objectKey{r.calendarID, r.href}][r.entryKey]
		if component == nil {
			return Schedule{}, ErrNotFound
		}
		event := r.view(component, accounts)
		key := seriesKey{r.calendarID, r.uid, r.href}
		if event.Recurring || r.recurrence != "" {
			event.SeriesID = masters[key]
			event.Recurring = event.Recurring || event.SeriesID != 0
			event.Occurrence = r.recurrence
		}
		event.Cancelled = event.Cancelled || cancelled[key]
		if event.Cancelled {
			event.CanRespond = false
		}
		if includeInvitations && (r.attendee != "" || event.CanRespond) {
			result.Invitations = append(result.Invitations, event)
		}
		if listOnly || event.Cancelled || (!includeInvitations && event.Response == "declined") {
			continue
		}
		if event.Response == "declined" && event.SeriesID == event.ID && hidden[event.InvitationVersion()] {
			hiddenSeries[event.ID] = true
			continue
		}
		result.Events = append(result.Events, occurrences(component, event, from, to, exceptions[key])...)
	}
	if len(hidden) > 0 {
		result.Events = slices.DeleteFunc(result.Events, func(event Event) bool {
			if event.Response != "declined" {
				return false
			}
			version := event.InvitationVersion()
			version.RecurrenceID = event.Occurrence
			return hiddenSeries[event.SeriesID] || hidden[version]
		})
	}
	sortedEvents(result.Events)
	return result, nil
}

// persistObject updates the calendar object's raw data and its stable per-event
// IDs in one transaction. Override rows retain their invitation link through a
// provider resync. A snapshot with no VEVENT is never used to erase old data.
func persistObject(ctx context.Context, tx *sql.Tx, src source, href, etag, raw string, cal *ical.Calendar,
	links map[entryKey]entryLink, emit bool, origin string,
) (map[entryKey]int64, error) {
	components := make(map[entryKey]*ical.Component)
	var ordered []entryKey
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent {
			continue
		}
		key := entryKey{field(c.Props, ical.PropUID), recurrenceKey(c.Props.Get(ical.PropRecurrenceID))}
		if key.uid == "" {
			return nil, fmt.Errorf("%w: event is missing a UID", ErrInvalid)
		}
		if _, exists := components[key]; exists {
			return nil, fmt.Errorf("%w: calendar object contains a duplicate occurrence", ErrInvalid)
		}
		components[key] = c
		ordered = append(ordered, key)
	}
	if len(components) == 0 {
		return nil, fmt.Errorf("%w: no events in calendar object", ErrInvalid)
	}

	var objectID int64
	var oldData string
	err := tx.QueryRowContext(ctx, `SELECT id,data FROM calendar_objects WHERE calendar_id = ? AND href = ?`, src.ID, href).Scan(&objectID, &oldData)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		row, err := tx.ExecContext(ctx, `INSERT INTO calendar_objects(calendar_id,href,etag,data) VALUES(?,?,?,?)`, src.ID, href, etag, raw)
		if err != nil {
			return nil, err
		}
		objectID, err = row.LastInsertId()
		if err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		if _, err := tx.ExecContext(ctx, `UPDATE calendar_objects SET data = ?, etag = ? WHERE id = ?`, raw, etag, objectID); err != nil {
			return nil, err
		}
	}

	var old = make(map[entryKey]int64)
	rows, err := tx.QueryContext(ctx, `SELECT id,uid,recurrence_id FROM calendar_entries WHERE object_id = ?`, objectID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var key entryKey
		var id int64
		if err := rows.Scan(&id, &key.uid, &key.recurrence); err != nil {
			_ = rows.Close()
			return nil, err
		}
		old[key] = id
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}

	ids := make(map[entryKey]int64)
	previousComponents := make(map[entryKey]*ical.Component)
	if emit && src.Automation && raw != oldData && oldData != "" {
		if previous, err := parseCalendar([]byte(oldData)); err == nil {
			for _, c := range previous.Children {
				if c.Name == ical.CompEvent {
					previousComponents[entryKey{field(c.Props, ical.PropUID), recurrenceKey(c.Props.Get(ical.PropRecurrenceID))}] = c
				}
			}
		}
	}
	var changes []struct {
		id   int64
		name string
	}
	for _, key := range ordered {
		id := old[key]
		link, updateLink := links[key]
		change := ""
		if id == 0 {
			row, err := tx.ExecContext(ctx, `INSERT INTO calendar_entries
				(object_id,uid,recurrence_id,mail_account,attendee,message_id,response)
				VALUES(?,?,?,?,?,?,?)`, objectID, key.uid, key.recurrence, link.account, link.attendee, link.messageID, link.response)
			if err != nil {
				return nil, err
			}
			id, err = row.LastInsertId()
			if err != nil {
				return nil, err
			}
			change = "created"
		} else if updateLink {
			if _, err := tx.ExecContext(ctx, `UPDATE calendar_entries SET mail_account=?, attendee=?, message_id=?, response=?,
				provider_responded_at=0, revision=revision+1 WHERE id=?`, link.account, link.attendee, link.messageID, link.response, id); err != nil {
				return nil, err
			}
			change = "updated"
		} else if raw != oldData {
			if _, err := tx.ExecContext(ctx, `UPDATE calendar_entries SET revision=revision+1 WHERE id=?`, id); err != nil {
				return nil, err
			}
			if !reflect.DeepEqual(components[key], previousComponents[key]) {
				change = "updated"
			}
		}
		if emit && change != "" {
			if key.recurrence != "" && strings.EqualFold(propValue(components[key].Props, ical.PropStatus), "CANCELLED") &&
				(previousComponents[key] == nil || !strings.EqualFold(propValue(previousComponents[key].Props, ical.PropStatus), "CANCELLED")) {
				change = "deleted"
			}
			changes = append(changes, struct {
				id   int64
				name string
			}{id, change})
		}
		ids[key] = id
	}
	for _, change := range changes {
		if err := recordChange(ctx, tx, src, "calendar.event."+change.name, change.id, origin); err != nil {
			return nil, err
		}
	}
	for key, id := range old {
		if _, ok := ids[key]; ok {
			continue
		}
		if emit {
			if err := recordChange(ctx, tx, src, "calendar.event.deleted", id, origin); err != nil {
				return nil, err
			}
		}
	}
	for key, id := range old {
		if _, ok := ids[key]; ok {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_entries WHERE id = ?`, id); err != nil {
			return nil, err
		}
	}
	return ids, invalidateSnapshot(ctx, tx, src, origin)
}

func removeObject(ctx context.Context, tx *sql.Tx, src source, href, origin string, emit bool) error {
	rows, err := tx.QueryContext(ctx, `SELECT e.id FROM calendar_entries e JOIN calendar_objects o ON o.id=e.object_id
		WHERE o.calendar_id=? AND o.href=?`, src.ID, href)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if emit {
			if err := recordChange(ctx, tx, src, "calendar.event.deleted", id, origin); err != nil {
				return err
			}
		}
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM calendar_objects WHERE calendar_id=? AND href=?`, src.ID, href)
	if err != nil {
		return err
	}
	return invalidateSnapshot(ctx, tx, src, origin)
}

func invalidateSnapshot(ctx context.Context, tx *sql.Tx, src source, origin string) error {
	if src.Kind == "local" || origin == "provider" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE calendar_sources SET generation=generation+1 WHERE id=?`, src.ID)
	return err
}

func recordChange(ctx context.Context, tx *sql.Tx, src source, event string, id int64, origin string) error {
	if !src.Automation {
		return nil
	}
	return store.RecordCalendarChange(ctx, tx, event, src.ID, id, origin)
}
