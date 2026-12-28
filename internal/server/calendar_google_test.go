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

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

type googleCalendarTransport func(*http.Request) (*http.Response, error)

func (f googleCalendarTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

const (
	googleTestSubject = "test-google-subject"
	googleTestEmail   = "calendar@example.com"
	googleTestHome    = "/caldav/v2/calendar@example.com/"
	googleTestPath    = googleTestHome + "events/"
	googleTestEvent   = "fixture.ics"
)

type googleCalendarFixture struct {
	challenge, subject, refresh, access string
	refreshCount, eventUpdates          int
	rejectRefresh, redirectDAV          bool
}

func (g *googleCalendarFixture) transport(t *testing.T, r *http.Request) (*http.Response, error) {
	t.Helper()
	response := func(status int, body string) *http.Response {
		return &http.Response{
			StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Request: r,
			Header: make(http.Header),
		}
	}
	jsonReply := func(status int, body string) (*http.Response, error) {
		reply := response(status, body)
		reply.Header.Set("Content-Type", "application/json")
		return reply, nil
	}
	if r.URL.Scheme != "https" {
		t.Fatalf("external request uses a non-HTTPS URL: %s", r.URL)
	}
	switch r.URL.Host {
	case "oauth2.googleapis.com":
		if err := r.ParseForm(); err != nil || r.URL.Path != "/token" {
			t.Fatalf("invalid token request: %s, %v", r.URL, err)
		}
		if r.Form.Get("grant_type") == "refresh_token" {
			g.refreshCount++
			if r.Form.Get("refresh_token") != "fixture-refresh" {
				t.Fatal("Google refresh request lost the saved refresh token")
			}
			if g.rejectRefresh {
				return jsonReply(http.StatusBadRequest, `{"error":"invalid_grant"}`)
			}
			g.access = "fixture-refreshed-access"
			return jsonReply(http.StatusOK, `{"access_token":"fixture-refreshed-access","token_type":"Bearer","expires_in":3600}`)
		}
		verifier := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "fixture-code" ||
			r.Form.Get("redirect_uri") != "http://localhost"+googleCalendarOAuthCallback ||
			base64.RawURLEncoding.EncodeToString(verifier[:]) != g.challenge {
			t.Fatal("authorization code exchange did not bind the code to the browser attempt")
		}
		g.access = "fixture-access"
		return jsonReply(http.StatusOK, fmt.Sprintf(`{"access_token":%q,"refresh_token":%q,"token_type":"Bearer","expires_in":3600}`, g.access, g.refresh))
	case "openidconnect.googleapis.com":
		if r.URL.Path != "/v1/userinfo" || r.Header.Get("Authorization") != "Bearer "+g.access {
			t.Fatal("Google UserInfo request is missing the access token")
		}
		return jsonReply(http.StatusOK, fmt.Sprintf(`{"sub":%q,"email":%q,"email_verified":true}`, g.subject, googleTestEmail))
	case "apidata.googleusercontent.com":
		if r.Header.Get("Authorization") != "Bearer "+g.access {
			t.Fatal("Google CalDAV request is missing the active access token")
		}
	default:
		t.Fatalf("request escaped to %s", r.URL.Host)
	}
	if g.redirectDAV {
		reply := response(http.StatusMovedPermanently, "")
		reply.Header.Set("Location", "https://outside.example/calendar")
		return reply, nil
	}

	const startXML = `<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">`
	const endXML = `</D:multistatus>`
	collection := func(path, name, privilege string) string {
		return fmt.Sprintf(`<D:response><D:href>%s</D:href><D:propstat><D:prop><D:displayname>%s</D:displayname>
			<D:resourcetype><D:collection/><C:calendar/></D:resourcetype>
			<D:current-user-privilege-set><D:privilege><D:%s/></D:privilege></D:current-user-privilege-set>
			</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, path, name, privilege)
	}
	switch {
	case r.Method == "PROPFIND" && r.URL.Path == googleTestHome+"user" && r.Header.Get("Depth") == "0":
		return response(http.StatusMultiStatus, startXML+fmt.Sprintf(`<D:response><D:href>%suser</D:href><D:propstat>
			<D:prop><C:calendar-home-set><D:href>%s</D:href></C:calendar-home-set></D:prop>
			<D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, googleTestHome, googleTestHome)+endXML), nil
	case r.Method == "PROPFIND" && r.URL.Path == googleTestHome && r.Header.Get("Depth") == "1":
		return response(http.StatusMultiStatus, startXML+collection(googleTestPath, "Google Primary", "write-content")+
			collection(googleTestHome+"holidays/", "Holidays", "read")+
			collection("https://outside.example/caldav/v2/other/", "Invalid collection", "read")+endXML), nil
	case r.Method == "PROPFIND" && r.URL.Path == googleTestPath && r.Header.Get("Depth") == "0":
		return response(http.StatusMultiStatus, startXML+collection(googleTestPath, "Google Primary", "write-content")+endXML), nil
	case r.Method == http.MethodOptions && r.URL.Path == googleTestPath:
		return response(http.StatusOK, ""), nil
	case r.Method == "REPORT" && r.URL.Path == googleTestPath:
		return response(http.StatusMultiStatus, startXML+`<D:sync-token>fixture-sync</D:sync-token><D:response><D:href>`+googleTestPath+googleTestEvent+
			`</D:href><D:propstat><D:prop><D:getetag>"provider-etag"</D:getetag><C:calendar-data>BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//Fixture//EN
BEGIN:VEVENT
UID:fixture@example.com
DTSTAMP:20300601T000000Z
DTSTART:20300601T120000Z
DTEND:20300601T130000Z
SUMMARY:Synced fixture
END:VEVENT
END:VCALENDAR
</C:calendar-data></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`+endXML), nil
	case r.Method == http.MethodPut && r.URL.Path == googleTestPath+googleTestEvent:
		raw, err := io.ReadAll(r.Body)
		if err != nil || r.Header.Get("If-Match") != `"provider-etag"` || !strings.Contains(string(raw), "SUMMARY:Updated fixture") {
			t.Fatal("writable Google calendar did not preserve the event update precondition")
		}
		g.eventUpdates++
		resp := response(http.StatusNoContent, "")
		resp.Header.Set("ETag", `"updated-etag"`)
		return resp, nil
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, googleTestPath):
		raw, err := io.ReadAll(r.Body)
		if err != nil || r.Header.Get("If-None-Match") != "*" || !strings.Contains(string(raw), "SUMMARY:New Google event") {
			t.Fatal("new event did not reach Google with the create precondition")
		}
		resp := response(http.StatusCreated, "")
		resp.Header.Set("ETag", `"created-etag"`)
		return resp, nil
	default:
		t.Fatalf("unexpected Google CalDAV request %s %s", r.Method, r.URL)
		return nil, errors.New("unexpected DAV request")
	}
}

func TestGoogleCalendarOAuthConnectSyncAndReconnect(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		if err := st.UpsertAccount(config.Account{Name: "gmail", Email: googleTestEmail, Provider: "gmail", Auth: "password", Password: "mail-password"}); err != nil {
			t.Fatal(err)
		}
	})
	g := googleCalendarFixture{subject: googleTestSubject, refresh: "fixture-refresh"}
	transport := http.DefaultTransport
	http.DefaultTransport = googleCalendarTransport(func(r *http.Request) (*http.Response, error) { return g.transport(t, r) })
	t.Cleanup(func() { http.DefaultTransport = transport })
	ctx := context.Background()
	router := chi.NewRouter()
	router.Get("/settings/{section}", s.handleSettingsSection)
	s.mountCalendarSettings(router)

	request := func(method, path string, form url.Values, session string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	start := func(form url.Values) string {
		t.Helper()
		w := request(http.MethodPost, calendarSettingsPath+"/google/start", form, "test-session")
		redirect, err := url.Parse(w.Header().Get("Location"))
		if err != nil || w.Code != http.StatusSeeOther || redirect.Host != "accounts.google.com" {
			t.Fatalf("did not start Google OAuth: HTTP %d, %v, %s", w.Code, err, redirect)
		}
		query := redirect.Query()
		g.challenge = query.Get("code_challenge")
		if query.Get("access_type") != "offline" || query.Get("code_challenge_method") != "S256" || g.challenge == "" ||
			query.Get("scope") != "openid email https://www.googleapis.com/auth/calendar" || query.Get("client_secret") != "" {
			t.Fatalf("incorrect Google OAuth parameters: %v", query)
		}
		return googleCalendarOAuthCallback + "?code=fixture-code&state=" + url.QueryEscape(query.Get("state"))
	}

	panel := request(http.MethodGet, calendarSettingsPath+"?connect=1&google=1", nil, "test-session")
	setup := decodeResponse[struct{ CalendarSettings calendarSettingsView }](t, panel).CalendarSettings
	if panel.Code != http.StatusOK || !setup.Connect || !setup.GoogleConnect ||
		setup.GoogleRedirectURL != "http://localhost"+googleCalendarOAuthCallback {
		t.Fatalf("wrong Google setup state: %+v", setup)
	}
	form := url.Values{"client_id": {"fixture-client"}, "client_secret": {"fixture-secret"}}
	callback := start(form)
	bad := request(http.MethodGet, callback, nil, "another-session")
	if !strings.Contains(bad.Header().Get("Location"), "google-expired") {
		t.Fatal("OAuth state was accepted in another session")
	}
	done := request(http.MethodGet, callback, nil, "test-session")
	pickerURL, err := url.Parse(done.Header().Get("Location"))
	if err != nil || done.Code != http.StatusSeeOther || pickerURL.Query().Get("setup") == "" {
		t.Fatalf("expected calendar picker after Google sign-in, got HTTP %d %s", done.Code, pickerURL)
	}
	replayed := request(http.MethodGet, callback, nil, "test-session")
	if !strings.Contains(replayed.Header().Get("Location"), "google-expired") {
		t.Fatal("OAuth state could be replayed")
	}
	picker := request(http.MethodGet, pickerURL.String(), nil, "test-session")
	selection := decodeResponse[struct{ CalendarSettings calendarSettingsView }](t, picker).CalendarSettings
	choices := make(map[string]bool)
	for _, item := range selection.Candidates {
		choices[item.Name] = item.Writable
	}
	holidayWritable, hasHolidays := choices["Holidays"]
	if len(choices) != 2 || !choices["Google Primary"] || !hasHolidays || holidayWritable ||
		strings.Contains(picker.Body.String(), "fixture-secret") || strings.Contains(picker.Body.String(), "fixture-access") {
		t.Fatalf("wrong Google Calendar discovery choices: %+v", selection.Candidates)
	}
	w := request(http.MethodPost, calendarSettingsPath+"/connect", url.Values{"setup": {pickerURL.Query().Get("setup")}, "calendar": {googleTestPath}}, "test-session")
	if !strings.Contains(w.Header().Get("Location"), "result=connected") {
		t.Fatalf("connect selected: %d %s", w.Code, w.Header().Get("Location"))
	}
	sources, err := s.calendar.Calendars(ctx)
	if err != nil || len(sources) != 1 || !sources[0].GoogleCalendar || !sources[0].CanAddEvents() {
		t.Fatalf("unexpected calendars: %v, %v", sources, err)
	}
	sourceID := sources[0].ID
	manageURL := calendarSettingsPath + "?manage=" + strconv.FormatInt(sourceID, 10)
	settings := request(http.MethodGet, manageURL, nil, "test-session")
	management := decodeResponse[struct{ CalendarSettings calendarSettingsView }](t, settings).CalendarSettings
	if !management.SelectedGoogle || management.Management.Selected == nil ||
		management.Management.Selected.ID != sourceID || !strings.Contains(settings.Body.String(), googleTestEmail) {
		t.Fatal("Google calendar management did not include the connected identity and its reconnect state")
	}
	g.redirectDAV = true
	if err := s.calendar.Sync(ctx, sourceID); err == nil {
		t.Fatal("CalDAV redirected to a foreign origin")
	}
	g.redirectDAV = false
	if err := s.calendar.Sync(ctx, sourceID); err != nil {
		t.Fatal(err)
	}
	from := time.Date(2030, 6, 1, 0, 0, 0, 0, time.UTC)
	events, err := s.calendar.Events(ctx, from, from.AddDate(0, 0, 1))
	if err != nil || len(events) != 1 || events[0].Title != "Synced fixture" || !events[0].CanEdit {
		t.Fatalf("Google events did not sync: %v %v", events, err)
	}
	events[0].Title = "Updated fixture"
	if _, err := s.calendar.SaveEvent(ctx, events[0], false); err != nil || g.eventUpdates != 1 {
		t.Fatalf("could not update Google event: %v", err)
	}
	created, err := s.calendar.SaveEvent(ctx, calendar.Event{
		Title: "New Google event", Start: from.Add(14 * time.Hour), End: from.Add(15 * time.Hour),
	}, false)
	if err != nil || created.CalendarID != sourceID {
		t.Fatalf("new event did not default to connected Google Calendar: %+v, %v", created, err)
	}
	expire := func() {
		t.Helper()
		if _, err := s.store.DB.Exec("UPDATE google_calendar_accounts SET expiry=1 WHERE subject=?", googleTestSubject); err != nil {
			t.Fatal(err)
		}
	}
	expire()
	if err := s.calendar.Sync(ctx, sourceID); err != nil || g.refreshCount != 1 {
		t.Fatalf("expired Google OAuth token did not refresh: %v", err)
	}
	if err := s.calendar.Sync(ctx, sourceID); err != nil || g.refreshCount != 1 {
		t.Fatalf("refreshed token was not reused: %v", err)
	}
	saved, err := s.store.GoogleCalendarAccount(ctx, googleTestSubject)
	if err != nil || saved.Token.Access != g.access || saved.Token.Refresh != g.refresh || saved.ClientSecret != "fixture-secret" {
		t.Fatal("Google authorization did not survive refresh")
	}
	g.refresh = ""
	reconnect := url.Values{"calendar_id": {strconv.FormatInt(sourceID, 10)}}
	done = request(http.MethodGet, start(reconnect), nil, "test-session")
	if !strings.Contains(done.Header().Get("Location"), "google-reconnected") {
		t.Fatal("repeat consent should retain the existing refresh token")
	}

	expire()
	g.rejectRefresh = true
	if err := s.calendar.Sync(ctx, sourceID); !errors.Is(err, calendar.ErrGoogleReauthorize) {
		t.Fatalf("revoked token did not require reconnection: %v", err)
	}
	source, err := s.calendar.Calendar(ctx, sourceID)
	if err != nil || source.Writable || !strings.Contains(source.SyncError, "Reconnect Google Calendar") {
		t.Fatalf("revoked connection did not expose reconnection status: %+v %v", source, err)
	}
	done = request(http.MethodGet, start(reconnect), nil, "test-session")
	if !strings.Contains(done.Header().Get("Location"), "google-authorization") {
		t.Fatal("a revoked refresh token must not be reused")
	}
	g.refresh = "fixture-new-refresh"
	g.subject = "wrong-google-account"
	done = request(http.MethodGet, start(reconnect), nil, "test-session")
	if !strings.Contains(done.Header().Get("Location"), "google-account") {
		t.Fatal("reconnection accepted the wrong Google account")
	}
	g.subject = googleTestSubject
	g.rejectRefresh = false
	done = request(http.MethodGet, start(reconnect), nil, "test-session")
	if !strings.Contains(done.Header().Get("Location"), "google-reconnected") {
		t.Fatal("could not reconnect Google Calendar after revocation")
	}
	if err := s.calendar.Sync(ctx, sourceID); err != nil {
		t.Fatal(err)
	}
	account, err := s.store.GetAccount("gmail")
	if err != nil || account.Auth != "password" || account.Password != "mail-password" {
		t.Fatal("Google Calendar consent altered the user's mail account")
	}

	backup, err := s.store.Export()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(backup)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "fixture-new-refresh") || strings.Contains(string(data), "fixture-secret") || !strings.Contains(string(data), googleTestSubject) {
		t.Fatal("config export did not preserve the link without Google OAuth secrets")
	}
	restored := serverWith(t, nil, nil)
	if _, err := restored.store.Import(backup); err != nil {
		t.Fatal(err)
	}
	imported, err := restored.calendar.Calendars(ctx)
	if err != nil || len(imported) != 1 || !imported[0].GoogleCalendar {
		t.Fatalf("Google calendar link was not restored: %+v %v", imported, err)
	}
	if err := restored.calendar.Sync(ctx, imported[0].ID); !errors.Is(err, calendar.ErrGoogleReauthorize) {
		t.Fatalf("restored connection did not require fresh Google authorization: %v", err)
	}
	if err := s.calendar.Disconnect(ctx, sourceID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.GoogleCalendarAccount(ctx, googleTestSubject); err == nil {
		t.Fatal("disconnecting the last calendar left unused Google credentials on disk")
	}
}
