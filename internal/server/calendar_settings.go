// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

const calendarSettingsPath = "/settings/calendar"
const calendarEventDefaultsSetting = store.CalendarEventDefaultsSetting

type calendarSetupTicket struct {
	setup      calendar.Setup
	candidates []calendar.DiscoveredCalendar
	session    string
}

type calendarMailboxDefault struct {
	Name, Address string
	CalendarID    int64
}

type calendarMailAccount struct {
	Name, Label, Address string
}

type calendarSettingsView struct {
	Calendars, Writable   []calendar.Calendar
	Groups                []calendarSourceGroup
	Defaults              []calendarMailboxDefault
	EventDefaults         calendarEventDefaults
	Identities            []calendarIdentityView
	MailAccounts          []calendarMailAccount
	MailAccount           string
	Connect               bool
	Create                bool
	ManualDiscovery       bool
	GoogleConnect         bool
	GoogleRedirectURL     string
	Candidates            []calendar.DiscoveredCalendar
	Ticket, Error, Notice string
	Management            calendarManagementView
	Email                 calendarEmailSettingsView
}

type calendarEventDefaults = store.CalendarEventDefaults

func (s *Server) calendarIdentities() []calendarIdentityView {
	var usable []calendarIdentityView
	for _, account := range s.accounts() {
		for _, id := range identities([]config.Account{account}) {
			if id.Address != "" {
				usable = append(usable, calendarIdentityView{Address: id.Address, Label: id.Name, Account: account.Name})
			}
		}
	}
	return usable
}

func (s *Server) calendarEventDefaults(cals []calendar.Calendar, senders []calendarIdentityView) calendarEventDefaults {
	var saved, defaults calendarEventDefaults
	if value, ok := s.store.Setting(calendarEventDefaultsSetting); ok {
		_ = json.Unmarshal([]byte(value), &saved)
	}
	for _, source := range cals {
		if !source.CanAddEvents() {
			continue
		}
		if defaults.CalendarID == 0 || source.ID == saved.CalendarID {
			defaults.CalendarID = source.ID
		}
	}
	for _, sender := range senders {
		if defaults.Identity == "" || strings.EqualFold(sender.Address, saved.Identity) {
			defaults.Identity = sender.Address
		}
	}
	return defaults
}

func (s *Server) mountCalendarSettings(r chi.Router) {
	s.mountCalendarManagement(r)
	r.Post(calendarSettingsPath+"/reminder-clock", s.handleCalendarReminderClock)
	r.Post(calendarSettingsPath+"/daily-agenda", s.handleCalendarAgendaSettings)
	r.Post(calendarSettingsPath+"/google/start", s.handleGoogleCalendarStart)
	r.Get(googleCalendarOAuthCallback, s.handleGoogleCalendarCallback)
	r.Post(calendarSettingsPath+"/discover", s.handleCalendarDiscover)
	r.Post(calendarSettingsPath+"/discover-mail", s.handleCalendarMailDiscover)
	r.Post(calendarSettingsPath+"/connect", s.handleCalendarConnect)
	r.Post(calendarSettingsPath+"/defaults", s.handleCalendarDefaults)
	r.Post(calendarSettingsPath+"/event-defaults", s.handleCalendarEventDefaults)
	for _, action := range []string{"sync", "disconnect", "automation"} {
		r.Post(calendarSettingsPath+"/{id}/"+action, s.handleCalendarSourceAction(action))
	}
}

func (s *Server) calendarSettings(r *http.Request) calendarSettingsView {
	query := r.URL.Query()
	v := calendarSettingsView{
		Connect: query.Get("connect") == "1", Create: query.Get("create") == "1",
		GoogleConnect: query.Get("google") == "1", GoogleRedirectURL: s.googleCalendarRedirectURL(),
	}
	var err error
	v.Calendars, err = s.calendar.Calendars(r.Context())
	if err != nil {
		slog.Error("load calendar settings", "err", err)
		v.Error = "Couldn't load calendars."
		return v
	}
	for _, src := range v.Calendars {
		if src.CanAddEvents() {
			v.Writable = append(v.Writable, src)
		}
	}
	v.Identities = s.calendarIdentities()
	v.EventDefaults = s.calendarEventDefaults(v.Calendars, v.Identities)
	accounts := s.accounts()
	labels := make(map[string]string, len(accounts))
	origins := s.workspaceOrigins("calendar")
	var sources []calendarSourceView
	for i, src := range v.Calendars {
		origin := origins.find(src.ConnectionAccount, src.ConnectionHost, src.ConnectionLogin)
		sources = append(sources, calendarSourceView{Calendar: src, Color: src.ColorIndex(i), Origin: origin})
	}
	v.Groups = calendarSourceGroups(sources, accounts, origins)
	for _, account := range accounts {
		labels[account.Name] = account.DisplayLabel()
		if account.CalDAVEndpoint() != "" {
			v.MailAccounts = append(v.MailAccounts, calendarMailAccount{account.Name, account.DisplayLabel(), account.Email})
		}
		cal, err := s.calendar.DefaultCalendar(r.Context(), account.Name)
		if err != nil {
			slog.Error("load default calendar", "err", err)
			v.Error = "Couldn't load mailbox defaults."
			break
		}
		v.Defaults = append(v.Defaults, calendarMailboxDefault{account.Name, account.Email, cal.ID})
	}
	v.Management = s.calendarManagement(r, v.Calendars, labels)
	v.Email = s.calendarEmailSettings(r, v.Calendars)
	v.setResult(query.Get("result"))
	if ticket := query.Get("setup"); ticket != "" {
		if setup, ok := s.calendarSetup(r, ticket, false); ok {
			v.Ticket, v.Candidates = ticket, setup.candidates
		} else {
			v.Error = "The setup expired. Find your calendars again."
		}
	}
	return v
}
func (v *calendarSettingsView) setResult(result string) {
	switch result {
	case "connected":
		v.Notice = "Calendar connected. Events appear after the first sync."
	case "synced":
		v.Notice = "Calendar refreshed."
	case "disconnected":
		v.Notice = "Calendar disconnected."
	case "saved":
		v.Notice = "Calendar settings saved."
	case "email-invalid":
		v.Error = "Check the time, time zone, email addresses and calendar selection."
	case "expired":
		v.Error = "The setup expired. Find your calendars again."
	case "busy":
		v.Error = "Too many calendar setups are open. Close a setup or try again in five minutes."
	case "sync-error":
		v.Error = "Couldn't refresh the calendar. Check its connection details below."
	case "error":
		v.Error = "Couldn't save calendar settings."
	case "created":
		v.Notice = "Calendar created."
	case "renamed":
		v.Notice = "Calendar renamed."
	case "recolored":
		v.Notice = "Calendar color saved."
	case "shared":
		v.Notice = "Sharing permissions saved by the provider."
	case "manage-invalid":
		v.Error = "Check the name, color, or sharing details and try again."
	case "manage-read-only":
		v.Error = "Your calendar provider or account permissions don't allow this action."
	case "manage-unsupported":
		v.Error = "This action isn't available through this calendar connection. Check your provider's calendar settings."
	case "manage-error":
		v.Error = "Couldn't complete the calendar action. If you were creating a calendar, check your provider before trying again."
	case "google-credentials":
		v.Error = "Enter the Google OAuth client ID and secret to continue."
	case "google-denied":
		v.Error = "Google Calendar access was not granted."
	case "google-expired":
		v.Error = "The Google authorization request expired. Try connecting again."
	case "google-authorization":
		v.Error = "Couldn't authorize Google Calendar. Check the OAuth client and grant offline calendar access."
	case "google-connection":
		v.Error = "Couldn't find Google calendars. Check that CalDAV API is enabled and the app has calendar access."
	case "google-account":
		v.Error = "Choose the same Google Account to reconnect these calendars."
	case "google-reconnected":
		v.Notice = "Google Calendar reconnected. Sync will resume shortly."
	case "no-selection":
		v.Error = "Select at least one calendar."
	case "connect-error":
		v.Error = "Couldn't connect the selected calendars. Check the connection and try again."
	}
}

func (s *Server) calendarSetup(r *http.Request, token string, consume bool) (calendarSetupTicket, bool) {
	session, err := r.Cookie(auth.SessionCookie)
	if err != nil {
		return calendarSetupTicket{}, false
	}
	s.calendarSetupMu.Lock()
	defer s.calendarSetupMu.Unlock()
	ticket, ok := s.calendarSetups[token]
	if !ok || ticket.session != session.Value {
		return calendarSetupTicket{}, false
	}
	if consume {
		delete(s.calendarSetups, token)
	}
	return ticket, true
}

func (s *Server) handleCalendarDiscover(w http.ResponseWriter, r *http.Request) {
	input := calendar.Setup{
		Kind: r.PostFormValue("kind"), Name: strings.TrimSpace(r.PostFormValue("name")),
		URL: strings.TrimSpace(r.PostFormValue("url")), Username: strings.TrimSpace(r.PostFormValue("username")),
		Password: r.PostFormValue("password"),
	}
	s.discoverCalendarSettings(w, r, input, "")
}

func (s *Server) handleCalendarMailDiscover(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("mail_account")
	input, err := s.calendar.SetupFromMailAccount(name)
	if err != nil {
		view := s.calendarSettings(r)
		view.Error = "Choose a compatible Mail account or connect a calendar manually."
		s.renderCalendarDiscoveryError(w, r, view)
		return
	}
	s.discoverCalendarSettings(w, r, input, name)
}

func (s *Server) discoverCalendarSettings(w http.ResponseWriter, r *http.Request, input calendar.Setup, mailAccount string) {
	session, err := r.Cookie(auth.SessionCookie)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	candidates, err := s.calendar.Preview(ctx, input)
	if err != nil {
		if r.URL.Path == googleCalendarOAuthCallback {
			s.finishGoogleCalendar(w, r, 0, "google-connection")
			return
		}
		view := s.calendarSettings(r)
		view.MailAccount, view.ManualDiscovery = mailAccount, mailAccount == ""
		if mailAccount != "" {
			view.Error = "Couldn't find calendars for this Mail account. Check that calendar sync is enabled at your provider, or connect manually with a calendar app password."
		} else if errors.Is(err, calendar.ErrInvalid) {
			view.Error = err.Error()
		} else {
			view.Error = "Couldn't find calendars. Check the URL and credentials."
		}
		s.renderCalendarDiscoveryError(w, r, view)
		return
	}
	token := auth.NewToken()
	s.calendarSetupMu.Lock()
	if len(s.calendarSetups) >= 16 {
		s.calendarSetupMu.Unlock()
		s.finishCalendarSettings(w, r, url.Values{"connect": {"1"}}, "busy", true)
		return
	}
	s.calendarSetups[token] = calendarSetupTicket{input, candidates, session.Value}
	s.calendarSetupMu.Unlock()
	time.AfterFunc(5*time.Minute, func() {
		s.calendarSetupMu.Lock()
		defer s.calendarSetupMu.Unlock()
		delete(s.calendarSetups, token)
	})
	s.finishCalendarSettings(w, r, url.Values{"setup": {token}}, "", false)
}

func (s *Server) handleCalendarConnect(w http.ResponseWriter, r *http.Request) {
	token := r.PostFormValue("setup")
	if r.PostFormValue("cancel") == "1" {
		s.calendarSetup(r, token, true)
		s.finishCalendarSettings(w, r, nil, "", false)
		return
	}
	ticket, ok := s.calendarSetup(r, token, false)
	if !ok {
		s.finishCalendarSettings(w, r, url.Values{"connect": {"1"}}, "expired", false)
		return
	}
	paths := r.PostForm["calendar"]
	var err error
	if len(paths) == 0 {
		err = calendar.ErrInvalid
	} else {
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		_, err = s.calendar.Connect(ctx, ticket.setup, paths)
	}
	if err != nil {
		result := "connect-error"
		if len(paths) == 0 {
			result = "no-selection"
		}
		s.finishCalendarSettings(w, r, url.Values{"setup": {token}}, result, true)
		return
	}
	s.calendarSetup(r, token, true)
	s.finishCalendarSettings(w, r, nil, "connected", false)
}

func (s *Server) renderCalendarSettings(w http.ResponseWriter, r *http.Request, view calendarSettingsView) {
	if isWorkspaceSettingsRequest(r) {
		s.renderWorkspaceSettings(w, r, "calendar_settings_manager", view)
		return
	}
	data := s.settingsData(w, r)
	data["Section"] = "calendar"
	data["Page"] = *settingsSection("calendar")
	data["CalendarSettings"] = view
	s.renderRequest(w, r, "settings", data)
}

func (s *Server) renderCalendarDiscoveryError(w http.ResponseWriter, r *http.Request, view calendarSettingsView) {
	if isWorkspaceSettingsRequest(r) {
		s.renderWorkspaceSettingsFeedback(w, "", view.Error)
		return
	}
	view.Connect = true
	s.renderCalendarSettings(w, r, view)
}

func (s *Server) finishCalendarSettings(w http.ResponseWriter, r *http.Request, state url.Values, result string, feedbackOnly bool) {
	if next := workspaceSettingsResult(w, r, calendarSettingsPath, state, result, feedbackOnly); next != nil {
		if feedbackOnly {
			var view calendarSettingsView
			view.setResult(result)
			s.renderWorkspaceSettingsFeedback(w, view.Notice, view.Error)
			return
		}
		s.renderCalendarSettings(w, next, s.calendarSettings(next))
	}
}

func (s *Server) handleCalendarDefaults(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PostFormValue("calendar_id"), 10, 64)
	if err == nil {
		err = s.calendar.SetDefault(r.Context(), r.PostFormValue("account"), id)
	}
	if err != nil {
		s.finishCalendarSettings(w, r, nil, "error", true)
		return
	}
	s.finishCalendarSettings(w, r, nil, "saved", true)
}

func (s *Server) handleCalendarEventDefaults(w http.ResponseWriter, r *http.Request) {
	var defaults calendarEventDefaults
	id := r.PostFormValue("calendar")
	if id != "" {
		value, err := strconv.ParseInt(id, 10, 64)
		source, lookupErr := s.calendar.Calendar(r.Context(), value)
		if err != nil || lookupErr != nil || !source.CanAddEvents() {
			s.finishCalendarSettings(w, r, nil, "error", true)
			return
		}
		defaults.CalendarID = value
	}
	if address := r.PostFormValue("identity"); address != "" {
		if _, ok := s.accountForAddress(address); !ok {
			s.finishCalendarSettings(w, r, nil, "error", true)
			return
		}
		defaults.Identity = address
	}
	encoded, err := json.Marshal(defaults)
	if err == nil {
		err = s.store.SetSetting(calendarEventDefaultsSetting, string(encoded))
	}
	if err != nil {
		slog.Error("save calendar event defaults", "err", err)
		s.finishCalendarSettings(w, r, nil, "error", true)
		return
	}
	s.finishCalendarSettings(w, r, nil, "saved", true)
}

func (s *Server) handleCalendarSourceAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
		result := "error"
		state := url.Values{}
		if err == nil {
			state.Set("manage", strconv.FormatInt(id, 10))
			switch action {
			case "sync":
				err = s.calendar.Sync(r.Context(), id)
				result = "synced"
				if err != nil {
					result = "sync-error"
				}
			case "disconnect":
				if r.PostFormValue("confirm") == "1" {
					err = s.calendar.Disconnect(r.Context(), id)
					result = "disconnected"
					if err == nil {
						state.Del("manage")
					}
				}
			case "automation":
				err = s.calendar.SetAutomation(r.Context(), id, r.PostFormValue("automation") == "1")
				result = "saved"
			}
		}
		if err != nil && result != "sync-error" {
			result = "error"
		}
		s.finishCalendarSettings(w, r, state, result, false)
	}
}
