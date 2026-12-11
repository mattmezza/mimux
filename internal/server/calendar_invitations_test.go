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

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/store"
)

func TestCalendarInvitationPagination(t *testing.T) {
	s := testServer(t)
	davtest.Calendar(t, s.store.DB, 1)
	folder, err := s.store.UpsertFolder("Personal", "Inbox", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var lastID int64
	for i := 1; i <= calendarInvitationPageSize+1; i++ {
		title := fmt.Sprintf("Invitation %03d", i)
		uid := uint32(i)
		if err := s.store.UpsertMessage(&store.Message{Account: "Personal", FolderID: folder, UID: uid, Date: now, Subject: title}); err != nil {
			t.Fatal(err)
		}
		msg, err := s.store.MessageByFolderUID(folder, uid)
		if err != nil || msg == nil {
			t.Fatalf("seed invitation %d: %v", i, err)
		}
		start := now.Add(time.Duration(i) * time.Hour)
		if _, err := s.store.DB.Exec(`INSERT INTO calendar_mail(message_id,state,account,uid,organizer,attendee,method,stamp,title,starts,ends)
			VALUES(?,'pending','Personal',?,'organizer@example.net','me@gmail.com','REQUEST',?,?,?,?)`,
			msg.ID, title, now.Unix(), title, start.Unix(), start.Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
		lastID = msg.ID
	}
	router := chi.NewRouter()
	s.mountCalendarRoutes(router)
	request := func(method, path, body string, hx bool, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if hx {
			req.Header.Set("HX-Request", "true")
			req.Header.Set("HX-Target", "calendar-body")
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s got status %d, want %d", method, path, w.Code, status)
		}
		return w
	}
	const query = "?date=2026-12-02&filter=1&source=1"
	const row = `class="calendar-invitation-item"`
	first := request(http.MethodGet, calendarInvitationsPath+query, "", true, http.StatusOK).Body.String()
	if strings.Count(first, row) != calendarInvitationPageSize || !strings.Contains(first, "Page 1 of 2") || !strings.Contains(first, `aria-label="51 invitations"`) || strings.Contains(first, `rel="prev"`) {
		t.Fatal("first page should show 50 rows, the full tab count and a next-page link only")
	}
	second := request(http.MethodGet, calendarInvitationsPath+query+"&page=2", "", true, http.StatusOK).Body.String()
	if strings.Count(second, row) != 1 || !strings.Contains(second, "Page 2 of 2") || !strings.Contains(second, "Invitation 051") || strings.Contains(second, `rel="next"`) {
		t.Fatal("second page should show the last row and a previous-page link only")
	}
	if !strings.Contains(second, invitationActivityPath(lastID)+`?date=2026-12-02&amp;filter=1&amp;from=calendar-invitations&amp;page=2&amp;source=1`) {
		t.Fatal("opening the invitation should carry the page and source filter")
	}
	invalid := request(http.MethodGet, calendarInvitationsPath+query+"&page=500", "", false, http.StatusFound)
	if want := calendarInvitationsPath + "?date=2026-12-02&filter=1&page=2&source=1"; invalid.Header().Get("Location") != want {
		t.Errorf("out-of-range page redirected to %q, want %q", invalid.Header().Get("Location"), want)
	}
	post := request(http.MethodPost, fmt.Sprintf("%s/mail/%d/ignore", calendarInvitationsPath, lastID)+query+"&page=2", "ignored=1", true, http.StatusOK)
	if post.Header().Get("HX-Replace-Url") != calendarInvitationsPath+query || strings.Contains(post.Body.String(), `aria-label="Invitation pages"`) || strings.Count(post.Body.String(), row) != calendarInvitationPageSize {
		t.Fatal("ignoring the only item on page two should fall back to page one and hide pagination")
	}
}

func TestCalendarInvitationPaginationPerTab(t *testing.T) {
	for _, tab := range []string{"pending", "responded", "ignored"} {
		t.Run(tab, func(t *testing.T) {
			now := time.Now()
			rows := make([]calendarInvitationRow, calendarInvitationPageSize+1)
			for i := range rows {
				start := now.Add(time.Duration(len(rows)-i) * time.Hour)
				rows[i].Event = calendar.Event{ID: int64(i + 1), Start: start, End: start.Add(time.Hour)}
			}
			list := calendarInvitationList{Pending: rows, Responded: rows, Ignored: rows}
			q := calendarQuery{Date: now, Invitations: true, InvitationTab: tab, InvitationPage: 2}
			list.selectPage(&q, now)
			if list.Page != 2 || len(list.Rows) != 1 || list.Rows[0].ID != 1 || !strings.Contains(list.Rows[0].URL, "page=2") {
				t.Fatal("second page should show the last row after sorting and keep its page in the detail link")
			}
			for _, item := range list.Tabs {
				wantCount := 0
				if item.Key == "pending" {
					wantCount = len(rows)
				}
				if strings.Contains(item.URL, "page=") || item.Count != wantCount {
					t.Errorf("tab %q links to %q with count %d, want a first-page link and count %d", item.Key, item.URL, item.Count, wantCount)
				}
			}
		})
	}
}

func TestCalendarInvitationListAndGridStatuses(t *testing.T) {
	s := testServer(t)
	if _, err := s.store.DB.Exec(`INSERT INTO calendar_sources(id,kind,collection,name,writable)
		VALUES(7,'local','/local/4f22d5fb-067b-4a4a-a74f-20bbd2886290/','Project Calendar',1)`); err != nil {
		t.Fatal(err)
	}
	davtest.Calendar(t, s.store.DB, 7)
	if err := s.calendar.SetDefault(t.Context(), "Personal", 7); err != nil {
		t.Fatal(err)
	}
	folder, err := s.store.UpsertFolder("Personal", "Inbox", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	seed := func(n uint32, uid, title, response string, sequence int) int64 {
		t.Helper()
		if err := s.store.UpsertMessage(&store.Message{Account: "Personal", FolderID: folder, UID: n, Date: date,
			Subject: title, FromAddress: "organizer@example.net", ToAddresses: "me@gmail.com"}); err != nil {
			t.Fatal(err)
		}
		msg, err := s.store.MessageByFolderUID(folder, n)
		if err != nil || msg == nil {
			t.Fatalf("seed message %d: %v", n, err)
		}
		start := date.Add(time.Duration(8+n) * time.Hour)
		end := start.Add(time.Hour)
		const stampLayout = "20060102T150405Z"
		ics := strings.Join([]string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Fixture//EN", "METHOD:REQUEST", "BEGIN:VEVENT",
			"UID:" + uid, fmt.Sprintf("SEQUENCE:%d", sequence), "DTSTAMP:" + date.Format(stampLayout), "DTSTART:" + start.Format(stampLayout), "DTEND:" + end.Format(stampLayout),
			"SUMMARY:" + title, "ORGANIZER:mailto:organizer@example.net", "ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:me@gmail.com", "END:VEVENT", "END:VCALENDAR", ""}, "\r\n")
		var body bytes.Buffer
		if err := gob.NewEncoder(&body).Encode(struct{ Calendar []byte }{[]byte(ics)}); err != nil {
			t.Fatal(err)
		}
		if err := s.store.SaveMessageBody(msg.ID, body.Bytes()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.store.DB.Exec(`INSERT INTO calendar_mail(message_id,state,account,uid,organizer,attendee,method,sequence,stamp,title,starts,ends)
			VALUES(?,'pending','Personal',?,'organizer@example.net','me@gmail.com','REQUEST',?,?,?,?,?)`,
			msg.ID, uid, sequence, date.Unix(), title, start.Unix(), end.Unix()); err != nil {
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
	pendingID := seed(1, "meeting-1", "Pending workshop", "", 0)
	acceptedID := seed(2, "meeting-2", "Accepted sync", "accepted", 0)
	seed(3, "meeting-3", "Tentative review", "tentative", 0)
	declinedID := seed(4, "meeting-4", "Declined call", "declined", 0)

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
		`data-calendar-invitation-tab="pending" aria-current="page"`, "Needs a response", "Pending workshop", "If accepted", "Project Calendar", "Ignore Pending workshop", `calendar-invitation-account`)
	if strings.Contains(list.Body.String(), "Accepted sync") {
		t.Fatal("a responded invitation appeared in Needs a response")
	}
	responded := request(http.MethodGet, calendarInvitationsPath+query+"&tab=responded", "calendar-body", nil, http.StatusOK,
		`data-calendar-invitation-tab="responded" aria-current="page"`, "Accepted sync", "Tentative review", "Declined call")
	if strings.Contains(responded.Body.String(), "Pending workshop") {
		t.Fatal("an unanswered invitation appeared in Responded")
	}
	request(http.MethodGet, calendarInvitationsPath+query+"&tab=responded&filter=1&source=1", "calendar-body", nil, http.StatusOK,
		"No invitations here for the selected calendars.", `name="tab" value="responded"`, `action="/calendar/invitations"`)
	const origin = query + "&from=" + calendarInvitationSource
	declinedPath := calendarEventPath(declinedID)
	request(http.MethodGet, declinedPath+origin, "calendar-overlay", nil, http.StatusOK,
		"Declined call", "Hide from calendar", "More invitation actions", "Open invitation email")
	declined, err := s.calendar.Event(t.Context(), declinedID)
	if err != nil {
		t.Fatal(err)
	}
	visibility := url.Values{"revision": {fmt.Sprint(declined.Revision)}, "hidden": {"1"}}
	hidden := request(http.MethodPost, declinedPath+"/visibility"+query, "calendar-overlay", visibility, http.StatusOK,
		"Hidden from your calendar. Your decline is still recorded.")
	if hidden.Header().Get("HX-Retarget") != "#calendar-body" || strings.Contains(hidden.Body.String(), "Declined call") {
		t.Fatal("hiding should refresh the schedule and remove the declined card")
	}
	request(http.MethodGet, calendarInvitationsPath+query+"&tab=responded", "calendar-body", nil, http.StatusOK, "Declined call")
	request(http.MethodGet, declinedPath+origin, "calendar-overlay", nil, http.StatusOK, "Show on calendar")
	visibility.Set("hidden", "0")
	request(http.MethodPost, declinedPath+"/visibility"+query, "calendar-overlay", visibility, http.StatusOK,
		"Declined invitation shown on your calendar.", "Declined call")
	request(http.MethodGet, invitationActivityPath(pendingID)+origin, "", nil, http.StatusOK,
		`aria-label="Back to invitations"`, `&amp;from=calendar-invitations`, "Pending workshop",
		`data-calendar-workspace`, `open data-calendar-invite-initial`, `id="calendar-body"`, `name="reply_calendar"`, "Project Calendar")
	request(http.MethodGet, calendarEventPath(acceptedID)+origin, "calendar-overlay", nil, http.StatusOK,
		"Back to invitations", "Accepted sync", "Accepted")
	decision := fmt.Sprintf("%s/mail/%d/ignore", calendarInvitationsPath, pendingID)
	ignored := request(http.MethodPost, decision+query, "calendar-body", url.Values{"ignored": {"1"}}, http.StatusOK,
		"You’re all caught up.", "Invitation ignored. No response sent.")
	if strings.Contains(ignored.Body.String(), "Pending workshop") {
		t.Fatal("ignored invitation still appeared among pending requests")
	}
	var replies int
	if err := s.store.DB.QueryRow(`SELECT count(*) FROM calendar_scheduling`).Scan(&replies); err != nil || replies != 3 {
		t.Fatalf("ignoring changed the reply queue: %d, %v", replies, err)
	}
	noGridCard := request(http.MethodGet, "/calendar"+query, "calendar-body", nil, http.StatusOK, "View invitations")
	if strings.Contains(noGridCard.Body.String(), "Pending workshop") {
		t.Fatal("ignored invitation left a needs-response card on the grid")
	}
	request(http.MethodGet, calendarInvitationsPath+query+"&tab=ignored&filter=1&source=7", "calendar-body", nil, http.StatusOK,
		`data-calendar-invitation-tab="ignored" aria-current="page"`, "Pending workshop", "Restore Pending workshop")
	request(http.MethodGet, invitationActivityPath(pendingID)+origin+"&tab=ignored&filter=1&source=7", "", nil, http.StatusOK,
		`aria-label="Back to invitations"`, `source=7&amp;tab=ignored`)
	request(http.MethodPost, decision+query+"&tab=ignored", "calendar-body", url.Values{"ignored": {"0"}}, http.StatusOK,
		"Invitation moved back to Needs a response.", "No ignored invitations.")
	request(http.MethodGet, calendarInvitationsPath+query, "calendar-body", nil, http.StatusOK, "Ignore Pending workshop")
	request(http.MethodPost, decision+query, "calendar-body", url.Values{"ignored": {"1"}}, http.StatusOK)
	if _, err := s.store.DB.Exec(`UPDATE calendar_mail SET state='done' WHERE message_id=?`, pendingID); err != nil {
		t.Fatal(err)
	}
	updatedID := seed(5, "meeting-1", "Updated workshop", "", 1)
	request(http.MethodGet, calendarInvitationsPath+query, "calendar-body", nil, http.StatusOK, "Ignore Updated workshop")
	request(http.MethodGet, calendarInvitationsPath+query+"&tab=ignored", "calendar-body", nil, http.StatusOK, "No ignored invitations.")
	request(http.MethodPost, decision+query, "calendar-body", url.Values{"ignored": {"1"}}, http.StatusConflict, "This invitation changed.")
	response := request(http.MethodPost, fmt.Sprintf("/messages/%d/rsvp", updatedID)+origin, "", url.Values{"response": {"accepted"}}, http.StatusSeeOther)
	back, err := url.Parse(response.Header().Get("Location"))
	if err != nil || back.IsAbs() || back.Host != "" || back.Path != invitationActivityPath(updatedID) ||
		back.Query().Get("from") != calendarInvitationSource || back.Query().Get("view") != "day" {
		t.Fatalf("response did not preserve invitation return context: %v, %v", back, err)
	}
	request(http.MethodGet, calendarInvitationsPath+query, "calendar-body", nil, http.StatusOK, "You’re all caught up.")
	request(http.MethodGet, calendarInvitationsPath+query+"&tab=responded", "calendar-body", nil, http.StatusOK, "Updated workshop")
	updatedSyncID := seed(6, "meeting-2", "New time for sync", "", 1)
	request(http.MethodPost, fmt.Sprintf("%s/mail/%d/ignore", calendarInvitationsPath, updatedSyncID)+query, "calendar-body", url.Values{"ignored": {"1"}}, http.StatusOK)
	kept := request(http.MethodGet, "/calendar"+query, "calendar-body", nil, http.StatusOK, "Accepted sync")
	if strings.Contains(kept.Body.String(), "New time for sync") {
		t.Fatal("ignored proposal replaced the saved event before calendar reconciliation")
	}
	// Mail updates can reconcile an existing legacy event directly.
	if _, err := s.store.DB.Exec(`UPDATE calendar_sources SET kind='local', endpoint='' WHERE id=7`); err != nil {
		t.Fatal(err)
	}

	message, err := s.store.MessageByID(updatedSyncID)
	if err != nil || message == nil {
		t.Fatalf("fetch update fixture: %v", err)
	}
	updated, err := s.calendar.InviteEvent(t.Context(), message)
	if err != nil {
		t.Fatal(err)
	}
	request(http.MethodGet, "/calendar"+query, "calendar-body", nil, http.StatusOK, "New time for sync", `data-calendar-rsvp="ignored"`)
	if _, err := s.store.DB.Exec(`UPDATE calendar_sources SET writable=0 WHERE id=7;
		UPDATE calendar_mail SET state='done' WHERE message_id=?`, updatedSyncID); err != nil {
		t.Fatal(err)
	}
	readOnlyDecision := fmt.Sprintf("%s/event/%d/ignore", calendarInvitationsPath, updated.ID)
	revision := fmt.Sprint(updated.Revision)
	request(http.MethodPost, readOnlyDecision+query+"&tab=ignored", "calendar-body", url.Values{"ignored": {"0"}, "revision": {revision}}, http.StatusOK,
		"Invitation moved back to Needs a response.", "No ignored invitations.")
	request(http.MethodPost, readOnlyDecision+query, "calendar-body", url.Values{"ignored": {"1"}, "revision": {revision}}, http.StatusOK,
		"Invitation ignored. No response sent.", "You’re all caught up.")
	active, err := s.calendar.Events(t.Context(), date, date.Add(24*time.Hour))
	if err != nil || len(active) != 3 {
		t.Fatalf("automation and conflict projection = %+v, %v, want three active events", active, err)
	}
}
