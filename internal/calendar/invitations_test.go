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
	event, err := s.RespondToMessage(ctx, msg, "maybe")
	if err != nil || event.Response != "tentative" {
		t.Fatalf("response = %+v, %v", event, err)
	}
	wantPending()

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
}
