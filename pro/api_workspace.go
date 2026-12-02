//go:build pro

// SPDX-License-Identifier: LicenseRef-Elastic-2.0

package pro

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/contacts"
	"github.com/mattmezza/mimux/internal/store"
)

const (
	calendarRead   = "calendar:read"
	calendarWrite  = "calendar:write"
	calendarRSVP   = "calendar:rsvp"
	calendarInvite = "calendar:invite"
	peopleRead     = "people:read"
	peopleWrite    = "people:write"
)

var errWorkspaceUnavailable = errors.New("workspace service unavailable")

type missingWorkspaceScope string

func (scope missingWorkspaceScope) Error() string {
	return "This token is missing the " + string(scope) + " scope."
}

func workspaceFailure(err error) (int, string, string) {
	var permission missingWorkspaceScope
	switch {
	case errors.As(err, &permission):
		return http.StatusForbidden, "insufficient_scope", permission.Error()
	case errors.Is(err, calendar.ErrNotFound), errors.Is(err, contacts.ErrNotFound):
		return http.StatusNotFound, "not_found", "No accessible resource with that ID."
	case errors.Is(err, calendar.ErrReadOnly), errors.Is(err, contacts.ErrReadOnly),
		errors.Is(err, calendar.ErrNoWritableCalendar), errors.Is(err, contacts.ErrNoWritableBook):
		return http.StatusForbidden, "read_only", "This resource is read-only."
	case errors.Is(err, calendar.ErrConflict), errors.Is(err, contacts.ErrConflict):
		return http.StatusConflict, "conflict", "The resource changed. Read it again before retrying."
	case errors.Is(err, contacts.ErrVersionUnavailable):
		return http.StatusBadGateway, "provider_error", "The CardDAV provider did not supply a version for this contact. Sync the address book and try again."
	case errors.Is(err, calendar.ErrInvalid), errors.Is(err, contacts.ErrInvalid):
		if _, reason, ok := strings.Cut(err.Error(), ": "); ok {
			return http.StatusBadRequest, "invalid_request", reason
		}
		return http.StatusBadRequest, "invalid_request", "Check the fields and try again."
	case errors.Is(err, errWorkspaceUnavailable):
		return http.StatusServiceUnavailable, "unavailable", "The workspace service is unavailable."
	default:
		slog.Warn("workspace request failed", "error", err)
		return http.StatusInternalServerError, "internal", "The workspace request could not be completed."
	}
}

type workspaceList[T any] struct {
	Data []T    `json:"data"`
	Next string `json:"next_cursor"`
}

type workspaceDeleted struct {
	ID      int64 `json:"id"`
	Deleted bool  `json:"deleted"`
}

func workspaceReply(w http.ResponseWriter, status int, response any, err error) {
	if err != nil {
		code, name, message := workspaceFailure(err)
		apiError(w, code, name, message)
		return
	}
	writeJSONStatus(w, status, response)
}

func queryWorkspaceInt(values url.Values, name string) (int64, error) {
	raw := values.Get(name)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%w: %s must be a non-negative integer", calendar.ErrInvalid, name)
	}
	return n, nil
}

func (a *api) mountWorkspace(r chi.Router) {
	r.With(requireScope(calendarRead)).Get("/calendars", a.handleWorkspaceCalendars)
	r.With(requireScope(calendarRead), requireScope("mail:read")).Get("/calendar/invitations", a.handleWorkspacePendingInvitations)
	r.With(requireScope(calendarRead)).Get("/calendar/events", a.handleWorkspaceEvents)
	r.With(requireScope(calendarRead)).Get("/calendar/events/{id}", a.handleWorkspaceEvent)
	r.With(requireScope(calendarWrite)).Post("/calendar/events", a.handleWorkspaceEventSave)
	r.With(requireScope(calendarWrite)).Put("/calendar/events/{id}", a.handleWorkspaceEventSave)
	r.With(requireScope(calendarWrite)).Delete("/calendar/events/{id}", a.handleWorkspaceEventDelete)
	r.With(requireScope(calendarRSVP)).Post("/calendar/events/{id}/rsvp", a.handleWorkspaceRSVP)
	r.With(requireScope(calendarWrite), requireScope(calendarInvite)).Post("/calendar/events/{id}/invitations", a.handleWorkspaceInvite)
	r.With(requireScope(calendarRead), requireScope("mail:read")).Get("/messages/{id}/calendar-invitation", a.handleWorkspaceMessageInvitation)
	r.With(requireScope(calendarRSVP), requireScope("mail:read")).Post("/messages/{id}/calendar-rsvp", a.handleWorkspaceMessageRSVP)
	r.With(requireScope(calendarWrite), requireScope("mail:read")).Post("/messages/{id}/calendar-copy", a.handleWorkspaceMessageCopy)

	r.With(requireScope(peopleRead)).Get("/address-books", a.handleWorkspaceBooks)
	for _, path := range []string{"/people", "/contacts"} {
		r.With(requireScope(peopleRead)).Get(path, a.handleWorkspaceContacts)
		r.With(requireScope(peopleRead)).Get(path+"/{id}", a.handleWorkspaceContact)
		r.With(requireScope(peopleWrite)).Post(path, a.handleWorkspaceContactSave)
		r.With(requireScope(peopleWrite)).Put(path+"/{id}", a.handleWorkspaceContactSave)
		r.With(requireScope(peopleWrite)).Delete(path+"/{id}", a.handleWorkspaceContactDelete)
	}
}

func (a *api) workspaceCalendars(ctx context.Context) (workspaceList[calendar.Calendar], error) {
	result := workspaceList[calendar.Calendar]{Data: []calendar.Calendar{}}
	if a.deps.Calendar == nil {
		return result, errWorkspaceUnavailable
	}
	items, err := a.deps.Calendar.Calendars(ctx)
	for _, item := range items {
		if item.Automation {
			result.Data = append(result.Data, item)
		}
	}
	return result, err
}

func (a *api) workspaceCalendar(ctx context.Context, id int64) error {
	if a.deps.Calendar == nil {
		return errWorkspaceUnavailable
	}
	cal, err := a.deps.Calendar.Calendar(ctx, id)
	if err == nil && !cal.Automation {
		return calendar.ErrNotFound
	}
	return err
}

type workspacePendingInvitation struct {
	MessageID      int64     `json:"message_id"`
	FolderID       int64     `json:"folder_id"`
	CalendarID     int64     `json:"calendar_id"`
	UID            string    `json:"uid"`
	Sequence       int       `json:"sequence"`
	Title          string    `json:"title"`
	Organizer      string    `json:"organizer"`
	Start          time.Time `json:"start"`
	End            time.Time `json:"end"`
	AllDay         bool      `json:"all_day"`
	Occurrence     string    `json:"occurrence,omitempty"`
	RecurrenceRule string    `json:"recurrence_rule,omitempty"`
	Recurring      bool      `json:"recurring"`
}

func (a *api) workspacePendingInvitations(ctx context.Context) (workspaceList[workspacePendingInvitation], error) {
	result := workspaceList[workspacePendingInvitation]{Data: []workspacePendingInvitation{}}
	if a.deps.Calendar == nil {
		return result, errWorkspaceUnavailable
	}
	items, err := a.deps.Calendar.PendingAutomationInvitations(ctx)
	for _, item := range items {
		result.Data = append(result.Data, workspacePendingInvitation{
			MessageID: item.MessageID, FolderID: item.FolderID, CalendarID: item.CalendarID,
			UID: item.UID, Sequence: item.Sequence,
			Title: item.Title, Organizer: item.Organizer, Start: item.Start, End: item.End, AllDay: item.AllDay,
			Occurrence: item.Occurrence, RecurrenceRule: item.RecurrenceRule, Recurring: item.Recurring,
		})
	}
	return result, err
}

type workspaceEventRange struct {
	From       string `json:"from,omitempty" jsonschema:"RFC3339 start; defaults to current time"`
	To         string `json:"to,omitempty" jsonschema:"RFC3339 end; defaults to 30 days after start, maximum 366 days"`
	CalendarID int64  `json:"calendar_id,omitempty" jsonschema:"restrict to this calendar ID"`
}

func (in workspaceEventRange) times() (time.Time, time.Time, error) {
	from := time.Now().UTC()
	if in.From != "" {
		parsed, err := time.Parse(time.RFC3339, in.From)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("%w: from must be an RFC3339 timestamp", calendar.ErrInvalid)
		}
		from = parsed
	}
	to := from.AddDate(0, 0, 30)
	if in.To != "" {
		parsed, err := time.Parse(time.RFC3339, in.To)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("%w: to must be an RFC3339 timestamp", calendar.ErrInvalid)
		}
		to = parsed
	}
	if !to.After(from) || to.Sub(from) > 366*24*time.Hour {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: choose a positive range of 366 days or fewer", calendar.ErrInvalid)
	}
	return from, to, nil
}

func (a *api) workspaceEvents(ctx context.Context, in workspaceEventRange) (workspaceList[calendar.Event], error) {
	result := workspaceList[calendar.Event]{Data: []calendar.Event{}}
	from, to, err := in.times()
	if err != nil {
		return result, err
	}
	open, err := a.workspaceCalendars(ctx)
	if err != nil {
		return result, err
	}
	allowed := make(map[int64]bool, len(open.Data))
	for _, item := range open.Data {
		allowed[item.ID] = true
	}
	if in.CalendarID != 0 && !allowed[in.CalendarID] {
		return result, calendar.ErrNotFound
	}
	if len(allowed) == 0 {
		return result, nil
	}
	items, err := a.deps.Calendar.Events(ctx, from, to)
	for _, item := range items {
		if allowed[item.CalendarID] && (in.CalendarID == 0 || in.CalendarID == item.CalendarID) {
			result.Data = append(result.Data, item)
		}
	}
	return result, err
}

func (a *api) workspaceOccurrence(ctx context.Context, id int64, occurrence string) (calendar.Event, error) {
	if a.deps.Calendar == nil {
		return calendar.Event{}, errWorkspaceUnavailable
	}
	event, err := a.deps.Calendar.EventOccurrence(ctx, id, occurrence)
	if err == nil {
		err = a.workspaceCalendar(ctx, event.CalendarID)
	}
	return event, err
}

type workspaceEventInput struct {
	CalendarID      int64     `json:"calendar_id,omitempty"`
	Revision        int64     `json:"revision,omitempty"`
	Title           string    `json:"title"`
	Description     string    `json:"description,omitempty"`
	Location        string    `json:"location,omitempty"`
	TimeZone        string    `json:"time_zone,omitempty" jsonschema:"IANA time zone such as Europe/Zurich"`
	MailAccount     string    `json:"mail_account,omitempty" jsonschema:"mail account name used to send invitations"`
	Organizer       string    `json:"organizer,omitempty" jsonschema:"primary or alias email address on the sending account"`
	Attendees       []string  `json:"attendees,omitempty"`
	Start           time.Time `json:"start" jsonschema:"RFC3339 start; midnight UTC for an all-day event"`
	End             time.Time `json:"end" jsonschema:"RFC3339 exclusive end; midnight UTC for an all-day event"`
	AllDay          bool      `json:"all_day,omitempty"`
	Notify          bool      `json:"notify,omitempty" jsonschema:"send an invitation or update to guests; requires calendar:invite"`
	RecurrenceRule  string    `json:"recurrence_rule,omitempty" jsonschema:"iCalendar RRULE such as FREQ=WEEKLY;BYDAY=MO;COUNT=10"`
	ClearRecurrence bool      `json:"clear_recurrence,omitempty" jsonschema:"convert a series to a single event"`
	Occurrence      string    `json:"occurrence,omitempty" jsonschema:"original occurrence key from the event list; omit to address the series"`
}

func (a *api) workspaceSaveEvent(ctx context.Context, token *store.APIToken, id int64, in workspaceEventInput) (calendar.Event, error) {
	var event calendar.Event
	if in.Notify && !token.HasScope(calendarInvite) {
		return event, missingWorkspaceScope(calendarInvite)
	}
	if id != 0 {
		var err error
		event, err = a.workspaceOccurrence(ctx, id, in.Occurrence)
		if err != nil {
			return calendar.Event{}, err
		}
	} else {
		if in.CalendarID == 0 {
			calendars, err := a.workspaceCalendars(ctx)
			if err != nil {
				return event, err
			}
			for _, c := range calendars.Data {
				if c.CanAddEvents() {
					in.CalendarID = c.ID
					break
				}
			}
		}
		if err := a.workspaceCalendar(ctx, in.CalendarID); err != nil {
			return event, err
		}
	}
	if in.CalendarID != 0 {
		event.CalendarID = in.CalendarID
	}
	if in.Revision != 0 {
		event.Revision = in.Revision
	}
	event.Title, event.Description, event.Location = in.Title, in.Description, in.Location
	event.Start, event.End, event.TimeZone, event.AllDay = in.Start, in.End, in.TimeZone, in.AllDay
	event.Attendees = in.Attendees
	event.RecurrenceRule, event.ClearRecurrence = in.RecurrenceRule, in.ClearRecurrence
	if id == 0 {
		event.Occurrence = in.Occurrence
	}
	if in.MailAccount != "" {
		event.MailAccount, event.Organizer = in.MailAccount, in.Organizer
	} else if in.Organizer != "" {
		event.Organizer = in.Organizer
	}
	if in.Notify && (event.MailAccount == "" || len(event.Attendees) == 0 && id == 0) {
		return calendar.Event{}, fmt.Errorf("%w: choose a sending account and include guests", calendar.ErrInvalid)
	}
	return a.deps.Calendar.SaveEvent(ctx, event, in.Notify)
}

type workspaceEventDelete struct {
	ID         int64  `json:"id"`
	Revision   int64  `json:"revision,omitempty"`
	Notify     bool   `json:"notify,omitempty" jsonschema:"send cancellation to guests; requires calendar:invite"`
	Occurrence string `json:"occurrence,omitempty" jsonschema:"original occurrence key from the event list; omit to address the series"`
}

func (a *api) workspaceDeleteEvent(ctx context.Context, token *store.APIToken, in workspaceEventDelete) (workspaceDeleted, error) {
	if in.Notify && !token.HasScope(calendarInvite) {
		return workspaceDeleted{}, missingWorkspaceScope(calendarInvite)
	}
	event, err := a.workspaceOccurrence(ctx, in.ID, in.Occurrence)
	if err != nil {
		return workspaceDeleted{}, err
	}
	if in.Revision == 0 {
		in.Revision = event.Revision
	}
	err = a.deps.Calendar.DeleteEventOccurrence(ctx, in.ID, in.Revision, in.Occurrence, in.Notify)
	return workspaceDeleted{ID: in.ID, Deleted: err == nil}, err
}

type workspaceRSVP struct {
	Response   string `json:"response" jsonschema:"accepted, tentative, or declined"`
	Note       string `json:"note,omitempty" jsonschema:"optional message to the organizer, up to 2000 characters; for email-delivered replies"`
	Occurrence string `json:"occurrence,omitempty" jsonschema:"original occurrence key from the event list; omit to address the series"`
}

func (a *api) workspaceRespond(ctx context.Context, id int64, in workspaceRSVP) (calendar.Event, error) {
	if _, err := a.workspaceOccurrence(ctx, id, in.Occurrence); err != nil {
		return calendar.Event{}, err
	}
	return a.deps.Calendar.RespondOccurrenceWithNote(ctx, id, in.Occurrence, in.Response, in.Note)
}

func (a *api) workspaceInvite(ctx context.Context, id int64, occurrence string) (calendar.Event, error) {
	event, err := a.workspaceOccurrence(ctx, id, occurrence)
	if err != nil {
		return calendar.Event{}, err
	}
	if !event.CanEdit {
		return calendar.Event{}, calendar.ErrReadOnly
	}
	if event.MailAccount == "" || len(event.Attendees) == 0 || event.Cancelled {
		return calendar.Event{}, fmt.Errorf("%w: add guests and a sending account to an active event", calendar.ErrInvalid)
	}
	if event.ScheduleStatus == "pending" || event.ScheduleStatus == "uncertain" {
		return event, nil
	}
	if event.ScheduleStatus == "failed" {
		return a.deps.Calendar.RetryScheduling(ctx, event.ID, event.Revision)
	}
	return a.deps.Calendar.SaveEvent(ctx, event, true)
}

func (a *api) workspaceMessage(ctx context.Context, id int64) (*store.Message, error) {
	if a.deps.Calendar == nil {
		return nil, errWorkspaceUnavailable
	}
	msg, err := a.store.MessageByID(id)
	if err == nil && msg == nil {
		return nil, calendar.ErrNotFound
	}
	return msg, err
}

func (a *api) workspaceMessageInvitation(ctx context.Context, id int64, occurrence string) (calendar.MessageInvitation, error) {
	msg, err := a.workspaceMessage(ctx, id)
	if err != nil {
		return calendar.MessageInvitation{}, err
	}
	return a.deps.Calendar.AutomationMessageInvitation(ctx, msg, occurrence)
}

func (a *api) workspaceRespondToMessage(ctx context.Context, id int64, in workspaceRSVP) (calendar.Event, error) {
	msg, err := a.workspaceMessage(ctx, id)
	if err != nil {
		return calendar.Event{}, err
	}
	source, err := a.deps.Calendar.InvitationOccurrenceCalendar(ctx, msg, in.Occurrence)
	if err != nil {
		return calendar.Event{}, err
	}
	if !source.Automation {
		return calendar.Event{}, calendar.ErrNotFound
	}
	return a.deps.Calendar.RespondToMessageOccurrence(ctx, msg, in.Occurrence, in.Response, in.Note)
}

type workspaceCopy struct {
	CalendarID int64 `json:"calendar_id" jsonschema:"writable destination calendar ID"`
}

func (a *api) workspaceCopyMessage(ctx context.Context, id int64, in workspaceCopy) (calendar.Event, error) {
	msg, err := a.workspaceMessage(ctx, id)
	if err != nil {
		return calendar.Event{}, err
	}
	if in.CalendarID == 0 {
		dst, err := a.deps.Calendar.DefaultCalendar(ctx, msg.Account)
		if err != nil {
			return calendar.Event{}, err
		}
		in.CalendarID = dst.ID
	}
	if err := a.workspaceCalendar(ctx, in.CalendarID); err != nil {
		return calendar.Event{}, err
	}
	return a.deps.Calendar.AddMessageCopy(ctx, msg, in.CalendarID)
}

func (a *api) handleWorkspaceCalendars(w http.ResponseWriter, r *http.Request) {
	result, err := a.workspaceCalendars(r.Context())
	workspaceReply(w, http.StatusOK, result, err)
}

func (a *api) handleWorkspacePendingInvitations(w http.ResponseWriter, r *http.Request) {
	result, err := a.workspacePendingInvitations(r.Context())
	workspaceReply(w, http.StatusOK, result, err)
}

func (a *api) handleWorkspaceEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, err := queryWorkspaceInt(q, "calendar_id")
	if err != nil {
		workspaceReply(w, http.StatusOK, nil, err)
		return
	}
	result, err := a.workspaceEvents(r.Context(), workspaceEventRange{From: q.Get("from"), To: q.Get("to"), CalendarID: id})
	workspaceReply(w, http.StatusOK, result, err)
}

func (a *api) handleWorkspaceEvent(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		result, err := a.workspaceOccurrence(r.Context(), id, r.URL.Query().Get("occurrence"))
		workspaceReply(w, http.StatusOK, result, err)
	}
}

func (a *api) handleWorkspaceEventSave(w http.ResponseWriter, r *http.Request) {
	var in workspaceEventInput
	if !decodeJSON(w, r, &in) {
		return
	}
	var id int64
	status := http.StatusCreated
	if r.Method == http.MethodPut {
		var ok bool
		if id, ok = pathID(w, r); !ok {
			return
		}
		if id <= 0 {
			workspaceReply(w, http.StatusOK, nil, calendar.ErrNotFound)
			return
		}
		status = http.StatusOK
	}
	result, err := a.workspaceSaveEvent(r.Context(), tokenOf(r), id, in)
	workspaceReply(w, status, result, err)
}

func (a *api) handleWorkspaceEventDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	revision, err := queryWorkspaceInt(q, "revision")
	if err != nil {
		workspaceReply(w, http.StatusOK, nil, err)
		return
	}
	notify := false
	if raw := q.Get("notify"); raw != "" {
		notify, err = strconv.ParseBool(raw)
		if err != nil {
			workspaceReply(w, http.StatusOK, nil, fmt.Errorf("%w: notify must be true or false", calendar.ErrInvalid))
			return
		}
	}
	result, err := a.workspaceDeleteEvent(r.Context(), tokenOf(r), workspaceEventDelete{ID: id, Revision: revision, Notify: notify, Occurrence: q.Get("occurrence")})
	workspaceReply(w, http.StatusOK, result, err)
}

func (a *api) handleWorkspaceRSVP(w http.ResponseWriter, r *http.Request) {
	var in workspaceRSVP
	if id, ok := pathID(w, r); ok && decodeJSON(w, r, &in) {
		result, err := a.workspaceRespond(r.Context(), id, in)
		workspaceReply(w, http.StatusOK, result, err)
	}
}

func (a *api) handleWorkspaceInvite(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		result, err := a.workspaceInvite(r.Context(), id, r.URL.Query().Get("occurrence"))
		workspaceReply(w, http.StatusOK, result, err)
	}
}

func (a *api) handleWorkspaceMessageInvitation(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		result, err := a.workspaceMessageInvitation(r.Context(), id, r.URL.Query().Get("occurrence"))
		workspaceReply(w, http.StatusOK, result, err)
	}
}

func (a *api) handleWorkspaceMessageRSVP(w http.ResponseWriter, r *http.Request) {
	var in workspaceRSVP
	if id, ok := pathID(w, r); ok && decodeJSON(w, r, &in) {
		result, err := a.workspaceRespondToMessage(r.Context(), id, in)
		workspaceReply(w, http.StatusOK, result, err)
	}
}

func (a *api) handleWorkspaceMessageCopy(w http.ResponseWriter, r *http.Request) {
	var in workspaceCopy
	if id, ok := pathID(w, r); ok && decodeJSON(w, r, &in) {
		result, err := a.workspaceCopyMessage(r.Context(), id, in)
		workspaceReply(w, http.StatusCreated, result, err)
	}
}
