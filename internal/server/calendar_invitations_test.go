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
	request := func(method, path, body string, json bool, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if json {
			req.Header.Set("Accept", "application/json")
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
	read := func(path string) calendarWorkspaceResponse {
		t.Helper()
		return calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, path, "", true, http.StatusOK))
	}
	first := read(calendarInvitationsPath + query).Calendar.Invitations
	if len(first.Rows) != calendarInvitationPageSize || first.Page != 1 || first.Pages != 2 || first.Tabs[0].Count != 51 ||
		first.PreviousURL != "" || first.NextURL == "" {
		t.Fatal("first page should expose 50 rows, the full tab count and a next-page link only")
	}
	second := read(calendarInvitationsPath + query + "&page=2").Calendar.Invitations
	if len(second.Rows) != 1 || second.Page != 2 || second.Pages != 2 || second.Rows[0].Title != "Invitation 051" ||
		second.NextURL != "" || second.PreviousURL == "" {
		t.Fatal("second page should expose the last row and a previous-page link only")
	}
	if second.Rows[0].URL != invitationActivityPath(lastID)+"?date=2026-12-02&filter=1&from=calendar-invitations&page=2&source=1" {
		t.Fatal("opening the invitation should carry the page and source filter")
	}
	invalid := read(calendarInvitationsPath + query + "&page=500")
	if want := calendarInvitationsPath + "?date=2026-12-02&filter=1&page=2&source=1"; invalid.URL != want {
		t.Errorf("out-of-range page normalized to %q, want %q", invalid.URL, want)
	}
	action := calendarTestPayload[map[string]string](t, request(http.MethodPost, fmt.Sprintf("%s/mail/%d/ignore", calendarInvitationsPath, lastID)+query+"&page=2", "ignored=1", true, http.StatusOK))
	updated := read(action["URL"])
	if updated.URL != calendarInvitationsPath+query || updated.Calendar.Invitations.Pages != 1 || len(updated.Calendar.Invitations.Rows) != calendarInvitationPageSize {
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
			r.Header.Set("Accept", "application/json")
		}
		if target == "overlay" {
			r.Header.Set("X-Mimux-Calendar-Overlay", "1")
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
	read := func(path string) calendarPageView {
		t.Helper()
		return calendarTestPayload[calendarWorkspaceResponse](t, request(http.MethodGet, path, "workspace", nil, http.StatusOK)).Calendar
	}
	grid := read("/calendar" + query)
	if grid.Invitations != nil || grid.PendingInvitationCount != 1 || len(grid.Days) != 1 {
		t.Fatal("the schedule should expose the invitation count without the invitation list")
	}
	states := map[string]string{}
	for _, card := range grid.Days[0].Timed {
		states[card.Title] = card.StatusKey
	}
	for title, state := range map[string]string{"Pending workshop": "needs-action", "Accepted sync": "accepted", "Tentative review": "tentative", "Declined call": "declined"} {
		if states[title] != state {
			t.Errorf("%s status = %q, want %q", title, states[title], state)
		}
	}
	list := read(calendarInvitationsPath + query).Invitations
	if list.ActiveLabel != "Needs a response" || len(list.Rows) != 1 {
		t.Fatalf("pending invitations = %+v", list)
	}
	pending := list.Rows[0]
	if pending.Title != "Pending workshop" || pending.Calendar.Name != "Project Calendar" || !pending.Calendar.Writable ||
		pending.ToggleURL == "" || pending.Origin.Account != "Personal" || !pending.MailActivity {
		t.Fatalf("pending invitation = %+v", pending)
	}
	responded := read(calendarInvitationsPath + query + "&tab=responded").Invitations
	if len(responded.Rows) != 3 || responded.ActiveLabel != "Responded" {
		t.Fatalf("responded list = %+v", responded)
	}
	filtered := read(calendarInvitationsPath + query + "&tab=responded&filter=1&source=1")
	if !filtered.Query.Filtered || filtered.Query.InvitationTab != "responded" || len(filtered.Invitations.Rows) != 0 {
		t.Fatal("a calendar filter should also apply to responded invitations")
	}
	const origin = query + "&from=" + calendarInvitationSource
	declinedPath := calendarEventPath(declinedID)
	detail := read(declinedPath + origin).Event
	if detail.Title != "Declined call" || detail.EventDecline.URL == "" || detail.EventDecline.Hidden || detail.MailURL == "" {
		t.Fatalf("declined event detail = %+v", detail)
	}
	declined, err := s.calendar.Event(t.Context(), declinedID)
	if err != nil {
		t.Fatal(err)
	}
	visibility := url.Values{"revision": {fmt.Sprint(declined.Revision)}, "hidden": {"1"}}
	hidden := calendarTestPayload[map[string]string](t, request(http.MethodPost, declinedPath+"/visibility"+query, "overlay", visibility, http.StatusOK,
		"Hidden from your calendar. Your decline is still recorded."))
	if path, err := url.Parse(hidden["URL"]); err != nil || path.Path != "/calendar" || path.Query().Get("date") != "2026-12-02" ||
		strings.Contains(request(http.MethodGet, hidden["URL"], "workspace", nil, http.StatusOK).Body.String(), "Declined call") {
		t.Fatal("hiding should refresh the schedule and remove the declined card")
	}
	request(http.MethodGet, calendarInvitationsPath+query+"&tab=responded", "workspace", nil, http.StatusOK, "Declined call")
	if detail := read(declinedPath + origin).Event; !detail.EventDecline.Hidden {
		t.Fatal("declined event should expose a show action after hiding")
	}
	visibility.Set("hidden", "0")
	request(http.MethodPost, declinedPath+"/visibility"+query, "overlay", visibility, http.StatusOK, "Declined invitation shown on your calendar.")
	request(http.MethodGet, "/calendar"+query, "workspace", nil, http.StatusOK, "Declined call")
	invite := read(invitationActivityPath(pendingID) + origin).Invitation
	if invite == nil || invite.BackLabel != "Back to invitations" || invite.Title != "Pending workshop" ||
		!strings.Contains(invite.RSVPAction, "from=calendar-invitations") || len(invite.ReplyOptions.Calendars) == 0 ||
		invite.ReplyOptions.Calendars[0].Name != "Project Calendar" {
		t.Fatalf("opened mail invitation = %+v", invite)
	}
	request(http.MethodGet, calendarEventPath(acceptedID)+origin, "overlay", nil, http.StatusOK, "Accepted sync", "Accepted")
	decision := fmt.Sprintf("%s/mail/%d/ignore", calendarInvitationsPath, pendingID)
	request(http.MethodPost, decision+query, "workspace", url.Values{"ignored": {"1"}}, http.StatusOK, "Invitation ignored. No response sent.")
	if len(read(calendarInvitationsPath+query).Invitations.Rows) != 0 {
		t.Fatal("ignored invitation still appeared among pending requests")
	}
	var replies int
	if err := s.store.DB.QueryRow(`SELECT count(*) FROM calendar_scheduling`).Scan(&replies); err != nil || replies != 3 {
		t.Fatalf("ignoring changed the reply queue: %d, %v", replies, err)
	}
	if grid := read("/calendar" + query); grid.PendingInvitationCount != 0 {
		t.Fatal("ignored invitation left a needs-response badge on the grid")
	}
	noGridCard := request(http.MethodGet, "/calendar"+query, "workspace", nil, http.StatusOK)
	if strings.Contains(noGridCard.Body.String(), "Pending workshop") {
		t.Fatal("ignored invitation left a needs-response card on the grid")
	}
	ignored := read(calendarInvitationsPath + query + "&tab=ignored&filter=1&source=7").Invitations
	if len(ignored.Rows) != 1 || !ignored.Rows[0].Ignored || ignored.Rows[0].ToggleURL == "" {
		t.Fatalf("ignored rows lack restore action: %+v", ignored.Rows)
	}
	backLink := read(invitationActivityPath(pendingID) + origin + "&tab=ignored&filter=1&source=7").Invitation
	if backLink.BackLabel != "Back to invitations" || !strings.Contains(backLink.BackURL, "source=7&tab=ignored") {
		t.Fatalf("ignored invitation return URL = %q", backLink.BackURL)
	}
	request(http.MethodPost, decision+query+"&tab=ignored", "workspace", url.Values{"ignored": {"0"}}, http.StatusOK,
		"Invitation moved back to Needs a response.")
	if len(read(calendarInvitationsPath+query+"&tab=ignored").Invitations.Rows) != 0 || len(read(calendarInvitationsPath+query).Invitations.Rows) != 1 {
		t.Fatal("restored invitation should return to pending")
	}
	request(http.MethodPost, decision+query, "workspace", url.Values{"ignored": {"1"}}, http.StatusOK)
	if _, err := s.store.DB.Exec(`UPDATE calendar_mail SET state='done' WHERE message_id=?`, pendingID); err != nil {
		t.Fatal(err)
	}
	updatedID := seed(5, "meeting-1", "Updated workshop", "", 1)
	request(http.MethodGet, calendarInvitationsPath+query, "workspace", nil, http.StatusOK, "Updated workshop")
	if len(read(calendarInvitationsPath+query+"&tab=ignored").Invitations.Rows) != 0 {
		t.Fatal("an updated invitation should clear the ignored state")
	}
	request(http.MethodPost, decision+query, "workspace", url.Values{"ignored": {"1"}}, http.StatusConflict, "This invitation changed.")
	response := request(http.MethodPost, fmt.Sprintf("/messages/%d/rsvp", updatedID)+origin, "", url.Values{"response": {"accepted"}}, http.StatusSeeOther)
	back, err := url.Parse(response.Header().Get("Location"))
	if err != nil || back.IsAbs() || back.Host != "" || back.Path != invitationActivityPath(updatedID) ||
		back.Query().Get("from") != calendarInvitationSource || back.Query().Get("view") != "day" {
		t.Fatalf("response did not preserve invitation return context: %v, %v", back, err)
	}
	if len(read(calendarInvitationsPath+query).Invitations.Rows) != 0 {
		t.Fatal("the pending tab should be empty after responding")
	}
	request(http.MethodGet, calendarInvitationsPath+query+"&tab=responded", "workspace", nil, http.StatusOK, "Updated workshop")
	updatedSyncID := seed(6, "meeting-2", "New time for sync", "", 1)
	request(http.MethodPost, fmt.Sprintf("%s/mail/%d/ignore", calendarInvitationsPath, updatedSyncID)+query, "workspace", url.Values{"ignored": {"1"}}, http.StatusOK)
	kept := request(http.MethodGet, "/calendar"+query, "workspace", nil, http.StatusOK, "Accepted sync")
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
	request(http.MethodGet, "/calendar"+query, "workspace", nil, http.StatusOK, "New time for sync", `"StatusKey":"ignored"`)
	if _, err := s.store.DB.Exec(`UPDATE calendar_sources SET writable=0 WHERE id=7;
		UPDATE calendar_mail SET state='done' WHERE message_id=?`, updatedSyncID); err != nil {
		t.Fatal(err)
	}
	readOnlyDecision := fmt.Sprintf("%s/event/%d/ignore", calendarInvitationsPath, updated.ID)
	revision := fmt.Sprint(updated.Revision)
	request(http.MethodPost, readOnlyDecision+query+"&tab=ignored", "workspace", url.Values{"ignored": {"0"}, "revision": {revision}}, http.StatusOK,
		"Invitation moved back to Needs a response.")
	request(http.MethodPost, readOnlyDecision+query, "workspace", url.Values{"ignored": {"1"}, "revision": {revision}}, http.StatusOK,
		"Invitation ignored. No response sent.")
	active, err := s.calendar.Events(t.Context(), date, date.Add(24*time.Hour))
	if err != nil || len(active) != 3 {
		t.Fatalf("automation and conflict projection = %+v, %v, want three active events", active, err)
	}
}
