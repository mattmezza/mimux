// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"

	"github.com/mattmezza/mimux/internal/store"
)

func TestRecurringMeetingScopesAndScheduling(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{}
	s := newCalendarTest(t, m)
	loc, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, time.March, 23, 9, 0, 0, 0, loc)
	series, err := s.SaveEvent(ctx, Event{Title: "Planning", MailAccount: "work", Attendees: []string{"guest@example.net"},
		Start: start, End: start.Add(time.Hour), TimeZone: loc.String(), RecurrenceRule: "FREQ=WEEKLY;BYDAY=MO;COUNT=3"}, true)
	if err != nil || series.SeriesID == 0 || series.SeriesID != series.ID {
		t.Fatalf("series: %+v, %v", series, err)
	}
	items, err := s.Events(ctx, start.Add(-time.Hour), start.AddDate(0, 0, 22))
	if err != nil || len(items) != 3 {
		t.Fatalf("weekly projection = %+v, %v", items, err)
	}
	second := items[1]
	if second.Start.In(loc).Hour() != 9 || second.Occurrence != "20260330T070000Z" || items[0].Occurrence != "20260323T080000Z" {
		t.Fatalf("DST projection = %+v", items)
	}
	if _, err := s.EventOccurrence(ctx, series.ID, "20260331T070000Z"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("off-pattern instance = %v", err)
	}
	second.Start, second.End = second.Start.Add(time.Hour), second.End.Add(time.Hour)
	second.Title = "Later planning"
	moved, err := s.SaveEvent(ctx, second, true)
	if err != nil || moved.ID == series.ID || moved.SeriesID != series.ID || moved.Occurrence != second.Occurrence {
		t.Fatalf("moved=%+v, %v", moved, err)
	}
	resolved, err := s.EventOccurrence(ctx, series.ID, second.Occurrence)
	if err != nil || resolved.ID != moved.ID || !resolved.Start.Equal(second.Start) {
		t.Fatalf("scope after reschedule = %+v, %v", resolved, err)
	}
	if err := s.DeleteEventOccurrence(ctx, series.ID, series.Revision, items[2].Occurrence, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale cancellation = %v", err)
	}
	if err := s.DeleteEventOccurrence(ctx, series.ID, 0, items[2].Occurrence, true); err != nil {
		t.Fatal(err)
	}
	items, err = s.Events(ctx, start.Add(-time.Hour), start.AddDate(0, 0, 22))
	if err != nil || len(items) != 2 || items[1].ID != moved.ID {
		t.Fatalf("projection after single cancellation = %+v, %v", items, err)
	}
	if err := s.DeleteEvent(ctx, series.ID, true); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if work, err := s.dispatch(ctx); err != nil || !work {
			t.Fatalf("dispatch = %t, %v", work, err)
		}
	}
	for i, expected := range []struct{ method, occurrence string }{
		{"REQUEST", ""}, {"REQUEST", second.Occurrence}, {"CANCEL", "20260406T070000Z"}, {"CANCEL", ""},
	} {
		got := m.sent[i]
		if got.method != expected.method || !strings.Contains(got.data, "BEGIN:VTIMEZONE") {
			t.Fatalf("message %d = %s %s", i, got.method, got.data)
		}
		calendarData, err := parseCalendar([]byte(got.data))
		if err != nil || eventComponent(calendarData, series.UID, expected.occurrence) == nil {
			t.Fatalf("message %d lost scope %q: %s (%v)", i, expected.occurrence, got.data, err)
		}
	}
}

func TestRecurringInvitationOccurrenceRSVPAndSeriesDefault(t *testing.T) {
	ctx := t.Context()
	payload := strings.Replace(meetingRequest, "SUMMARY:Planning", "RRULE:FREQ=DAILY;COUNT=3\nSUMMARY:Planning", 1)
	m := &calendarTestMail{data: map[int64]string{}}
	s := newCalendarTest(t, m)
	folder, err := s.store.UpsertFolder("work", "Inbox", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.UpsertMessage(&store.Message{Account: "work", FolderID: folder, UID: 1,
		FromAddress: "host@example.net", Date: time.Now(), StructureUnknown: true}); err != nil {
		t.Fatal(err)
	}
	msg, err := s.store.MessageByFolderUID(folder, 1)
	if err != nil || msg == nil {
		t.Fatalf("fixture message = %v, %v", msg, err)
	}
	m.data[msg.ID] = payload
	if err := s.store.SetMessageStructure(folder, 1, false, "", true); err != nil {
		t.Fatal(err)
	}
	if err := s.processCalendarMail(ctx, msg.ID); err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 4)
	queue, err := s.MailInvitations(ctx)
	if err != nil || len(queue) != 1 || len(queue[0].Occurrences(from, to)) != 3 {
		t.Fatalf("unanswered series not projected: %+v, %v", queue, err)
	}
	const key = "20261128T123000Z"
	single, err := s.RespondToMessageOccurrence(ctx, msg, key, "decline", "I have a conflict that day.")
	if err != nil || single.RecurrenceID != key || single.SeriesID == 0 || single.Response != "declined" {
		t.Fatalf("occurrence RSVP = %+v, %v", single, err)
	}
	if queue, err := s.MailInvitations(ctx); err != nil || len(queue) != 1 {
		t.Fatalf("single RSVP must leave the series unanswered: %+v, %v", queue, err)
	}
	series, err := s.RespondToMessage(ctx, msg, "accept")
	if err != nil || series.ID != single.SeriesID || series.Occurrence != "" || series.Response != "accepted" {
		t.Fatalf("series RSVP = %+v, %v", series, err)
	}
	schedule, err := s.CalendarSchedule(ctx, from, to)
	if err != nil || len(schedule.Events) != 3 || schedule.Events[0].Response != "accepted" ||
		schedule.Events[1].Response != "declined" || schedule.Events[2].Response != "accepted" {
		t.Fatalf("projected RSVP status = %+v, %v", schedule.Events, err)
	}
	for range 2 {
		if work, err := s.dispatch(ctx); err != nil || !work {
			t.Fatalf("dispatch = %t, %v", work, err)
		}
	}
	reply, err := parseCalendar([]byte(m.sent[0].data))
	if err != nil {
		t.Fatal(err)
	}
	c := eventComponent(reply, single.UID, key)
	if c == nil || field(c.Props, ical.PropComment) != "I have a conflict that day." {
		t.Fatalf("scoped reply missed the original start or comment: %s", m.sent[0].data)
	}
}
