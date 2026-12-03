// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

func TestGoogleCalendarSyncUsesAccountLabel(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		if err := st.UpsertAccount(config.Account{Name: "gmail", Label: "Gmail", Provider: "gmail", Email: "me@gmail.com"}); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := s.store.DB.Exec(`INSERT INTO calendar_sources (name,kind,endpoint,collection,username,google_account) VALUES
		('Personal','caldav',?,'/me/','me@gmail.com','first'),
		('Shared','caldav',?,'/shared/','me@gmail.com','first'),
		('Other','caldav',?,'/other/','other@example.com','second')`,
		store.GoogleCalDAVOrigin, store.GoogleCalDAVOrigin, store.GoogleCalDAVOrigin); err != nil {
		t.Fatal(err)
	}
	view := s.workspaceSyncStatus(t.Context(), "calendar")
	if len(view.Accounts) != 2 {
		t.Fatalf("Google Calendar accounts = %+v", view.Accounts)
	}
	for _, account := range view.Accounts {
		want := account.Login
		if account.Login == "me@gmail.com" {
			want = "Gmail"
			if len(account.Collections) != 2 {
				t.Errorf("Gmail calendar collections = %+v", account.Collections)
			}
		}
		if account.Name != want || account.Server != "Google Calendar" {
			t.Errorf("Google sync label = %q (%q), want %q (Google Calendar)", account.Name, account.Server, want)
		}
	}
}

func TestWorkspaceSyncStatusAndManualRefresh(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/calendar.ics" {
			http.Error(w, "Unavailable", http.StatusServiceUnavailable)
			return
		}
		close(started)
		<-release
		w.Header().Set("Content-Type", "text/calendar")
		_, _ = fmt.Fprint(w, "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Test//EN\r\nEND:VCALENDAR\r\n")
	}))
	defer remote.Close()
	defer finish()
	s := serverWith(t, nil, func(st *store.Store) {
		if err := st.UpsertAccount(config.Account{
			Name: "office", Label: "Office Mail", Email: "office@example.test", Provider: "purelymail",
		}); err != nil {
			t.Fatal(err)
		}
	})
	if err := s.store.CreateUser("sync", "unused"); err != nil {
		t.Fatal(err)
	}
	user, err := s.store.UserByName("sync")
	if err != nil {
		t.Fatal(err)
	}
	const session = "workspace-sync-test"
	if err := s.store.CreateSession(session, user.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	seed := func(query string, args ...any) {
		t.Helper()
		if _, err := s.store.DB.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	seed(`INSERT INTO calendar_sources (id,name,kind,endpoint,collection,username,last_synced) VALUES
		(10,'Fixture feed','ics',?,'','',0),(11,'Work','caldav',?,'/work/','fixture',unixepoch()),
		(12,'Shared','caldav',?,'/shared/','fixture',unixepoch())`, remote.URL+"/calendar.ics?key=secret-feed-token", remote.URL, remote.URL)
	seed(`INSERT INTO contact_connections (id,name,url,password) VALUES (13,'Office contacts',?,'secret-contacts-password')`, remote.URL)
	seed(`INSERT INTO contact_books (name,kind,connection_id,remote_path,last_synced) VALUES ('Coworkers','carddav',13,'/coworkers/',?)`, time.Now().UTC().Format(time.RFC3339))
	seed(`INSERT INTO contact_connections (id,name,url,username,connection_account) VALUES (14,'Office previous label',?,'office@example.test','office')`, remote.URL)
	seed(`INSERT INTO contact_books (name,kind,connection_id,remote_path) VALUES ('Team','carddav',14,'/team/')`)
	handler := s.Handler()
	request := func(method, path string, csrf bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
		if csrf {
			req.AddCookie(&http.Cookie{Name: auth.CSRFCookie, Value: "sync-test-token"})
			req.Header.Set("X-CSRF-Token", "sync-test-token")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	assertBody := func(rec *httptest.ResponseRecorder, snippets ...string) string {
		t.Helper()
		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s", rec.Code, body)
		}
		for _, snippet := range snippets {
			if !strings.Contains(body, snippet) {
				t.Errorf("response missing %q", snippet)
			}
		}
		if strings.Contains(body, "secret-feed-token") || strings.Contains(body, "secret-contacts-password") {
			t.Error("response exposed a sync credential")
		}
		return body
	}
	assertBody(request(http.MethodGet, "/calendar", false), `id="workspace-sync-status"`, `id="workspace-sync-mobile"`, "Fixture feed")
	assertBody(request(http.MethodGet, "/people", false), `id="workspace-sync-status"`, `id="workspace-sync-mobile"`, "People sync", "Office contacts")
	assertBody(request(http.MethodGet, "/people/sync/account/14", false), "Office Mail", "Team", "Awaiting first sync")
	assertBody(request(http.MethodGet, "/calendar/sync/status", false), `hx-swap-oob="outerHTML"`, `data-workspace-sync-state="waiting"`, "First sync pending", `data-workspace-sync-state="ok"`)
	assertBody(request(http.MethodGet, "/calendar/sync/account/11", false), "Work", "Shared", "Last synced", "Sync now")
	if got := request(http.MethodGet, "/calendar/sync/account/12", false).Code; got != http.StatusNotFound {
		t.Fatalf("additional collection status = %d, want grouped under the first collection", got)
	}
	const feed = "/calendar/sync/account/10"
	if got := request(http.MethodPost, feed, false).Code; got != http.StatusForbidden {
		t.Fatalf("missing-CSRF status = %d, want 403", got)
	}
	completed := make(chan *httptest.ResponseRecorder, 1)
	go func() { completed <- request(http.MethodPost, feed, true) }()
	select {
	case <-started:
	case rec := <-completed:
		t.Fatalf("sync completed before contacting the feed with status %d", rec.Code)
	case <-time.After(5 * time.Second):
		t.Fatal("sync never contacted the feed")
	}
	assertBody(request(http.MethodGet, feed, false), `data-workspace-sync-state="syncing"`, "Syncing…")
	finish()
	select {
	case rec := <-completed:
		assertBody(rec, `data-workspace-sync-state="ok"`, "Sync complete.", "Last synced")
	case <-time.After(5 * time.Second):
		t.Fatal("sync did not settle")
	}
	assertBody(request(http.MethodPost, "/people/sync/account/13", true), `data-workspace-sync-state="error"`, "Some data couldn’t be refreshed", "Coworkers", "Last synced")
	assertBody(request(http.MethodGet, "/people/sync/status", false), `data-workspace-sync-state="error"`, "Sync issue", "Office contacts")
}

func TestCalendarLocationLinks(t *testing.T) {
	s := serverWith(t, nil, nil)
	card := calendarCard{DetailURL: "/calendar/events/1", GridEditURL: "/calendar/events/1/move"}
	card.Title = "Planning session"
	card.Location = "https://meet.example.test/room"
	var out strings.Builder
	if err := s.tmpl["calendar"].ExecuteTemplate(&out, "calendar_card", map[string]any{"Card": card, "Kind": "time"}); err != nil {
		t.Fatal(err)
	}
	body := out.String()
	if !strings.Contains(body, `href="/calendar/events/1"`) ||
		!strings.Contains(body, `data-calendar-location-link href="https://meet.example.test/room" target="_blank" rel="noopener noreferrer"`) {
		t.Fatal("event and location links must be independent")
	}
	for _, location := range []string{"Meeting room 2", "javascript:alert(1)", "//relative.example.test", "https://user:secret@example.test"} {
		if got := calendarLocationURL(location); got != "" {
			t.Errorf("calendarLocationURL(%q) = %q", location, got)
		}
	}
}
