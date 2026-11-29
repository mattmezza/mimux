// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/emersion/go-ical"

	"github.com/mattmezza/mimux/internal/mail"
)

type scheduleJob struct {
	id, eventID, calendarID                                       int64
	operation, account, sender, recipients, method, subject, data string
	replySubject, inReplyTo, references                           string
}

func meetingJob(id int64, src source, event Event, method string, to []string) scheduleJob {
	recipients, _ := json.Marshal(to)
	return scheduleJob{
		eventID: id, calendarID: src.ID, account: event.MailAccount, sender: event.Organizer,
		recipients: string(recipients), method: method, subject: event.Title,
	}
}

func prepareJob(ctx context.Context, tx *sql.Tx, job scheduleJob, cal *ical.Calendar, component *ical.Component) error {
	out := newCalendar()
	out.Props.SetText(ical.PropMethod, job.method)
	for _, child := range cal.Children {
		if child.Name == ical.CompTimezone {
			out.Children = append(out.Children, child)
		}
	}
	out.Children = append(out.Children, component)
	data, err := encodeCalendar(out)
	if err != nil {
		return err
	}
	job.data = data
	_, err = tx.ExecContext(ctx, `INSERT INTO calendar_scheduling
		(operation,event_id,calendar_id,account,sender,recipients,method,subject,data,reply_subject,in_reply_to,mail_references)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(operation) DO NOTHING`, job.operation, job.eventID, job.calendarID,
		job.account, job.sender, job.recipients, job.method, job.subject, job.data, job.replySubject, job.inReplyTo, job.references)
	return err
}

func cloneProps(props ical.Props) ical.Props {
	copyProps := make(ical.Props, len(props))
	for _, list := range props {
		for _, property := range list {
			clone := property
			clone.Params = make(ical.Params, len(property.Params))
			for name, values := range property.Params {
				clone.Params[name] = append([]string(nil), values...)
			}
			copyProps.Add(&clone)
		}
	}
	return copyProps
}

func setSequence(c *ical.Component, value int) {
	p := ical.NewProp(ical.PropSequence)
	p.Value = strconv.Itoa(value)
	c.Props.Set(p)
}

func sequence(c *ical.Component) int {
	n, _ := strconv.Atoi(propValue(c.Props, ical.PropSequence))
	return n
}

func disableProviderScheduling(c *ical.Component) {
	for _, name := range []string{ical.PropOrganizer, ical.PropAttendee} {
		for n := range c.Props[name] {
			prop := &c.Props[name][n]
			prop.Params.Set("SCHEDULE-AGENT", "CLIENT")
		}
	}
}

func replaceComponent(list []*ical.Component, old, replacement *ical.Component) []*ical.Component {
	for i, c := range list {
		if c == old {
			list[i] = replacement
			return list
		}
	}
	return append(list, replacement)
}

func (s *Service) wakeScheduler() {
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

func (s *Service) RetryScheduling(ctx context.Context, id, revision int64) (Event, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	r, err := s.entry(ctx, id)
	if err != nil {
		return Event{}, err
	}
	if revision != r.revision || r.scheduleStatus != "failed" {
		return Event{}, ErrConflict
	}
	if err := s.retryLatestScheduling(ctx, id); err != nil {
		return Event{}, err
	}
	return s.Event(ctx, id)
}

func (s *Service) retryLatestScheduling(ctx context.Context, id int64) error {
	result, err := s.store.DB.ExecContext(ctx, `UPDATE calendar_scheduling SET state='pending',last_error=''
		WHERE id=(SELECT id FROM calendar_scheduling WHERE event_id=? ORDER BY id DESC LIMIT 1) AND state='failed'`, id)
	if err := requireUpdated(result, err); err != nil {
		return err
	}
	s.wakeScheduler()
	return nil
}

func (s *Service) startScheduler(ctx context.Context) {
	if s.mail == nil {
		return
	}
	go func() {
		// After a restart the SMTP server may already have accepted a claimed
		// message. Keep the result visible without sending another reply.
		if _, err := s.store.DB.ExecContext(ctx, `UPDATE calendar_scheduling SET state='uncertain'
			WHERE state='sending'`); err != nil && ctx.Err() == nil {
			slog.Warn("calendar scheduling recovery", "err", err)
		}
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		s.wakeScheduler()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-s.notify:
			}
			for range 16 {
				sent, err := s.dispatch(ctx)
				if err != nil && ctx.Err() == nil {
					slog.Warn("calendar scheduling", "err", err)
				}
				if !sent || err != nil {
					break
				}
			}
		}
	}()
}

func (s *Service) dispatch(ctx context.Context) (bool, error) {
	var job scheduleJob
	err := s.store.DB.QueryRowContext(ctx, `UPDATE calendar_scheduling SET state='sending'
		WHERE id=(SELECT id FROM calendar_scheduling WHERE state='pending' ORDER BY id LIMIT 1)
		RETURNING id,event_id,calendar_id,account,sender,recipients,method,subject,data,reply_subject,in_reply_to,mail_references`).
		Scan(&job.id, &job.eventID, &job.calendarID, &job.account, &job.sender, &job.recipients, &job.method,
			&job.subject, &job.data, &job.replySubject, &job.inReplyTo, &job.references)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var to []string
	err = json.Unmarshal([]byte(job.recipients), &to)
	if err == nil {
		err = s.mail.SendCalendarScheduling(ctx, job.account, job.sender, to, mail.CalendarSchedulingMessage{
			Method: job.method, Title: job.subject, Data: []byte(job.data), ReplySubject: job.replySubject,
			InReplyTo: job.inReplyTo, References: job.references,
		})
	}
	state, lastError := "sent", ""
	var sentAt int64
	if errors.Is(err, mail.ErrCalendarDeliveryUncertain) {
		state, lastError = "uncertain", "Mail delivery could not be confirmed"
	} else if err != nil {
		state, lastError = "failed", "Mail delivery failed"
	} else {
		sentAt = time.Now().Unix()
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	tx, dbErr := s.store.DB.BeginTx(finishCtx, nil)
	if dbErr != nil {
		return true, dbErr
	}
	defer func() { _ = tx.Rollback() }()
	if _, dbErr := tx.ExecContext(finishCtx, `UPDATE calendar_scheduling SET state=?,last_error=?,sent_at=? WHERE id=?`,
		state, lastError, sentAt, job.id); dbErr != nil {
		return true, dbErr
	}
	if state == "sent" {
		var allowed bool
		check := tx.QueryRowContext(finishCtx, "SELECT automation FROM calendar_sources WHERE id=?", job.calendarID).Scan(&allowed)
		if check != nil && !errors.Is(check, sql.ErrNoRows) {
			return true, check
		}
		if allowed {
			eventName := "calendar.invitation.sent"
			if job.method == "REPLY" {
				eventName = "calendar.invitation.responded"
			}
			if dbErr := recordChange(finishCtx, tx, source{Calendar: Calendar{ID: job.calendarID, Automation: true}},
				eventName, job.eventID, "mimux"); dbErr != nil {
				return true, dbErr
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return true, fmt.Errorf("record calendar mail status: %w", err)
	}
	return true, nil
}
