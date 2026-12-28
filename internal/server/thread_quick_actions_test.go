// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"

	"github.com/mattmezza/mimux/internal/config"
)

func TestThreadMessageQuickActionsRespectPlacement(t *testing.T) {
	s := serverWith(t, []config.Account{{Name: "Personal"}}, nil)
	rootID, _, _, _ := seedDraftThread(t, s)
	prefs := s.store.GetPrefs()
	prefs.QuickActions = "archive=bar,reply=bar,forward=menu,star=menu,unread=menu"
	if err := s.store.SavePrefs(prefs); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	path := "/t/" + strconv.FormatInt(rootID, 10)
	draftThreadRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("thread detail returned %d", rec.Code)
	}
	view := mailResponse[struct {
		Ordered             []messageView
		MsgQABar, MsgQAMenu []string
	}](t, rec)
	if len(view.Ordered) != 2 {
		t.Fatalf("thread has %d messages, want 2", len(view.Ordered))
	}
	if !slices.Equal(view.MsgQABar, []string{"archive", "reply"}) ||
		!slices.Equal(view.MsgQAMenu, []string{"forward", "star", "unread"}) {
		t.Fatalf("thread message actions: bar=%v menu=%v", view.MsgQABar, view.MsgQAMenu)
	}
}
