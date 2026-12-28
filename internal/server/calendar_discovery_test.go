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
	s.mountCalendarSettings(router)
	view := readSettingsResource[struct{ CalendarSettings calendarSettingsView }](t, s, "calendar?connect=1").CalendarSettings
	if !view.Connect || len(view.MailAccounts) != 1 || view.MailAccounts[0] != (calendarMailAccount{"personal", "Personal mailbox", "me@example.net"}) {
		t.Fatalf("unexpected compatible accounts: %+v", view.MailAccounts)
	}
	form := url.Values{"mail_account": {"gmail"}, "url": {"https://example.org/"}}
	r := httptest.NewRequest(http.MethodPost, calendarSettingsPath+"/discover-mail", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), "Choose a compatible Mail account or connect a calendar manually.") {
		t.Fatalf("incompatible discovery request returned HTTP %d without the manual fallback", w.Code)
	}
}
