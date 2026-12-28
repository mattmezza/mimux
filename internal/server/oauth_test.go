// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.UpsertAccount(config.Account{Name: "Personal", Provider: "gmail", Email: "me@gmail.com", Auth: "oauth2", OAuth2ClientID: "cid", OAuth2ClientSecret: "secret"}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Server: config.Server{BaseURL: "https://mail.example.com"}}
	srv, err := New(cfg, st, mail.NewManager(cfg, st), "test")
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

// oauthRouter mounts just the OAuth routes (no auth middleware) for testing.
func oauthRouter(s *Server) http.Handler {
	r := chi.NewRouter()
	r.Get("/oauth/{name}/start", s.handleOAuthStart)
	r.Get("/oauth/callback", s.handleOAuthCallback)
	return r
}

func TestOAuthStartRedirectsToProvider(t *testing.T) {
	s := testServer(t)
	rec := httptest.NewRecorder()
	oauthRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/Personal/start", nil))

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if loc.Host != "accounts.google.com" {
		t.Errorf("redirect host = %q, want accounts.google.com", loc.Host)
	}
	// State cookie set, and its nonce matches the state query param.
	var nonce string
	for _, c := range rec.Result().Cookies() {
		if c.Name == oauthStateCookie {
			nonce = c.Value
		}
	}
	if nonce == "" {
		t.Fatal("no state cookie set")
	}
	_, stateNonce, _ := strings.Cut(loc.Query().Get("state"), ":")
	if stateNonce != nonce {
		t.Errorf("state nonce %q != cookie nonce %q", stateNonce, nonce)
	}
	if loc.Query().Get("access_type") != "offline" {
		t.Errorf("access_type = %q, want offline", loc.Query().Get("access_type"))
	}
}

func TestAccountsManagerShowsReconnectWithExpiredOAuthToken(t *testing.T) {
	s := testServer(t)
	if err := s.store.SaveToken("Personal", store.StoredToken{
		Access: "expired", Refresh: "stored-refresh-token", Expiry: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	s.renderAccountsManager(rec, httptest.NewRequest(http.MethodGet, "/settings", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"PreviouslyAuthorized":true`) || !strings.Contains(body, `"CanOAuth":true`) || strings.Contains(body, "stored-refresh-token") {
		t.Fatal("expected a Reconnect link for the account with a stored token")
	}
}

func TestOAuthStartUnknownAccount(t *testing.T) {
	s := testServer(t)
	rec := httptest.NewRecorder()
	oauthRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/Nope/start", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestOAuthCallbackRejectsBadState(t *testing.T) {
	s := testServer(t)
	// Cookie nonce and state nonce disagree → reject.
	req := httptest.NewRequest(http.MethodGet, "/oauth/callback?state=Personal:aaa&code=x", nil)
	req.AddCookie(&http.Cookie{Name: oauthStateCookie, Value: "bbb"})
	rec := httptest.NewRecorder()
	oauthRouter(s).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func TestGmailOAuthCallbackRequiresFreshRefreshToken(t *testing.T) {
	s := testServer(t)
	if err := s.store.SaveToken("Personal", store.StoredToken{Refresh: "old-refresh"}); err != nil {
		t.Fatal(err)
	}
	refresh := ""
	transport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = transport })
	http.DefaultTransport = googleCalendarTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://oauth2.googleapis.com/token" || r.FormValue("code") != "fixture-code" {
			return nil, fmt.Errorf("unexpected Gmail token request")
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(fmt.Sprintf(`{"access_token":"access","refresh_token":%q,"expires_in":3600}`, refresh))),
		}, nil
	})
	callback := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/oauth/callback?state=Personal:nonce&code=fixture-code", nil)
		req.AddCookie(&http.Cookie{Name: oauthStateCookie, Value: "nonce"})
		oauthRouter(s).ServeHTTP(rec, req)
		return rec
	}
	if rec := callback(); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "offline access") {
		t.Fatalf("missing offline grant: got HTTP %d: %s", rec.Code, rec.Body.String())
	}
	token, err := s.store.GetToken("Personal")
	if err != nil || token == nil || token.Refresh != "old-refresh" {
		t.Fatalf("the existing grant was discarded: %v", err)
	}
	refresh = "new-refresh"
	if rec := callback(); rec.Code != http.StatusSeeOther {
		t.Fatalf("fresh offline grant: got HTTP %d: %s", rec.Code, rec.Body.String())
	}
	token, err = s.store.GetToken("Personal")
	if err != nil || token == nil || token.Refresh != refresh {
		t.Fatalf("the new grant was not saved: %v", err)
	}
}
