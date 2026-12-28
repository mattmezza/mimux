// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/auth"
)

func apiTokenRouter(s *Server) http.Handler {
	r := chi.NewRouter()
	r.Get("/settings/api", func(w http.ResponseWriter, r *http.Request) { s.renderAPITokens(w, r, "") })
	r.Post("/settings/api", s.handleAPITokenCreate)
	r.Post("/settings/api/{id}/revoke", s.handleAPITokenRevoke)
	return r
}

func postAPIToken(t *testing.T, r http.Handler, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// TestAPITokenCreateShowsSecretOnce pins the one-shot reveal: the plaintext is
// rendered by the create response and by nothing afterwards, because only its
// hash was stored.
func TestAPITokenCreateShowsSecretOnce(t *testing.T) {
	s := serverWith(t, nil, nil)
	s.pro = true
	r := apiTokenRouter(s)

	rec := postAPIToken(t, r, "/settings/api", url.Values{
		"label":  {"Home Assistant"},
		"scopes": {"mail:read", "mail:send", "admin:everything"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
	}
	resource := decodeResponse[struct {
		NewSecret string
		Tokens    []apiTokenItem
	}](t, rec)
	secret := resource.NewSecret
	if !strings.HasPrefix(secret, auth.APITokenPrefix) || len(resource.Tokens) != 1 {
		t.Fatalf("create did not return the newly minted token and its public metadata")
	}

	toks, err := s.store.ListAPITokens()
	if err != nil || len(toks) != 1 {
		t.Fatalf("ListAPITokens = %d tokens, %v", len(toks), err)
	}
	if toks[0].Label != "Home Assistant" {
		t.Errorf("label = %q", toks[0].Label)
	}
	if toks[0].Scopes != "mail:read mail:send" {
		t.Errorf("scopes = %q, want the unknown one dropped", toks[0].Scopes)
	}
	if strings.Contains(toks[0].Hash, secret) {
		t.Error("the stored hash contains the secret")
	}
	if !auth.VerifyPassword(secret, toks[0].Hash) {
		t.Error("the rendered secret does not verify against the stored hash")
	}

	// Re-rendering the manager must not show it again.
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/settings/api", nil))
	if strings.Contains(rec.Body.String(), secret) || strings.Contains(rec.Body.String(), toks[0].Hash) {
		t.Error("the token listing exposes the secret or its hash")
	}

	// Revoke: the row survives, marked, and loses its Revoke button.
	rec = postAPIToken(t, r, "/settings/api/"+strconv.FormatInt(toks[0].ID, 10)+"/revoke", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke = %d: %s", rec.Code, rec.Body.String())
	}
	revoked := decodeResponse[struct{ Tokens []apiTokenItem }](t, rec)
	if len(revoked.Tokens) != 1 || revoked.Tokens[0].Live || revoked.Tokens[0].RevokedAt.IsZero() {
		t.Error("revoked token is not marked as such")
	}
	got, _ := s.store.APITokenByID(toks[0].ID)
	if got == nil || got.Live() {
		t.Errorf("token still live after revoke: %+v", got)
	}
}

func TestAPITokenCreateRejectsBadInput(t *testing.T) {
	s := serverWith(t, nil, nil)
	s.pro = true
	r := apiTokenRouter(s)

	if rec := postAPIToken(t, r, "/settings/api", url.Values{"label": {"  "}}); rec.Code != http.StatusBadRequest {
		t.Errorf("blank label = %d, want 400", rec.Code)
	}
	if rec := postAPIToken(t, r, "/settings/api", url.Values{"label": {"x"}, "expires": {"tomorrow"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("junk expiry = %d, want 400", rec.Code)
	}
	if toks, _ := s.store.ListAPITokens(); len(toks) != 0 {
		t.Errorf("rejected requests still created %d tokens", len(toks))
	}

	// No scope ticked still yields a usable read-only token rather than one
	// that authenticates and can do nothing.
	if rec := postAPIToken(t, r, "/settings/api", url.Values{"label": {"bare"}}); rec.Code != http.StatusOK {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
	}
	toks, _ := s.store.ListAPITokens()
	if len(toks) != 1 || toks[0].Scopes != "mail:read" {
		t.Errorf("default scopes = %+v", toks)
	}
	if !toks[0].ExpiresAt.IsZero() {
		t.Errorf("blank expiry should mean never, got %v", toks[0].ExpiresAt)
	}
}

func TestAPISettingsIncludesAvailableScopes(t *testing.T) {
	s := serverWith(t, nil, nil)
	s.pro = true
	data := readSettingsResource[struct {
		Section   string
		Page      settingsPage
		Pro       proInfo
		APIScopes []struct{ ID, Label string }
	}](t, s, "api")
	if data.Section != "api" || !data.Page.Pro || !data.Pro.Active ||
		len(data.APIScopes) == 0 || data.APIScopes[0].ID != "mail:read" {
		t.Fatalf("unexpected API configuration: %+v", data)
	}
}

// TestAPITokenExpiryIsEndOfDay: a date picked in the browser means "valid
// through that day", not "dead at midnight of that morning".
func TestAPITokenExpiryIsEndOfDay(t *testing.T) {
	got, err := parseTokenExpiry("2030-01-31")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2030, 1, 31, 23, 59, 59, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("parseTokenExpiry = %v, want %v", got, want)
	}
	if blank, err := parseTokenExpiry(""); err != nil || !blank.IsZero() {
		t.Errorf("blank expiry = %v, %v", blank, err)
	}
}

// A free build has no API, no MCP server and no CLI, so Settings → API offers
// the conversion notice instead of a create form — and refuses the post even if
// something aims one at the endpoint anyway.
func TestAPITokenCreateRefusedInFreeBuild(t *testing.T) {
	s := serverWith(t, nil, nil) // s.pro is false: nothing registered an extension
	rec := postAPIToken(t, apiTokenRouter(s), "/settings/api", url.Values{"label": {"nope"}})
	if rec.Code != http.StatusForbidden {
		t.Errorf("create = %d, want 403", rec.Code)
	}
	if toks, _ := s.store.ListAPITokens(); len(toks) != 0 {
		t.Errorf("a free build minted %d tokens", len(toks))
	}

	data := readSettingsResource[struct{ Pro proInfo }](t, s, "api")
	if data.Pro.Active || data.Pro.BuyURL != proPricingURL || data.Pro.Contact != proContactMail {
		t.Fatalf("wrong API capabilities for a free build: %+v", data.Pro)
	}
}
