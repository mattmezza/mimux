// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattmezza/mimux/internal/mail"
)

func (s *Service) claimDailyAgenda(ctx context.Context, pref AgendaSettings, ids []int64, day string, now time.Time) (bool, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	current, selected, err := s.DailyAgendaSettings(ctx)
	if err != nil {
		return false, err
	}
	if !current.Enabled || current.EmailClock != pref.EmailClock || current.Sender != pref.Sender ||
		current.Recipient != pref.Recipient || current.Selected != pref.Selected || !slices.Equal(current.Calendars, pref.Calendars) || !slices.Equal(selected, ids) {
		return false, nil
	}
	result, err := s.store.DB.ExecContext(ctx, `INSERT INTO calendar_agenda_deliveries (day,state) VALUES (?, 'sending')
		ON CONFLICT(day) DO UPDATE SET state='sending' WHERE state='retry' AND next_attempt<=?`, day, now.Unix())
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n != 0, err
}

func (s *Service) dispatchDailyAgenda(ctx context.Context, now time.Time) error {
	pref, ids, err := s.DailyAgendaSettings(ctx)
	if err != nil || !pref.Enabled || (pref.Selected && len(ids) == 0) {
		return err
	}
	if err := pref.validate(); err != nil {
		return err
	}
	local := now.In(s.emailLocation(pref.TimeZone))
	if local.Before(scheduledCalendarTime(local, pref.Time)) {
		return nil
	}
	day := local.Format(time.DateOnly)
	var handled bool
	err = s.store.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM calendar_agenda_deliveries
		WHERE day=? AND (state<>'retry' OR next_attempt>?))`, day, now.Unix()).Scan(&handled)
	if err != nil || handled {
		return err
	}
	accounts, err := s.store.ListAccounts()
	if err != nil {
		return err
	}
	account, sender, recipient := agendaAddresses(accounts, pref)
	if sender == "" || recipient == "" {
		return nil
	}
	midnight := scheduledCalendarTime(local, "00:00")
	end := scheduledCalendarTime(local.AddDate(0, 0, 1), "00:00")
	events, err := s.Events(ctx, midnight, end)
	if err != nil {
		return err
	}
	if pref.Selected {
		events = slices.DeleteFunc(events, func(event Event) bool { return !slices.Contains(ids, event.CalendarID) })
	}
	calendars, err := s.Calendars(ctx)
	if err != nil {
		return err
	}
	names := make(map[int64]string, len(calendars))
	for _, calendar := range calendars {
		names[calendar.ID] = calendar.Name
	}
	claimed, err := s.claimDailyAgenda(ctx, pref, ids, day, now)
	if err != nil || !claimed {
		return err
	}
	message := agendaContent(midnight, end, events, names)
	mailErr := s.mail.SendCalendarAgenda(ctx, account, sender, recipient, message)
	state, nextAttempt := "sent", int64(0)
	switch {
	case errors.Is(mailErr, mail.ErrCalendarDeliveryUncertain):
		state = "uncertain"
	case mailErr != nil:
		state, nextAttempt = "retry", now.Add(10*time.Minute).Unix()
	}
	if mailErr != nil && ctx.Err() == nil {
		slog.Warn("daily calendar agenda delivery", "day", day, "state", state)
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err = s.store.DB.ExecContext(finishCtx, `UPDATE calendar_agenda_deliveries SET state=?, next_attempt=?
		WHERE day=? AND state='sending'`, state, nextAttempt, day)
	return err
}

func agendaContent(day, next time.Time, events []Event, names map[int64]string) mail.CalendarEmail {
	date := day.Format("Monday, 2 January 2006")
	count := strconv.Itoa(len(events)) + " events"
	if len(events) == 1 {
		count = "1 event"
	}
	content := calendarEmailContent{
		Kind: "Daily agenda", Heading: date, Subtitle: count + " · " + day.Location().String(), Agenda: true,
	}
	for _, event := range events {
		when := "All day"
		if !event.AllDay {
			start, end := event.Start.In(day.Location()), event.End.In(day.Location())
			when = start.Format("15:04")
			if start.Before(day) {
				when = start.Format("Mon 15:04")
			}
			if end.After(start) {
				if end.Before(next) {
					when += "–" + end.Format("15:04")
				} else {
					when += "–" + end.Format("Mon 15:04")
				}
			}
		}
		content.Events = append(content.Events, calendarEmailEvent{
			Title: calendarEmailTitle(event.Title), When: when, Calendar: agendaLine(names[event.CalendarID]),
			Location: agendaLine(event.Location), Description: agendaDescription(event.Description),
		})
	}
	return content.message("Calendar agenda for " + date)
}

func agendaLine(value string) string { return strings.Join(strings.Fields(value), " ") }
