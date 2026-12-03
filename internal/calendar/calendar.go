// SPDX-License-Identifier: AGPL-3.0-only
// Package calendar manages local events, connected calendars and invitations.
package calendar

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/dav"
	mimuxmail "github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

var (
	ErrNotFound           = errors.New("calendar or event not found")
	ErrReadOnly           = errors.New("calendar action is read-only")
	ErrConflict           = errors.New("the calendar changed, reload it and try again")
	ErrInvalid            = errors.New("invalid calendar action")
	ErrNoWritableCalendar = errors.New("connect a writable calendar to add events")
)

const LocalID int64 = 1

type Calendar struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Kind         string    `json:"kind"`
	Writable     bool      `json:"writable"`
	Automation   bool      `json:"automation"`
	LastSynced   time.Time `json:"last_synced,omitempty"`
	SyncError    string    `json:"sync_error,omitempty"`
	PaletteColor int       `json:"palette_color,omitempty"`

	GoogleCalendar    bool   `json:"-"`
	ConnectionAccount string `json:"-"`
	ConnectionHost    string `json:"-"`
	ConnectionLogin   string `json:"-"`
}

func (c Calendar) CanAddEvents() bool { return c.Kind == "caldav" && c.Writable }

type Event struct {
	ID                int64           `json:"id"`
	CalendarID        int64           `json:"calendar_id"`
	MessageID         int64           `json:"message_id,omitempty"`
	Revision          int64           `json:"revision"`
	UID               string          `json:"uid"`
	RecurrenceID      string          `json:"recurrence_id,omitempty"`
	SeriesID          int64           `json:"series_id,omitempty"`
	Occurrence        string          `json:"occurrence,omitempty"`
	Title             string          `json:"title"`
	Description       string          `json:"description,omitempty"`
	Location          string          `json:"location,omitempty"`
	TimeZone          string          `json:"time_zone,omitempty"`
	MailAccount       string          `json:"mail_account,omitempty"`
	Organizer         string          `json:"organizer,omitempty"`
	OrganizerName     string          `json:"organizer_name,omitempty"`
	Response          string          `json:"response,omitempty"`
	ScheduleStatus    string          `json:"schedule_status,omitempty"`
	RecurrenceRule    string          `json:"recurrence_rule,omitempty"`
	CustomRecurrence  bool            `json:"custom_recurrence,omitempty"`
	Start             time.Time       `json:"start"`
	End               time.Time       `json:"end"`
	AllDay            bool            `json:"all_day"`
	Cancelled         bool            `json:"cancelled"`
	CanEdit           bool            `json:"can_edit"`
	CanDelete         bool            `json:"can_delete"`
	CanRespond        bool            `json:"can_respond"`
	ProviderSchedules bool            `json:"provider_schedules"`
	Recurring         bool            `json:"recurring"`
	Attendees         []string        `json:"attendees,omitempty"`
	GuestResponses    []GuestResponse `json:"guest_responses,omitempty"`

	InvitationAttendee    string `json:"-"`
	SharedOrganizer       bool   `json:"-"`
	CanMove               bool   `json:"-"`
	CanNotifyCancellation bool   `json:"-"`
	RecurrenceDateCount   int    `json:"-"`
	invitationSequence    int
	invitationStamp       int64
	ClearRecurrence       bool      `json:"-"`
	ScheduleSentAt        time.Time `json:"schedule_sent_at,omitzero"`
	ProviderRespondedAt   time.Time `json:"provider_responded_at,omitzero"`
}

type GuestResponse struct {
	Address  string `json:"address"`
	Name     string `json:"name,omitempty"`
	Response string `json:"response"`
}

type mailer interface {
	CalendarData(context.Context, *store.Message) ([]byte, error)
	CachedCalendarData(int64) []byte
	SendCalendarScheduling(context.Context, string, string, []string, mimuxmail.CalendarSchedulingMessage) error
	SendCalendarReminder(context.Context, string, string, mimuxmail.CalendarEmail) error
	SendCalendarAgenda(context.Context, string, string, string, mimuxmail.CalendarEmail) error
	SendCalendarPush(context.Context, mimuxmail.CalendarPush) error
}

type Service struct {
	store *store.Store
	mail  mailer

	googleRefresh sync.Mutex

	// A provider write cannot be part of a SQLite transaction. Serialize it
	// with sync and scheduling so an older snapshot cannot overwrite its result.
	mutations sync.Mutex
	notify    chan struct{}
	reminders chan struct{}
	refresh   dav.RefreshWorker
	syncing   dav.SyncActivity
}

func New(st *store.Store, mail mailer) *Service {
	return &Service{store: st, mail: mail, notify: make(chan struct{}, 1),
		reminders: make(chan struct{}, 1), refresh: dav.NewRefreshWorker()}
}

func (s *Service) Start(ctx context.Context) {
	s.startScheduler(ctx)
	s.startReminders(ctx)
	s.startSync(ctx)
	s.startCalendarMail(ctx)
}

type source struct {
	Calendar
	endpoint, collection, username, password string
	syncToken, schedulingAddresses           string
	autoSchedule                             bool
	generation                               int64
	googleAccount                            string
	googleAccessToken                        func(context.Context) (string, error)
}

const sourceColumns = `id, name, kind, writable, automation, last_synced, sync_error,
	endpoint, collection, username, password, sync_token, scheduling_addresses, auto_schedule, generation, connection_account, palette_color, google_account`

type scanner interface {
	Scan(...any) error
}

func scanSource(row scanner) (source, error) {
	var s source
	var synced int64
	err := row.Scan(&s.ID, &s.Name, &s.Kind, &s.Writable, &s.Automation, &synced, &s.SyncError,
		&s.endpoint, &s.collection, &s.username, &s.password, &s.syncToken, &s.schedulingAddresses, &s.autoSchedule, &s.generation, &s.ConnectionAccount, &s.PaletteColor, &s.googleAccount)
	s.GoogleCalendar = s.googleAccount != ""
	if synced > 0 {
		s.LastSynced = time.Unix(synced, 0)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return source{}, ErrNotFound
	}
	return s, err
}

func (s *Service) source(ctx context.Context, id int64) (source, error) {
	src, err := scanSource(s.store.DB.QueryRowContext(ctx, "SELECT "+sourceColumns+" FROM calendar_sources WHERE id = ?", id))
	if err == nil {
		s.resolveMailCredentials(&src)
		if src.googleAccount != "" {
			subject := src.googleAccount
			src.googleAccessToken = func(ctx context.Context) (string, error) { return s.googleAccessToken(ctx, subject) }
		}
	}
	return src, err
}

func (s *Service) resolveMailCredentials(src *source) {
	if src.ConnectionAccount != "" {
		src.password = ""
		if src.Kind == "caldav" {
			src.password = s.mailCalendarPassword(src.ConnectionAccount, src.endpoint, src.username)
		}
		if src.password == "" {
			src.Writable = false
		}
	}
}

func (s *Service) Calendar(ctx context.Context, id int64) (Calendar, error) {
	src, err := s.source(ctx, id)
	return src.Calendar, err
}

func (s *Service) sources(ctx context.Context) ([]source, error) {
	rows, err := s.store.DB.QueryContext(ctx, "SELECT "+sourceColumns+` FROM calendar_sources
		WHERE kind <> 'local' OR EXISTS (SELECT 1 FROM calendar_objects WHERE calendar_id=calendar_sources.id)
		ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := make([]source, 0)
	for rows.Next() {
		item, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Service) Calendars(ctx context.Context) ([]Calendar, error) {
	sources, err := s.sources(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]Calendar, 0, len(sources))
	for _, item := range sources {
		s.resolveMailCredentials(&item)
		if item.Kind == "caldav" {
			if endpoint, err := url.Parse(item.endpoint); err == nil {
				item.ConnectionHost = strings.ToLower(endpoint.Host)
			}
			item.ConnectionLogin = item.username
		}
		result = append(result, item.Calendar)
	}
	return result, nil
}

// DefaultCalendar returns a zero Calendar when there is no writable connection.
func (s *Service) DefaultCalendar(ctx context.Context, account string) (Calendar, error) {
	var id int64
	err := s.store.DB.QueryRowContext(ctx, "SELECT calendar_id FROM calendar_defaults WHERE account = ?", account).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Calendar{}, err
	}
	if id != 0 {
		dst, err := s.Calendar(ctx, id)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return Calendar{}, err
		}
		if dst.CanAddEvents() {
			return dst, nil
		}
	}
	calendars, err := s.Calendars(ctx)
	for _, dst := range calendars {
		if dst.CanAddEvents() {
			return dst, nil
		}
	}
	return Calendar{}, err
}

func (s *Service) eventDestination(ctx context.Context, id int64, account string) (source, error) {
	if id == 0 {
		dst, err := s.DefaultCalendar(ctx, account)
		if err != nil {
			return source{}, err
		}
		if dst.ID == 0 {
			return source{}, ErrNoWritableCalendar
		}
		id = dst.ID
	}
	src, err := s.source(ctx, id)
	if err == nil && !src.CanAddEvents() {
		return source{}, ErrNoWritableCalendar
	}
	return src, err
}

func (s *Service) SetDefault(ctx context.Context, account string, id int64) error {
	if _, err := s.account(account); err != nil {
		return err
	}
	src, err := s.source(ctx, id)
	if err != nil {
		return err
	}
	if !src.CanAddEvents() {
		return ErrNoWritableCalendar
	}
	_, err = s.store.DB.ExecContext(ctx, "INSERT INTO calendar_defaults(account,calendar_id) VALUES(?,?) ON CONFLICT(account) DO UPDATE SET calendar_id=excluded.calendar_id", account, id)
	return err
}

func (s *Service) SetAutomation(ctx context.Context, id int64, allowed bool) error {
	result, err := s.store.DB.ExecContext(ctx, "UPDATE calendar_sources SET automation = ? WHERE id = ?", allowed, id)
	return requireUpdated(result, err)
}

func (s *Service) Disconnect(ctx context.Context, id int64) error {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	src, err := s.source(ctx, id)
	if err != nil {
		return err
	}
	if src.Kind == "local" {
		return ErrReadOnly
	}
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, "DELETE FROM calendar_sources WHERE id = ?", id)
	if err := requireUpdated(result, err); err != nil {
		return err
	}
	if err := store.DeleteUnusedGoogleCalendarAccount(ctx, tx, src.googleAccount); err != nil {
		return err
	}
	return tx.Commit()
}

func requireUpdated(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Service) account(name string) (config.Account, error) {
	accounts, err := s.store.ListAccounts()
	if err != nil {
		return config.Account{}, err
	}
	for _, account := range accounts {
		if account.Name == name {
			return account, nil
		}
	}
	return config.Account{}, fmt.Errorf("%w: select a mail account", ErrInvalid)
}

func identity(account config.Account, wanted string) string {
	if wanted == "" || strings.EqualFold(wanted, account.Email) {
		return account.Email
	}
	for _, alias := range account.Aliases {
		if strings.EqualFold(wanted, alias.Email) {
			return alias.Email
		}
	}
	return ""
}

func mailbox(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 7 && strings.EqualFold(value[:7], "mailto:") {
		value = value[7:]
	}
	addr, err := mail.ParseAddress(value)
	if err != nil {
		return ""
	}
	return strings.ToLower(addr.Address)
}

func sortedEvents(events []Event) {
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].Start.Equal(events[j].Start) {
			return events[i].ID < events[j].ID
		}
		return events[i].Start.Before(events[j].Start)
	})
}
