// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/contacts"
)

const googleContactsOAuthCallback = peopleSettingsPath + "/google/callback"

type googleContactsOAuthAttempt struct {
	config                     *oauth2.Config
	verifier, session, subject string
	connectionID               int64
	expires                    time.Time
}

func (s *Server) handleGoogleContactsStart(w http.ResponseWriter, r *http.Request) {
	session, err := r.Cookie(auth.SessionCookie)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	now := time.Now()
	attempt := googleContactsOAuthAttempt{session: session.Value, verifier: oauth2.GenerateVerifier(), expires: now.Add(10 * time.Minute)}
	clientID, clientSecret := strings.TrimSpace(r.PostFormValue("client_id")), strings.TrimSpace(r.PostFormValue("client_secret"))
	var loginHint string
	if id := r.PostFormValue("connection_id"); id != "" {
		attempt.connectionID, err = strconv.ParseInt(id, 10, 64)
		if err != nil || attempt.connectionID < 1 {
			s.finishGoogleContacts(w, r, 0, "missing-connection")
			return
		}
		saved, email, err := s.contacts.GoogleAuthorization(r.Context(), attempt.connectionID)
		if err != nil {
			s.finishGoogleContacts(w, r, attempt.connectionID, "missing-connection")
			return
		}
		attempt.subject, loginHint = saved.Subject, email
		if clientID == "" && clientSecret == "" {
			clientID, clientSecret = saved.ClientID, saved.ClientSecret
		}
	}
	if clientID == "" || clientSecret == "" || len(clientID) > 512 || len(clientSecret) > 1024 {
		s.finishGoogleContacts(w, r, attempt.connectionID, "google-credentials")
		return
	}
	attempt.config = contacts.GoogleOAuthConfig(clientID, clientSecret, s.googleContactsRedirectURL())
	state := auth.NewToken()
	s.contactSetupMu.Lock()
	for id, pending := range s.googleContactsOAuth {
		if !now.Before(pending.expires) {
			delete(s.googleContactsOAuth, id)
		}
	}
	if len(s.googleContactsOAuth) >= 16 {
		s.contactSetupMu.Unlock()
		s.finishGoogleContacts(w, r, attempt.connectionID, "mail-setup-busy")
		return
	}
	s.googleContactsOAuth[state] = attempt
	s.contactSetupMu.Unlock()

	options := []oauth2.AuthCodeOption{
		oauth2.AccessTypeOffline, oauth2.S256ChallengeOption(attempt.verifier), oauth2.SetAuthURLParam("prompt", "consent"),
	}
	if loginHint != "" {
		options = append(options, oauth2.SetAuthURLParam("login_hint", loginHint))
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, attempt.config.AuthCodeURL(state, options...), http.StatusSeeOther)
}

func (s *Server) handleGoogleContactsCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	session, err := r.Cookie(auth.SessionCookie)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	query := r.URL.Query()
	state := query.Get("state")
	s.contactSetupMu.Lock()
	attempt, ok := s.googleContactsOAuth[state]
	ok = ok && attempt.session == session.Value && time.Now().Before(attempt.expires)
	if ok {
		delete(s.googleContactsOAuth, state)
	}
	s.contactSetupMu.Unlock()
	if !ok {
		s.finishGoogleContacts(w, r, 0, "google-expired")
		return
	}
	code := query.Get("code")
	if query.Get("error") != "" || code == "" {
		s.finishGoogleContacts(w, r, attempt.connectionID, "google-denied")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	setup, err := s.contacts.AuthorizeGoogle(ctx, attempt.config, code, attempt.verifier, attempt.subject)
	if err != nil {
		result := "google-authorization"
		if errors.Is(err, contacts.ErrGoogleAccount) {
			result = "google-account"
		}
		s.finishGoogleContacts(w, r, attempt.connectionID, result)
		return
	}
	if attempt.connectionID != 0 {
		result := "google-reconnected"
		if err := s.contacts.ReauthorizeGoogle(ctx, attempt.connectionID, setup); err != nil {
			result = "google-connection"
		}
		s.finishGoogleContacts(w, r, attempt.connectionID, result)
		return
	}
	s.discoverContactsSettings(w, r.WithContext(ctx), setup, true)
}

func (s *Server) finishGoogleContacts(w http.ResponseWriter, r *http.Request, id int64, result string) {
	state := url.Values{"connect": {"1"}, "google": {"1"}}
	if id != 0 {
		state = url.Values{"connection": {strconv.FormatInt(id, 10)}}
		if result != "google-reconnected" {
			state.Set("google", "1")
		}
	}
	s.finishPeopleSettings(w, r, state, result, false)
}

func (s *Server) googleContactsRedirectURL() string {
	return strings.TrimRight(s.cfg.Server.BaseURL, "/") + googleContactsOAuthCallback
}
