// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"bytes"
	"encoding/gob"
	"fmt"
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
	request := func(method, path string, form url.Values, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		req.Header.Set("Accept", "application/json")
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, rec.Code, want, rec.Body)
		}
		return rec
	}
	type previewData struct {
		HasCard            bool
		Title, ActivityURL string
		Preview            invitePreviewStatus
	}
	readPreview := func() previewData {
		t.Helper()
		return calendarTestPayload[previewData](t, request(http.MethodGet, "/messages/1/invite", nil, http.StatusOK))
	}
	readInvite := func(method, path string, values url.Values, status int) inviteView {
		t.Helper()
		return calendarTestPayload[struct{ Invitation inviteView }](t, request(method, path, values, status)).Invitation
	}
	preview := readPreview()
	if !preview.HasCard || preview.Title != "Planning session" || preview.ActivityURL != "/messages/1/invite/activity" ||
		preview.Preview.Label != "Calendar invitation" || preview.Preview.Response != "" {
		t.Fatalf("incorrect mail preview: %+v", preview)
	}
	invitation := readInvite(http.MethodGet, preview.ActivityURL, nil, http.StatusOK)
	if !invitation.ShowButtons || invitation.MyStatus != "" ||
		invitation.Description != "Review the release schedule.\nBring notes, please." ||
		invitation.Recurrence != "Weekly · 3 events" || invitation.ReplyOccurrence != "20261127T123000Z" || !invitation.ReplySeries ||
		invitation.OrganizerName != "Alex Example" || invitation.OrganizerEmail != "host@example.com" ||
		invitation.Location != "https://meet.example.com/planning" || invitation.MailURL != fmt.Sprintf("/?m=%d&src=%d", msg.ID, msg.FolderID) ||
		len(invitation.Conflicts) != 1 || invitation.Conflicts[0].Description != "Discuss the roadmap." ||
		len(invitation.Copies) != 1 || invitation.ForwardFrom == "" || invitation.ForwardAction == "" || invitation.IgnoreAction == "" {
		t.Fatalf("incorrect invitation activity: %+v", invitation)
	}
	if len(invitation.Attendees) != 3 || len(invitation.MoreAttendees) != 1 || invitation.AttendeeCount != 4 ||
		invitation.Attendees[0].Response != "" || invitation.Attendees[1].Response != "accepted" ||
		invitation.Attendees[2].Response != "tentative" || invitation.MoreAttendees[0].Response != "declined" {
		t.Fatalf("incorrect invitee responses: %+v, %+v", invitation.Attendees, invitation.MoreAttendees)
	}
	if invitation.ReplyOptions.From != "me@gmail.com" || len(invitation.ReplyOptions.Senders) != 1 ||
		invitation.ReplyOptions.Senders[0].Color != "#123456" || len(invitation.ReplyOptions.Calendars) != 1 ||
		invitation.ReplyOptions.Calendars[0].Name != "Personal" || invitation.ReplyOptions.CalendarID != calendar.LocalID ||
		invitation.InviteeEmails != "me@gmail.com, design@example.com, qa@example.com, ops@example.com" ||
		invitation.InviteeReplyURL == "" || invitation.OrganizerReplyURL == "" {
		t.Fatalf("incorrect reply options: %+v", invitation)
	}
	occurrence := readInvite(http.MethodGet, "/messages/1/invite/activity?occurrence=20261127T123000Z", nil, http.StatusOK)
	if occurrence.Scope != "This occurrence" || occurrence.ReplyOccurrence == "" || !occurrence.ReplySeries {
		t.Fatalf("the occurrence activity should offer both response scopes: %+v", occurrence)
	}
	composer := calendarTestPayload[composeView](t, request(http.MethodGet, "/messages/1/invite/email-invitees", nil, http.StatusOK))
	if composer.To != "host@example.com, design@example.com, qa@example.com, ops@example.com" || composer.Subject != "Re: Planning invitation" ||
		!strings.Contains(composer.Body, "Review the release schedule.") || composer.InReplyTo != "planning@example.com" {
		t.Fatalf("reply composer = %+v", composer)
	}
	workspace := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, "/messages/1/invite/activity?from="+calendarInvitationSource, nil, http.StatusOK)).Calendar
	if workspace.Invitations == nil || workspace.Invitation == nil || workspace.Invitation.BackLabel != "Back to invitations" {
		t.Fatalf("incorrect activity from Calendar: %+v", workspace)
	}
	if invitation.BackLabel != "Back to email" {
		t.Fatalf("incorrect standalone activity return link: %+v", invitation)
	}
	const ignorePath = "/messages/1/invite/ignore"
	ignored := readInvite(http.MethodPost, ignorePath, url.Values{"ignored": {"1"}}, http.StatusOK)
	if !ignored.Ignored || ignored.Notice == "" {
		t.Fatalf("ignore did not update the invitation: %+v", ignored)
	}
	restored := readInvite(http.MethodPost, ignorePath, url.Values{"ignored": {"0"}}, http.StatusOK)
	if restored.Ignored || !restored.ShowButtons || restored.MyStatus != "" {
		t.Fatalf("restoring the invitation did not make it pending again: %+v", restored)
	}
	invalid := readInvite(http.MethodPost, "/messages/1/calendar-copy", url.Values{"calendar": {"invalid"}}, http.StatusOK)
	if invalid.CopyError != "Choose a writable calendar." || len(invalid.Copies) != 1 {
		t.Fatalf("save-copy error lost its destinations: %+v", invalid)
	}
	copied := readInvite(http.MethodPost, "/messages/1/calendar-copy", url.Values{"calendar": {strconv.FormatInt(calendar.LocalID, 10)}}, http.StatusOK)
	if copied.CopyURL == "" || len(copied.Conflicts) != 1 || len(copied.Copies) != 0 {
		t.Fatalf("save-copy did not update the activity or counted itself as a conflict: %+v", copied)
	}
	invalidRSVP := readInvite(http.MethodPost, "/messages/1/rsvp", url.Values{
		"response": {"accepted"}, "reply_from": {"me@gmail.com"}, "reply_calendar": {"-1"}, "note": {"Keep this note."},
	}, http.StatusOK)
	if !strings.Contains(invalidRSVP.Error, "choose an available calendar") || !invalidRSVP.ResponseNoteEnabled ||
		invalidRSVP.ResponseNote != "Keep this note." || invalidRSVP.ReplyOptions.From != "me@gmail.com" {
		t.Fatalf("invalid RSVP lost the entered information: %+v", invalidRSVP)
	}
	responded := readInvite(http.MethodPost, "/messages/1/rsvp", url.Values{
		"response": {"tentative:series"}, "note": {"I will try to join."},
		"reply_from": {"me@gmail.com"}, "reply_calendar": {strconv.FormatInt(calendar.LocalID, 10)},
	}, http.StatusOK)
	if responded.ReplyDelivery.State != "pending" || responded.ReplyDelivery.Text != "Sending response…" || responded.ReplyDelivery.PollURL == "" {
		t.Fatalf("incorrect activity update: %+v", responded.ReplyDelivery)
	}
	var eventID int64
	var replySubject, inReplyTo, references string
	if err := s.store.DB.QueryRow(`SELECT event_id, reply_subject, in_reply_to, mail_references FROM calendar_scheduling WHERE method='REPLY'`).
		Scan(&eventID, &replySubject, &inReplyTo, &references); err != nil {
		t.Fatal(err)
	}
	eventDetail := calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, fmt.Sprintf("/calendar/events/%d", eventID), nil, http.StatusOK)).Calendar.Event
	if eventDetail == nil || eventDetail.ReplyOptions.From != "me@gmail.com" ||
		eventDetail.InviteeEmails != "me@gmail.com, design@example.com, qa@example.com, ops@example.com" ||
		!strings.HasPrefix(eventDetail.InviteeReplyURL, fmt.Sprintf("/calendar/events/%d/email-invitees", eventID)) {
		t.Fatalf("event invitees = %+v", eventDetail)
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
	delivery := calendarTestPayload[calendarReplyDelivery](t, request(http.MethodGet, replyPath, nil, http.StatusOK))
	if delivery.State != "sent" || delivery.Text != "Tentative reply sent" || delivery.DateTime != "2026-11-28T14:12:00Z" || delivery.PollURL != "" {
		t.Fatalf("settled reply status = %+v", delivery)
	}
	preview = readPreview()
	if preview.Preview.Label != "Maybe" || preview.Preview.Response != "tentative" {
		t.Fatalf("settled reply preview = %+v", preview)
	}

	const forwardPath = "/messages/1/invite/forward"
	invalidForward := readInvite(http.MethodPost, forwardPath, url.Values{
		"recipients": {"not-an-email"}, "note": {"For your calendar."},
	}, http.StatusUnprocessableEntity)
	if invalidForward.ForwardError != "Enter email addresses separated by commas." || invalidForward.ForwardNote != "For your calendar." ||
		invalidForward.ForwardRecipients != "not-an-email" {
		t.Fatalf("invalid forward lost its error or entered values: %+v", invalidForward)
	}
	if queued, err := s.store.ListScheduled(); err != nil || len(queued) != 0 {
		t.Fatalf("invalid forward queued a message: %v, %v", queued, err)
	}
	forwardReq := httptest.NewRequest(http.MethodPost, forwardPath, strings.NewReader(url.Values{
		"recipients": {"partner@example.com, reader@example.com, PARTNER@example.com"},
		"note":       {"For your calendar."},
	}.Encode()))
	forwardReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	forwardReq.Header.Set("Accept", "application/json")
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
	single := readInvite(http.MethodPost, "/messages/1/rsvp", url.Values{
		"response": {"accepted:occurrence"}, "reply_occurrence": {key},
		"note_toggle": {"1"}, "note": {"Discarded note."},
	}, http.StatusOK)
	if single.ActivityURL != "/messages/1/invite/activity?occurrence="+key || single.Reminder == nil {
		t.Fatalf("the occurrence reply did not update its activity URL or reminders: %+v", single)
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
	composer := calendarTestPayload[composeView](t, rec)
	if composer.From != "me@gmail.com" || composer.To != "guest+tag@example.test" || composer.Subject != "Re: Planning" ||
		composer.InReplyTo != "" || !strings.Contains(composer.Body, "Invitation: Planning") || !strings.Contains(composer.Body, "Bring notes.") {
		t.Fatalf("standalone event reply composer = %+v", composer)
	}
	if queued, err := s.store.ListScheduled(); err != nil || len(queued) != 0 {
		t.Fatalf("opening the composer queued mail: %+v, %v", queued, err)
	}
}
