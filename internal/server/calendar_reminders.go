// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/mattmezza/mimux/internal/calendar"
)

type calendarReminderMailbox struct {
	Account, Address, Label string
}

type calendarReminderView struct {
	Account, Days string
	Mailboxes     []calendarReminderMailbox
	MaxDays       int
}

type calendarEventReminderView struct {
	calendarReminderView
	Action, Notice, Delivery string
	Configured               bool
	Available                bool
	CanInherit               bool
	Inherited                bool
	MissingMailbox           bool
	Open                     bool
}

func (s *Server) calendarReminderMailboxes() []calendarReminderMailbox {
	var list []calendarReminderMailbox
	for _, account := range s.accounts() {
		if account.Email != "" {
			list = append(list, calendarReminderMailbox{account.Name, account.Email, account.DisplayLabel()})
		}
	}
	return list
}

func (s *Server) calendarEventReminder(r *http.Request, q calendarQuery, event calendar.Event) *calendarEventReminderView {
	pref, inherited, err := s.calendar.EventEmailReminder(r.Context(), event)
	if err != nil {
		slog.Warn("load calendar email reminder", "event", event.ID, "err", err)
		return nil
	}
	view := &calendarEventReminderView{
		calendarReminderView: calendarReminderView{
			Account: pref.Account, Days: "1", Mailboxes: s.calendarReminderMailboxes(), MaxDays: calendar.MaxReminderDays,
		},
		Action: q.eventURL(event.ID, "/reminder", q.Occurrence), Configured: pref.Days > 0,
		Available:  !event.Cancelled && event.Response != "declined",
		CanInherit: event.SeriesID != 0 && event.Occurrence != "", Inherited: inherited,
	}
	if !view.Available && !view.Configured {
		return nil
	}
	if view.Configured {
		view.Days = strconv.Itoa(pref.Days)
		view.Delivery, err = s.calendar.EventEmailReminderDelivery(r.Context(), event, pref)
		if err != nil {
			slog.Warn("load calendar email reminder delivery", "event", event.ID, "err", err)
		}
		view.MissingMailbox = true
		for _, mailbox := range view.Mailboxes {
			if mailbox.Account == pref.Account && strings.EqualFold(mailbox.Address, pref.Recipient) {
				view.MissingMailbox = false
				break
			}
		}
	}
	if view.Account == "" {
		view.Account = event.MailAccount
	}
	switch r.URL.Query().Get("notice") {
	case "reminder-saved":
		view.Notice = "Email reminder saved."
	case "reminder-removed":
		view.Notice = "Email reminder removed."
	case "reminder-inherited":
		view.Notice = "Using the series reminder."
	}
	view.Open = r.URL.Query().Get("email_reminder") == "1" || view.Notice != "" || (r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reminder"))
	return view
}

func calendarReminderForm(account, days, timeZone string) (calendar.EmailReminder, error) {
	lead, err := strconv.Atoi(strings.TrimSpace(days))
	if err != nil || lead < 1 || lead > calendar.MaxReminderDays {
		return calendar.EmailReminder{}, fmt.Errorf("%w: enter between 1 and %d days for the email reminder", calendar.ErrInvalid, calendar.MaxReminderDays)
	}
	if account == "" {
		return calendar.EmailReminder{}, fmt.Errorf("%w: choose a mailbox for the email reminder", calendar.ErrInvalid)
	}
	return calendar.EmailReminder{Account: account, Days: lead, TimeZone: timeZone}, nil
}

func (s *Server) handleCalendarEmailReminder(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	event, err := s.calendarEventFor(r)
	if err != nil {
		status, problem := calendarError(err, "Couldn’t load this event.")
		s.renderCalendarPage(w, r, q, nil, nil, false, status, problem)
		return
	}
	var pref calendar.EmailReminder
	var notice string
	switch r.PostFormValue("reminder_action") {
	case "save":
		pref, err = calendarReminderForm(r.PostFormValue("reminder_account"), r.PostFormValue("reminder_days"), q.displayLocation().String())
		notice = "reminder-saved"
	case "remove":
		notice = "reminder-removed"
	case "inherit":
		pref.Days = -1
		notice = "reminder-inherited"
	default:
		err = fmt.Errorf("%w: choose a reminder action", calendar.ErrInvalid)
	}
	if err == nil {
		var revision int64
		revision, _ = strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
		err = s.calendar.SetEventEmailReminder(r.Context(), event.ID, q.Occurrence, revision, pref)
	}
	if err != nil {
		status, problem := calendarError(err, "Couldn’t update this email reminder.")
		s.renderCalendarPage(w, r, q, &event, nil, false, status, problem)
		return
	}

	// eventURL uses a same-origin Calendar route and encodes its query values.
	location, _ := url.Parse(q.eventURL(event.ID, "", q.Occurrence))
	query := location.Query()
	query.Set("notice", notice)
	location.RawQuery = query.Encode()
	if calendarFragment(r) != calendarOverlayTemplate {
		http.Redirect(w, r, location.String(), http.StatusSeeOther) //nolint:gosec
		return
	}
	w.Header().Set("HX-Push-Url", "false")
	renderRequest := r.Clone(r.Context())
	renderRequest.URL.RawQuery = location.RawQuery
	s.renderCalendarPage(w, renderRequest, q, &event, nil, false, http.StatusOK, "")
}

type calendarEditorReminderView struct {
	calendarReminderView
	Choice, OriginalChoice, OriginalDays string
	ManageURL                            string
	CanInherit                           bool
}

func (s *Server) prepareCalendarEditorReminder(r *http.Request, editor *calendarEditor, event *calendar.Event) {
	view := &editor.Reminder
	view.Mailboxes = s.calendarReminderMailboxes()
	view.MaxDays = calendar.MaxReminderDays
	if editor.Editing && editor.ProviderSchedules && editor.HasExistingGuests {
		location, _ := url.Parse(editor.DetailURL)
		query := location.Query()
		query.Set("email_reminder", "1")
		location.RawQuery = query.Encode()
		view.ManageURL = location.String()
		return
	}
	if event == nil || r.Method != http.MethodGet {
		return
	}
	pref, inherited, err := s.calendar.EventEmailReminder(r.Context(), *event)
	if err != nil {
		slog.Warn("load calendar editor email reminder", "event", event.ID, "err", err)
		view.Choice, view.OriginalChoice, view.OriginalDays = "keep", "keep", view.Days
		return
	}
	if inherited {
		view.Choice = "inherit"
	}
	if pref.Days > 0 {
		view.Days = strconv.Itoa(pref.Days)
		if !inherited {
			view.Choice = "keep"
			for _, mailbox := range view.Mailboxes {
				if mailbox.Account == pref.Account && strings.EqualFold(mailbox.Address, pref.Recipient) {
					view.Choice = "account:" + mailbox.Account
					break
				}
			}
		}
	}
	view.OriginalChoice, view.OriginalDays = view.Choice, view.Days
}

func readCalendarEditorReminder(r *http.Request, view *calendarEditorReminderView) {
	if r.PostForm.Has("reminder_days") {
		view.Days = r.PostForm.Get("reminder_days")
	}
	view.Account = r.PostForm.Get("reminder_account")
	view.Choice = r.PostForm.Get("reminder_choice")
	view.OriginalChoice = r.PostForm.Get("reminder_original_choice")
	view.OriginalDays = r.PostForm.Get("reminder_original_days")
}

func calendarEditorReminder(editor calendarEditor, timeZone string) (*calendar.EmailReminder, error) {
	view := editor.Reminder
	if !editor.Editing {
		if view.Account == "" {
			return nil, nil
		}
		pref, err := calendarReminderForm(view.Account, view.Days, timeZone)
		return &pref, err
	}
	if view.Choice == view.OriginalChoice && (view.Days == view.OriginalDays || !strings.HasPrefix(view.Choice, "account:")) {
		return nil, nil
	}
	switch view.Choice {
	case "":
		return &calendar.EmailReminder{}, nil
	case "inherit":
		return &calendar.EmailReminder{Days: -1}, nil
	case "keep":
		return nil, nil
	}
	account, valid := strings.CutPrefix(view.Choice, "account:")
	if !valid {
		return nil, fmt.Errorf("%w: choose a reminder action", calendar.ErrInvalid)
	}
	pref, err := calendarReminderForm(account, view.Days, timeZone)
	return &pref, err
}
