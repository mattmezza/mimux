// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

type contactsSettingsTransport func(*http.Request) (*http.Response, error)

func (f contactsSettingsTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestConnectAddressBooksFromMailSettings(t *testing.T) {
	account := config.Account{
		Name: "work", Label: "Work Mail", Email: "work@example.test", Password: "test-mail-secret",
		IMAPHost: "imap.fastmail.com", SMTPHost: "smtp.fastmail.com",
	}
	s := serverWith(t, nil, func(st *store.Store) {
		if err := st.UpsertAccount(account); err != nil {
			t.Fatal(err)
		}
		if err := st.CreateUser("owner", "unused"); err != nil {
			t.Fatal(err)
		}
		user, err := st.UserByName("owner")
		if err != nil {
			t.Fatal(err)
		}
		for _, session := range []string{"owner-session", "separate-session"} {
			if err := st.CreateSession(session, user.ID, time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
		}
	})
	handler := s.Handler()
	requests := 0
	prev := http.DefaultTransport
	http.DefaultTransport = contactsSettingsTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		w := httptest.NewRecorder()
		user, password, ok := r.BasicAuth()
		if !ok || user != account.Email || password != account.Password || r.Method != "PROPFIND" || r.URL.String() != "https://carddav.fastmail.com/" {
			t.Error("unexpected CardDAV discovery request")
			w.WriteHeader(http.StatusForbidden)
			return w.Result(), nil
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, `<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:carddav">
		<d:response><d:href>/work/</d:href><d:propstat><d:prop>
		<d:resourcetype><d:collection/><c:addressbook/></d:resourcetype><d:displayname>Work contacts</d:displayname>
		</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
		return w.Result(), nil
	})
	t.Cleanup(func() { http.DefaultTransport = prev })
	request := func(method, target, session string, form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
		req.AddCookie(&http.Cookie{Name: auth.CSRFCookie, Value: "test-csrf"})
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-CSRF-Token", "test-csrf")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	page := request(http.MethodGet, peopleSettingsPath+"?connect=1", "owner-session", nil)
	view := decodeResponse[struct{ ContactSettings contactSettingsView }](t, page).ContactSettings
	if page.Code != http.StatusOK || !view.Connect || len(view.MailAccounts) != 1 ||
		view.MailAccounts[0].Name != account.Name || strings.Contains(page.Body.String(), account.Password) {
		t.Fatalf("discovery settings did not offer the compatible account safely: %+v", view.MailAccounts)
	}
	discovery := request(http.MethodPost, peopleSettingsPath+"/discover-mail", "owner-session", url.Values{"mail_account": {account.Name}})
	location := discovery.Header().Get("Location")
	if discovery.Code != http.StatusSeeOther || !strings.HasPrefix(location, peopleSettingsPath+"?setup=") {
		t.Fatalf("discovery redirect = %d, %q", discovery.Code, location)
	}
	preview := request(http.MethodGet, location, "owner-session", nil)
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), "Work contacts") || strings.Contains(preview.Body.String(), account.Password) {
		t.Fatalf("discovered address book did not appear safely in People settings, status = %d", preview.Code)
	}
	token := strings.TrimPrefix(location, peopleSettingsPath+"?setup=")
	connect := peopleSettingsPath + "/connect-mail"
	selection := url.Values{"setup": {token}, "book": {"/work/"}}
	before := requests
	otherSession := request(http.MethodPost, connect, "separate-session", selection)
	if got := otherSession.Header().Get("Location"); got != peopleSettingsPath+"?result=mail-setup-expired" || requests != before {
		t.Fatalf("setup ticket was not bound to its session, redirect = %q", got)
	}
	forged := request(http.MethodPost, connect, "owner-session", url.Values{"setup": {token}, "book": {"/unlisted/"}})
	redirect, err := url.Parse(forged.Header().Get("Location"))
	if err != nil || forged.Code != http.StatusSeeOther || redirect.Path != peopleSettingsPath ||
		redirect.Query().Get("setup") != token || redirect.Query().Get("result") != "mail-selection-invalid" || requests != before {
		t.Fatalf("unlisted address book was not rejected, redirect = %q", forged.Header().Get("Location"))
	}
	saved := request(http.MethodPost, connect, "owner-session", selection)
	if got := saved.Header().Get("Location"); got != peopleSettingsPath+"?result=connected" {
		t.Fatalf("saving the selected address books redirected to %q", got)
	}
	page = request(http.MethodGet, peopleSettingsPath, "owner-session", nil)
	view = decodeResponse[struct{ ContactSettings contactSettingsView }](t, page).ContactSettings
	if page.Code != http.StatusOK || len(view.Connections) != 1 || view.Connections[0].Name != "Work Mail" ||
		view.Connections[0].Google || len(view.Connections[0].Books) != 1 || view.Connections[0].Books[0].Name != "Work Mail · Work contacts" ||
		strings.Contains(page.Body.String(), account.Password) {
		t.Fatalf("linked Mail account did not appear safely in People settings, status = %d, connections = %+v", page.Code, view.Connections)
	}
}
