// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/calendar"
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
	Defaults              []calendarMailboxDefault
	EventDefaults         calendarEventDefaults
	Identities            []calendarIdentityView
	MailAccounts          []calendarMailAccount
	MailAccountLabels     map[string]string
	MailAccount           string
	ManualDiscovery       bool
	Candidates            []calendar.DiscoveredCalendar
	Ticket, Error, Notice string
	Management            calendarManagementView
}

type calendarEventDefaults = store.CalendarEventDefaults

func (s *Server) calendarIdentities() []calendarIdentityView {
	var usable []calendarIdentityView
	for _, id := range identities(s.accounts()) {
		if id.Address != "" {
			usable = append(usable, calendarIdentityView{Address: id.Address, Label: id.Name})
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
		if !source.Writable {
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
	var v calendarSettingsView
	var err error
	v.Calendars, err = s.calendar.Calendars(r.Context())
	if err != nil {
		slog.Error("load calendar settings", "err", err)
		v.Error = "Couldn't load calendars."
		return v
	}
	for _, src := range v.Calendars {
		if src.Writable {
			v.Writable = append(v.Writable, src)
		}
	}
	v.Identities = s.calendarIdentities()
	v.EventDefaults = s.calendarEventDefaults(v.Calendars, v.Identities)
	v.MailAccountLabels = make(map[string]string)
	for _, account := range s.accounts() {
		v.MailAccountLabels[account.Name] = account.DisplayLabel()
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
	v.Management = s.calendarManagement(r, v.Calendars, v.MailAccountLabels)
	switch r.URL.Query().Get("result") {
	case "connected":
		v.Notice = "Calendar connected. Events appear after the first sync."
	case "synced":
		v.Notice = "Calendar refreshed."
	case "disconnected":
		v.Notice = "Calendar disconnected."
	case "saved":
		v.Notice = "Calendar settings saved."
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
	}
	if ticket := r.URL.Query().Get("setup"); ticket != "" {
		if setup, ok := s.calendarSetup(r, ticket, false); ok {
			v.Ticket, v.Candidates = ticket, setup.candidates
		} else {
			v.Error = "The setup expired. Find your calendars again."
		}
	}
	return v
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
		s.renderCalendarSettings(w, r, view)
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
		view := s.calendarSettings(r)
		view.MailAccount, view.ManualDiscovery = mailAccount, mailAccount == ""
		if mailAccount != "" {
			view.Error = "Couldn't find calendars for this Mail account. Check that calendar sync is enabled at your provider, or connect manually with a calendar app password."
		} else if errors.Is(err, calendar.ErrInvalid) {
			view.Error = err.Error()
		} else {
			view.Error = "Couldn't find calendars. Check the URL and credentials."
		}
		s.renderCalendarSettings(w, r, view)
		return
	}
	token := auth.NewToken()
	s.calendarSetupMu.Lock()
	if len(s.calendarSetups) >= 16 {
		s.calendarSetupMu.Unlock()
		redirectCalendarSettings(w, r, "busy")
		return
	}
	s.calendarSetups[token] = calendarSetupTicket{input, candidates, session.Value}
	s.calendarSetupMu.Unlock()
	time.AfterFunc(5*time.Minute, func() {
		s.calendarSetupMu.Lock()
		defer s.calendarSetupMu.Unlock()
		delete(s.calendarSetups, token)
	})
	http.Redirect(w, r, calendarSettingsPath+"?setup="+token, http.StatusSeeOther)
}

func (s *Server) handleCalendarConnect(w http.ResponseWriter, r *http.Request) {
	token := r.PostFormValue("setup")
	if r.PostFormValue("cancel") == "1" {
		s.calendarSetup(r, token, true)
		http.Redirect(w, r, calendarSettingsPath, http.StatusSeeOther)
		return
	}
	ticket, ok := s.calendarSetup(r, token, false)
	if !ok {
		redirectCalendarSettings(w, r, "expired")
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
		view := s.calendarSettings(r)
		view.Ticket, view.Candidates = token, ticket.candidates
		view.Error = "Couldn't connect the selected calendars. Check the connection and try again."
		if len(paths) == 0 {
			view.Error = "Select at least one of the calendars below."
		}
		s.renderCalendarSettings(w, r, view)
		return
	}
	s.calendarSetup(r, token, true)
	redirectCalendarSettings(w, r, "connected")
}

func (s *Server) renderCalendarSettings(w http.ResponseWriter, r *http.Request, view calendarSettingsView) {
	data := s.settingsData(w, r)
	data["Section"] = "calendar"
	data["Page"] = *settingsSection("calendar")
	data["CalendarSettings"] = view
	s.renderRequest(w, r, "settings", data)
}

func (s *Server) handleCalendarDefaults(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PostFormValue("calendar_id"), 10, 64)
	if err == nil {
		err = s.calendar.SetDefault(r.Context(), r.PostFormValue("account"), id)
	}
	if err != nil {
		redirectCalendarSettings(w, r, "error")
		return
	}
	redirectCalendarSettings(w, r, "saved")
}

func (s *Server) handleCalendarEventDefaults(w http.ResponseWriter, r *http.Request) {
	var defaults calendarEventDefaults
	id := r.PostFormValue("calendar")
	if id != "" {
		value, err := strconv.ParseInt(id, 10, 64)
		source, lookupErr := s.calendar.Calendar(r.Context(), value)
		if err != nil || lookupErr != nil || !source.Writable {
			redirectCalendarSettings(w, r, "error")
			return
		}
		defaults.CalendarID = value
	}
	if address := r.PostFormValue("identity"); address != "" {
		if _, ok := s.accountForAddress(address); !ok {
			redirectCalendarSettings(w, r, "error")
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
		redirectCalendarSettings(w, r, "error")
		return
	}
	redirectCalendarSettings(w, r, "saved")
}

func (s *Server) handleCalendarSourceAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
		result := "error"
		if err == nil {
			switch action {
			case "sync":
				err = s.calendar.Sync(r.Context(), id)
				result = "synced"
				if err != nil {
					redirectCalendarSettings(w, r, "sync-error")
					return
				}
			case "disconnect":
				if r.PostFormValue("confirm") == "1" {
					err = s.calendar.Disconnect(r.Context(), id)
					result = "disconnected"
				}
			case "automation":
				err = s.calendar.SetAutomation(r.Context(), id, r.PostFormValue("automation") == "1")
				result = "saved"
			}
		}
		if err != nil {
			result = "error"
		}
		redirectCalendarSettings(w, r, result)
	}
}

func redirectCalendarSettings(w http.ResponseWriter, r *http.Request, result string) {
	http.Redirect(w, r, calendarSettingsPath+"?result="+result, http.StatusSeeOther)
}
