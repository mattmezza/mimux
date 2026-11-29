// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/store"
)

func TestCalendarInvitationListAndGridStatuses(t *testing.T) {
	s := testServer(t)
	folder, err := s.store.UpsertFolder("Personal", "Inbox", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	seed := func(n uint32, title, response string) int64 {
		t.Helper()
		if err := s.store.UpsertMessage(&store.Message{Account: "Personal", FolderID: folder, UID: n, Date: date,
			Subject: title, FromAddress: "organizer@example.net", ToAddresses: "me@gmail.com"}); err != nil {
			t.Fatal(err)
		}
		msg, err := s.store.MessageByFolderUID(folder, n)
		if err != nil || msg == nil {
			t.Fatalf("seed message %d: %v", n, err)
		}
		uid := fmt.Sprintf("meeting-%d", n)
		start := date.Add(time.Duration(8+n) * time.Hour)
		end := start.Add(time.Hour)
		const stampLayout = "20060102T150405Z"
		ics := strings.Join([]string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Fixture//EN", "METHOD:REQUEST", "BEGIN:VEVENT",
			"UID:" + uid, "DTSTAMP:" + date.Format(stampLayout), "DTSTART:" + start.Format(stampLayout), "DTEND:" + end.Format(stampLayout),
			"SUMMARY:" + title, "ORGANIZER:mailto:organizer@example.net", "ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:me@gmail.com", "END:VEVENT", "END:VCALENDAR", ""}, "\r\n")
		var body bytes.Buffer
		if err := gob.NewEncoder(&body).Encode(struct{ Calendar []byte }{[]byte(ics)}); err != nil {
			t.Fatal(err)
		}
		if err := s.store.SaveMessageBody(msg.ID, body.Bytes()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.store.DB.Exec(`INSERT INTO calendar_mail(message_id,state,account,uid,organizer,attendee,method,stamp,title,starts,ends)
			VALUES(?,'pending','Personal',?,'organizer@example.net','me@gmail.com','REQUEST',?,?,?,?)`,
			msg.ID, uid, date.Unix(), title, start.Unix(), end.Unix()); err != nil {
			t.Fatal(err)
		}
		if response == "" {
			return msg.ID
		}
		event, err := s.calendar.RespondToMessage(t.Context(), msg, response)
		if err != nil {
			t.Fatal(err)
		}
		return event.ID
	}
	pendingID := seed(1, "Pending workshop", "")
	acceptedID := seed(2, "Accepted sync", "accepted")
	seed(3, "Tentative review", "tentative")
	seed(4, "Declined call", "declined")

	router := chi.NewRouter()
	s.mountCalendarRoutes(router)
	request := func(method, path, target string, form url.Values, status int, snippets ...string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if target != "" {
			r.Header.Set("HX-Request", "true")
			r.Header.Set("HX-Target", target)
		}
		if form != nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s = %d, want %d", method, path, w.Code, status)
		}
		for _, snippet := range snippets {
			if !strings.Contains(w.Body.String(), snippet) {
				t.Errorf("%s %s is missing %q", method, path, snippet)
			}
		}
		return w
	}
	const query = "?date=2026-12-02&timezone=UTC&view=day"
	grid := request(http.MethodGet, "/calendar"+query, "calendar-body", nil, http.StatusOK,
		"Review invitations", `data-calendar-rsvp="needs-action"`, `data-calendar-rsvp="accepted"`,
		`data-calendar-rsvp="tentative"`, `data-calendar-rsvp="declined"`, "Declined call")
	if strings.Contains(grid.Body.String(), "calendar-invitation-rows") {
		t.Fatal("the schedule rendered the invitation list")
	}
	list := request(http.MethodGet, calendarInvitationsPath+query, "calendar-body", nil, http.StatusOK,
		"Needs a response", "Responded</h2>", "Pending workshop", "Accepted sync", "Tentative review", "Declined call")
	if strings.Index(list.Body.String(), "Pending workshop") >= strings.Index(list.Body.String(), "Responded</h2>") {
		t.Fatal("the pending invitation did not appear before responses")
	}
	const origin = query + "&from=" + calendarInvitationSource
	request(http.MethodGet, invitationActivityPath(pendingID)+origin, "", nil, http.StatusOK,
		`aria-label="Back to invitations"`, `&amp;from=calendar-invitations`, "Pending workshop",
		`data-calendar-workspace`, `open data-calendar-invite-initial`, `id="calendar-body"`)
	request(http.MethodGet, calendarEventPath(acceptedID)+origin, "calendar-overlay", nil, http.StatusOK,
		"Back to invitations", "Accepted sync", "Accepted")
	response := request(http.MethodPost, fmt.Sprintf("/messages/%d/rsvp", pendingID)+origin, "", url.Values{"response": {"accepted"}}, http.StatusSeeOther)
	back, err := url.Parse(response.Header().Get("Location"))
	if err != nil || back.Query().Get("from") != calendarInvitationSource || back.Query().Get("view") != "day" {
		t.Fatalf("response did not preserve invitation return context: %v, %v", back, err)
	}
	request(http.MethodGet, calendarInvitationsPath+query, "calendar-body", nil, http.StatusOK, "You’re all caught up.", "Pending workshop")
	active, err := s.calendar.Events(t.Context(), date, date.Add(24*time.Hour))
	if err != nil || len(active) != 3 {
		t.Fatalf("automation and conflict projection = %+v, %v, want three active events", active, err)
	}
}
