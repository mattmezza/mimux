// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/contacts"
	"github.com/mattmezza/mimux/internal/store"
)

const (
	googleContactsSubject = "contacts-fixture-subject"
	googleContactsEmail   = "people@example.com"
	googleContactsHome    = "/carddav/v1/principals/people@example.com/lists"
	googleContactsBook    = googleContactsHome + "/default"
	googleContactsSaved   = googleContactsBook + "/fixture"
	googleContactsCreated = googleContactsBook + "/assigned"
)

type googleContactsFixture struct {
	subject, challenge, access     string
	refreshes, creates             int
	revoked, foreign, invalidToken bool
	principalDiscovery             bool
	change                         string
	createdRaw                     string
}

func (g *googleContactsFixture) transport(t *testing.T, req *http.Request) (*http.Response, error) {
	t.Helper()
	reply := func(status int, contentType, body string) *http.Response {
		return &http.Response{
			StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Request: req,
			Header: http.Header{"Content-Type": {contentType}},
		}
	}
	if req.URL.Scheme != "https" {
		t.Fatal("Google request was sent without HTTPS")
	}
	switch req.URL.Host {
	case "oauth2.googleapis.com":
		if err := req.ParseForm(); err != nil || req.URL.Path != "/token" {
			t.Fatalf("invalid Google token request: %v", err)
		}
		if req.Form.Get("grant_type") == "refresh_token" {
			if req.Form.Get("refresh_token") != "contacts-refresh" {
				t.Fatal("unexpected Google refresh token")
			}
			g.refreshes++
			if g.revoked {
				return reply(http.StatusBadRequest, "application/json", `{"error":"invalid_grant"}`), nil
			}
			g.access = "refreshed-access"
		} else {
			verifier := sha256.Sum256([]byte(req.Form.Get("code_verifier")))
			if req.Form.Get("grant_type") != "authorization_code" || req.Form.Get("code") != "fixture-code" ||
				req.Form.Get("redirect_uri") != "http://localhost"+googleContactsOAuthCallback ||
				base64.RawURLEncoding.EncodeToString(verifier[:]) != g.challenge {
				t.Fatal("Google Contacts did not bind the code to the browser attempt")
			}
			g.access = "contacts-access"
		}
		return reply(http.StatusOK, "application/json", fmt.Sprintf(`{"access_token":%q,"refresh_token":"contacts-refresh","token_type":"Bearer","expires_in":3600}`, g.access)), nil
	case "openidconnect.googleapis.com":
		if req.URL.Path != "/v1/userinfo" || req.Header.Get("Authorization") != "Bearer "+g.access {
			t.Fatal("Google UserInfo request is missing its access token")
		}
		return reply(http.StatusOK, "application/json", fmt.Sprintf(`{"sub":%q,"email":%q,"email_verified":true}`, g.subject, googleContactsEmail)), nil
	case "www.googleapis.com":
		if req.Header.Get("Authorization") != "Bearer "+g.access {
			t.Fatal("Google CardDAV request is missing its active access token")
		}
	default:
		t.Fatalf("Google Contacts request escaped to %s", req.URL.Host)
	}

	const start = `<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">`
	const end = `</D:multistatus>`
	prop := func(href, values string) string {
		return `<D:response><D:href>` + href + `</D:href><D:propstat><D:prop>` + values + `</D:prop>
			<D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
	}
	card := func(uid, name string) string {
		return "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:" + uid + "\r\nFN:" + name + "\r\nEND:VCARD\r\n"
	}
	requestPath := req.URL.EscapedPath()
	depth := req.Header.Get("Depth")
	switch {
	case req.Method == "PROPFIND" && requestPath == "/.well-known/carddav" && depth == "0":
		resp := reply(http.StatusMovedPermanently, "text/plain", "")
		resp.Header.Set("Location", googleContactsBook)
		if g.principalDiscovery {
			resp.Header.Set("Location", "/discovery")
		}
		if g.foreign {
			resp.Header.Set("Location", "https://other.example/book")
		}
		return resp, nil
	case req.Method == "PROPFIND" && requestPath == "/discovery" && depth == "0":
		return reply(http.StatusMultiStatus, "application/xml", start+prop("/discovery",
			`<D:current-user-principal><D:href>/account</D:href></D:current-user-principal>`)+end), nil
	case req.Method == "PROPFIND" && requestPath == "/account" && depth == "0":
		return reply(http.StatusMultiStatus, "application/xml", start+prop("/account",
			`<C:addressbook-home-set><D:href>`+googleContactsHome+`</D:href></C:addressbook-home-set>`)+end), nil
	case req.Method == "PROPFIND" && requestPath == googleContactsHome && depth == "1":
		return reply(http.StatusMultiStatus, "application/xml", start+prop(googleContactsBook,
			`<D:displayname>Contacts fixture</D:displayname><D:resourcetype><D:collection/><C:addressbook/></D:resourcetype>`)+end), nil
	case req.Method == "PROPFIND" && requestPath == googleContactsBook && depth == "0":
		// Google can redirect straight to the account's collection and omit
		// resourcetype and DAV ACL properties.
		return reply(http.StatusMultiStatus, "application/xml", start+prop(googleContactsBook,
			`<D:displayname>Contacts fixture</D:displayname><D:sync-token>initial</D:sync-token>`)+end), nil
	case req.Method == "PROPFIND" && requestPath == googleContactsBook && depth == "1":
		listing := prop(googleContactsBook, `<D:resourcetype><D:collection/><C:addressbook/></D:resourcetype>`)
		if g.change != "deleted" {
			listing += prop(googleContactsSaved, `<D:getetag>"provider-contact"</D:getetag>`)
		}
		return reply(http.StatusMultiStatus, "application/xml", start+listing+end), nil
	case req.Method == "REPORT" && requestPath == googleContactsBook && depth == "1":
		raw, err := io.ReadAll(req.Body)
		if err != nil || !strings.Contains(string(raw), "<D:sync-collection") {
			t.Fatal("unexpected Google Contacts sync report")
		}
		if g.invalidToken {
			return reply(http.StatusForbidden, "application/xml", `<D:error xmlns:D="DAV:"><D:valid-sync-token/></D:error>`), nil
		}
		body := start + `<D:sync-token>next</D:sync-token>`
		switch g.change {
		case "edited":
			body += prop(googleContactsSaved, `<D:getetag>"edited-contact"</D:getetag>`)
		case "deleted":
			body += `<D:response><D:href>` + googleContactsSaved + `</D:href><D:status>HTTP/1.1 404 Not Found</D:status></D:response>`
		case "incomplete":
			body += `<D:response><D:href>` + googleContactsBook + `</D:href><D:status>HTTP/1.1 507 Insufficient Storage</D:status></D:response>`
		}
		return reply(http.StatusMultiStatus, "application/xml", body+end), nil
	case req.Method == http.MethodGet && requestPath == googleContactsSaved:
		name, tag := "Synced contact", `"provider-contact"`
		if g.change == "edited" {
			name, tag = "Edited on Google", `"edited-contact"`
		}
		resp := reply(http.StatusOK, "text/vcard", card("remote-uid", name))
		resp.Header.Set("ETag", tag)
		return resp, nil
	case req.Method == http.MethodPost && requestPath == googleContactsBook:
		raw, err := io.ReadAll(req.Body)
		if err != nil || !strings.Contains(string(raw), "VERSION:3.0") || !strings.Contains(string(raw), "FN:Imported contact") || req.Header.Get("If-None-Match") != "" {
			t.Fatal("new contact did not reach Google's POST endpoint as a vCard 3.0")
		}
		g.creates++
		g.createdRaw = card("assigned-uid", "Imported contact")
		resp := reply(http.StatusCreated, "text/plain", "")
		resp.Header.Set("Location", "assigned")
		return resp, nil
	case req.Method == http.MethodGet && requestPath == googleContactsCreated:
		resp := reply(http.StatusOK, "text/vcard", g.createdRaw)
		resp.Header.Set("ETag", `"assigned-etag"`)
		return resp, nil
	case req.Method == http.MethodPut && requestPath == googleContactsCreated:
		raw, err := io.ReadAll(req.Body)
		if err != nil || !strings.Contains(string(raw), "FN:Updated contact") || req.Header.Get("If-Match") != `"assigned-etag"` {
			t.Fatal("Google Contact edit did not use the provider UID and ETag")
		}
		resp := reply(http.StatusNoContent, "text/plain", "")
		resp.Header.Set("ETag", `"updated-etag"`)
		return resp, nil
	case req.Method == http.MethodDelete && requestPath == googleContactsCreated:
		if req.Header.Get("If-Match") != `"updated-etag"` {
			t.Fatal("Google Contact deletion omitted the provider ETag")
		}
		return reply(http.StatusNoContent, "text/plain", ""), nil
	default:
		t.Fatalf("unexpected Google CardDAV request %s %s at depth %q", req.Method, req.URL, depth)
		return nil, errors.New("unexpected CardDAV request")
	}
}

func TestGoogleContactsOAuthLifecycle(t *testing.T) {
	newServer := func() *Server {
		return serverWith(t, nil, func(st *store.Store) {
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
	}
	s := newServer()
	if err := s.store.UpsertAccount(config.Account{Name: "gmail", Provider: "gmail", Email: googleContactsEmail, Auth: "password", Password: "gmail-password"}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	g := googleContactsFixture{subject: googleContactsSubject}
	transport := http.DefaultTransport
	http.DefaultTransport = contactsSettingsTransport(func(r *http.Request) (*http.Response, error) { return g.transport(t, r) })
	t.Cleanup(func() { http.DefaultTransport = transport })

	handler := s.Handler()
	request := func(method, target, session string, form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
		req.AddCookie(&http.Cookie{Name: auth.CSRFCookie, Value: "fixture-csrf"})
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-CSRF-Token", "fixture-csrf")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	start := func(form url.Values) string {
		t.Helper()
		w := request(http.MethodPost, peopleSettingsPath+"/google/start", "owner-session", form)
		target, err := url.Parse(w.Header().Get("Location"))
		if err != nil || w.Code != http.StatusSeeOther || target.Host != "accounts.google.com" {
			t.Fatalf("Google OAuth start: HTTP %d, %q, %v", w.Code, w.Header().Get("Location"), err)
		}
		query := target.Query()
		g.challenge = query.Get("code_challenge")
		if query.Get("access_type") != "offline" || query.Get("code_challenge_method") != "S256" || g.challenge == "" ||
			query.Get("scope") != "openid email https://www.googleapis.com/auth/carddav" || query.Get("client_secret") != "" {
			t.Fatal("incorrect Google Contacts OAuth parameters")
		}
		return googleContactsOAuthCallback + "?code=fixture-code&state=" + url.QueryEscape(query.Get("state"))
	}
	page := request(http.MethodGet, peopleSettingsPath+"?connect=1&google=1", "owner-session", nil)
	readPeopleSettings := func(w *httptest.ResponseRecorder) contactSettingsView {
		return decodeResponse[struct{ ContactSettings contactSettingsView }](t, w).ContactSettings
	}
	googleSettings := readPeopleSettings(page)
	if page.Code != http.StatusOK || !googleSettings.Connect || !googleSettings.GoogleConnect ||
		googleSettings.GoogleRedirectURL != "http://localhost"+googleContactsOAuthCallback {
		t.Fatalf("wrong Google setup state: %+v", googleSettings)
	}
	form := url.Values{"client_id": {"contacts-client"}, "client_secret": {"contacts-secret"}}
	callback := start(form)
	if w := request(http.MethodGet, callback, "separate-session", nil); !strings.Contains(w.Header().Get("Location"), "google-expired") {
		t.Fatal("OAuth state was accepted in a different browser session")
	}
	w := request(http.MethodGet, callback, "owner-session", nil)
	picker, err := url.Parse(w.Header().Get("Location"))
	if err != nil || w.Code != http.StatusSeeOther || picker.Query().Get("setup") == "" {
		t.Fatalf("expected address book picker after consent, got HTTP %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := request(http.MethodGet, callback, "owner-session", nil); !strings.Contains(w.Header().Get("Location"), "google-expired") {
		t.Fatal("OAuth state could be replayed")
	}
	page = request(http.MethodGet, picker.String(), "owner-session", nil)
	if !strings.Contains(page.Body.String(), "Contacts fixture") || strings.Contains(page.Body.String(), "contacts-secret") ||
		strings.Contains(page.Body.String(), "contacts-access") {
		t.Fatal("book picker omitted the authorized books or exposed credentials")
	}
	if _, err := s.store.GoogleContactAccount(ctx, googleContactsSubject); err == nil {
		t.Fatal("authorization was saved without a confirmed address book selection")
	}
	selection := url.Values{"setup": {picker.Query().Get("setup")}, "book": {googleContactsBook}}
	if w := request(http.MethodPost, peopleSettingsPath+"/connect-mail", "owner-session", selection); !strings.Contains(w.Header().Get("Location"), "result=connected") {
		t.Fatalf("could not connect selected address book: %s", w.Header().Get("Location"))
	}
	books, err := s.contacts.Books(ctx)
	if err != nil || len(books) != 1 || !books[0].CanAddContacts() {
		t.Fatalf("Google Contacts book was not writable after connection: %+v, %v", books, err)
	}
	connections, err := s.contacts.Connections(ctx)
	if err != nil || len(connections) != 1 {
		t.Fatalf("unexpected Google Contacts connections: %+v, %v", connections, err)
	}
	bookID, id := books[0].ID, connections[0].ID
	management := request(http.MethodGet, peopleSettingsPath+"?connection="+strconv.FormatInt(id, 10), "owner-session", nil)
	managed := readPeopleSettings(management)
	if managed.ManageConnection != id || len(managed.Connections) != 1 || !managed.Connections[0].Google ||
		managed.Connections[0].Login != googleContactsEmail {
		t.Fatal("People settings did not show the Google identity or reconnect action")
	}
	g.foreign = true
	if err := s.contacts.Sync(ctx, id); err == nil {
		t.Fatal("Google CardDAV redirect to another origin was accepted")
	}
	g.foreign = false
	if err := s.contacts.Sync(ctx, id); err != nil {
		t.Fatal(err)
	}
	got, err := s.contacts.List(ctx, bookID, "", 10)
	if err != nil || len(got) != 1 || got[0].Name != "Synced contact" {
		t.Fatalf("initial Google Contacts sync failed: %+v, %v", got, err)
	}
	firstID := got[0].ID
	if _, err := s.store.DB.Exec("UPDATE google_contact_accounts SET expiry=1 WHERE subject=?", googleContactsSubject); err != nil {
		t.Fatal(err)
	}
	g.change = "edited"
	if err := s.contacts.Sync(ctx, id); err != nil || g.refreshes != 1 {
		t.Fatalf("Google Contacts sync did not refresh the token: %v", err)
	}
	if saved, err := s.contacts.Get(ctx, firstID); err != nil || saved.Name != "Edited on Google" {
		t.Fatalf("incremental changes did not update the existing contact: %+v, %v", saved, err)
	}
	g.change = "incomplete"
	if err := s.contacts.Sync(ctx, id); err == nil {
		t.Fatal("accepted an incomplete Google Contacts change listing")
	}
	if _, err := s.contacts.Get(ctx, firstID); err != nil {
		t.Fatalf("incomplete change listing lost a contact: %v", err)
	}
	g.change = "deleted"
	if err := s.contacts.Sync(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.contacts.Get(ctx, firstID); !errors.Is(err, contacts.ErrNotFound) {
		t.Fatalf("Google deletion did not remove its cached contact: %v", err)
	}
	g.invalidToken = true
	if err := s.contacts.Sync(ctx, id); err != nil {
		t.Fatalf("could not recover an invalid sync token: %v", err)
	}
	g.invalidToken = false

	const importVCard = "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:original-uid\r\nFN:Imported contact\r\nEND:VCARD\r\n"
	if added, skipped, err := s.contacts.Import(ctx, bookID, strings.NewReader(importVCard)); err != nil || added != 1 || skipped != 0 {
		t.Fatalf("could not import into Google Contacts: added %d skipped %d, %v", added, skipped, err)
	}
	if added, skipped, err := s.contacts.Import(ctx, bookID, strings.NewReader(importVCard)); err != nil || added != 0 || skipped != 1 || g.creates != 1 {
		t.Fatalf("repeat import duplicated a contact whose UID Google reassigned: added %d skipped %d, %v", added, skipped, err)
	}
	got, err = s.contacts.List(ctx, bookID, "", 10)
	if err != nil || len(got) != 1 || got[0].UID != "assigned-uid" {
		t.Fatalf("new Google contact is missing its provider UID: %+v, %v", got, err)
	}
	created := got[0]
	created.Name = "Updated contact"
	updated, err := s.contacts.Save(ctx, created)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.contacts.Delete(ctx, updated.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.contacts.SetAutomation(ctx, bookID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.DB.Exec("UPDATE google_contact_accounts SET expiry=1 WHERE subject=?", googleContactsSubject); err != nil {
		t.Fatal(err)
	}
	g.revoked = true
	if err := s.contacts.Sync(ctx, id); !errors.Is(err, contacts.ErrGoogleReauthorize) {
		t.Fatalf("revoked access did not require reconnecting: %v", err)
	}
	reconnectURL := peopleSettingsPath + "?connection=" + strconv.FormatInt(id, 10) + "&google=1"
	for _, path := range []string{peopleSettingsPath, reconnectURL} {
		page = request(http.MethodGet, path, "owner-session", nil)
		view := readPeopleSettings(page)
		if page.Code != http.StatusOK || len(view.Connections) != 1 || view.Connections[0].ID != id ||
			!view.Connections[0].Google || strings.Contains(page.Body.String(), "contacts-secret") {
			t.Fatalf("%s did not provide the saved connection safely", path)
		}
		if path == reconnectURL && (!view.Connections[0].GoogleSetup || !view.Connections[0].SavedClient) {
			t.Fatal("reconnect setup did not recognize the saved OAuth credentials")
		}
	}
	g.revoked = false
	reconnect := url.Values{"connection_id": {strconv.FormatInt(id, 10)}}
	g.subject = "another-google-subject"
	if w := request(http.MethodGet, start(reconnect), "owner-session", nil); !strings.Contains(w.Header().Get("Location"), "google-account") {
		t.Fatal("reconnection accepted the wrong Google account")
	}
	g.subject = googleContactsSubject
	if w := request(http.MethodGet, start(reconnect), "owner-session", nil); !strings.Contains(w.Header().Get("Location"), "google-reconnected") {
		t.Fatalf("could not reconnect Google Contacts: %s", w.Header().Get("Location"))
	}
	mailAccount, err := s.store.GetAccount("gmail")
	if err != nil || mailAccount.Password != "gmail-password" || mailAccount.Auth != "password" {
		t.Fatal("Google Contacts connection changed the separate Gmail credentials")
	}
	backup, err := s.store.Export()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(backup)
	if err != nil || strings.Contains(string(raw), "contacts-secret") || strings.Contains(string(raw), "contacts-refresh") ||
		strings.Contains(string(raw), "contacts-access") || !strings.Contains(string(raw), googleContactsSubject) {
		t.Fatal("portable backup omitted the Google contact link or included OAuth secrets")
	}
	restored := newServer()
	if _, err := restored.store.Import(backup); err != nil {
		t.Fatal(err)
	}
	restoredBooks, err := restored.contacts.Books(ctx)
	if err != nil || len(restoredBooks) != 1 || restoredBooks[0].Writable || !restoredBooks[0].Automation {
		t.Fatalf("portable restore did not retain address book settings: %+v, %v", restoredBooks, err)
	}
	connections, err = restored.contacts.Connections(ctx)
	if err != nil || len(connections) != 1 {
		t.Fatalf("could not find the restored Google Contacts connection: %+v, %v", connections, err)
	}
	restoredID := connections[0].ID
	if err := restored.contacts.Sync(ctx, restoredID); !errors.Is(err, contacts.ErrGoogleReauthorize) {
		t.Fatalf("restored connection did not require fresh OAuth: %v", err)
	}
	handler = restored.Handler()
	restoredReconnect := url.Values{"connection_id": {strconv.FormatInt(restoredID, 10)}}
	w = request(http.MethodPost, peopleSettingsPath+"/google/start", "owner-session", restoredReconnect)
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "result=google-credentials") {
		t.Fatal("a restored connection without credentials did not open OAuth setup")
	}
	page = request(http.MethodGet, w.Header().Get("Location"), "owner-session", nil)
	restoreSettings := readPeopleSettings(page)
	if page.Code != http.StatusOK || len(restoreSettings.Connections) != 1 || restoreSettings.ManageConnection != restoredID ||
		!restoreSettings.Connections[0].GoogleSetup || restoreSettings.Connections[0].SavedClient {
		t.Fatal("OAuth setup did not request credentials for the restored connection")
	}
	g.principalDiscovery = true
	form.Set("connection_id", strconv.FormatInt(restoredID, 10))
	if w := request(http.MethodGet, start(form), "owner-session", nil); !strings.Contains(w.Header().Get("Location"), "google-reconnected") {
		t.Fatalf("could not reauthorize restored Google Contacts: %s", w.Header().Get("Location"))
	}
	if err := restored.contacts.Sync(ctx, restoredID); err != nil {
		t.Fatal(err)
	}
	if err := s.contacts.Disconnect(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.GoogleContactAccount(ctx, googleContactsSubject); err == nil {
		t.Fatal("disconnecting Google Contacts left OAuth credentials on disk")
	}
}
