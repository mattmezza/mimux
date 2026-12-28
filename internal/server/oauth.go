// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"golang.org/x/oauth2"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

const oauthStateCookie = "mimux_oauth_state"
const mailOAuthCallback = "/oauth/callback"

func isOAuthCallback(path string) bool {
	return path == mailOAuthCallback || path == googleCalendarOAuthCallback || path == googleContactsOAuthCallback
}

// handleOAuthStart redirects to the provider consent screen. The state param
// carries "<account>:<nonce>"; the nonce is also set in a short-lived cookie
// and re-checked on callback (CSRF protection for the OAuth flow).
func (s *Server) handleOAuthStart(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	ac, ok := s.accountByName(name)
	if !ok || ac.Auth != "oauth2" {
		http.NotFound(w, r)
		return
	}
	oc, err := mail.OAuthConfig(ac, s.cfg.Server.BaseURL)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	nonce := auth.NewToken()
	http.SetCookie(w, &http.Cookie{
		Name: oauthStateCookie, Value: nonce, Path: "/",
		HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode, MaxAge: 600,
	})
	// offline + prompt=consent so the provider returns a refresh token.
	url := oc.AuthCodeURL(name+":"+nonce,
		oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent"))
	http.Redirect(w, r, url, http.StatusFound)
}

// handleOAuthCallback exchanges the authorization code for tokens, stores them
// and wakes the account worker.
func (s *Server) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	name, nonce, ok := strings.Cut(r.URL.Query().Get("state"), ":")
	c, err := r.Cookie(oauthStateCookie)
	if !ok || err != nil || c.Value == "" || c.Value != nonce {
		http.Error(w, "invalid oauth state", http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: oauthStateCookie, Value: "", Path: "/", MaxAge: -1})
	ac, found := s.accountByName(name)
	if !found || ac.Auth != "oauth2" {
		http.NotFound(w, r)
		return
	}
	if errMsg := r.URL.Query().Get("error"); errMsg != "" {
		http.Error(w, "authorization denied: "+errMsg, http.StatusBadRequest)
		return
	}
	oc, err := mail.OAuthConfig(ac, s.cfg.Server.BaseURL)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	if ac.Provider == "gmail" {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, auth.GoogleOAuthClient())
	}
	tok, err := oc.Exchange(ctx, r.URL.Query().Get("code"))
	if err != nil {
		slog.Error("OAuth code exchange failed", "account", name)
		http.Error(w, "token exchange failed", http.StatusBadGateway)
		return
	}
	if ac.Provider == "gmail" && tok.RefreshToken == "" {
		http.Error(w, "Google did not grant offline access for Gmail. Reconnect and approve access again.", http.StatusBadGateway)
		return
	}
	if err := s.store.SaveToken(name, store.StoredToken{
		Access: tok.AccessToken, Refresh: tok.RefreshToken, Expiry: tok.Expiry,
	}); err != nil {
		slog.Error("oauth save token", "account", name, "err", err)
		http.Error(w, "could not store token", http.StatusInternalServerError)
		return
	}
	s.mail.Wake(name)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

type oauthRequestLogFormatter struct {
	*middleware.DefaultLogFormatter
}

func (f oauthRequestLogFormatter) NewLogEntry(r *http.Request) middleware.LogEntry {
	if isOAuthCallback(r.URL.Path) {
		request := *r
		request.RequestURI = r.URL.EscapedPath()
		r = &request
	}
	return f.DefaultLogFormatter.NewLogEntry(r)
}

func oauthSafeRequestLogger(next http.Handler) http.Handler {
	return middleware.RequestLogger(oauthRequestLogFormatter{&middleware.DefaultLogFormatter{
		Logger: log.Default(), NoColor: !middleware.IsTTY,
	}})(next)
}
