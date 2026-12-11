// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-vcard"
	"github.com/google/uuid"

	"github.com/mattmezza/mimux/internal/dav"
)

// WorkspaceExport is the user-owned workspace and provider configuration.
// Local resources travel with stable keys. Remote resources are synced again.
type WorkspaceExport struct {
	CalendarAutomation bool                        `json:"personal_calendar_automation"`
	ContactsAutomation bool                        `json:"personal_contacts_automation"`
	Calendars          []calendarLinkExport        `json:"calendar_sources,omitempty"`
	LocalCalendars     []localCalendarExport       `json:"local_calendars,omitempty"`
	EventDefault       *calendarKeyExport          `json:"default_event_calendar,omitempty"`
	EventIdentity      string                      `json:"default_event_identity,omitempty"`
	Defaults           []calendarDestExport        `json:"calendar_defaults,omitempty"`
	Events             []calendarItemExport        `json:"local_calendar_objects,omitempty"`
	IgnoredInvitations []CalendarInvitationVersion `json:"ignored_calendar_invitations,omitempty"`
	HiddenDeclines     []CalendarInvitationVersion `json:"hidden_calendar_declines,omitempty"`
	AddressBooks       []cardDAVLinkExport         `json:"carddav_connections,omitempty"`
	Contacts           []contactItemExport         `json:"local_contacts,omitempty"`
}

type calendarKeyExport struct {
	Kind       string `json:"kind"`
	Endpoint   string `json:"endpoint,omitempty"`
	Collection string `json:"collection,omitempty"`
	Username   string `json:"username,omitempty"`
}

func (k *calendarKeyExport) scanArgs() []any {
	return []any{&k.Kind, &k.Endpoint, &k.Collection, &k.Username}
}

type calendarLinkExport struct {
	calendarKeyExport
	Name              string `json:"name"`
	Password          string `json:"password,omitempty"`
	ConnectionAccount string `json:"connection_account,omitempty"`
	GoogleAccount     string `json:"google_account,omitempty"`
	Automation        bool   `json:"automation"`
	Color             int    `json:"palette_color,omitempty"`
}

type localCalendarExport struct {
	Key        string `json:"key,omitempty"`
	Name       string `json:"name"`
	Automation bool   `json:"automation"`
	Color      int    `json:"palette_color,omitempty"`
}

type calendarDestExport struct {
	Calendar calendarKeyExport `json:"calendar"`
	Account  string            `json:"account"`
}

const (
	CalendarEventDefaultsSetting  = "calendar_event_defaults"
	CalendarDisplaySetting        = "calendar_display"
	CalendarMobileDisplaySetting  = CalendarDisplaySetting + "_mobile"
	CalendarReminderClockSetting  = "calendar_reminder_clock"
	CalendarAgendaSetting         = "calendar_daily_agenda"
	CalendarLayoutSetting         = "calendar_preferred_layout"
	CalendarMobileLayoutSetting   = CalendarLayoutSetting + "_mobile"
	CalendarZoneVisibilitySetting = "calendar_secondary_timezones_pinned"
	CalendarMobileZonesSetting    = CalendarZoneVisibilitySetting + "_mobile"
	ContactsNameFormatSetting     = "contacts_name_format"
)

var workspacePreferenceKeys = [...]string{
	CalendarDisplaySetting, CalendarLayoutSetting, CalendarZoneVisibilitySetting,
	CalendarMobileDisplaySetting, CalendarMobileLayoutSetting, CalendarMobileZonesSetting,
	CalendarReminderClockSetting, CalendarAgendaSetting,
	ContactsNameFormatSetting, workspaceSyncSetting,
}

func isWorkspacePreference(key string) bool { return slices.Contains(workspacePreferenceKeys[:], key) }

type CalendarEventDefaults struct {
	CalendarID int64  `json:"calendar_id"`
	Identity   string `json:"identity"`
}

type calendarItemExport struct {
	Calendar string                `json:"calendar,omitempty"`
	Href     string                `json:"href"`
	Data     string                `json:"icalendar"`
	Entries  []calendarEntryExport `json:"entries"`
}

type calendarEntryExport struct {
	UID          string `json:"uid"`
	RecurrenceID string `json:"recurrence_id,omitempty"`
	MailAccount  string `json:"mail_account,omitempty"`
	Attendee     string `json:"attendee,omitempty"`
	Response     string `json:"response,omitempty"`
}

type cardDAVLinkExport struct {
	URL               string                  `json:"url"`
	Username          string                  `json:"username,omitempty"`
	Password          string                  `json:"password,omitempty"`
	Name              string                  `json:"name"`
	ReadOnly          bool                    `json:"read_only"`
	ConnectionAccount string                  `json:"connection_account,omitempty"`
	GoogleAccount     string                  `json:"google_account,omitempty"`
	Books             []cardDAVBookLinkExport `json:"books,omitempty"`
}

type cardDAVBookLinkExport struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	Automation bool   `json:"automation"`
}

type contactItemExport struct {
	UID       string          `json:"uid"`
	Name      string          `json:"name"`
	SearchKey string          `json:"search_key"`
	Fields    json.RawMessage `json:"fields"`
	VCard     string          `json:"vcard,omitempty"`
}

func portableRows[T any](tx *sql.Tx, query string, scan func(*sql.Rows, *T) error, args ...any) ([]T, error) {
	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var values []T
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	return values, rows.Err()
}

func (s *Store) exportWorkspace() (*WorkspaceExport, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var out WorkspaceExport
	if err := tx.QueryRow(`SELECT
		(SELECT automation FROM calendar_sources WHERE id=1),
		(SELECT automation FROM contact_books WHERE kind='local')`).Scan(
		&out.CalendarAutomation, &out.ContactsAutomation); err != nil {
		return nil, err
	}
	out.Calendars, err = portableRows(tx, `SELECT kind,endpoint,collection,username,name,password,connection_account,automation,palette_color,google_account
		FROM calendar_sources WHERE kind<>'local' ORDER BY kind,endpoint,collection,username`,
		func(rows *sql.Rows, c *calendarLinkExport) error {
			return rows.Scan(append(c.scanArgs(), &c.Name, &c.Password, &c.ConnectionAccount, &c.Automation, &c.Color, &c.GoogleAccount)...)
		})
	if err != nil {
		return nil, err
	}
	out.LocalCalendars, err = portableRows(tx, `SELECT collection,name,automation,palette_color
		FROM calendar_sources WHERE kind='local' ORDER BY collection`,
		func(rows *sql.Rows, c *localCalendarExport) error {
			return rows.Scan(&c.Key, &c.Name, &c.Automation, &c.Color)
		})
	if err != nil {
		return nil, err
	}
	defaults, err := portableEventDefaults(tx)
	if err != nil {
		return nil, err
	}
	out.EventIdentity = defaults.Identity
	if defaults.CalendarID != 0 {
		var key calendarKeyExport
		err := tx.QueryRow("SELECT kind,endpoint,collection,username FROM calendar_sources WHERE id=?", defaults.CalendarID).Scan(key.scanArgs()...)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			out.EventDefault = &key
		}
	}
	out.Defaults, err = portableRows(tx, `SELECT s.kind,s.endpoint,s.collection,s.username,a.name
		FROM accounts a LEFT JOIN calendar_defaults d ON d.account=a.name
		JOIN calendar_sources s ON s.id=COALESCE(d.calendar_id,1) ORDER BY a.name`,
		func(rows *sql.Rows, d *calendarDestExport) error {
			return rows.Scan(append(d.Calendar.scanArgs(), &d.Account)...)
		})
	if err != nil {
		return nil, err
	}
	out.Events, err = portableRows(tx, `SELECT s.collection,o.href,o.data FROM calendar_objects o
		JOIN calendar_sources s ON s.id=o.calendar_id WHERE s.kind='local' ORDER BY s.collection,o.href`,
		func(rows *sql.Rows, o *calendarItemExport) error { return rows.Scan(&o.Calendar, &o.Href, &o.Data) })
	if err != nil {
		return nil, err
	}
	for i := range out.Events {
		o := &out.Events[i]
		o.Entries, err = portableRows(tx, `SELECT e.uid,e.recurrence_id,e.mail_account,e.attendee,e.response
			FROM calendar_entries e JOIN calendar_objects o ON o.id=e.object_id
			JOIN calendar_sources s ON s.id=o.calendar_id WHERE s.kind='local' AND s.collection=? AND o.href=?
			ORDER BY e.uid,e.recurrence_id`,
			func(rows *sql.Rows, e *calendarEntryExport) error {
				return rows.Scan(&e.UID, &e.RecurrenceID, &e.MailAccount, &e.Attendee, &e.Response)
			}, o.Calendar, o.Href)
		if err != nil {
			return nil, err
		}
	}
	out.IgnoredInvitations, err = portableRows(tx, `SELECT `+calendarInvitationColumns+` FROM calendar_ignored_invitations ORDER BY account,uid,recurrence_id,organizer,attendee`,
		func(rows *sql.Rows, invite *CalendarInvitationVersion) error {
			return rows.Scan(invite.destinations()...)
		})
	if err != nil {
		return nil, err
	}
	out.HiddenDeclines, err = exportHiddenCalendarDeclines(tx)
	if err != nil {
		return nil, err
	}
	out.AddressBooks, err = portableRows(tx, `SELECT url,username,CASE WHEN connection_account='' AND google_account='' THEN password ELSE '' END,
		name,read_only,connection_account,google_account FROM contact_connections ORDER BY url,username`,
		func(rows *sql.Rows, c *cardDAVLinkExport) error {
			return rows.Scan(&c.URL, &c.Username, &c.Password, &c.Name, &c.ReadOnly, &c.ConnectionAccount, &c.GoogleAccount)
		})
	if err != nil {
		return nil, err
	}
	for i := range out.AddressBooks {
		c := &out.AddressBooks[i]
		c.Books, err = portableRows(tx, `SELECT b.remote_path,b.name,b.automation FROM contact_books b
			JOIN contact_connections c ON c.id=b.connection_id WHERE c.url=? AND c.username=?
			ORDER BY b.remote_path`,
			func(rows *sql.Rows, b *cardDAVBookLinkExport) error {
				return rows.Scan(&b.Path, &b.Name, &b.Automation)
			}, c.URL, c.Username)
		if err != nil {
			return nil, err
		}
	}
	out.Contacts, err = portableRows(tx, `SELECT c.uid,c.name,c.search_key,c.fields,c.raw FROM contacts c
		JOIN contact_books b ON b.id=c.book_id WHERE b.kind='local' ORDER BY c.uid`,
		func(rows *sql.Rows, c *contactItemExport) error {
			var fields string
			err := rows.Scan(&c.UID, &c.Name, &c.SearchKey, &fields, &c.VCard)
			c.Fields = json.RawMessage(fields)
			return err
		})
	if err != nil {
		return nil, err
	}
	return &out, tx.Commit()
}

func (s *Store) importWorkspace(e ConfigExport, sum *ImportSummary) error {
	w := e.Workspace
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, c := range w.Calendars {
		if _, err := dav.NewClient(c.Endpoint, c.Username, c.Password); err != nil {
			return fmt.Errorf("import: invalid calendar connection: %w", err)
		}
		caldav := c.Kind == "caldav" && isDAVPath(c.Collection)
		feed := c.Kind == "ics" && c.Collection == ""
		if strings.TrimSpace(c.Name) == "" || !caldav && !feed {
			return errors.New("import: invalid calendar source")
		}
		if c.ConnectionAccount != "" && (!caldav || c.Password != "") {
			return errors.New("import: invalid calendar Mail account link")
		}
		if c.GoogleAccount != "" && (!caldav || c.Endpoint != GoogleCalDAVOrigin || !strings.HasPrefix(c.Collection, "/caldav/v2/") ||
			c.Username == "" || c.Password != "" || c.ConnectionAccount != "" || len(c.GoogleAccount) > 255) {
			return errors.New("import: invalid Google Calendar connection")
		}
		const credentialsChanged = "password<>excluded.password OR connection_account<>excluded.connection_account OR google_account<>excluded.google_account"
		if _, err := tx.Exec(`INSERT INTO calendar_sources
			(kind,endpoint,collection,username,name,password,connection_account,automation,palette_color,google_account) VALUES(?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(kind,endpoint,collection,username) DO UPDATE SET name=excluded.name,
				password=excluded.password,connection_account=excluded.connection_account,automation=excluded.automation,palette_color=excluded.palette_color,google_account=excluded.google_account,
				writable=CASE WHEN `+credentialsChanged+` THEN 0 ELSE writable END,
				auto_schedule=CASE WHEN `+credentialsChanged+` THEN 0 ELSE auto_schedule END,
				scheduling_addresses=CASE WHEN `+credentialsChanged+` THEN '' ELSE scheduling_addresses END,
				sync_token=CASE WHEN `+credentialsChanged+` THEN '' ELSE sync_token END,
				last_synced=CASE WHEN `+credentialsChanged+` THEN 0 ELSE last_synced END,
				generation=generation+(`+credentialsChanged+`)`,
			c.Kind, c.Endpoint, c.Collection, c.Username, c.Name, c.Password, c.ConnectionAccount, c.Automation, c.Color, c.GoogleAccount); err != nil {
			return err
		}
		sum.CalendarSources++
	}
	if _, err := tx.Exec(`UPDATE calendar_sources SET automation=? WHERE id=1`, w.CalendarAutomation); err != nil {
		return err
	}
	for _, c := range w.LocalCalendars {
		if strings.TrimSpace(c.Name) == "" || !validLocalCalendarKey(c.Key) {
			return errors.New("import: invalid local calendar")
		}
		if _, err := tx.Exec(`INSERT INTO calendar_sources (kind,collection,name,writable,automation,palette_color)
			VALUES('local',?,?,1,?,?) ON CONFLICT(kind,endpoint,collection,username) DO UPDATE SET
			name=excluded.name,automation=excluded.automation,palette_color=excluded.palette_color`,
			c.Key, c.Name, c.Automation, c.Color); err != nil {
			return err
		}
		if c.Key != "" {
			sum.CalendarSources++
		}
	}
	if err := importWorkspacePreferences(tx, e, sum); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE contact_books SET automation=? WHERE kind='local'`, w.ContactsAutomation); err != nil {
		return err
	}
	for _, d := range w.Defaults {
		key := d.Calendar
		// Match the connection and the account's stable name. A restored remote
		// calendar is unavailable as a default until its permissions are verified.
		if _, err := tx.Exec(`INSERT INTO calendar_defaults(account,calendar_id)
			SELECT ?, s.id FROM calendar_sources s JOIN accounts a ON a.name=?
			WHERE s.kind=? AND s.endpoint=? AND s.collection=? AND s.username=? AND s.kind<>'ics'
			ON CONFLICT(account) DO UPDATE SET calendar_id=excluded.calendar_id`,
			d.Account, d.Account, key.Kind, key.Endpoint, key.Collection, key.Username); err != nil {
			return err
		}
	}
	for _, o := range w.Events {
		if err := importCalendarObject(tx, o); err != nil {
			return err
		}
		sum.CalendarObjects++
	}
	for _, invite := range w.IgnoredInvitations {
		if invite.Account == "" || invite.UID == "" || invite.Organizer == "" || invite.Attendee == "" {
			return errors.New("import: invalid ignored calendar invitation")
		}
		if _, err := tx.Exec(setCalendarIgnored, append(invite.args(), invite.Account)...); err != nil {
			return err
		}
	}
	for _, invite := range w.HiddenDeclines {
		if invite.Account == "" || invite.UID == "" || invite.Organizer == "" || invite.Attendee == "" {
			return errors.New("import: invalid hidden calendar decline")
		}
		if _, err := tx.Exec(setCalendarDeclineHidden, append(invite.args(), invite.Account)...); err != nil {
			return err
		}
	}
	for _, c := range w.AddressBooks {
		if err := importCardDAVLink(tx, c); err != nil {
			return err
		}
		sum.CardDAVConnections++
	}
	for _, c := range w.Contacts {
		if err := importLocalContact(tx, c); err != nil {
			return err
		}
		sum.Contacts++
	}
	return tx.Commit()
}

func importWorkspacePreferences(tx *sql.Tx, e ConfigExport, sum *ImportSummary) error {
	const save = `INSERT INTO app_settings (key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`
	w := e.Workspace
	defaults := CalendarEventDefaults{Identity: w.EventIdentity}
	if e.Version < 6 {
		raw, ok := e.Settings[CalendarEventDefaultsSetting]
		if !ok && w.EventDefault == nil {
			return nil
		}
		// v5 included the sender in a raw settings row. Only its calendar key
		// refers to the same calendar on a different server.
		_ = json.Unmarshal([]byte(raw), &defaults)
		defaults.CalendarID = 0
	} else {
		for _, key := range workspacePreferenceKeys {
			if value, ok := e.Settings[key]; ok {
				if _, err := tx.Exec(save, key, value); err != nil {
					return err
				}
				sum.Settings++
			} else if _, err := tx.Exec("DELETE FROM app_settings WHERE key=?", key); err != nil {
				return err
			}
		}
	}
	if key := w.EventDefault; key != nil {
		err := tx.QueryRow("SELECT id FROM calendar_sources WHERE kind=? AND endpoint=? AND collection=? AND username=?",
			key.Kind, key.Endpoint, key.Collection, key.Username).Scan(&defaults.CalendarID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if defaults == (CalendarEventDefaults{}) {
		_, err := tx.Exec("DELETE FROM app_settings WHERE key=?", CalendarEventDefaultsSetting)
		return err
	}
	value, err := json.Marshal(defaults)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(save, CalendarEventDefaultsSetting, string(value)); err != nil {
		return err
	}
	sum.Settings++
	return nil
}

func portableEventDefaults(tx *sql.Tx) (CalendarEventDefaults, error) {
	var defaults CalendarEventDefaults
	var value string
	err := tx.QueryRow("SELECT value FROM app_settings WHERE key=?", CalendarEventDefaultsSetting).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return defaults, nil
	}
	if err != nil {
		return defaults, err
	}
	_ = json.Unmarshal([]byte(value), &defaults)
	return defaults, nil
}

func isDAVPath(value string) bool {
	u, err := url.Parse(value)
	return err == nil && strings.HasPrefix(value, "/") && u.Host == "" && u.RawQuery == "" && u.Fragment == ""
}

func validLocalCalendarKey(key string) bool {
	if key == "" {
		return true
	}
	if !strings.HasPrefix(key, "/local/") || !strings.HasSuffix(key, "/") {
		return false
	}
	value := strings.TrimSuffix(strings.TrimPrefix(key, "/local/"), "/")
	id, err := uuid.Parse(value)
	return err == nil && id.String() == value
}

func importCalendarObject(tx *sql.Tx, o calendarItemExport) error {
	cal, err := ical.NewDecoder(strings.NewReader(o.Data)).Decode()
	if err != nil || cal == nil || o.Href == "" || len(cal.Events()) == 0 || len(cal.Events()) != len(o.Entries) {
		return errors.New("import: invalid local calendar event")
	}
	validUIDs := make(map[string]int)
	for _, component := range cal.Events() {
		uid, _ := component.Props.Text(ical.PropUID)
		validUIDs[uid]++
	}
	keys := make(map[[2]string]bool)
	for _, e := range o.Entries {
		key := [2]string{e.UID, e.RecurrenceID}
		if e.UID == "" || validUIDs[e.UID] == 0 || keys[key] {
			return errors.New("import: invalid local calendar entry")
		}
		validUIDs[e.UID]--
		keys[key] = true
	}
	var id int64
	var oldData string
	err = tx.QueryRow(`SELECT o.id,o.data FROM calendar_objects o JOIN calendar_sources s ON s.id=o.calendar_id
		WHERE s.kind='local' AND s.collection=? AND o.href=?`, o.Calendar, o.Href).Scan(&id, &oldData)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if err := tx.QueryRow(`INSERT INTO calendar_objects (calendar_id,href,data)
			SELECT id,?,? FROM calendar_sources WHERE kind='local' AND collection=? RETURNING id`, o.Href, o.Data, o.Calendar).Scan(&id); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		if oldData != o.Data {
			if _, err := tx.Exec(`UPDATE calendar_objects SET data=? WHERE id=?`, o.Data, id); err != nil {
				return err
			}
		}
	}
	for _, e := range o.Entries {
		if _, err := tx.Exec(`INSERT INTO calendar_entries (object_id,uid,recurrence_id,mail_account,attendee,response)
			VALUES(?,?,?,?,?,?) ON CONFLICT(object_id,uid,recurrence_id) DO UPDATE SET
				message_id=CASE WHEN mail_account=excluded.mail_account AND attendee=excluded.attendee THEN message_id ELSE 0 END,
				mail_account=excluded.mail_account,attendee=excluded.attendee,response=excluded.response,revision=revision+1
			WHERE ? OR mail_account<>excluded.mail_account OR attendee<>excluded.attendee OR response<>excluded.response`,
			id, e.UID, e.RecurrenceID, e.MailAccount, e.Attendee, e.Response, oldData != o.Data); err != nil {
			return err
		}
	}
	existing, err := portableRows(tx, `SELECT uid,recurrence_id FROM calendar_entries WHERE object_id=?`,
		func(rows *sql.Rows, key *[2]string) error { return rows.Scan(&key[0], &key[1]) }, id)
	if err != nil {
		return err
	}
	for _, key := range existing {
		if keys[key] {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM calendar_entries WHERE object_id=? AND uid=? AND recurrence_id=?`,
			id, key[0], key[1]); err != nil {
			return err
		}
	}
	return nil
}

func importCardDAVLink(tx *sql.Tx, c cardDAVLinkExport) error {
	if c.GoogleAccount != "" && (c.URL != GoogleCardDAVEndpoint || c.Username == "" || c.ConnectionAccount != "" ||
		c.Password != "" || len(c.GoogleAccount) > 255) {
		return errors.New("import: invalid Google Contacts connection")
	}
	if c.ConnectionAccount != "" {
		c.Password = ""
	}
	if _, err := dav.NewClient(c.URL, c.Username, c.Password); err != nil {
		return fmt.Errorf("import: invalid CardDAV connection: %w", err)
	}
	if strings.TrimSpace(c.Name) == "" {
		return errors.New("import: invalid CardDAV connection name")
	}
	// A changed login or read-only setting must be checked against the
	// provider again before existing address books can be used for writes.
	if _, err := tx.Exec(`UPDATE contact_books SET writable=0,sync_token='' WHERE connection_id IN (
		SELECT id FROM contact_connections WHERE url=? AND username=?
		AND (password<>? OR connection_account<>? OR google_account<>? OR read_only<>? OR read_only=1))`,
		c.URL, c.Username, c.Password, c.ConnectionAccount, c.GoogleAccount, c.ReadOnly); err != nil {
		return err
	}
	var id int64
	if err := tx.QueryRow(`INSERT INTO contact_connections (url,username,password,name,read_only,connection_account,google_account)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(url,username) DO UPDATE SET password=excluded.password,name=excluded.name,
			read_only=excluded.read_only,connection_account=excluded.connection_account,google_account=excluded.google_account
		WHERE contact_connections.google_account='' OR contact_connections.google_account=excluded.google_account RETURNING id`,
		c.URL, c.Username, c.Password, c.Name, c.ReadOnly, c.ConnectionAccount, c.GoogleAccount).Scan(&id); err != nil {
		return err
	}
	for _, b := range c.Books {
		// A new placeholder book stays read-only until the provider confirms its
		// permissions. Discovery matches the path and installs the current name.
		if !strings.HasPrefix(b.Path, "/") || strings.HasPrefix(b.Path, "//") {
			return errors.New("import: invalid CardDAV address book path")
		}
		if _, err := tx.Exec(`INSERT INTO contact_books (connection_id,name,kind,writable,automation,remote_path)
			VALUES(?,?,'carddav',0,?,?) ON CONFLICT(connection_id,remote_path) DO UPDATE SET automation=excluded.automation`,
			id, b.Name, b.Automation, b.Path); err != nil {
			return err
		}
	}
	return nil
}

func importLocalContact(tx *sql.Tx, c contactItemExport) error {
	var fields bytes.Buffer
	if c.UID == "" || c.Name == "" || json.Compact(&fields, c.Fields) != nil || fields.Bytes()[0] != '{' {
		return errors.New("import: invalid local contact")
	}
	if c.VCard != "" {
		card, err := vcard.NewDecoder(strings.NewReader(c.VCard)).Decode()
		if err != nil || strings.TrimSpace(card.Value(vcard.FieldUID)) != c.UID {
			return errors.New("import: invalid local vCard")
		}
	}
	_, err := tx.Exec(`INSERT INTO contacts (book_id,uid,name,search_key,fields,raw)
		SELECT id,?,?,?,?,? FROM contact_books WHERE kind='local'
		ON CONFLICT(book_id,uid) DO UPDATE SET name=excluded.name,search_key=excluded.search_key,
			fields=excluded.fields,raw=excluded.raw,revision=revision+1
		WHERE name<>excluded.name OR search_key<>excluded.search_key OR fields<>excluded.fields OR raw<>excluded.raw`,
		c.UID, c.Name, c.SearchKey, fields.String(), c.VCard)
	return err
}
