// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

func TestCalendarSidebarGroupsAllSourcesWhileFiltering(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		for _, account := range []config.Account{{Name: "work", Label: "Work"}, {Name: "home", Label: "Home"}, {Name: "empty-account"}} {
			account.Email, account.Provider, account.Auth, account.Password = account.Name+"@example.test", "purelymail", "password", "fixture-password"
			if err := st.UpsertAccount(account); err != nil {
				t.Fatal(err)
			}
		}
		prefs := st.GetPrefs()
		prefs.AccountColors["work"] = "#22c55e"
		if err := st.SavePrefs(prefs); err != nil {
			t.Fatal(err)
		}
	})
	_, err := s.store.DB.Exec(`INSERT INTO calendar_sources
		(id,name,kind,endpoint,collection,username,connection_account,writable,last_synced,sync_error)
		VALUES
		(2,'Work','caldav','https://work.example.test/','/default/','','work',1,0,''),
		(3,'Team','caldav','https://work.example.test/','/team/','','work',0,1769306400,'Provider unavailable'),
		(4,'Home','caldav','https://home.example.test/','/default/','','home',1,0,''),
		(5,'Public holidays','ics','https://public.example.test/feed.ics','','','',0,0,''),
		(6,'Shared','caldav','https://dav.example.test/?private=never-display-this','/shared/','opaque-api-user','',1,0,''),
		(7,'Project','caldav','https://dav.example.test/?private=never-display-this','/project/','opaque-api-user','',1,0,''),
		(8,'Partner','caldav','https://dav.example.test/','/partner/','partner@example.test','',1,0,''),
		(9,'Manually linked','caldav','https://purelymail.com/','/legacy/','work@example.test','',1,0,'')`)
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodGet, "/calendar?date=2026-11-29&view=month&filter=1&source=3&source=6", nil)
		if fragment {
			req.Header.Set("HX-Request", "true")
			req.Header.Set("HX-Target", "calendar-body")
		}
		res := httptest.NewRecorder()
		s.handleCalendarPage(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("Calendar (fragment = %t) returned %d", fragment, res.Code)
		}
		body := res.Body.String()
		groups := regexp.MustCompile(`(?s)<fieldset class="calendar-source-group">(.*?)</fieldset>`).FindAllStringSubmatch(body, -1)
		want := [][]string{
			{`>Local</legend>`, `id="calendar-source-1"`},
			{`title="Work"`, `background-color:#22c55e`, `id="calendar-source-2"`, `id="calendar-source-3" name="source" value="3" checked`, "Read-only", "Sync unavailable", "Last synced", `id="calendar-source-9"`},
			{`title="Home"`, `background-color:#6366f1`, `id="calendar-source-4"`},
			{`>dav.example.test</legend>`, `id="calendar-source-6" name="source" value="6" checked`, `id="calendar-source-7"`},
			{`>dav.example.test</legend>`, `>partner@example.test</p>`, `id="calendar-source-8"`},
			{`>Subscriptions</legend>`, `id="calendar-source-5"`, "Read-only"},
		}
		if len(groups) != len(want) {
			t.Fatalf("Calendar (fragment = %t) got %d groups, want %d", fragment, len(groups), len(want))
		}
		for i, snippets := range want {
			for _, snippet := range snippets {
				if !strings.Contains(groups[i][1], snippet) {
					t.Errorf("group %d missing %q (fragment = %t)", i, snippet, fragment)
				}
			}
		}
		for _, hidden := range []string{"empty-account", "never-display-this", "opaque-api-user"} {
			if strings.Contains(body, hidden) {
				t.Errorf("Calendar unexpectedly exposed %q", hidden)
			}
		}
	}
}
