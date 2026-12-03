// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

type capturedMeetingMail struct {
	account, from, method, data string
	to                          []string
}

func TestRSVPIncludesNoteWithoutChangingCalendarDescription(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{data: map[int64]string{5: meetingRequest}}
	s := newCalendarTest(t, m)
	davtest.Calendar(t, s.store.DB, LocalID)
	if err := s.SetAutomation(ctx, LocalID, true); err != nil {
		t.Fatal(err)
	}
	msg := &store.Message{ID: 5, Account: "work", FromAddress: "host@example.net"}
	note := "Thanks, I can’t join.\nI’ll review the notes."
	ev, err := s.RespondToMessageWithNote(ctx, msg, "declined", note)
	if err != nil || ev.Response != "declined" || ev.Description != "" {
		t.Fatalf("response = %+v, %v", ev, err)
	}
	if work, err := s.dispatch(ctx); !work || err != nil {
		t.Fatalf("dispatch = %t, %v", work, err)
	}
	settled, err := s.Event(ctx, ev.ID)
	if err != nil || settled.ScheduleStatus != "sent" || settled.ScheduleSentAt.IsZero() {
		t.Fatalf("saved delivery receipt = %+v, %v", settled, err)
	}
	if read, err := s.AutomationMessageInvitation(ctx, msg, ""); err != nil || !read.Current ||
		read.Event.Response != "declined" || read.Event.ScheduleStatus != "sent" || !read.Event.ScheduleSentAt.Equal(settled.ScheduleSentAt) {
		t.Fatalf("invitation delivery receipt = %+v, %v", read, err)
	}
	if _, err := s.RespondToMessageWithNote(ctx, msg, "declined", note); err != nil {
		t.Fatal(err)
	}
	if work, err := s.dispatch(ctx); work || err != nil || len(m.sent) != 1 {
		t.Fatalf("repeat reply = %t, %v, sent %d", work, err, len(m.sent))
	}
	reply, err := parseCalendar([]byte(m.sent[0].data))
	if err != nil {
		t.Fatal(err)
	}
	if got := field(eventComponent(reply, ev.UID, "").Props, ical.PropComment); got != note {
		t.Fatalf("reply comment = %q", got)
	}
	changes, err := s.store.WorkspaceChangesAfter(ctx, 0, 20)
	if err != nil || len(changes) != 2 || changes[1].Event != "calendar.invitation.responded" ||
		changes[1].Invitation == nil || *changes[1].Invitation != (store.InvitationChange{Method: "REPLY", Response: "declined"}) {
		t.Fatalf("response webhook changes = %+v, %v", changes, err)
	}
}

func TestMailboxInvitationUpdatesAndCancellationForAutomation(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{data: map[int64]string{}}
	s := newCalendarTest(t, m)
	davtest.Calendar(t, s.store.DB, LocalID)
	st := s.store
	if err := s.SetAutomation(ctx, LocalID, true); err != nil {
		t.Fatal(err)
	}
	folder, err := st.UpsertFolder("work", "Inbox", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	process := func(uid uint32, data string) *store.Message {
		t.Helper()
		if err := st.UpsertMessage(&store.Message{Account: "work", FolderID: folder, UID: uid,
			FromAddress: "host@example.net", Date: time.Now()}); err != nil {
			t.Fatal(err)
		}
		msg, err := st.MessageByFolderUID(folder, uid)
		if err != nil || msg == nil {
			t.Fatalf("message = %+v, %v", msg, err)
		}
		m.data[msg.ID] = data
		for range 2 {
			if err := s.processCalendarMail(ctx, msg.ID); err != nil {
				t.Fatal(err)
			}
		}
		return msg
	}
	request := process(1, meetingRequest)
	edit := strings.NewReplacer("DTSTAMP:20261126T123000Z", "DTSTAMP:20261126T133000Z", "SUMMARY:Planning", "SUMMARY:Revised planning").Replace(meetingRequest)
	update := process(2, edit)
	if got, err := s.AutomationMessageInvitation(ctx, request, ""); err != nil || got.Current || got.Event.CanRespond || got.Event.Title != "Planning" {
		t.Fatalf("old request = %+v, %v", got, err)
	}
	if got, err := s.AutomationMessageInvitation(ctx, update, ""); err != nil || !got.Current || !got.Event.CanRespond || got.Event.Title != "Revised planning" {
		t.Fatalf("same-sequence update = %+v, %v", got, err)
	}
	cancel := strings.NewReplacer("METHOD:REQUEST", "METHOD:CANCEL", "SEQUENCE:0", "SEQUENCE:1",
		"SUMMARY:Planning\n", "", "DTSTART:20261127T123000Z\n", "", "DTEND:20261127T130000Z\n", "",
		"ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:alias@example.com\n", "").Replace(meetingRequest)
	cancellation := process(3, cancel)
	process(4, strings.Replace(cancel, "UID:original-1", "UID:unrelated", 1))
	process(5, cancel)
	if got, err := s.AutomationMessageInvitation(ctx, cancellation, ""); err != nil || !got.Current || got.Event.CanRespond ||
		!got.Event.Cancelled || got.Method != "CANCEL" || got.Event.Title != "Revised planning" || got.Event.Start.IsZero() {
		t.Fatalf("cancellation = %+v, %v", got, err)
	}
	if got, err := s.AutomationMessageInvitation(ctx, update, ""); err != nil || got.Current || got.Event.CanRespond {
		t.Fatalf("cancelled request = %+v, %v", got, err)
	}
	if items, err := s.MailInvitations(ctx); err != nil || len(items) != 0 {
		t.Fatalf("pending invitations after cancellation = %+v, %v", items, err)
	}
	changes, err := st.WorkspaceChangesAfter(ctx, 0, 20)
	if err != nil || len(changes) != 3 {
		t.Fatalf("invitation changes = %+v, %v", changes, err)
	}
	for i, expected := range []struct {
		id      int64
		event   string
		method  string
		version int
	}{
		{request.ID, "calendar.invitation.received", "REQUEST", 0},
		{update.ID, "calendar.invitation.received", "REQUEST", 0},
		{cancellation.ID, "calendar.invitation.cancelled", "CANCEL", 1},
	} {
		change := changes[i]
		if change.Event != expected.event || change.Origin != "mail" || change.ResourceID != expected.id ||
			change.Invitation == nil || *change.Invitation != (store.InvitationChange{Method: expected.method, Sequence: expected.version, MessageID: expected.id}) {
			t.Errorf("unexpected change %d: %+v, metadata %+v", i, change, change.Invitation)
		}
	}
}

func TestInviteHistorySurvivesWorkerProcessingNewestFirst(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{data: map[int64]string{}}
	s := newCalendarTest(t, m)
	st := s.store
	folder, err := st.UpsertFolder("work", "Inbox", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Date(2026, 11, 27, 12, 30, 0, 0, time.UTC)
	update := strings.NewReplacer("SEQUENCE:0", "SEQUENCE:1", "20261127T123000Z", "20261127T160000Z",
		"20261127T130000Z", "20261127T163000Z").Replace(meetingRequest)
	index := func(uid uint32, payload string) *store.Message {
		t.Helper()
		if err := st.UpsertMessage(&store.Message{Account: "work", FolderID: folder, UID: uid,
			FromAddress: "host@example.net", Date: time.Now(), StructureUnknown: true}); err != nil {
			t.Fatal(err)
		}
		msg, err := st.MessageByFolderUID(folder, uid)
		if err != nil || msg == nil {
			t.Fatalf("message = %+v, %v", msg, err)
		}
		m.data[msg.ID] = payload
		if err := st.SetMessageStructure(folder, uid, false, "", true); err != nil {
			t.Fatal(err)
		}
		if err := s.processCalendarMail(ctx, msg.ID); err != nil {
			t.Fatal(err)
		}
		return msg
	}
	newer := index(2, update)
	older := index(1, meetingRequest)
	history, err := s.MessageInvitationHistory(ctx, newer)
	if err != nil || !history.Previous.Start.Equal(first) || history.NewerID != 0 {
		t.Fatalf("history = %+v, %v", history, err)
	}
	stale, err := s.MessageInvitationHistory(ctx, older)
	if err != nil || stale.NewerID != newer.ID || stale.NewerFolderID != folder {
		t.Fatalf("superseded version = %+v, %v", stale, err)
	}
	if _, err := s.RespondToMessage(ctx, older, "accepted"); !errors.Is(err, ErrConflict) {
		t.Fatalf("RSVP to superseded message = %v", err)
	}
}

func TestOldInviteHistoryRecoversFromCacheOrWhenRead(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{data: map[int64]string{}, cached: map[int64]string{}}
	s := newCalendarTest(t, m)
	st := s.store
	folder, err := st.UpsertFolder("work", "Inbox", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	seed := func(uid uint32) *store.Message {
		t.Helper()
		if err := st.UpsertMessage(&store.Message{Account: "work", FolderID: folder, UID: uid,
			FromAddress: "host@example.net", Date: time.Now().AddDate(0, -3, 0)}); err != nil {
			t.Fatal(err)
		}
		msg, err := st.MessageByFolderUID(folder, uid)
		if err != nil || msg == nil {
			t.Fatalf("message = %+v, %v", msg, err)
		}
		if _, err := st.DB.Exec(`INSERT INTO calendar_mail(message_id) VALUES(?)`, msg.ID); err != nil {
			t.Fatal(err)
		}
		return msg
	}
	cached, uncached := seed(1), seed(2)
	m.cached[cached.ID] = meetingRequest
	m.data[uncached.ID] = strings.Replace(meetingRequest, "SEQUENCE:0", "SEQUENCE:1", 1)
	for _, msg := range []*store.Message{cached, uncached} {
		if err := s.processCalendarMail(ctx, msg.ID); err != nil {
			t.Fatal(err)
		}
	}
	wantIndex := func(id int64, wantUID string) {
		t.Helper()
		var got, state string
		if err := st.DB.QueryRow(`SELECT uid,state FROM calendar_mail WHERE message_id=?`, id).Scan(&got, &state); err != nil || got != wantUID || state != "done" {
			t.Fatalf("index for message %d = %q, %q, %v", id, got, state, err)
		}
	}
	wantIndex(cached.ID, "original-1")
	wantIndex(uncached.ID, "")
	history, err := s.MessageInvitationHistory(ctx, uncached)
	if err != nil || history.Previous.Start.IsZero() {
		t.Fatalf("on-demand history = %+v, %v", history, err)
	}
	wantIndex(uncached.ID, "original-1")
}

type calendarTestMail struct {
	data      map[int64]string
	cached    map[int64]string
	sent      []capturedMeetingMail
	sendError error
	pushes    []mail.CalendarPush
	pushError error
}

func (m *calendarTestMail) CalendarData(_ context.Context, msg *store.Message) ([]byte, error) {
	return []byte(m.data[msg.ID]), nil
}

func (m *calendarTestMail) CachedCalendarData(id int64) []byte {
	return []byte(m.cached[id])
}

func (m *calendarTestMail) SendCalendarScheduling(_ context.Context, account, from string, to []string, message mail.CalendarSchedulingMessage) error {
	m.sent = append(m.sent, capturedMeetingMail{account, from, message.Method, string(message.Data), to})
	return m.sendError
}

func (m *calendarTestMail) SendCalendarReminder(_ context.Context, _, _ string, _ mail.CalendarEmail) error {
	return nil
}

func (m *calendarTestMail) SendCalendarAgenda(_ context.Context, _, _, _ string, _ mail.CalendarEmail) error {
	return nil
}

func (m *calendarTestMail) SendCalendarPush(_ context.Context, message mail.CalendarPush) error {
	m.pushes = append(m.pushes, message)
	return m.pushError
}

func newCalendarTest(t *testing.T, m *calendarTestMail) *Service {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	err = st.UpsertAccount(config.Account{Name: "work", Email: "me@example.com", IMAPHost: "imap.example.com", SMTPHost: "smtp.example.com",
		Aliases: []config.Alias{{Email: "alias@example.com"}}})
	if err != nil {
		t.Fatal(err)
	}
	return New(st, m)
}

const meetingRequest = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//Test//EN
METHOD:REQUEST
BEGIN:VEVENT
UID:original-1
DTSTAMP:20261126T123000Z
SEQUENCE:0
DTSTART:20261127T123000Z
DTEND:20261127T130000Z
SUMMARY:Planning
ORGANIZER:mailto:host@example.net
ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:alias@example.com
END:VEVENT
END:VCALENDAR`

func TestReplyUsesMatchingAliasAndKeepsOneCalendarEvent(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{data: map[int64]string{5: meetingRequest}}
	s := newCalendarTest(t, m)
	davtest.Calendar(t, s.store.DB, LocalID)
	msg := &store.Message{ID: 5, Account: "work", FromAddress: "host@example.net"}
	event, err := s.RespondToMessage(ctx, msg, "accept")
	if err != nil || event.Response != "accepted" || event.ScheduleStatus != "pending" || event.MessageID != msg.ID {
		t.Fatalf("reply = %+v, %v", event, err)
	}
	duplicate, err := s.RespondToMessage(ctx, msg, "accept")
	if err != nil || duplicate.ID != event.ID {
		t.Fatalf("duplicate reply = %+v, %v", duplicate, err)
	}
	if delivered, err := s.dispatch(ctx); !delivered || err != nil {
		t.Fatalf("dispatch = %v, %v", delivered, err)
	}
	if delivered, err := s.dispatch(ctx); delivered || err != nil {
		t.Fatalf("duplicate dispatch = %v, %v", delivered, err)
	}
	if len(m.sent) != 1 {
		t.Fatalf("sent %d replies", len(m.sent))
	}
	reply := m.sent[0]
	if reply.account != "work" || reply.from != "alias@example.com" || reply.method != "REPLY" ||
		len(reply.to) != 1 || reply.to[0] != "host@example.net" ||
		!strings.Contains(reply.data, "PARTSTAT=ACCEPTED") || !strings.Contains(reply.data, "UID:original-1") {
		t.Fatalf("unexpected reply %+v", reply)
	}

	declined, err := s.Respond(ctx, event.ID, "decline")
	if err != nil || declined.ID != event.ID || declined.Response != "declined" {
		t.Fatalf("decline = %+v, %v", declined, err)
	}
	list, err := s.Events(ctx, event.Start.Add(-time.Hour), event.End.Add(time.Hour))
	if err != nil || len(list) != 0 {
		t.Fatalf("declined event appears in range: %+v, %v", list, err)
	}

	copy, err := s.AddMessageCopy(ctx, msg, LocalID)
	if err != nil || copy.ID == event.ID || copy.UID == event.UID || copy.Organizer != "" || len(copy.Attendees) != 0 {
		t.Fatalf("independent copy = %+v, %v", copy, err)
	}
	retry, err := s.AddMessageCopy(ctx, msg, LocalID)
	if err != nil || retry.ID != copy.ID {
		t.Fatalf("second copy = %+v, %v", retry, err)
	}
	linked, err := s.MessageCopy(ctx, msg.ID)
	if err != nil || linked.ID != copy.ID {
		t.Fatalf("linked copy = %+v, %v", linked, err)
	}
}

func TestCalendarMailRetriesOnlyDefiniteFailures(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{sendError: errors.New("SMTP rejected")}
	s := newCalendarTest(t, m)
	davtest.Calendar(t, s.store.DB, LocalID)
	start := time.Date(2026, 11, 27, 12, 30, 0, 0, time.UTC)
	event, err := s.SaveEvent(ctx, Event{Title: "Planning", MailAccount: "work", Attendees: []string{"guest@example.net"},
		Start: start, End: start.Add(time.Hour)}, true)
	if err != nil || event.ScheduleStatus != "pending" {
		t.Fatalf("save = %+v, %v", event, err)
	}
	if worked, err := s.dispatch(ctx); !worked || err != nil {
		t.Fatalf("dispatch = %v, %v", worked, err)
	}
	m.sendError = mail.ErrCalendarDeliveryUncertain
	retried, err := s.RetryScheduling(ctx, event.ID, event.Revision)
	if err != nil || retried.ScheduleStatus != "pending" {
		t.Fatalf("retry = %+v, %v", retried, err)
	}
	if worked, err := s.dispatch(ctx); !worked || err != nil {
		t.Fatalf("dispatch retry = %v, %v", worked, err)
	}
	uncertain, err := s.Event(ctx, event.ID)
	if err != nil || uncertain.ScheduleStatus != "uncertain" {
		t.Fatalf("uncertain = %+v, %v", uncertain, err)
	}
	if _, err := s.RetryScheduling(ctx, event.ID, event.Revision); !errors.Is(err, ErrConflict) {
		t.Fatalf("uncertain retry = %v, want a conflict", err)
	}
	if len(m.sent) != 2 || m.sent[0].method != "REQUEST" || m.sent[0].data != m.sent[1].data {
		t.Fatalf("retry changed the payload or sent an extra message: %+v", m.sent)
	}
}

func TestCalendarInboxTracksUpdatesAndCancellation(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{data: map[int64]string{}}
	s := newCalendarTest(t, m)
	st := s.store
	folder, err := st.UpsertFolder("work", "Inbox", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	stamp := func(t time.Time) string { return t.Format("20060102T150405Z") }
	request := strings.NewReplacer("20261126T123000Z", stamp(now),
		"20261127T123000Z", stamp(now.Add(24*time.Hour)),
		"20261127T130000Z", stamp(now.Add(25*time.Hour))).Replace(meetingRequest)
	seed := func(uid uint32, data string) *store.Message {
		t.Helper()
		if err := st.UpsertMessage(&store.Message{Account: "work", FolderID: folder, UID: uid,
			FromAddress: "host@example.net", Date: now, StructureUnknown: true}); err != nil {
			t.Fatal(err)
		}
		msg, err := st.MessageByFolderUID(folder, uid)
		if err != nil || msg == nil {
			t.Fatalf("message %d: %+v, %v", uid, msg, err)
		}
		m.data[msg.ID] = data
		if err := st.SetMessageStructure(folder, uid, false, "", true); err != nil {
			t.Fatal(err)
		}
		return msg
	}
	wantPending := func(expected ...int64) {
		t.Helper()
		pending, err := s.PendingInvitations(ctx)
		if err != nil || len(pending) != len(expected) {
			t.Fatalf("pending = %+v, err = %v, want IDs %v", pending, err, expected)
		}
		for i, id := range expected {
			if pending[i].MessageID != id {
				t.Fatalf("pending invitation %d = %+v, want message %d", i, pending[i], id)
			}
		}
	}
	msg := seed(1, request)
	seed(2, request)
	s.pollCalendarMail(ctx)
	wantPending(msg.ID)
	davtest.Calendar(t, st.DB, LocalID)
	event, err := s.RespondToMessage(ctx, msg, "maybe")
	if err != nil || event.Response != "tentative" {
		t.Fatalf("response = %+v, %v", event, err)
	}
	wantPending()

	// An already saved local invitation still tracks updates and cancellations.
	if _, err := st.DB.Exec(`UPDATE calendar_sources SET kind='local', endpoint='', collection='' WHERE id=?`, event.CalendarID); err != nil {
		t.Fatal(err)
	}

	update := strings.NewReplacer(stamp(now), stamp(now.Add(time.Second)), "SUMMARY:Planning", "SUMMARY:Planning update").Replace(request)
	updated := seed(3, update)
	s.pollCalendarMail(ctx)
	wantPending(updated.ID)
	linked, err := s.Event(ctx, event.ID)
	if err != nil || linked.Title != "Planning update" || linked.Response != "" {
		t.Fatalf("updated event = %+v, %v", linked, err)
	}
	if _, err := s.RespondToMessage(ctx, msg, "accepted"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale response = %v, want conflict", err)
	}

	cancellation := strings.NewReplacer("METHOD:REQUEST", "METHOD:CANCEL", stamp(now.Add(time.Second)), stamp(now.Add(2*time.Second))).Replace(update)
	seed(4, cancellation)
	s.pollCalendarMail(ctx)
	wantPending()
	linked, err = s.Event(ctx, event.ID)
	if err != nil || !linked.Cancelled {
		t.Fatalf("cancelled event = %+v, %v", linked, err)
	}
	if _, err := s.RespondToMessage(ctx, updated, "accepted"); !errors.Is(err, ErrConflict) {
		t.Fatalf("cancelled response = %v, want conflict", err)
	}
}

func TestGuestReplyUpdatesOnlyMatchedInvitedAddress(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{}
	s := newCalendarTest(t, m)
	davtest.Calendar(t, s.store.DB, LocalID)
	if err := s.SetAutomation(ctx, LocalID, true); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	event, err := s.SaveEvent(ctx, Event{Title: "Planning", MailAccount: "work", Attendees: []string{"guest@example.net", "other@example.net"},
		Start: start, End: start.Add(time.Hour)}, true)
	if err != nil {
		t.Fatal(err)
	}
	const guest = "guest@example.net"
	ics := strings.NewReplacer("METHOD:REQUEST", "METHOD:REPLY", "UID:original-1", "UID:"+event.UID,
		"host@example.net", "me@example.com", "alias@example.com", guest,
		"SEQUENCE:0", "SEQUENCE:1", "PARTSTAT=NEEDS-ACTION", "PARTSTAT=ACCEPTED").Replace(meetingRequest)
	makeReply := func(payload string) invitation {
		t.Helper()
		m.data = map[int64]string{50: payload}
		inv, err := s.readInvitation(ctx, &store.Message{ID: 50, Account: "work"})
		if err != nil {
			t.Fatal(err)
		}
		return inv
	}
	if err := s.applyGuestReply(ctx, makeReply(ics), "different@example.net"); err != nil {
		t.Fatal(err)
	}
	pending, err := s.Event(ctx, event.ID)
	if err != nil || pending.GuestResponses[0].Response != "needs-action" {
		t.Fatalf("unexpected response from a different sender: %+v, %v", pending, err)
	}
	if err := s.applyGuestReply(ctx, makeReply(ics), guest); err != nil {
		t.Fatal(err)
	}
	older := strings.NewReplacer("DTSTAMP:20261126", "DTSTAMP:20261125", "PARTSTAT=ACCEPTED", "PARTSTAT=DECLINED").Replace(ics)
	if err := s.applyGuestReply(ctx, makeReply(older), guest); err != nil {
		t.Fatal(err)
	}
	saved, err := s.Event(ctx, event.ID)
	if err != nil || len(saved.GuestResponses) != 2 || saved.GuestResponses[0].Address != guest ||
		saved.GuestResponses[0].Response != "accepted" || saved.GuestResponses[1].Response != "needs-action" {
		t.Fatalf("unexpected guest responses: %+v, %v", saved.GuestResponses, err)
	}
	changes, err := s.store.WorkspaceChangesAfter(ctx, 0, 20)
	if err != nil || len(changes) != 3 || changes[2].Event != "calendar.invitation.reply_received" || changes[2].ResourceID != event.ID ||
		changes[2].Invitation == nil || *changes[2].Invitation != (store.InvitationChange{Method: "REPLY", Sequence: 1, Response: "accepted", MessageID: 50}) {
		t.Fatalf("guest reply changes = %+v, %v", changes, err)
	}
}
