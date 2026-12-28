// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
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
	req := httptest.NewRequest(http.MethodGet, "/calendar?date=2026-11-29&view=month&filter=1&source=3&source=6", nil)
	res := httptest.NewRecorder()
	s.handleCalendarPage(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("calendar returned %d", res.Code)
	}
	view := calendarTestPayload[calendarWorkspaceResponse](t, res).Calendar
	want := []struct {
		label, detail, color string
		sources              []int64
	}{
		{"Work", "", "#22c55e", []int64{2, 3, 9}},
		{"Home", "", "#6366f1", []int64{4}},
		{"dav.example.test", "", "", []int64{6, 7}},
		{"dav.example.test", "partner@example.test", "", []int64{8}},
		{"Subscriptions", "", "", []int64{5}},
	}
	if len(view.SourceGroups) != len(want) {
		t.Fatalf("calendar got %d groups, want %d", len(view.SourceGroups), len(want))
	}
	for i, expected := range want {
		group := view.SourceGroups[i]
		var sources []int64
		for _, source := range group.Sources {
			sources = append(sources, source.ID)
			if source.Checked != (source.ID == 3 || source.ID == 6) {
				t.Errorf("source %d checked = %t", source.ID, source.Checked)
			}
			if source.ID == 3 && (source.Writable || source.SyncError == "" || source.LastSynced.IsZero()) || source.ID == 5 && source.Writable {
				t.Errorf("source status lost: %+v", source)
			}
		}
		if group.Label != expected.label || group.Detail != expected.detail || group.Origin.Color != expected.color || !slices.Equal(sources, expected.sources) {
			t.Errorf("group %d = %+v", i, group)
		}
	}
	for _, hidden := range []string{"empty-account", "never-display-this", "opaque-api-user"} {
		if strings.Contains(res.Body.String(), hidden) {
			t.Errorf("calendar unexpectedly exposed %q", hidden)
		}
	}
}
