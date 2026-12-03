// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/mattmezza/mimux/internal/calendar"
)

const (
	calendarPrivateReminderForm = "calendar-private-reminders"
	calendarDetailReminderForm  = "calendar-detail-reminders"
	calendarEditorReminderID    = "calendar-editor-reminder"
	calendarDetailReminderID    = "calendar-event-reminder"
	calendarMailReminderForm    = "calendar-mail-reminders"
	calendarMailReminderID      = "calendar-mail-reminder"
)

type calendarReminderMailbox struct {
	Account, Address, Label string
}

type calendarReminderRow struct {
	Account, Days string
	Address       string
	Delivery      string
	Unavailable   bool
}

type calendarReminderView struct {
	FormID      string
	Rows        []calendarReminderRow
	SavedCount  int
	Mailboxes   []calendarReminderMailbox
	MaxDays     int
	MaxRows     int
	Inherited   bool
	CanInherit  bool
	Unavailable bool
	Available   bool
}

type calendarEventReminderView struct {
	calendarReminderView
	Action, Notice string
	Open           bool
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

func (s *Server) reminderFields(event *calendar.Event) calendarReminderView {
	view := calendarReminderView{
		Mailboxes: s.calendarReminderMailboxes(), MaxDays: calendar.MaxReminderDays, MaxRows: calendar.MaxEmailReminders,
		Available: event == nil || (!event.Cancelled && event.Response != "declined"),
	}
	if event != nil {
		view.CanInherit = event.SeriesID != 0 && event.Occurrence != ""
	}
	return view
}

func calendarReminderRows(prefs []calendar.EmailReminder, mailboxes []calendarReminderMailbox) []calendarReminderRow {
	var rows []calendarReminderRow
	for _, pref := range prefs {
		row := calendarReminderRow{Account: pref.Account, Days: strconv.Itoa(pref.Days), Address: pref.Recipient, Unavailable: true}
		for _, mailbox := range mailboxes {
			if mailbox.Account == pref.Account && strings.EqualFold(mailbox.Address, pref.Recipient) {
				row.Unavailable = false
				break
			}
		}
		if row.Unavailable {
			row.Account = ""
		}
		rows = append(rows, row)
	}
	return rows
}

func readCalendarReminderRows(form url.Values) []calendarReminderRow {
	accounts, days := form["reminder_account"], form["reminder_days"]
	rows := make([]calendarReminderRow, min(len(accounts), len(days), calendar.MaxEmailReminders))
	for i := range rows {
		rows[i] = calendarReminderRow{Account: accounts[i], Days: days[i]}
	}
	return rows
}

func calendarReminderUpdate(form url.Values, timeZone string) (calendar.EmailReminderUpdate, error) {
	if form.Get("reminder_inherit") == "1" {
		return calendar.EmailReminderUpdate{Inherit: true}, nil
	}
	accounts, days := form["reminder_account"], form["reminder_days"]
	if len(accounts) != len(days) || len(accounts) > calendar.MaxEmailReminders {
		return calendar.EmailReminderUpdate{}, fmt.Errorf("%w: choose up to %d email reminders", calendar.ErrInvalid, calendar.MaxEmailReminders)
	}
	update := calendar.EmailReminderUpdate{Reminders: make([]calendar.EmailReminder, len(accounts))}
	for i, account := range accounts {
		before, err := strconv.Atoi(strings.TrimSpace(days[i]))
		if err != nil || before < 1 || before > calendar.MaxReminderDays {
			return calendar.EmailReminderUpdate{}, fmt.Errorf("%w: enter between 1 and %d days for an email reminder", calendar.ErrInvalid, calendar.MaxReminderDays)
		}
		if account == "" {
			return calendar.EmailReminderUpdate{}, fmt.Errorf("%w: choose a mailbox for each email reminder", calendar.ErrInvalid)
		}
		update.Reminders[i] = calendar.EmailReminder{Account: account, Days: before, TimeZone: timeZone}
	}
	return update, nil
}

func (s *Server) calendarEventReminder(r *http.Request, q calendarQuery, event calendar.Event) *calendarEventReminderView {
	prefs, inherited, err := s.calendar.EventEmailReminders(r.Context(), event)
	if err != nil {
		slog.Warn("load calendar email reminders", "event", event.ID, "err", err)
		return nil
	}
	view := &calendarEventReminderView{
		calendarReminderView: s.reminderFields(&event),
		Action:               q.eventURL(event.ID, "/reminder", q.Occurrence),
	}
	view.FormID = calendarDetailReminderForm
	if !view.Available && len(prefs) == 0 {
		return nil
	}
	view.Inherited = inherited
	view.Rows = calendarReminderRows(prefs, view.Mailboxes)
	view.SavedCount = len(prefs)
	reminderPost := r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reminder")
	view.Notice = calendarReminderNotice(r.URL.Query().Get("notice"))
	if reminderPost && view.Notice == "" && r.PostForm.Get("reminder_action") == "save" {
		view.Rows = readCalendarReminderRows(r.PostForm)
		view.Inherited = r.PostForm.Get("reminder_inherit") == "1"
	} else {
		for i, pref := range prefs {
			view.Rows[i].Delivery, err = s.calendar.EventEmailReminderDelivery(r.Context(), event, pref)
			if err != nil {
				slog.Warn("load calendar email reminder delivery", "event", event.ID, "err", err)
			}
		}
	}
	view.Open = r.URL.Query().Get("email_reminder") == "1" || view.Notice != "" || reminderPost
	return view
}

func calendarReminderNotice(notice string) string {
	switch notice {
	case "reminder-saved":
		return "Email reminders saved."
	case "reminder-removed":
		return "Email reminders removed."
	case "reminder-inherited":
		return "Using the series reminders."
	default:
		return ""
	}
}

func (s *Server) renderCalendarReminderSection(w http.ResponseWriter, view *calendarEventReminderView, sectionID string, status int, problem string) {
	if view == nil {
		view = &calendarEventReminderView{}
	}
	view.FormID = calendarDetailReminderForm
	switch sectionID {
	case calendarEditorReminderID:
		view.FormID = calendarPrivateReminderForm
	case calendarMailReminderID:
		view.FormID = calendarMailReminderForm
	}
	w.Header().Add("Vary", "HX-Request, HX-Target")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("HX-Push-Url", "false")
	if status != http.StatusOK {
		w.Header().Set("X-Workspace-Swap", "true")
		w.WriteHeader(status)
	}
	s.renderPartial(w, "calendar_reminder_section", map[string]any{
		"Reminder": view, "ID": sectionID, "Open": true, "Error": problem,
	})
}

func (s *Server) handleCalendarEmailReminder(w http.ResponseWriter, r *http.Request) {
	q := s.calendarQueryFor(r)
	private := r.PostFormValue("reminder_editor") == "1"
	sectionID := calendarDetailReminderID
	if private {
		sectionID = calendarEditorReminderID
	} else if r.Header.Get("HX-Target") == calendarMailReminderID {
		sectionID = calendarMailReminderID
	}
	fragment := r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == sectionID
	event, err := s.calendarEventFor(r)
	if err != nil {
		status, problem := calendarError(err, "Couldn’t load this event.")
		if fragment {
			s.renderCalendarReminderSection(w, nil, sectionID, status, problem)
			return
		}
		s.renderCalendarPage(w, r, q, nil, nil, false, status, problem)
		return
	}
	var update calendar.EmailReminderUpdate
	switch r.PostFormValue("reminder_action") {
	case "save":
		update, err = calendarReminderUpdate(r.PostForm, q.displayLocation().String())
	case "remove":
	default:
		err = fmt.Errorf("%w: choose a reminder action", calendar.ErrInvalid)
	}
	if err == nil {
		revision, _ := strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
		err = s.calendar.SetEventEmailReminders(r.Context(), event.ID, q.Occurrence, revision, update)
	}
	if err != nil {
		status, problem := calendarError(err, "Couldn’t update these email reminders.")
		if fragment {
			s.renderCalendarReminderSection(w, s.calendarEventReminder(r, q, event), sectionID, status, problem)
			return
		}
		s.renderCalendarPage(w, r, q, &event, nil, false, status, problem)
		return
	}

	notice := "reminder-saved"
	if update.Inherit {
		notice = "reminder-inherited"
	} else if len(update.Reminders) == 0 {
		notice = "reminder-removed"
	}
	suffix := ""
	if private {
		suffix = "/edit"
	}
	location, _ := url.Parse(q.eventURL(event.ID, suffix, q.Occurrence))
	query := location.Query()
	query.Set("notice", notice)
	location.RawQuery = query.Encode()
	renderRequest := r.Clone(r.Context())
	renderRequest.URL.RawQuery = location.RawQuery
	if fragment {
		s.renderCalendarReminderSection(w, s.calendarEventReminder(renderRequest, q, event), sectionID, http.StatusOK, "")
		return
	}
	if calendarFragment(r) != calendarOverlayTemplate {
		http.Redirect(w, r, location.String(), http.StatusSeeOther) //nolint:gosec
		return
	}
	w.Header().Set("HX-Push-Url", "false")
	s.renderCalendarPage(w, renderRequest, q, &event, nil, false, http.StatusOK, "")
}

type calendarEditorReminderView struct {
	calendarReminderView
	Original, Action, Notice string
}

func calendarReminderSignature(inherited bool, rows []calendarReminderRow) string {
	if inherited {
		return "inherit"
	}
	values := make([][2]string, 0, len(rows))
	for _, row := range rows {
		values = append(values, [2]string{row.Account, row.Days})
	}
	data, _ := json.Marshal(values)
	return string(data)
}

func (s *Server) prepareCalendarEditorReminder(r *http.Request, editor *calendarEditor, event *calendar.Event) {
	view := &editor.Reminder
	fields := s.reminderFields(event)
	view.Mailboxes, view.MaxDays, view.MaxRows, view.Available = fields.Mailboxes, fields.MaxDays, fields.MaxRows, fields.Available
	if editor.Editing {
		view.FormID = calendarPrivateReminderForm
		view.Notice = calendarReminderNotice(r.URL.Query().Get("notice"))
		// The private form's controls are absent from an event save. Reload
		// them from the event when the editor rerenders a validation error.
		if event == nil {
			if saved, err := s.calendarEventFor(r); err == nil {
				event = &saved
			}
		}
	}
	if event == nil || (r.Method != http.MethodGet && view.FormID == "") {
		return
	}
	prefs, inherited, err := s.calendar.EventEmailReminders(r.Context(), *event)
	if err != nil {
		slog.Warn("load calendar editor email reminders", "event", event.ID, "err", err)
		return
	}
	view.Rows = calendarReminderRows(prefs, view.Mailboxes)
	view.SavedCount = len(prefs)
	view.Inherited = inherited
	view.Original = calendarReminderSignature(inherited, view.Rows)
}

func readCalendarEditorReminder(r *http.Request, view *calendarEditorReminderView) {
	view.Rows = readCalendarReminderRows(r.PostForm)
	view.Inherited = r.PostForm.Get("reminder_inherit") == "1"
	view.Original = r.PostForm.Get("reminder_original")
}

func calendarEditorReminder(r *http.Request, editor calendarEditor, timeZone string) (*calendar.EmailReminderUpdate, error) {
	original, included := r.PostForm["reminder_original"]
	if !included {
		return nil, nil
	}
	view := editor.Reminder
	if original[0] == calendarReminderSignature(view.Inherited, view.Rows) {
		return nil, nil
	}
	update, err := calendarReminderUpdate(r.PostForm, timeZone)
	return &update, err
}
