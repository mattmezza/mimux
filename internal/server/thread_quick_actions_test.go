// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/mattmezza/mimux/internal/config"
)

func TestThreadMessageQuickActionsRespectPlacement(t *testing.T) {
	s := serverWith(t, []config.Account{{Name: "Personal"}}, nil)
	rootID, draft, _, _ := seedDraftThread(t, s)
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
	items := strings.Split(rec.Body.String(), "data-thread-message-actions")
	if len(items) != 3 {
		t.Fatalf("got %d message toolbars, want 2", len(items)-1)
	}
	for i, id := range []int64{rootID, draft.ID} {
		footer := items[i+1]
		bar, menu, ok := strings.Cut(footer, `class="msg-actions-more thread-message-more"`)
		if !ok {
			t.Fatalf("message %d has no quick-action menu", id)
		}
		menu, _, _ = strings.Cut(menu, "</details>")
		msg := strconv.FormatInt(id, 10)
		archive := strings.Index(bar, `hx-post="/messages/`+msg+`/archive"`)
		reply := strings.Index(bar, `hx-get="/compose?reply=`+msg+`&mode=reply"`)
		if archive < 0 || reply < archive || strings.Contains(bar, `aria-label="Forward"`) {
			t.Errorf("message %d bar should show Archive then Reply: %s", id, bar)
		}
		forward := strings.Index(menu, `hx-get="/compose?reply=`+msg+`&mode=forward"`)
		star := strings.Index(menu, `hx-post="/messages/`+msg+`/star"`)
		unread := strings.Index(menu, "data-read-label")
		if forward < 0 || star < forward || unread < star {
			t.Errorf("message %d menu should show Forward, Star, and Mark unread: %s", id, menu)
		}
		if strings.Contains(bar+menu, "Toggle dark/light") || strings.Contains(bar+menu, "Re-fetch from server") {
			t.Errorf("message %d shows actions hidden in preferences", id)
		}
	}
}
