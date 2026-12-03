// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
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
	Account, Days               string
	Address, Channels           string
	EmailDelivery, PushDelivery string
	Email, Push, Unavailable    bool
}

type calendarReminderView struct {
	FormID     string
	Rows       []calendarReminderRow
	SavedCount int
	Mailboxes  []calendarReminderMailbox
	MaxDays    int
	MaxRows    int
	Inherited  bool
	CanInherit bool
	PushReady  bool
	Available  bool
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

func (s *Server) reminderFields(ctx context.Context, event *calendar.Event) calendarReminderView {
	view := calendarReminderView{
		Mailboxes: s.calendarReminderMailboxes(), MaxDays: calendar.MaxReminderDays, MaxRows: calendar.MaxReminders,
		Available: event == nil || (!event.Cancelled && event.Response != "declined"),
		PushReady: s.store.HasPushSubs(ctx),
	}
	if event != nil {
		view.CanInherit = event.SeriesID != 0 && event.Occurrence != ""
	}
	return view
}

func calendarReminderRows(prefs []calendar.Reminder, mailboxes []calendarReminderMailbox) []calendarReminderRow {
	var rows []calendarReminderRow
	for _, pref := range prefs {
		row := calendarReminderRow{
			Account: pref.Account, Days: strconv.Itoa(pref.Days), Address: pref.Recipient,
			Email: pref.SendsEmail(), Push: pref.Push, Unavailable: pref.SendsEmail(),
		}
		switch {
		case row.Email && row.Push:
			row.Channels = "both"
		case row.Email:
			row.Channels = "email"
		default:
			row.Channels = "push"
		}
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
	accounts, days, channels := form["reminder_account"], form["reminder_days"], form["reminder_channels"]
	rows := make([]calendarReminderRow, min(len(accounts), len(days), calendar.MaxReminders))
	for i := range rows {
		channel := "email"
		if i < len(channels) {
			channel = channels[i]
		}
		row := calendarReminderRow{
			Days: days[i], Channels: channel, Email: channel == "email" || channel == "both",
			Push: channel == "push" || channel == "both",
		}
		if row.Email {
			row.Account = accounts[i]
		}
		rows[i] = row
	}
	return rows
}

func calendarReminderUpdate(form url.Values, timeZone string) (calendar.ReminderUpdate, error) {
	if form.Get("reminder_inherit") == "1" {
		return calendar.ReminderUpdate{Inherit: true}, nil
	}
	accounts, days, channels := form["reminder_account"], form["reminder_days"], form["reminder_channels"]
	if len(accounts) != len(days) || len(accounts) > calendar.MaxReminders || (len(channels) != 0 && len(channels) != len(days)) {
		return calendar.ReminderUpdate{}, fmt.Errorf("%w: choose up to %d reminders", calendar.ErrInvalid, calendar.MaxReminders)
	}
	var update calendar.ReminderUpdate
	for _, row := range readCalendarReminderRows(form) {
		before, err := strconv.Atoi(strings.TrimSpace(row.Days))
		if err != nil || before < 1 || before > calendar.MaxReminderDays {
			return calendar.ReminderUpdate{}, fmt.Errorf("%w: enter between 1 and %d days for a reminder", calendar.ErrInvalid, calendar.MaxReminderDays)
		}
		if !row.Email && !row.Push {
			return calendar.ReminderUpdate{}, fmt.Errorf("%w: choose Email or Push for each reminder", calendar.ErrInvalid)
		}
		if row.Email && row.Account == "" {
			return calendar.ReminderUpdate{}, fmt.Errorf("%w: choose a mailbox for each email reminder", calendar.ErrInvalid)
		}
		update.Reminders = append(update.Reminders, calendar.Reminder{Account: row.Account, Days: before, TimeZone: timeZone, Push: row.Push})
	}
	return update, nil
}

func (s *Server) calendarEventReminder(r *http.Request, q calendarQuery, event calendar.Event) *calendarEventReminderView {
	prefs, inherited, err := s.calendar.EventReminders(r.Context(), event)
	if err != nil {
		slog.Warn("load calendar reminders", "event", event.ID, "err", err)
		return nil
	}
	view := &calendarEventReminderView{
		calendarReminderView: s.reminderFields(r.Context(), &event),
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
			if pref.SendsEmail() {
				view.Rows[i].EmailDelivery, err = s.calendar.EventReminderDelivery(r.Context(), event, pref, false)
				if err != nil {
					slog.Warn("load calendar email reminder delivery", "event", event.ID, "err", err)
				}
			}
			if pref.Push {
				view.Rows[i].PushDelivery, err = s.calendar.EventReminderDelivery(r.Context(), event, pref, true)
				if err != nil {
					slog.Warn("load calendar push reminder delivery", "event", event.ID, "err", err)
				}
			}
		}
	}
	view.Open = r.URL.Query().Get("email_reminder") == "1" || view.Notice != "" || reminderPost
	return view
}

func calendarReminderNotice(notice string) string {
	switch notice {
	case "reminder-saved":
		return "Reminders saved."
	case "reminder-removed":
		return "Reminders removed."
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

func (s *Server) handleCalendarReminder(w http.ResponseWriter, r *http.Request) {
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
	var update calendar.ReminderUpdate
	switch r.PostFormValue("reminder_action") {
	case "save":
		update, err = calendarReminderUpdate(r.PostForm, q.displayLocation().String())
	case "remove":
	default:
		err = fmt.Errorf("%w: choose a reminder action", calendar.ErrInvalid)
	}
	if err == nil {
		revision, _ := strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
		err = s.calendar.SetEventReminders(r.Context(), event.ID, q.Occurrence, revision, update)
	}
	if err != nil {
		status, problem := calendarError(err, "Couldn’t update these reminders.")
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
	values := make([][]string, 0, len(rows))
	for _, row := range rows {
		value := []string{row.Account, row.Days}
		if row.Channels != "email" {
			value = append(value, row.Channels)
		}
		values = append(values, value)
	}
	data, _ := json.Marshal(values)
	return string(data)
}

func (s *Server) prepareCalendarEditorReminder(r *http.Request, editor *calendarEditor, event *calendar.Event) {
	view := &editor.Reminder
	fields := s.reminderFields(r.Context(), event)
	view.Mailboxes, view.MaxDays, view.MaxRows, view.Available = fields.Mailboxes, fields.MaxDays, fields.MaxRows, fields.Available
	view.PushReady = fields.PushReady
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
	prefs, inherited, err := s.calendar.EventReminders(r.Context(), *event)
	if err != nil {
		slog.Warn("load calendar editor reminders", "event", event.ID, "err", err)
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

func calendarEditorReminder(r *http.Request, editor calendarEditor, timeZone string) (*calendar.ReminderUpdate, error) {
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
