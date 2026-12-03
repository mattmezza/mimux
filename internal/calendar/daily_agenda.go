// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattmezza/mimux/internal/mail"
)

func (s *Service) claimDailyAgenda(ctx context.Context, pref AgendaSettings, ids []int64, day, channel string, now time.Time) (bool, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	current, selected, err := s.DailyAgendaSettings(ctx)
	if err != nil {
		return false, err
	}
	if !current.Enabled || current.NoEmail != pref.NoEmail || current.Push != pref.Push || current.EmailClock != pref.EmailClock || current.Sender != pref.Sender ||
		current.Recipient != pref.Recipient || current.Selected != pref.Selected || !slices.Equal(current.Calendars, pref.Calendars) || !slices.Equal(selected, ids) {
		return false, nil
	}
	result, err := s.store.DB.ExecContext(ctx, `INSERT INTO calendar_agenda_deliveries (day, channel, state) VALUES (?, ?, 'sending')
		ON CONFLICT(day, channel) DO UPDATE SET state='sending' WHERE state='retry' AND next_attempt<=?`, day, channel, now.Unix())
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
	if err := pref.validateDelivery(); err != nil {
		return err
	}
	local := now.In(s.emailLocation(pref.TimeZone))
	if local.Before(scheduledCalendarTime(local, pref.Time)) {
		return nil
	}
	day := local.Format(time.DateOnly)
	email, err := s.agendaChannelDue(ctx, day, "email", pref.SendsEmail(), now)
	if err != nil {
		return err
	}
	push, err := s.agendaChannelDue(ctx, day, "push", pref.Push, now)
	if err != nil || (!email && !push) {
		return err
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
	if push {
		err := s.deliverDailyAgenda(ctx, pref, ids, day, "push", now, func() error {
			return s.mail.SendCalendarPush(ctx, agendaPush(midnight, end, now, events, ids))
		})
		if err != nil {
			return err
		}
	}
	if !email {
		return nil
	}
	accounts, err := s.store.ListAccounts()
	if err != nil {
		return err
	}
	account, sender, recipient := agendaAddresses(accounts, pref)
	if sender == "" || recipient == "" {
		return nil
	}
	calendars, err := s.Calendars(ctx)
	if err != nil {
		return err
	}
	names := make(map[int64]string, len(calendars))
	for _, calendar := range calendars {
		names[calendar.ID] = calendar.Name
	}
	return s.deliverDailyAgenda(ctx, pref, ids, day, "email", now, func() error {
		return s.mail.SendCalendarAgenda(ctx, account, sender, recipient, agendaContent(midnight, end, events, names))
	})
}

func (s *Service) agendaChannelDue(ctx context.Context, day, channel string, enabled bool, now time.Time) (bool, error) {
	if !enabled {
		return false, nil
	}
	var handled bool
	err := s.store.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM calendar_agenda_deliveries
		WHERE day=? AND channel=? AND (state<>'retry' OR next_attempt>?))`, day, channel, now.Unix()).Scan(&handled)
	return !handled, err
}

func (s *Service) deliverDailyAgenda(ctx context.Context, pref AgendaSettings, ids []int64, day, channel string, now time.Time, send func() error) error {
	claimed, err := s.claimDailyAgenda(ctx, pref, ids, day, channel, now)
	if err != nil || !claimed {
		return err
	}
	deliveryErr := send()
	state, nextAttempt := calendarDeliveryResult(deliveryErr, now)
	if deliveryErr != nil && ctx.Err() == nil {
		slog.Warn("daily calendar agenda delivery", "day", day, "channel", channel, "state", state)
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err = s.store.DB.ExecContext(finishCtx, `UPDATE calendar_agenda_deliveries SET state=?, next_attempt=?
		WHERE day=? AND channel=? AND state='sending'`, state, nextAttempt, day, channel)
	return err
}

func agendaPush(day, next, now time.Time, events []Event, ids []int64) mail.CalendarPush {
	date := day.Format(time.DateOnly)
	query := url.Values{"date": {date}, "view": {"day"}, "timezone": {day.Location().String()}}
	if len(ids) > 0 {
		query.Set("filter", "1")
		selected := make([]string, 0, len(ids))
		for _, id := range ids {
			selected = append(selected, strconv.FormatInt(id, 10))
		}
		query.Set("source", strings.Join(selected, ","))
	}
	body := []string{agendaEventCount(len(events))}
	for _, event := range events[:min(len(events), 3)] {
		title := []rune(calendarEmailTitle(event.Title))
		label := string(title[:min(len(title), 40)])
		if len(title) > 40 {
			label += "…"
		}
		body = append(body, agendaEventWhen(day, next, event)+" · "+label)
	}
	if len(events) > 3 {
		body = append(body, fmt.Sprintf("+%d more", len(events)-3))
	}
	return mail.CalendarPush{
		Title: "Calendar agenda · " + day.Format("Mon, 2 Jan"),
		Body:  strings.Join(body, "\n"),
		Path:  "/calendar?" + query.Encode(),
		Key:   "agenda/" + date,
		TTL:   next.Sub(now),
	}
}

func agendaContent(day, next time.Time, events []Event, names map[int64]string) mail.CalendarEmail {
	date := day.Format("Monday, 2 January 2006")
	content := calendarEmailContent{
		Kind: "Daily agenda", Heading: date, Subtitle: agendaEventCount(len(events)) + " · " + day.Location().String(), Agenda: true,
	}
	for _, event := range events {
		content.Events = append(content.Events, calendarEmailEvent{
			Title: calendarEmailTitle(event.Title), When: agendaEventWhen(day, next, event), Calendar: agendaLine(names[event.CalendarID]),
			Location: agendaLine(event.Location), Description: agendaDescription(event.Description),
		})
	}
	return content.message("Calendar agenda for " + date)
}

func agendaLine(value string) string { return strings.Join(strings.Fields(value), " ") }

func agendaEventCount(n int) string {
	if n == 1 {
		return "1 event"
	}
	return strconv.Itoa(n) + " events"
}

func agendaEventWhen(day, next time.Time, event Event) string {
	if event.AllDay {
		return "All day"
	}
	start, end := event.Start.In(day.Location()), event.End.In(day.Location())
	when := start.Format("15:04")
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
	return when
}
