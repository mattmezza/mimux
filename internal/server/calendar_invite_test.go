// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

func TestMailInvitationPreviewAndActivity(t *testing.T) {
	s := testServer(t)
	davtest.Calendar(t, s.store.DB, 1)
	prefs := s.store.GetPrefs()
	prefs.AccountColors["Personal"] = "#123456"
	if err := s.store.SavePrefs(prefs); err != nil {
		t.Fatal(err)
	}
	folder, err := s.store.UpsertFolder("Personal", "Inbox", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	err = s.store.UpsertMessage(&store.Message{Account: "Personal", FolderID: folder, UID: 1,
		Subject: "Planning invitation", MessageID: "planning@example.com", Refs: "<previous@example.com>",
		FromAddress: "host@example.com", ToAddresses: "me@gmail.com", Date: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := s.store.MessageByFolderUID(folder, 1)
	if err != nil || msg == nil {
		t.Fatalf("fixture message = %v, %v", msg, err)
	}
	ics := strings.Join([]string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Fixture//EN", "METHOD:REQUEST",
		"BEGIN:VEVENT", "UID:mail-invite-test", "DTSTAMP:20261126T123000Z", "DTSTART:20261127T123000Z", "DTEND:20261127T133000Z",
		"RRULE:FREQ=WEEKLY;COUNT=3",
		"SUMMARY:Planning session", `DESCRIPTION:Review the release schedule.\nBring notes\, please.`,
		"LOCATION:https://meet.example.com/planning",
		"ORGANIZER;CN=Alex Example:mailto:host@example.com", "ATTENDEE:mailto:me@gmail.com", "ATTENDEE;PARTSTAT=ACCEPTED:mailto:design@example.com",
		"ATTENDEE;PARTSTAT=TENTATIVE:mailto:qa@example.com", "ATTENDEE;PARTSTAT=DECLINED:mailto:ops@example.com", "END:VEVENT", "END:VCALENDAR", ""}, "\r\n")
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(struct{ Calendar []byte }{[]byte(ics)}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.SaveMessageBody(msg.ID, buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	conflictStart := time.Date(2026, 11, 27, 13, 0, 0, 0, time.UTC)
	if _, err := s.calendar.SaveEvent(t.Context(), calendar.Event{
		CalendarID: calendar.LocalID, Title: "Existing workshop", Description: "Discuss the roadmap.",
		Start: conflictStart, End: conflictStart.Add(time.Hour),
	}, false); err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	s.mountCalendarRoutes(r)
	request := func(method, path string, hx bool, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if hx {
			req.Header.Set("HX-Request", "true")
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s = %d, %s", method, path, rec.Code, rec.Body)
		}
		return rec
	}
	preview := request(http.MethodGet, "/messages/1/invite", true, nil).Body.String()
	if !strings.Contains(preview, "View invitation") || strings.Contains(preview, "<form") || strings.Contains(preview, "release schedule") ||
		strings.Contains(preview, "data-rsvp-response") {
		t.Fatalf("incorrect mail preview: %s", preview)
	}
	modal := request(http.MethodGet, "/messages/1/invite/activity", true, nil).Body.String()
	for _, expected := range []string{
		"data-mail-invite-dialog", "release schedule.\nBring notes, please.", `data-mail-invite-sheet="overlaps"`,
		"Needs response", "Weekly · 3 events", "First occurrence", "Entire series",
		`name="reply_occurrence" value="20261127T123000Z"`, `value="accepted:occurrence"`, `value="accepted:series"`,
		"Organized by <span", "Alex Example</span> &lt;host@example.com&gt;", `name="note_enabled"`,
		"Overlaps with 1 other event", `data-mail-invite-overlap-detail="0" hidden`, "Discuss the roadmap.",
		`aria-label="Back to invitation"`, `data-mail-invite-sheet="save-copy"`,
		"Forward invite", "Show 1 more", `id="invite-guests-more-1" class="mail-invite-guests-list" hidden`,
		`data-mail-invite-sheet="forward"`, `name="recipients" type="email" multiple required`, "Queueing forward",
		`href="https://meet.example.com/planning" target="_blank" rel="noopener noreferrer"`,
		"Open invitation email", `aria-label="Ignore invitation"`, fmt.Sprintf(`href="/?m=%d&amp;src=%d"`, msg.ID, msg.FolderID),
		`name="reply_from"`, `value="me@gmail.com" data-account-color="#123456" selected`, `name="reply_calendar"`,
		`data-calendar-color="0" selected>Personal</option>`,
		`data-copy-addr="me@gmail.com, design@example.com, qa@example.com, ops@example.com"`,
		`title="Copy invitee emails" aria-label="Copy invitee emails"`, `title="Reply all by email" aria-label="Reply all by email"`,
		`title="Reply to organizer by email" aria-label="Reply to organizer by email"`,
		`data-rsvp-response="accepted" title="Accepted"`, `data-rsvp-response="tentative" title="Maybe"`,
		`data-rsvp-response="declined" title="Declined"`, ">No response</span>",
	} {
		if !strings.Contains(modal, expected) {
			t.Errorf("activity dialog missing %q: %s", expected, modal)
		}
	}
	header, _, _ := strings.Cut(modal, "</header>")
	if strings.Contains(modal, `aria-label="Recurring event scope"`) || strings.Contains(modal, "Your response") ||
		strings.Index(modal, "Organized by") > strings.Index(modal, "Weekly · 3 events") ||
		!strings.Contains(header, "Open invitation email") || strings.Count(modal, "Open invitation email") != 1 {
		t.Fatal("the invitation should show the organizer near the time and link to the email from the header menu")
	}
	occurrence := request(http.MethodGet, "/messages/1/invite/activity?occurrence=20261127T123000Z", true, nil).Body.String()
	if !strings.Contains(occurrence, "This occurrence") || !strings.Contains(occurrence, `value="accepted:series"`) {
		t.Fatal("the occurrence activity should offer both response scopes")
	}
	compose := request(http.MethodGet, "/messages/1/invite/email-invitees", true, nil).Body.String()
	for _, want := range []string{"host@example.com, design@example.com, qa@example.com, ops@example.com", "Re: Planning invitation",
		"Review the release schedule.", `name="in_reply_to" value="planning@example.com"`} {
		if !strings.Contains(compose, want) {
			t.Errorf("reply composer missing %q: %s", want, compose)
		}
	}
	calendarModal := request(http.MethodGet, "/messages/1/invite/activity?from="+calendarInvitationSource, true, nil).Body.String()
	if !strings.Contains(calendarModal, "data-mail-invite-dialog") || !strings.Contains(calendarModal, "Back to invitations") {
		t.Fatalf("incorrect activity dialog from Calendar: %s", calendarModal)
	}
	page := request(http.MethodGet, "/messages/1/invite/activity", false, nil).Body.String()
	if !strings.Contains(page, "<!DOCTYPE html>") || !strings.Contains(page, "Back to email") {
		t.Fatalf("incorrect standalone activity: %s", page)
	}
	const ignorePath = "/messages/1/invite/ignore"
	ignoredResponse := request(http.MethodPost, ignorePath, true, url.Values{"ignored": {"1"}})
	ignored := ignoredResponse.Body.String()
	if !strings.Contains(ignored, "Restore invitation") || strings.Contains(ignored, "Needs response") {
		t.Fatalf("ignore did not update the invitation header: %s", ignored)
	}
	if ignoredResponse.Header().Get("X-Invite-Updated") != "true" {
		t.Fatal("ignoring an invite should refresh the calendar invitation list")
	}
	restored := request(http.MethodPost, ignorePath, true, url.Values{"ignored": {"0"}}).Body.String()
	if !strings.Contains(restored, "Needs response") {
		t.Fatalf("restoring the invitation did not make it pending again: %s", restored)
	}
	invalid := request(http.MethodPost, "/messages/1/calendar-copy", true, url.Values{"calendar": {"invalid"}}).Body.String()
	if !strings.Contains(invalid, `data-mail-invite-sheet="save-copy" data-mail-invite-sheet-reopen`) ||
		!strings.Contains(invalid, "Choose a writable calendar.") {
		t.Fatalf("save-copy error did not reopen the dialog: %s", invalid)
	}
	copied := request(http.MethodPost, "/messages/1/calendar-copy", true, url.Values{"calendar": {strconv.FormatInt(calendar.LocalID, 10)}}).Body.String()
	if !strings.Contains(copied, "Open calendar copy") || !strings.Contains(copied, "Overlaps with 1 other event") ||
		strings.Contains(copied, `data-mail-invite-sheet="save-copy"`) {
		t.Fatalf("save-copy did not update the activity or counted itself as a conflict: %s", copied)
	}
	invalidRSVP := request(http.MethodPost, "/messages/1/rsvp", true, url.Values{
		"response": {"accepted"}, "reply_from": {"me@gmail.com"}, "reply_calendar": {"-1"}, "note": {"Keep this note."},
	}).Body.String()
	for _, want := range []string{"choose an available calendar", "Keep this note.", `value="me@gmail.com" data-account-color="#123456" selected`} {
		if !strings.Contains(invalidRSVP, want) {
			t.Errorf("invalid RSVP response missing %q", want)
		}
	}
	rec := request(http.MethodPost, "/messages/1/rsvp", true, url.Values{
		"response": {"tentative:series"}, "note": {"I will try to join."},
		"reply_from": {"me@gmail.com"}, "reply_calendar": {strconv.FormatInt(calendar.LocalID, 10)},
	})
	if !strings.Contains(rec.Body.String(), `data-mail-invite-reply-state="pending"`) ||
		!strings.Contains(rec.Body.String(), `hx-disinherit="hx-disabled-elt"`) ||
		!strings.Contains(rec.Body.String(), "Sending response…") || strings.Contains(rec.Body.String(), "Response saved.") ||
		strings.Contains(rec.Body.String(), "data-mail-invite-dialog") || rec.Header().Get("HX-Trigger-After-Swap") != "mimux:invite-1" {
		t.Fatalf("incorrect activity update: %s, headers = %v", rec.Body, rec.Header())
	}
	var eventID int64
	var replySubject, inReplyTo, references string
	if err := s.store.DB.QueryRow(`SELECT event_id, reply_subject, in_reply_to, mail_references FROM calendar_scheduling WHERE method='REPLY'`).
		Scan(&eventID, &replySubject, &inReplyTo, &references); err != nil {
		t.Fatal(err)
	}
	eventDetail := request(http.MethodGet, fmt.Sprintf("/calendar/events/%d", eventID), true, nil).Body.String()
	for _, want := range []string{`name="reply_from"`, `data-copy-addr="me@gmail.com, design@example.com, qa@example.com, ops@example.com"`,
		fmt.Sprintf(`/calendar/events/%d/email-invitees`, eventID)} {
		if !strings.Contains(eventDetail, want) {
			t.Errorf("event detail missing %q", want)
		}
	}
	if replySubject != "Planning invitation" || inReplyTo != "planning@example.com" || references != "<previous@example.com> <planning@example.com>" {
		t.Fatalf("reply metadata = %q, %q, %q", replySubject, inReplyTo, references)
	}
	replyPath := "/calendar/events/" + strconv.FormatInt(eventID, 10) + "/reply-delivery"
	stillSending := httptest.NewRecorder()
	r.ServeHTTP(stillSending, httptest.NewRequest(http.MethodGet, replyPath, nil))
	if stillSending.Code != http.StatusNoContent {
		t.Fatalf("pending status = %d, %s", stillSending.Code, stillSending.Body)
	}
	sentAt := time.Date(2026, 11, 28, 14, 12, 0, 0, time.UTC)
	if _, err := s.store.DB.Exec(`UPDATE calendar_scheduling SET state='sent', sent_at=? WHERE event_id=?`, sentAt.Unix(), eventID); err != nil {
		t.Fatal(err)
	}
	delivery := request(http.MethodGet, replyPath, true, nil)
	if body := delivery.Body.String(); !strings.Contains(body, "Tentative reply sent") ||
		!strings.Contains(body, `datetime="2026-11-28T14:12:00Z"`) || strings.Contains(body, "hx-get") ||
		delivery.Header().Get("HX-Trigger-After-Swap") != "mimux:invite-1" {
		t.Fatalf("settled reply status = %s, %v", body, delivery.Header())
	}
	preview = request(http.MethodGet, "/messages/1/invite", true, nil).Body.String()
	if !strings.Contains(preview, `data-rsvp-response="tentative">Maybe`) {
		t.Fatalf("settled reply preview = %s", preview)
	}

	const forwardPath = "/messages/1/invite/forward"
	invalidForward := request(http.MethodPost, forwardPath, true, url.Values{
		"recipients": {"not-an-email"}, "note": {"For your calendar."},
	}).Body.String()
	if !strings.Contains(invalidForward, "Enter email addresses separated by commas.") ||
		!strings.Contains(invalidForward, "For your calendar.") ||
		!strings.Contains(invalidForward, `value="not-an-email"`) {
		t.Fatalf("invalid forward lost its error or entered values: %s", invalidForward)
	}
	if queued, err := s.store.ListScheduled(); err != nil || len(queued) != 0 {
		t.Fatalf("invalid forward queued a message: %v, %v", queued, err)
	}
	forwardReq := httptest.NewRequest(http.MethodPost, forwardPath, strings.NewReader(url.Values{
		"recipients": {"partner@example.com, reader@example.com, PARTNER@example.com"},
		"note":       {"For your calendar."},
	}.Encode()))
	forwardReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	forwardReq.Header.Set("HX-Request", "true")
	forward := httptest.NewRecorder()
	r.ServeHTTP(forward, forwardReq)
	if forward.Code != http.StatusNoContent {
		t.Fatalf("forward = %d, %s", forward.Code, forward.Body)
	}
	queued, err := s.store.ListScheduled()
	if err != nil || len(queued) != 1 {
		t.Fatalf("queued forwards = %v, %v", queued, err)
	}
	out := queued[0]
	if out.Account != msg.Account || out.From != "me@gmail.com" || out.To != "partner@example.com, reader@example.com" ||
		out.Subject != "Fwd: Planning invitation" || !strings.HasPrefix(out.Body, "For your calendar.\n\nForwarded invitation: Planning session") ||
		len(out.Attachments) != 1 || out.Attachments[0].Filename != "invitation.ics" || string(out.Attachments[0].Data) != ics {
		t.Fatalf("unexpected queued forward: %+v", out)
	}
	account, _ := s.accountByName(out.Account)
	raw, _, err := mail.BuildMessage(account, mail.ComposeInput{
		To: mail.SplitAddrList(out.To), Subject: out.Subject, Body: out.Body, Mode: out.Mode, From: out.From,
		Attachments: []mail.OutAttachment{{Filename: out.Attachments[0].Filename, ContentType: out.Attachments[0].ContentType, Data: out.Attachments[0].Data}},
	}, time.Now())
	if err != nil || !bytes.Contains(raw, []byte("Content-Type: text/calendar\r\n")) {
		t.Fatalf("forward MIME calendar part missing: %v, %s", err, raw)
	}
	parsed := mail.ParseCalendar(raw)
	if parsed == nil || len(parsed.Events) != 1 || parsed.Events[0].UID != "mail-invite-test" {
		t.Fatalf("forward calendar payload is no longer readable: %+v", parsed)
	}
	const key = "20261127T123000Z"
	single := request(http.MethodPost, "/messages/1/rsvp", true, url.Values{
		"response": {"accepted:occurrence"}, "reply_occurrence": {key},
		"note_toggle": {"1"}, "note": {"Discarded note."},
	})
	if single.Header().Get("X-Invite-Activity") != "/messages/1/invite/activity?occurrence="+key ||
		!strings.Contains(single.Body.String(), `id="calendar-mail-reminder"`) {
		t.Fatalf("the occurrence reply did not update its activity URL or reminder controls: %v", single.Header())
	}
	master, err := s.calendar.Event(t.Context(), eventID)
	if err != nil || master.Response != "tentative" {
		t.Fatalf("the occurrence reply changed the series response: %v, %v", master.Response, err)
	}
	var payload string
	if err := s.store.DB.QueryRow(`SELECT data FROM calendar_scheduling WHERE method='REPLY' ORDER BY id DESC LIMIT 1`).Scan(&payload); err != nil ||
		!strings.Contains(payload, "RECURRENCE-ID:"+key) || strings.Contains(payload, "Discarded note.") {
		t.Fatalf("unexpected occurrence reply: %v, %s", err, payload)
	}
}

func TestCalendarReplyFromUsesDeliveredAlias(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		if err := st.UpsertAccount(config.Account{Name: "Work", Email: "me@example.test", IMAPHost: "imap.example.test", SMTPHost: "smtp.example.test",
			Aliases: []config.Alias{{Email: "alias@example.test"}}}); err != nil {
			t.Fatal(err)
		}
	})
	msg := &store.Message{Account: "Work", ToAddresses: `"Work" <ALIAS@example.test>`}
	if got := s.calendarReplyFrom(msg, "me@example.test"); got != "alias@example.test" {
		t.Fatalf("delivered alias = %q", got)
	}
	msg.ToAddresses = "not-alias@example.test"
	if got := s.calendarReplyFrom(msg, "me@example.test"); got != "me@example.test" {
		t.Fatalf("unrelated recipient matched as %q", got)
	}
	folder, err := s.store.UpsertFolder("Work", "Inbox", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	msg.FolderID, msg.UID, msg.ToAddresses = folder, 1, "me@example.test"
	if err := s.store.UpsertMessage(msg); err != nil {
		t.Fatal(err)
	}
	msg, err = s.store.MessageByFolderUID(folder, 1)
	if err != nil || msg == nil {
		t.Fatalf("fixture message = %v, %v", msg, err)
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(struct{ Headers string }{
		"Delivered-To: outside@example.test\r\nX-Original-To: ALIAS@example.test\r\nTo: me@example.test\r\n\r\n",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.SaveMessageBody(msg.ID, buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	if got := s.calendarReplyFrom(msg, "me@example.test"); got != "alias@example.test" {
		t.Fatalf("cached delivery recipient = %q", got)
	}
}

func TestCalendarInviteeReplyWithoutInvitationEmail(t *testing.T) {
	s := testServer(t)
	davtest.Calendar(t, s.store.DB, 1)
	start := time.Date(2027, 1, 5, 11, 0, 0, 0, time.UTC)
	event, err := s.calendar.SaveEvent(t.Context(), calendar.Event{
		CalendarID: calendar.LocalID, MailAccount: "Personal", Organizer: "me@gmail.com",
		Title: "Planning", Start: start, End: start.Add(time.Hour), Description: "Bring notes.",
		Attendees: []string{"me@gmail.com", "guest+tag@example.test"},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	s.mountCalendarRoutes(r)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/calendar/events/%d/email-invitees", event.ID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("composer = %d, %s", rec.Code, rec.Body)
	}
	for _, want := range []string{`data-from="me@gmail.com"`, `value="guest+tag@example.test"`, `value="Re: Planning"`,
		`name="in_reply_to" value=""`, "Invitation: Planning", "Bring notes."} {
		if !strings.Contains(html.UnescapeString(rec.Body.String()), want) {
			t.Errorf("composer missing %q", want)
		}
	}
	if queued, err := s.store.ListScheduled(); err != nil || len(queued) != 0 {
		t.Fatalf("opening the composer queued mail: %+v, %v", queued, err)
	}
}
