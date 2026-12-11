// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"

	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/store"
)

func TestRecurringMeetingScopesAndScheduling(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{}
	s := newCalendarTest(t, m)
	davtest.Calendar(t, s.store.DB, LocalID)
	if err := s.SetAutomation(ctx, LocalID, true); err != nil {
		t.Fatal(err)
	}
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
	series, err = s.Event(ctx, series.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveEvent(ctx, series, true); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteEvent(ctx, series.ID, true); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if work, err := s.dispatch(ctx); err != nil || !work {
			t.Fatalf("dispatch = %t, %v", work, err)
		}
	}
	for i, expected := range []struct{ method, occurrence string }{
		{"REQUEST", ""}, {"REQUEST", second.Occurrence}, {"CANCEL", "20260406T070000Z"}, {"REQUEST", ""}, {"CANCEL", ""},
	} {
		got := m.sent[i]
		if got.method != expected.method || !strings.Contains(got.data, "BEGIN:VTIMEZONE") {
			t.Fatalf("message %d = %s %s", i, got.method, got.data)
		}
		calendarData, err := parseCalendar([]byte(got.data))
		if err != nil || eventComponent(calendarData, series.UID, expected.occurrence) == nil {
			t.Fatalf("message %d lost scope %q: %s (%v)", i, expected.occurrence, got.data, err)
		}
		if i == 3 {
			master := eventComponent(calendarData, series.UID, "")
			if eventComponent(calendarData, series.UID, second.Occurrence) == nil ||
				recurrenceKey(master.Props.Get(ical.PropExceptionDates)) != "20260406T070000Z" {
				t.Fatalf("series update missed existing exceptions: %s", got.data)
			}
		}
	}
	changes, err := s.store.WorkspaceChangesAfter(ctx, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	var sentOccurrence bool
	for _, change := range changes {
		if change.Event == "calendar.invitation.sent" && change.SeriesID == series.ID && change.Occurrence == second.Occurrence {
			sentOccurrence = true
		}
	}
	if !sentOccurrence {
		t.Fatalf("scoped webhook was lost when the series was deleted before delivery: %+v", changes)
	}
}

func TestAllDayRecurrenceStartsOnFirstMatchingDate(t *testing.T) {
	ctx := t.Context()
	s := newCalendarTest(t, &calendarTestMail{})
	davtest.Calendar(t, s.store.DB, LocalID)
	start := time.Date(2026, time.November, 28, 0, 0, 0, 0, time.UTC)
	event, err := s.SaveEvent(ctx, Event{Title: "Weekly focus", AllDay: true,
		Start: start, End: start.AddDate(0, 0, 1), RecurrenceRule: "FREQ=WEEKLY;BYDAY=MO,TH;COUNT=3"}, false)
	if err != nil || event.Start.Format(time.DateOnly) != "2026-11-30" {
		t.Fatalf("first occurrence = %+v, %v", event, err)
	}
	items, err := s.Events(ctx, start, start.AddDate(0, 0, 30))
	if err != nil || len(items) != 3 || items[1].Occurrence != "20261203" || items[2].Occurrence != "20261207" {
		t.Fatalf("all-day series projection = %+v, %v", items, err)
	}
}

func TestProviderManagedOccurrenceCanReplyWithNote(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{}
	s := newCalendarTest(t, m)
	payload := strings.Replace(meetingRequest, "SUMMARY:Planning", "RRULE:FREQ=DAILY;COUNT=3\nSUMMARY:Planning", 1)
	const occurrence = "20261128T123000Z"
	uploaded := make(chan string, 1)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPut || r.URL.Path != "/calendar/recurring.ics" || r.Header.Get("If-Match") != `"before"` {
			t.Errorf("provider request = %v %v, If-Match = %q", r.Method, r.URL.Path, r.Header.Get("If-Match"))
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		uploaded <- string(body)
		w.Header().Set("ETag", `"after"`)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer provider.Close()
	cal, err := parseCalendar([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	cal.Props.Del(ical.PropMethod)
	raw, err := encodeCalendar(cal)
	if err != nil {
		t.Fatal(err)
	}
	db := s.store.DB
	var calendarID, eventID int64
	if err := db.QueryRow(`INSERT INTO calendar_sources
		(name,kind,endpoint,collection,username,password,writable,auto_schedule,scheduling_addresses)
		VALUES('Work','caldav',?,'/calendar/','fixture','fixture',1,1,'alias@example.com') RETURNING id`, provider.URL).Scan(&calendarID); err != nil {
		t.Fatal(err)
	}
	var objectID int64
	if err := db.QueryRow(`INSERT INTO calendar_objects(calendar_id,href,etag,data)
		VALUES(?,'/calendar/recurring.ics','"before"',?) RETURNING id`, calendarID, raw).Scan(&objectID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`INSERT INTO calendar_entries(object_id,uid) VALUES(?,'original-1') RETURNING id`, objectID).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	item, err := s.RespondOccurrenceWithNote(ctx, eventID, occurrence, "maybe", "A later call might run over.")
	if err != nil || item.Response != "tentative" || item.ID == eventID || item.ScheduleStatus != "pending" {
		t.Fatalf("provider RSVP = %+v, %v", item, err)
	}
	cal, err = parseCalendar([]byte(<-uploaded))
	if err != nil {
		t.Fatal(err)
	}
	series := eventComponent(cal, item.UID, "")
	instance := eventComponent(cal, item.UID, occurrence)
	if series == nil || instance == nil || series.Props.Get(ical.PropOrganizer).Params.Get("SCHEDULE-AGENT") != "" ||
		instance.Props.Get(ical.PropOrganizer).Params.Get("SCHEDULE-AGENT") != "CLIENT" ||
		attendeeProp(instance, "alias@example.com").Params.Get("SCHEDULE-AGENT") != "CLIENT" || instance.Props.Get(ical.PropComment) != nil {
		t.Fatal("only the occurrence should use client scheduling, and the private note must stay out of CalDAV")
	}
	if work, err := s.dispatch(ctx); err != nil || !work {
		t.Fatalf("dispatch = %t, %v", work, err)
	}
	if !strings.Contains(m.sent[0].data, "COMMENT:A later call might run over.") {
		t.Fatalf("outgoing iTIP reply omitted the note: %s", m.sent[0].data)
	}
}

func TestRecurringInvitationOccurrenceRSVPAndSeriesDefault(t *testing.T) {
	ctx := t.Context()
	payload := strings.Replace(meetingRequest, "SUMMARY:Planning", "RRULE:FREQ=DAILY;COUNT=3\nSUMMARY:Planning", 1)
	m := &calendarTestMail{data: map[int64]string{}}
	s := newCalendarTest(t, m)
	davtest.Calendar(t, s.store.DB, LocalID)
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
	single, err = s.EventOccurrence(ctx, single.ID, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetEventDeclineHidden(ctx, single.ID, single.Revision, key, true); err != nil {
		t.Fatal(err)
	}
	schedule, err = s.CalendarSchedule(ctx, from, to)
	if err != nil || len(schedule.Events) != 2 || len(schedule.Invitations) != 2 {
		t.Fatalf("hidden occurrence should stay in the invitation list only: %+v, %v", schedule, err)
	}
	backup, err := s.store.Export()
	if err != nil {
		t.Fatal(err)
	}
	if backup.Workspace == nil || !slices.Contains(backup.Workspace.HiddenDeclines, single.InvitationVersion()) {
		t.Fatal("the portable backup did not include the hidden decline")
	}
	restored := newCalendarTest(t, &calendarTestMail{})
	if _, err := restored.store.Import(backup); err != nil {
		t.Fatal(err)
	}
	if hidden, err := restored.store.CalendarDeclineHidden(ctx, single.InvitationVersion()); err != nil || !hidden {
		t.Fatalf("restored decline visibility = %t, %v", hidden, err)
	}
	if err := s.SetEventDeclineHidden(ctx, single.ID, single.Revision, key, false); err != nil {
		t.Fatal(err)
	}
	series, err = s.RespondToMessage(ctx, msg, "decline")
	if err != nil {
		t.Fatal(err)
	}
	const firstKey = "20261127T123000Z"
	const thirdKey = "20261129T123000Z"
	if _, err := s.RespondToMessageOccurrence(ctx, msg, thirdKey, "accept", ""); err != nil {
		t.Fatal(err)
	}
	first, err := s.EventOccurrence(ctx, series.ID, firstKey)
	if err != nil || first.Response != "declined" {
		t.Fatalf("generated declined occurrence = %+v, %v", first, err)
	}
	if err := s.SetEventDeclineHidden(ctx, first.ID, first.Revision, firstKey, true); err != nil {
		t.Fatal(err)
	}
	schedule, err = s.CalendarSchedule(ctx, from, to)
	if err != nil || len(schedule.Events) != 2 || schedule.Events[0].Occurrence != key || schedule.Events[1].Occurrence != thirdKey {
		t.Fatalf("hiding a generated occurrence affected other slots: %+v, %v", schedule.Events, err)
	}
	if err := s.SetEventDeclineHidden(ctx, series.ID, first.Revision, "", true); err != nil {
		t.Fatal(err)
	}
	schedule, err = s.CalendarSchedule(ctx, from, to)
	if err != nil || len(schedule.Events) != 1 || schedule.Events[0].Occurrence != thirdKey || schedule.Events[0].Response != "accepted" {
		t.Fatalf("hiding a declined series should preserve accepted exceptions: %+v, %v", schedule.Events, err)
	}
}

func TestCancelSeriesNotifiesOccurrenceOnlyGuests(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{}
	s := newCalendarTest(t, m)
	davtest.Calendar(t, s.store.DB, LocalID)
	start := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	series, err := s.SaveEvent(ctx, Event{
		Title: "Lunch", MailAccount: "work", Start: start, End: start.Add(time.Hour), RecurrenceRule: "FREQ=WEEKLY;COUNT=2",
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	once, err := s.EventOccurrence(ctx, series.ID, "20261211T120000Z")
	if err != nil {
		t.Fatal(err)
	}
	once.Attendees = []string{"guest@example.net"}
	if _, err := s.SaveEvent(ctx, once, true); err != nil {
		t.Fatal(err)
	}
	series, err = s.Event(ctx, series.ID)
	if err != nil || !series.CanNotifyCancellation || len(series.Attendees) != 0 {
		t.Fatalf("series invitation actions = %+v, %v", series, err)
	}
	if err := s.DeleteEventRevision(ctx, series.ID, series.Revision, true); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if work, err := s.dispatch(ctx); err != nil || !work {
			t.Fatalf("dispatch = %t, %v", work, err)
		}
	}
	cancel := m.sent[1]
	if cancel.method != "CANCEL" || len(cancel.to) != 1 || cancel.to[0] != once.Attendees[0] ||
		strings.Contains(cancel.data, "RECURRENCE-ID") {
		t.Fatalf("series cancellation = %+v", cancel)
	}
	if _, err := s.Event(ctx, series.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cancelled series still exists: %v", err)
	}
}
