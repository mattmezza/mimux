// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/mattmezza/mimux/internal/mail"
)

const (
	MaxReminderDays   = 365
	MaxEmailReminders = 20
)

// EmailReminder is a private preference attached to a saved event.
type EmailReminder struct {
	Account   string
	Recipient string
	Days      int
	TimeZone  string
}

// EmailReminderUpdate replaces the reminders at one scope. An empty list
// suppresses reminders for that occurrence. Inherit restores the series rules.
type EmailReminderUpdate struct {
	Reminders []EmailReminder
	Inherit   bool
}

type emailReminderKey struct {
	eventID    int64
	occurrence string
}

func reminderKey(event Event) emailReminderKey {
	if event.SeriesID != 0 {
		return emailReminderKey{event.SeriesID, event.Occurrence}
	}
	return emailReminderKey{event.ID, ""}
}

type emailReminderRule struct {
	EmailReminder
	emailReminderKey
	enabledAt int64
}

func scanEmailReminder(row scanner) (emailReminderRule, error) {
	var rule emailReminderRule
	err := row.Scan(&rule.eventID, &rule.occurrence, &rule.Account, &rule.Recipient, &rule.Days, &rule.TimeZone, &rule.enabledAt)
	return rule, err
}

const emailReminderColumns = `event_id, occurrence, account, recipient, days, time_zone, enabled_at`

func (s *Service) eventEmailReminderRules(ctx context.Context, key emailReminderKey) ([]emailReminderRule, error) {
	rows, err := s.store.DB.QueryContext(ctx, `SELECT `+emailReminderColumns+`
		FROM calendar_email_reminders WHERE event_id=? AND occurrence=COALESCE(
			(SELECT occurrence FROM calendar_email_reminders WHERE event_id=? AND occurrence=? LIMIT 1), '')
		ORDER BY days DESC, account`, key.eventID, key.eventID, key.occurrence)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var rules []emailReminderRule
	for rows.Next() {
		rule, err := scanEmailReminder(rows)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

// EventEmailReminders returns the effective reminders and whether the current
// occurrence inherits its series rules, including an empty series.
func (s *Service) EventEmailReminders(ctx context.Context, event Event) (prefs []EmailReminder, inherited bool, err error) {
	key := reminderKey(event)
	rules, err := s.eventEmailReminderRules(ctx, key)
	inherited = key.occurrence != "" && (len(rules) == 0 || rules[0].occurrence == "")
	for _, rule := range rules {
		if rule.Days > 0 {
			prefs = append(prefs, rule.EmailReminder)
		}
	}
	return prefs, inherited, err
}

// EventEmailReminderDelivery reports the last attempt for a standalone event
// or a particular occurrence. Series preferences have no single delivery.
func (s *Service) EventEmailReminderDelivery(ctx context.Context, event Event, pref EmailReminder) (string, error) {
	key := reminderKey(event)
	if event.SeriesID != 0 && key.occurrence == "" {
		return "", nil
	}
	var state string
	err := s.store.DB.QueryRowContext(ctx, `SELECT state FROM calendar_email_reminder_deliveries
		WHERE event_id=? AND occurrence=? AND days=? AND account=? AND recipient=?`,
		key.eventID, key.occurrence, pref.Days, pref.Account, pref.Recipient).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	starts, _ := s.reminderClock().times(event, pref)
	if state == "retry" && !time.Now().Before(starts) {
		state = "failed"
	}
	return state, err
}

func (s *Service) validateEmailReminders(update *EmailReminderUpdate) error {
	if len(update.Reminders) > MaxEmailReminders {
		return fmt.Errorf("%w: choose up to %d email reminders", ErrInvalid, MaxEmailReminders)
	}
	if update.Inherit && len(update.Reminders) > 0 {
		return fmt.Errorf("%w: choose either series or custom reminders", ErrInvalid)
	}
	type identity struct {
		account string
		days    int
	}
	seen := make(map[identity]bool)
	for i := range update.Reminders {
		reminder := &update.Reminders[i]
		if reminder.Days < 1 || reminder.Days > MaxReminderDays {
			return fmt.Errorf("%w: enter between 1 and %d days for an email reminder", ErrInvalid, MaxReminderDays)
		}
		key := identity{reminder.Account, reminder.Days}
		if seen[key] {
			return fmt.Errorf("%w: choose a different day or mailbox for each email reminder", ErrInvalid)
		}
		seen[key] = true
		account, err := s.account(reminder.Account)
		if err != nil {
			return err
		}
		reminder.Recipient = mailbox(account.Email)
		if reminder.Recipient == "" {
			return fmt.Errorf("%w: choose a mailbox for the email reminder", ErrInvalid)
		}
		if _, err := time.LoadLocation(reminder.TimeZone); err != nil {
			return fmt.Errorf("%w: choose a valid time zone for the email reminder", ErrInvalid)
		}
	}
	return nil
}

func writeEmailReminders(ctx context.Context, tx *sql.Tx, key emailReminderKey, update EmailReminderUpdate, now time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT `+emailReminderColumns+`
		FROM calendar_email_reminders WHERE event_id=? AND occurrence=?`, key.eventID, key.occurrence)
	if err != nil {
		return err
	}
	type ruleIdentity struct {
		days               int
		account, recipient string
	}
	existing := make(map[ruleIdentity]emailReminderRule)
	for rows.Next() {
		rule, err := scanEmailReminder(rows)
		if err != nil {
			_ = rows.Close()
			return err
		}
		existing[ruleIdentity{rule.Days, rule.Account, rule.Recipient}] = rule
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_email_reminders WHERE event_id=? AND occurrence=?`, key.eventID, key.occurrence); err != nil {
		return err
	}
	prefs := update.Reminders
	if key.occurrence != "" && len(prefs) == 0 && !update.Inherit {
		prefs = []EmailReminder{{}}
	}
	for _, pref := range prefs {
		at := now.Unix()
		if prior, ok := existing[ruleIdentity{pref.Days, pref.Account, pref.Recipient}]; ok {
			at, pref.TimeZone = prior.enabledAt, prior.TimeZone
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO calendar_email_reminders (`+emailReminderColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			key.eventID, key.occurrence, pref.Account, pref.Recipient, pref.Days, pref.TimeZone, at); err != nil {
			return err
		}
	}
	return nil
}

// SetEventEmailReminders is independent of provider write access and scheduling.
func (s *Service) SetEventEmailReminders(ctx context.Context, id int64, occurrence string, revision int64, update EmailReminderUpdate) error {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	event, err := s.EventOccurrence(ctx, id, occurrence)
	if err != nil {
		return err
	}
	if revision != event.Revision {
		return ErrConflict
	}
	key := reminderKey(event)
	if update.Inherit && key.occurrence == "" {
		return fmt.Errorf("%w: this event has no series reminders to inherit", ErrInvalid)
	}
	if len(update.Reminders) > 0 && (event.Cancelled || event.Response == "declined") {
		return fmt.Errorf("%w: this event won’t receive reminders", ErrInvalid)
	}
	if err := s.validateEmailReminders(&update); err != nil {
		return err
	}
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := writeEmailReminders(ctx, tx, key, update, time.Now()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.wakeEmailReminders()
	return nil
}

func reminderTimes(event Event, pref EmailReminder) (starts, due time.Time) {
	starts = event.Start
	if event.AllDay {
		zone, err := time.LoadLocation(pref.TimeZone)
		if err != nil {
			zone = time.UTC
		}
		starts = time.Date(starts.Year(), starts.Month(), starts.Day(), 0, 0, 0, 0, zone)
		day := starts.AddDate(0, 0, -pref.Days)
		return starts, time.Date(day.Year(), day.Month(), day.Day(), 9, 0, 0, 0, zone)
	}
	if zone, err := time.LoadLocation(event.TimeZone); event.TimeZone != "" && err == nil {
		starts = starts.In(zone)
	} else if starts.Location() == time.UTC {
		if zone, err := time.LoadLocation(pref.TimeZone); err == nil {
			starts = starts.In(zone)
		}
	}
	return starts, starts.AddDate(0, 0, -pref.Days)
}

type dueReminder struct {
	event Event
	key   emailReminderKey
	rule  emailReminderRule
}

func (s *Service) reminderRules(ctx context.Context) (map[emailReminderKey][]emailReminderRule, int, error) {
	rows, err := s.store.DB.QueryContext(ctx, `SELECT `+emailReminderColumns+` FROM calendar_email_reminders`)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	rules := make(map[emailReminderKey][]emailReminderRule)
	maxDays := 0
	for rows.Next() {
		rule, err := scanEmailReminder(rows)
		if err != nil {
			return nil, 0, err
		}
		rules[rule.emailReminderKey] = append(rules[rule.emailReminderKey], rule)
		maxDays = max(maxDays, rule.Days)
	}
	return rules, maxDays, rows.Err()
}

// Include the full object for any event with a preference. Recurrence uses the
// same projection as Calendar, including moved overrides and excluded dates.
const reminderProjection = projectionEntries + `
	WHERE EXISTS (SELECT 1 FROM calendar_email_reminders r JOIN calendar_entries re ON re.id=r.event_id
		WHERE re.object_id=e.object_id AND r.days>0)`

func (s *Service) dueEmailReminders(ctx context.Context, now time.Time) ([]dueReminder, error) {
	rules, maxDays, err := s.reminderRules(ctx)
	if err != nil || maxDays == 0 {
		return nil, err
	}
	window := now.UTC()
	schedule, err := s.projectEventEntries(ctx, reminderProjection, window.Add(-36*time.Hour), window.AddDate(0, 0, maxDays+2), false)
	if err != nil {
		return nil, err
	}
	var due []dueReminder
	clock := s.reminderClock()
	for _, event := range schedule.Events {
		key := reminderKey(event)
		applicable, ok := rules[key]
		if !ok && key.occurrence != "" {
			applicable = rules[emailReminderKey{eventID: key.eventID}]
		}
		for _, rule := range applicable {
			if rule.Days == 0 {
				continue
			}
			starts, reminderAt := clock.times(event, rule.EmailReminder)
			if !now.Before(starts) || now.Before(reminderAt) {
				continue
			}
			// Avoid sending past reminders in bulk when setting up a series.
			if key.occurrence != "" && rule.occurrence == "" && reminderAt.Unix() < rule.enabledAt {
				continue
			}
			due = append(due, dueReminder{event, key, rule})
		}
	}
	return due, nil
}

func (s *Service) wakeEmailReminders() {
	select {
	case s.reminders <- struct{}{}:
	default:
	}
}

func (s *Service) startEmailReminders(ctx context.Context) {
	if s.mail == nil {
		return
	}
	go func() {
		// A process interrupted during SMTP may have sent the message.
		if _, err := s.store.DB.ExecContext(ctx, `UPDATE calendar_email_reminder_deliveries
			SET state='uncertain' WHERE state='sending'`); err != nil && ctx.Err() == nil {
			slog.Warn("calendar email reminder recovery", "err", err)
		}
		if _, err := s.store.DB.ExecContext(ctx, `UPDATE calendar_agenda_deliveries
			SET state='uncertain' WHERE state='sending'`); err != nil && ctx.Err() == nil {
			slog.Warn("daily calendar agenda recovery", "err", err)
		}
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		s.wakeEmailReminders()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-s.reminders:
			}
			if err := s.dispatchEmailReminders(ctx, time.Now()); err != nil && ctx.Err() == nil {
				slog.Warn("calendar email reminders", "err", err)
			}
			if err := s.dispatchDailyAgenda(ctx, time.Now()); err != nil && ctx.Err() == nil {
				slog.Warn("daily calendar agenda", "err", err)
			}
		}
	}()
}

func (s *Service) claimEmailReminder(ctx context.Context, item dueReminder, now time.Time) (bool, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	// The scan and SMTP calls may take time. Check that the event and the
	// exact reminder preference remain current before claiming delivery.
	var revision int64
	err := s.store.DB.QueryRowContext(ctx, "SELECT revision FROM calendar_entries WHERE id=?", item.event.ID).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && revision != item.event.Revision) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	rules, err := s.eventEmailReminderRules(ctx, item.key)
	if err != nil {
		return false, err
	}
	if !slices.Contains(rules, item.rule) {
		return false, nil
	}
	starts, due := s.reminderClock().times(item.event, item.rule.EmailReminder)
	if !now.Before(starts) || now.Before(due) ||
		(item.key.occurrence != "" && item.rule.occurrence == "" && due.Unix() < item.rule.enabledAt) {
		return false, nil
	}
	tx, err := s.store.DB.ExecContext(ctx, `INSERT INTO calendar_email_reminder_deliveries
		(event_id, occurrence, days, account, recipient, state) VALUES (?, ?, ?, ?, ?, 'sending')
		ON CONFLICT(event_id, occurrence, days, account, recipient) DO UPDATE SET state='sending'
		WHERE state='retry' AND next_attempt<=?`, item.key.eventID, item.key.occurrence,
		item.rule.Days, item.rule.Account, item.rule.Recipient, now.Unix())
	if err != nil {
		return false, err
	}
	updated, err := tx.RowsAffected()
	return updated != 0, err
}

func (s *Service) dispatchEmailReminders(ctx context.Context, now time.Time) error {
	scanStarted := time.Now()
	due, err := s.dueEmailReminders(ctx, now)
	if err != nil {
		return err
	}
	names := make(map[int64]string)
	if len(due) > 0 {
		if calendars, err := s.Calendars(ctx); err == nil {
			for _, source := range calendars {
				names[source.ID] = source.Name
			}
		}
	}
	for _, item := range due {
		attemptTime := now.Add(time.Since(scanStarted))
		claimed, err := s.claimEmailReminder(ctx, item, attemptTime)
		if err != nil {
			return err
		}
		if !claimed {
			continue
		}
		message := reminderContent(item.event, item.rule.EmailReminder, names[item.event.CalendarID])
		mailErr := s.mail.SendCalendarReminder(ctx, item.rule.Account, item.rule.Recipient, message)
		state, nextAttempt := "sent", int64(0)
		switch {
		case errors.Is(mailErr, mail.ErrCalendarDeliveryUncertain):
			state = "uncertain"
		case mailErr != nil:
			state, nextAttempt = "retry", attemptTime.Add(10*time.Minute).Unix()
		}
		if mailErr != nil && ctx.Err() == nil {
			slog.Warn("calendar email reminder delivery", "event", item.event.ID, "state", state)
		}
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		_, err = s.store.DB.ExecContext(finishCtx, `UPDATE calendar_email_reminder_deliveries SET state=?, next_attempt=?
			WHERE event_id=? AND occurrence=? AND days=? AND account=? AND recipient=? AND state='sending'`,
			state, nextAttempt, item.key.eventID, item.key.occurrence, item.rule.Days, item.rule.Account, item.rule.Recipient)
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

func reminderContent(event Event, pref EmailReminder, calendarName string) mail.CalendarEmail {
	title := calendarEmailTitle(event.Title)
	var when string
	if event.AllDay {
		const date = "Mon, 2 Jan 2006"
		when = event.Start.Format(date)
		if last := event.End.AddDate(0, 0, -1); last.After(event.Start) {
			when += " to " + last.Format(date)
		}
		when += " · All day"
	} else {
		const timestamp = "Mon, 2 Jan 2006 at 15:04 MST"
		start, _ := reminderTimes(event, pref)
		end := event.End.In(start.Location())
		when = start.Format(timestamp)
		if end.After(start) {
			if end.Year() == start.Year() && end.YearDay() == start.YearDay() && end.Format("MST") == start.Format("MST") {
				when = start.Format("Mon, 2 Jan 2006 at 15:04") + "–" + end.Format("15:04 MST")
			} else {
				when += " to " + end.Format(timestamp)
			}
		}
	}
	lead := fmt.Sprintf("%d days before", pref.Days)
	if pref.Days == 1 {
		lead = "1 day before"
	}
	content := calendarEmailContent{
		Kind: "Event reminder", Heading: title, Subtitle: lead,
		Events: []calendarEmailEvent{{Title: title, When: when, Calendar: calendarName, Location: event.Location, Description: event.Description}},
	}
	return content.message("Reminder: " + title)
}
