// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/calendar"
)

const googleCalendarOAuthCallback = calendarSettingsPath + "/google/callback"

type googleCalendarOAuthAttempt struct {
	config   *oauth2.Config
	verifier string
	session  string
	subject  string
	sourceID int64
}

func (s *Server) handleGoogleCalendarStart(w http.ResponseWriter, r *http.Request) {
	session, err := r.Cookie(auth.SessionCookie)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	attempt := googleCalendarOAuthAttempt{session: session.Value, verifier: oauth2.GenerateVerifier()}
	clientID := strings.TrimSpace(r.PostFormValue("client_id"))
	clientSecret := strings.TrimSpace(r.PostFormValue("client_secret"))
	var loginHint string
	if source := r.PostFormValue("calendar_id"); source != "" {
		id, err := strconv.ParseInt(source, 10, 64)
		if err != nil || id < 1 {
			s.finishGoogleCalendar(w, r, 0, "google-credentials")
			return
		}
		saved, email, err := s.calendar.GoogleCalendarAuthorization(r.Context(), id)
		if err != nil {
			result := "google-connection"
			if errors.Is(err, sql.ErrNoRows) {
				result = "google-credentials"
			}
			s.finishGoogleCalendar(w, r, 0, result)
			return
		}
		attempt.sourceID, attempt.subject, loginHint = id, saved.Subject, email
		clientID, clientSecret = saved.ClientID, saved.ClientSecret
	}
	if clientID == "" || clientSecret == "" || len(clientID) > 512 || len(clientSecret) > 1024 {
		s.finishGoogleCalendar(w, r, 0, "google-credentials")
		return
	}
	attempt.config = calendar.GoogleOAuthConfig(clientID, clientSecret, s.googleCalendarRedirectURL())
	state := auth.NewToken()
	s.calendarSetupMu.Lock()
	if len(s.googleCalendarOAuth) >= 16 {
		s.calendarSetupMu.Unlock()
		s.finishGoogleCalendar(w, r, attempt.sourceID, "busy")
		return
	}
	s.googleCalendarOAuth[state] = attempt
	s.calendarSetupMu.Unlock()
	time.AfterFunc(10*time.Minute, func() {
		s.calendarSetupMu.Lock()
		defer s.calendarSetupMu.Unlock()
		delete(s.googleCalendarOAuth, state)
	})
	options := []oauth2.AuthCodeOption{
		oauth2.AccessTypeOffline, oauth2.S256ChallengeOption(attempt.verifier), oauth2.SetAuthURLParam("prompt", "consent"),
	}
	if loginHint != "" {
		options = append(options, oauth2.SetAuthURLParam("login_hint", loginHint))
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, attempt.config.AuthCodeURL(state, options...), http.StatusSeeOther)
}

func (s *Server) handleGoogleCalendarCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	session, err := r.Cookie(auth.SessionCookie)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	query := r.URL.Query()
	state := query.Get("state")
	s.calendarSetupMu.Lock()
	attempt, ok := s.googleCalendarOAuth[state]
	ok = ok && attempt.session == session.Value
	if ok {
		delete(s.googleCalendarOAuth, state)
	}
	s.calendarSetupMu.Unlock()
	if !ok {
		s.finishGoogleCalendar(w, r, 0, "google-expired")
		return
	}
	code := query.Get("code")
	if query.Get("error") != "" || code == "" {
		s.finishGoogleCalendar(w, r, attempt.sourceID, "google-denied")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	setup, err := s.calendar.AuthorizeGoogle(ctx, attempt.config, code, attempt.verifier, attempt.subject)
	if err != nil {
		result := "google-authorization"
		if errors.Is(err, calendar.ErrGoogleAccount) {
			result = "google-account"
		}
		s.finishGoogleCalendar(w, r, attempt.sourceID, result)
		return
	}
	if attempt.sourceID != 0 {
		result := "google-reconnected"
		if err := s.calendar.ReauthorizeGoogle(ctx, setup); err != nil {
			result = "google-connection"
		}
		s.finishGoogleCalendar(w, r, attempt.sourceID, result)
		return
	}
	s.discoverCalendarSettings(w, r.WithContext(ctx), setup, "")
}

func (s *Server) finishGoogleCalendar(w http.ResponseWriter, r *http.Request, id int64, result string) {
	state := url.Values{"connect": {"1"}, "google": {"1"}}
	if id != 0 {
		state = url.Values{"manage": {strconv.FormatInt(id, 10)}}
	}
	s.finishCalendarSettings(w, r, state, result, false)
}

func (s *Server) googleCalendarRedirectURL() string {
	return strings.TrimRight(s.cfg.Server.BaseURL, "/") + googleCalendarOAuthCallback
}
