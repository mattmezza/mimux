// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

const DefaultAgendaTime = "05:00"

type EmailClock struct {
	Time     string `json:"time,omitempty"`
	TimeZone string `json:"timezone,omitempty"`
}

type agendaCalendarKey struct {
	Kind       string `json:"kind"`
	Endpoint   string `json:"endpoint,omitempty"`
	Collection string `json:"collection,omitempty"`
	Username   string `json:"username,omitempty"`
}

func (src source) agendaKey() agendaCalendarKey {
	return agendaCalendarKey{src.Kind, src.endpoint, src.collection, src.username}
}

type AgendaSettings struct {
	EmailClock
	Enabled   bool                `json:"enabled"`
	NoEmail   bool                `json:"no_email,omitempty"`
	Push      bool                `json:"push,omitempty"`
	Sender    string              `json:"sender,omitempty"`
	Recipient string              `json:"recipient,omitempty"`
	Selected  bool                `json:"selected_only,omitempty"`
	Calendars []agendaCalendarKey `json:"calendars,omitempty"`
}

// Email is enabled by default for settings saved before push support.
func (p AgendaSettings) SendsEmail() bool { return !p.NoEmail }

func (p AgendaSettings) validateDelivery() error {
	if p.Enabled && p.NoEmail && !p.Push {
		return fmt.Errorf("%w: choose Email or Push for the daily agenda", ErrInvalid)
	}
	return p.validate()
}

func loadEmailSettings[T any](st *store.Store, key string) (T, error) {
	var setting T
	raw, ok := st.Setting(key)
	if !ok {
		return setting, nil
	}
	return setting, json.Unmarshal([]byte(raw), &setting)
}

func (s *Service) saveEmailSettings(key string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	// Serialize writes with claims so pending messages see the saved schedule.
	s.mutations.Lock()
	defer s.mutations.Unlock()
	if err := s.store.SetSetting(key, string(data)); err != nil {
		return err
	}
	s.wakeReminders()
	return nil
}

func (c EmailClock) validate() error {
	if c.Time != "" {
		at, err := time.Parse("15:04", c.Time)
		if err != nil || at.Format("15:04") != c.Time {
			return fmt.Errorf("%w: enter a valid send time", ErrInvalid)
		}
	}
	if c.TimeZone != "" {
		if _, err := time.LoadLocation(c.TimeZone); err != nil {
			return fmt.Errorf("%w: choose a valid time zone", ErrInvalid)
		}
	}
	return nil
}

func (s *Service) defaultEmailLocation() *time.Location {
	display, err := loadEmailSettings[struct {
		TimeZone string `json:"timezone"`
	}](s.store, store.CalendarDisplaySetting)
	if err == nil && display.TimeZone != "" {
		if zone, err := time.LoadLocation(display.TimeZone); err == nil {
			return zone
		}
	}
	return time.Local
}

func (s *Service) emailLocation(configured string) *time.Location {
	if configured != "" {
		if zone, err := time.LoadLocation(configured); err == nil {
			return zone
		}
	}
	return s.defaultEmailLocation()
}

func (s *Service) ReminderClock() EmailClock {
	clock, _ := loadEmailSettings[EmailClock](s.store, store.CalendarReminderClockSetting)
	return clock
}

func (s *Service) SetReminderClock(clock EmailClock) error {
	if err := clock.validate(); err != nil {
		return err
	}
	return s.saveEmailSettings(store.CalendarReminderClockSetting, clock)
}

type reminderSchedule struct {
	timeOfDay string
	zone      *time.Location
}

func (s *Service) reminderClock() reminderSchedule {
	clock := s.ReminderClock()
	if clock.Time == "" && clock.TimeZone == "" {
		return reminderSchedule{}
	}
	return reminderSchedule{timeOfDay: clock.Time, zone: s.emailLocation(clock.TimeZone)}
}

func (clock reminderSchedule) times(event Event, pref Reminder) (starts, due time.Time) {
	if clock.zone == nil {
		return reminderTimes(event, pref)
	}
	starts = event.Start.In(clock.zone)
	if event.AllDay {
		starts = time.Date(event.Start.Year(), event.Start.Month(), event.Start.Day(), 0, 0, 0, 0, clock.zone)
	}
	clockTime := clock.timeOfDay
	if clockTime == "" {
		if !event.AllDay {
			return starts, starts.AddDate(0, 0, -pref.Days)
		}
		clockTime = "09:00"
	}
	day := starts.AddDate(0, 0, -pref.Days)
	return starts, scheduledCalendarTime(day, clockTime)
}

// The requested local time can fall in a DST gap. Use the first
// available minute after the gap in either direction of Go's normalization.
func scheduledCalendarTime(day time.Time, clockTime string) time.Time {
	clock, _ := time.Parse("15:04", clockTime)
	at := time.Date(day.Year(), day.Month(), day.Day(), clock.Hour(), clock.Minute(), 0, 0, day.Location())
	const wallLayout = "2006-01-02 15:04"
	wanted := day.Format(time.DateOnly) + " " + clockTime
	switch actual := at.Format(wallLayout); {
	case actual < wanted:
		for at.Format(wallLayout) < wanted {
			at = at.Add(time.Minute)
		}
	case actual > wanted:
		for at.Add(-time.Minute).Format(wallLayout) >= wanted {
			at = at.Add(-time.Minute)
		}
	}
	return at
}

func (s *Service) DailyAgendaSettings(ctx context.Context) (AgendaSettings, []int64, error) {
	pref, err := loadEmailSettings[AgendaSettings](s.store, store.CalendarAgendaSetting)
	if err != nil {
		return pref, nil, err
	}
	if pref.Time == "" {
		pref.Time = DefaultAgendaTime
	}
	if !pref.Selected {
		return pref, nil, nil
	}
	sources, err := s.sources(ctx)
	if err != nil {
		return pref, nil, err
	}
	var ids []int64
	for _, src := range sources {
		if slices.Contains(pref.Calendars, src.agendaKey()) {
			ids = append(ids, src.ID)
		}
	}
	return pref, ids, nil
}

func (s *Service) SetDailyAgendaSettings(ctx context.Context, pref AgendaSettings, ids []int64) error {
	if pref.Time == "" {
		pref.Time = DefaultAgendaTime
	}
	if err := pref.validateDelivery(); err != nil {
		return err
	}
	if pref.Recipient != "" {
		if pref.Recipient = mailbox(pref.Recipient); pref.Recipient == "" && pref.SendsEmail() {
			return fmt.Errorf("%w: enter a valid agenda recipient", ErrInvalid)
		}
	}
	if pref.SendsEmail() && (pref.Enabled || pref.Sender != "") {
		accounts, err := s.store.ListAccounts()
		if err != nil {
			return err
		}
		_, sender, _ := agendaAddresses(accounts, pref)
		if sender == "" {
			return fmt.Errorf("%w: choose a sending address for the daily agenda", ErrInvalid)
		}
	}
	pref.Calendars = nil
	if pref.Selected {
		if len(ids) == 0 && pref.Enabled {
			return fmt.Errorf("%w: choose at least one calendar for the daily agenda", ErrInvalid)
		}
		sources, err := s.sources(ctx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			i := slices.IndexFunc(sources, func(src source) bool { return src.ID == id })
			if i < 0 {
				return fmt.Errorf("%w: choose an available calendar", ErrInvalid)
			}
			key := sources[i].agendaKey()
			if !slices.Contains(pref.Calendars, key) {
				pref.Calendars = append(pref.Calendars, key)
			}
		}
	}
	return s.saveEmailSettings(store.CalendarAgendaSetting, pref)
}

func agendaAddresses(accounts []config.Account, pref AgendaSettings) (account, sender, recipient string) {
	if len(accounts) == 0 {
		return "", "", ""
	}
	if pref.Sender == "" {
		account, sender = accounts[0].Name, accounts[0].Email
	} else if found, ok := config.AccountForAddress(accounts, pref.Sender); ok {
		account, sender = found.Name, identity(found, pref.Sender)
	}
	recipient = pref.Recipient
	if recipient == "" {
		recipient = accounts[0].Email
	}
	return account, sender, mailbox(recipient)
}
