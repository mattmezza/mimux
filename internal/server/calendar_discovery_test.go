// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

func TestCalendarSettingsOffersCompatibleMailAccounts(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		for _, account := range []config.Account{
			{Name: "personal", Label: "Personal mailbox", Email: "me@example.net", Provider: "purelymail", Password: "synthetic-mail-password"},
			{Name: "gmail", Email: "gmail@example.net", Provider: "gmail", Auth: "oauth2"},
		} {
			if err := st.UpsertAccount(account); err != nil {
				t.Fatal(err)
			}
		}
	})
	router := chi.NewRouter()
	router.Get(calendarSettingsPath, func(w http.ResponseWriter, r *http.Request) {
		s.renderCalendarSettings(w, r, s.calendarSettings(r))
	})
	s.mountCalendarSettings(router)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, calendarSettingsPath+"?connect=1", nil))
	body := w.Body.String()
	for _, want := range []string{`action="/settings/calendar/discover-mail"`, "Personal mailbox · me@example.net", "Connect manually"} {
		if w.Code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("calendar settings returned %d, missing %q", w.Code, want)
		}
	}
	if strings.Contains(body, "synthetic-mail-password") || strings.Contains(body, `<option value="gmail"`) {
		t.Fatal("discovery settings rendered credentials or offered an incompatible account")
	}
	form := url.Values{"mail_account": {"gmail"}, "url": {"https://example.org/"}}
	r := httptest.NewRequest(http.MethodPost, calendarSettingsPath+"/discover-mail", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), "Choose a compatible Mail account or connect a calendar manually.") {
		t.Fatalf("incompatible discovery request returned HTTP %d without the manual fallback", w.Code)
	}
}
