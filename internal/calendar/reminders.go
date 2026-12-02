// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/mattmezza/mimux/internal/mail"
)

const MaxReminderDays = 365

// EmailReminder is a private preference attached to a saved event. Zero days
// disables the reminder. A single occurrence can use -1 to inherit its series.
type EmailReminder struct {
	Account   string
	Recipient string
	Days      int
	TimeZone  string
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

func (s *Service) emailReminderRule(ctx context.Context, key emailReminderKey) (emailReminderRule, error) {
	rule, err := scanEmailReminder(s.store.DB.QueryRowContext(ctx, `SELECT `+emailReminderColumns+`
		FROM calendar_email_reminders WHERE event_id=? AND occurrence IN (?, '')
		ORDER BY occurrence DESC LIMIT 1`, key.eventID, key.occurrence))
	if errors.Is(err, sql.ErrNoRows) {
		return emailReminderRule{}, nil
	}
	return rule, err
}

// EventEmailReminder returns the effective preference and whether the current
// occurrence inherits it from the series. A missing preference also inherits.
func (s *Service) EventEmailReminder(ctx context.Context, event Event) (pref EmailReminder, inherited bool, err error) {
	key := reminderKey(event)
	rule, err := s.emailReminderRule(ctx, key)
	return rule.EmailReminder, key.occurrence != "" && rule.occurrence == "", err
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
		WHERE event_id=? AND occurrence=?`, key.eventID, key.occurrence).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	starts, _ := reminderTimes(event, pref)
	if state == "retry" && !time.Now().Before(starts) {
		state = "failed"
	}
	return state, err
}

func (s *Service) validateEmailReminder(reminder *EmailReminder) error {
	if reminder.Days < 1 || reminder.Days > MaxReminderDays {
		return fmt.Errorf("%w: enter between 1 and %d days for the email reminder", ErrInvalid, MaxReminderDays)
	}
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
	return nil
}

type emailReminderWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func writeEmailReminder(ctx context.Context, db emailReminderWriter, key emailReminderKey, pref EmailReminder, now time.Time) error {
	if pref.Days == -1 || (pref.Days == 0 && key.occurrence == "") {
		_, err := db.ExecContext(ctx, `DELETE FROM calendar_email_reminders WHERE event_id=? AND occurrence=?`,
			key.eventID, key.occurrence)
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO calendar_email_reminders (`+emailReminderColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(event_id, occurrence) DO UPDATE SET account=excluded.account, recipient=excluded.recipient,
			days=excluded.days, time_zone=excluded.time_zone, enabled_at=excluded.enabled_at
		WHERE days<>excluded.days OR account<>excluded.account OR recipient<>excluded.recipient OR time_zone<>excluded.time_zone`,
		key.eventID, key.occurrence, pref.Account, pref.Recipient, pref.Days, pref.TimeZone, now.Unix())
	return err
}

// SetEventEmailReminder is independent of provider write access and scheduling.
func (s *Service) SetEventEmailReminder(ctx context.Context, id int64, occurrence string, revision int64, pref EmailReminder) error {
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
	switch {
	case pref.Days == 0 || (pref.Days == -1 && key.occurrence != ""):
		pref.Account, pref.Recipient, pref.TimeZone = "", "", ""
	default:
		if event.Cancelled || event.Response == "declined" {
			return fmt.Errorf("%w: this event won’t receive reminders", ErrInvalid)
		}
		if err := s.validateEmailReminder(&pref); err != nil {
			return err
		}
	}
	if err := writeEmailReminder(ctx, s.store.DB, key, pref, time.Now()); err != nil {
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

func (s *Service) reminderRules(ctx context.Context) (map[emailReminderKey]emailReminderRule, int, error) {
	rows, err := s.store.DB.QueryContext(ctx, `SELECT `+emailReminderColumns+` FROM calendar_email_reminders`)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	rules := make(map[emailReminderKey]emailReminderRule)
	maxDays := 0
	for rows.Next() {
		rule, err := scanEmailReminder(rows)
		if err != nil {
			return nil, 0, err
		}
		rules[rule.emailReminderKey] = rule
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
	for _, event := range schedule.Events {
		key := reminderKey(event)
		rule, ok := rules[key]
		if !ok && key.occurrence != "" {
			rule = rules[emailReminderKey{eventID: key.eventID}]
		}
		if rule.Days == 0 {
			continue
		}
		starts, reminderAt := reminderTimes(event, rule.EmailReminder)
		if !now.Before(starts) || now.Before(reminderAt) {
			continue
		}
		// Adding a reminder late still works for a specific event. For a
		// series avoid sending a batch of old reminders at setup time.
		if key.occurrence != "" && rule.occurrence == "" && reminderAt.Unix() < rule.enabledAt {
			continue
		}
		due = append(due, dueReminder{event, key, rule})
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
	rule, err := s.emailReminderRule(ctx, item.key)
	if err != nil || rule != item.rule {
		return false, err
	}
	starts, _ := reminderTimes(item.event, rule.EmailReminder)
	if !now.Before(starts) {
		return false, nil
	}
	tx, err := s.store.DB.ExecContext(ctx, `INSERT INTO calendar_email_reminder_deliveries
		(event_id, occurrence, state) VALUES (?, ?, 'sending')
		ON CONFLICT(event_id, occurrence) DO UPDATE SET state='sending'
		WHERE state='retry' AND next_attempt<=?`, item.key.eventID, item.key.occurrence, now.Unix())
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
	for _, item := range due {
		attemptTime := now.Add(time.Since(scanStarted))
		claimed, err := s.claimEmailReminder(ctx, item, attemptTime)
		if err != nil {
			return err
		}
		if !claimed {
			continue
		}
		subject, body := reminderContent(item.event, item.rule.EmailReminder)
		mailErr := s.mail.SendCalendarReminder(ctx, item.rule.Account, item.rule.Recipient, subject, body)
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
			WHERE event_id=? AND occurrence=? AND state='sending'`, state, nextAttempt, item.key.eventID, item.key.occurrence)
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

func reminderContent(event Event, pref EmailReminder) (string, string) {
	title := strings.Join(strings.Fields(event.Title), " ")
	if title == "" {
		title = "Untitled event"
	}
	var body strings.Builder
	fmt.Fprintln(&body, title)
	if event.AllDay {
		const date = "Mon, 2 Jan 2006"
		last := event.End.AddDate(0, 0, -1)
		if last.After(event.Start) {
			fmt.Fprintf(&body, "When: %s to %s (all day)\n", event.Start.Format(date), last.Format(date))
		} else {
			fmt.Fprintf(&body, "When: %s (all day)\n", event.Start.Format(date))
		}
	} else {
		const timestamp = "Mon, 2 Jan 2006 at 15:04 MST"
		start, _ := reminderTimes(event, pref)
		end := event.End.In(start.Location())
		when := start.Format(timestamp)
		if end.After(start) {
			when += " to " + end.Format(timestamp)
		}
		fmt.Fprintf(&body, "When: %s\n", when)
	}
	if event.Location != "" {
		fmt.Fprintf(&body, "Where: %s\n", event.Location)
	}
	if event.Description != "" {
		fmt.Fprintf(&body, "\n%s\n", event.Description)
	}
	return "Reminder: " + title, body.String()
}
