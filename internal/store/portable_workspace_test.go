// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestPortableMultipleLocalCalendars(t *testing.T) {
	const key = "/local/4f22d5fb-067b-4a4a-a74f-20bbd2886290/"
	src := open(t)
	exec := func(st *Store, query string, values ...any) {
		t.Helper()
		if _, err := st.DB.Exec(query, values...); err != nil {
			t.Fatal(err)
		}
	}
	exec(src, "UPDATE calendar_sources SET name='Personal renamed',palette_color=7 WHERE id=1")
	exec(src, `INSERT INTO calendar_sources(id,kind,collection,name,writable,palette_color,automation)
		VALUES (2,'local',?,'Volunteering',1,10,1)`, key)
	if err := src.SetSetting(CalendarEventDefaultsSetting, `{"calendar_id":2,"identity":"test@example.net"}`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{1, 2} {
		uid := fmt.Sprintf("event-%d", id)
		data := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//mimux fixture//EN\r\nBEGIN:VEVENT\r\nUID:" + uid +
			"\r\nDTSTAMP:20261127T000000Z\r\nDTSTART:20261201T093000Z\r\nSUMMARY:Test\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
		exec(src, "INSERT INTO calendar_objects (id,calendar_id,href,data) VALUES (?,?,'same.ics',?)", id, id, data)
		exec(src, "INSERT INTO calendar_entries (object_id,uid) VALUES (?,?)", id, uid)
	}
	backup, err := src.Export()
	if err != nil {
		t.Fatal(err)
	}
	dst := open(t)
	exec(dst, `INSERT INTO calendar_sources(id,name,kind,endpoint) VALUES (2,'Unrelated','ics','https://other.example/feed.ics')`)
	for i := 0; i < 2; i++ {
		if _, err := dst.Import(backup); err != nil {
			t.Fatal(err)
		}
	}
	var total int
	if err := dst.DB.QueryRow(`SELECT COUNT(*) FROM calendar_sources c
		JOIN calendar_objects o ON o.calendar_id=c.id JOIN calendar_entries e ON e.object_id=o.id
		WHERE (c.id=1 AND c.name='Personal renamed' AND c.palette_color=7 AND e.uid='event-1')
		OR (c.id>2 AND c.collection=? AND c.name='Volunteering' AND c.palette_color=10 AND c.automation=1 AND e.uid='event-2')`, key).Scan(&total); err != nil || total != 2 {
		t.Fatalf("local calendar metadata and event mapping count: %d, %v", total, err)
	}
	raw, _ := dst.Setting(CalendarEventDefaultsSetting)
	var defaults CalendarEventDefaults
	if err := json.Unmarshal([]byte(raw), &defaults); err != nil || defaults.CalendarID <= 2 || defaults.Identity != "test@example.net" {
		t.Fatalf("default calendar was not remapped: %+v, %v", defaults, err)
	}
}

func TestPortableWorkspaceRoundTrip(t *testing.T) {
	src := open(t)
	seedConfig(t, src)
	exec := func(s *Store, query string, params ...any) {
		t.Helper()
		if _, err := s.DB.Exec(query, params...); err != nil {
			t.Fatal(err)
		}
	}
	const (
		calendarURL = "https://calendar.example/dav/"
		bookURL     = "https://contacts.example/dav/"
		collection  = "/me/shared/"
	)
	exec(src, `UPDATE calendar_sources SET automation=1 WHERE kind='local'`)
	exec(src, `UPDATE contact_books SET automation=1 WHERE kind='local'`)
	exec(src, `INSERT INTO calendar_sources
		(id,name,kind,endpoint,collection,username,password,writable,automation,auto_schedule,scheduling_addresses,sync_token,last_synced)
		VALUES(2,'Work','caldav',?,?, 'user','caldav-fixture',1,1,1,'me@example.net','old-calendar-token',7),
		      (3,'Feed','ics','https://feeds.example/events.ics','','','feed-fixture',0,0,0,'','old-feed-token',7)`, calendarURL, collection)
	exec(src, `INSERT INTO calendar_defaults(account,calendar_id) VALUES('work',2)`)
	const eventData = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//mimux fixture//EN\r\n" +
		"BEGIN:VEVENT\r\nUID:gathering\r\nDTSTAMP:20261127T000000Z\r\nDTSTART:20261201T093000Z\r\nDTEND:20261201T103000Z\r\n" +
		"ORGANIZER:mailto:organizer@example.net\r\nATTENDEE;PARTSTAT=TENTATIVE:mailto:me@example.net\r\nSUMMARY:Personal event\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:gathering\r\nRECURRENCE-ID:20261208T093000Z\r\nDTSTAMP:20261127T000000Z\r\nDTSTART:20261208T093000Z\r\nDTEND:20261208T103000Z\r\n" +
		"ORGANIZER:mailto:organizer@example.net\r\nATTENDEE;PARTSTAT=DECLINED:mailto:me@example.net\r\nSUMMARY:Personal event\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	exec(src, `INSERT INTO calendar_objects (id,calendar_id,href,data) VALUES
		(1,1,'event.ics',?),(2,2,'/me/shared/cached.ics','REMOTE_EVENT_CACHE')`, eventData)
	exec(src, `INSERT INTO calendar_entries (object_id,uid,recurrence_id,mail_account,attendee,message_id,response)
		VALUES (1,'gathering','','work','me@example.net',100,'tentative'),
		(1,'gathering','20261208T093000Z','work','me@example.net',101,'declined')`)
	exec(src, `INSERT INTO calendar_scheduling (operation,event_id,calendar_id,account,sender,recipients,method,subject,data)
		VALUES('pending-operation',1,1,'work','me@example.net','[]','REPLY','Pending invitation','PENDING_MAIL')`)
	exec(src, `INSERT INTO workspace_changes (event,source_id,resource_id,origin) VALUES ('calendar.event.updated',1,1,'mimux')`)
	exec(src, `INSERT INTO contact_connections (id,name,url,username,password,read_only)
		VALUES(1,'Friends',?,'user','carddav-fixture',1)`, bookURL)
	exec(src, `INSERT INTO contact_books (id,connection_id,name,kind,writable,automation,remote_path,last_synced)
		VALUES(2,1,'Friends book','carddav',0,1,'/me/friends/','2026-11-27T00:00:00Z')`)
	const rawVCard = "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:friend\r\nFN:Ada Friend\r\nX-CUSTOM:kept\r\nEND:VCARD\r\n"
	exec(src, `INSERT INTO contacts (book_id,uid,name,search_key,fields,raw) VALUES
		(1,'friend','Ada Friend','ada friend','{"name":"Ada Friend","emails":["ada@example.net"]}',?),
		(2,'cached-contact','CACHED_CONTACT','cached contact','{}','')`, rawVCard)

	portable, err := src.Export()
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.MarshalIndent(portable, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	for _, excluded := range []string{"REMOTE_EVENT_CACHE", "CACHED_CONTACT", "old-calendar-token", "old-feed-token", "PENDING_MAIL", "pending-operation", "calendar.event.updated", "message_id"} {
		if strings.Contains(string(body), excluded) {
			t.Errorf("export contains excluded workspace data %q", excluded)
		}
	}
	var decoded ConfigExport
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}

	dst := open(t)
	// IDs from the export belong to the original database.
	exec(dst, `INSERT INTO calendar_sources(id,name,kind,endpoint) VALUES(2,'Unrelated','ics','https://other.example/feed.ics')`)
	exec(dst, `INSERT INTO contact_connections(id,name,url) VALUES(1,'Unrelated','https://other.example/books/')`)
	for i := 0; i < 2; i++ {
		sum, err := dst.Import(decoded)
		if err != nil || sum.CalendarSources != 2 || sum.CalendarObjects != 1 || sum.CardDAVConnections != 1 || sum.Contacts != 1 {
			t.Fatalf("import summary = %+v, err = %v", sum, err)
		}
	}
	var defaultID int64
	var password string
	var writable, automation, autoSchedule bool
	var token, scheduleAddresses string
	err = dst.DB.QueryRow(`SELECT s.id,s.password,s.writable,s.automation,s.auto_schedule,s.scheduling_addresses,s.sync_token
		FROM calendar_defaults d JOIN calendar_sources s ON s.id=d.calendar_id
		WHERE d.account='work' AND s.endpoint=? AND s.collection=?`, calendarURL, collection).
		Scan(&defaultID, &password, &writable, &automation, &autoSchedule, &scheduleAddresses, &token)
	if err != nil || defaultID <= 2 || password != "caldav-fixture" || writable || !automation || autoSchedule || scheduleAddresses != "" || token != "" {
		t.Fatalf("restored calendar settings invalid, err = %v", err)
	}
	var count int
	err = dst.DB.QueryRow(`SELECT COUNT(*) FROM calendar_entries
		WHERE ((recurrence_id='' AND response='tentative') OR (recurrence_id='20261208T093000Z' AND response='declined'))
		AND attendee='me@example.net' AND mail_account='work' AND message_id=0 AND revision=1`).Scan(&count)
	if err != nil || count != 2 {
		t.Fatalf("restored local participation rows = %d, err = %v", count, err)
	}
	var readOnly bool
	err = dst.DB.QueryRow(`SELECT c.password,c.read_only,b.writable,b.automation FROM contact_connections c
		JOIN contact_books b ON b.connection_id=c.id WHERE c.url=? AND c.username='user' AND b.remote_path='/me/friends/'`, bookURL).
		Scan(&password, &readOnly, &writable, &automation)
	if err != nil || password != "carddav-fixture" || !readOnly || writable || !automation {
		t.Fatalf("restored CardDAV settings invalid, err = %v", err)
	}
	var raw string
	var revision int64
	err = dst.DB.QueryRow(`SELECT raw,revision FROM contacts WHERE uid='friend'`).Scan(&raw, &revision)
	if err != nil || raw != rawVCard || revision != 1 {
		t.Fatalf("local contact lost raw vCard or idempotency, revision = %d, err = %v", revision, err)
	}
	var jobs, journal, events, contacts, calendars, books int
	err = dst.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM calendar_scheduling),(SELECT COUNT(*) FROM workspace_changes),
		(SELECT COUNT(*) FROM calendar_objects),(SELECT COUNT(*) FROM contacts),
		(SELECT COUNT(*) FROM calendar_sources),(SELECT COUNT(*) FROM contact_books)`).
		Scan(&jobs, &journal, &events, &contacts, &calendars, &books)
	if err != nil || jobs != 0 || journal != 0 || events != 1 || contacts != 1 || calendars != 4 || books != 2 {
		t.Fatalf("workspace import created unexpected rows: jobs=%d changes=%d events=%d contacts=%d calendars=%d books=%d, err=%v",
			jobs, journal, events, contacts, calendars, books, err)
	}

	for version := 1; version <= 4; version++ {
		if _, err := dst.Import(ConfigExport{Version: version, Settings: map[string]string{"ai_api_key": "old-format"}}); err != nil {
			t.Fatalf("version %d import: %v", version, err)
		}
	}
	var localCalendar, localBook bool
	err = dst.DB.QueryRow(`SELECT (SELECT automation FROM calendar_sources WHERE kind='local'),
		(SELECT automation FROM contact_books WHERE kind='local')`).Scan(&localCalendar, &localBook)
	if err != nil || !localCalendar || !localBook {
		t.Fatalf("older backup changed local automation grants: calendar=%t contacts=%t, err=%v", localCalendar, localBook, err)
	}
}
