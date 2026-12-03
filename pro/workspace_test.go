//go:build pro

// SPDX-License-Identifier: LicenseRef-Elastic-2.0

package pro

import (
	"bytes"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/contacts"
	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/ext"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

func TestWorkspaceAPIRequiresScopeAndSourceOptIn(t *testing.T) {
	st := openStore(t)
	davtest.Calendar(t, st.DB, calendar.LocalID)
	davtest.AddressBook(t, st.DB, contacts.LocalBookID)
	cfg := &config.Config{}
	m := mail.NewManager(cfg, st)
	cal, adr := calendar.New(st, m), contacts.New(st)
	handler := routes(ext.Deps{Mail: m, Store: st, Cfg: cfg, Calendar: cal, Contacts: adr}).Handler
	request := func(scopes string) *testAPI {
		return &testAPI{h: handler, st: st, secret: mintToken(t, st, &store.APIToken{Label: scopes, Scopes: scopes})}
	}
	full := request("calendar:read calendar:write calendar:rsvp people:read people:write")
	room := request("mail:read")
	check := func(client *testAPI, status int, method, path string, body any, fragment string) {
		t.Helper()
		rec := client.req(t, method, path, body)
		if rec.Code != status || !strings.Contains(rec.Body.String(), fragment) {
			t.Fatalf("%s %s => %d: %s (expected %d containing %q)", method, path, rec.Code, rec.Body.String(), status, fragment)
		}
	}

	start := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	event := workspaceEventInput{Title: "Release secret", Start: start, End: start.Add(time.Hour)}
	contact := workspaceContactInput{Name: "Private person"}
	check(room, 403, "GET", "/v1/calendars", nil, calendarRead)
	check(room, 403, "GET", "/v1/people", nil, peopleRead)
	check(full, 200, "GET", "/v1/calendars", nil, `"data":[]`)
	check(full, 200, "GET", "/v1/people", nil, `"data":[]`)
	check(full, 404, "POST", "/v1/calendar/events", event, "not_found")
	check(full, 404, "POST", "/v1/people", contact, "not_found")
	check(full, 403, "POST", "/v1/messages/1/calendar-rsvp", workspaceRSVP{Response: "accepted"}, "mail:read")
	check(full, 403, "POST", "/v1/messages/1/calendar-copy", workspaceCopy{CalendarID: 1}, "mail:read")
	if err := cal.SetAutomation(t.Context(), calendar.LocalID, true); err != nil {
		t.Fatal(err)
	}
	if err := adr.SetAutomation(t.Context(), contacts.LocalBookID, true); err != nil {
		t.Fatal(err)
	}
	invite := event
	invite.Notify = true
	check(full, 403, "POST", "/v1/calendar/events", invite, calendarInvite)
	check(full, 201, "POST", "/v1/calendar/events", event, event.Title)
	check(full, 200, "GET", "/v1/calendar/events?from=2026-11-27T00:00:00Z&to=2026-11-29T00:00:00Z", nil, event.Title)
	check(full, 200, "GET", "/v1/calendar/events/1", nil, event.Title)
	check(full, 403, "POST", "/v1/calendar/events/1/invitations", nil, calendarInvite)
	check(full, 403, "DELETE", "/v1/calendar/events/1?notify=true", nil, calendarInvite)
	event.Title = "Release planning"
	check(full, 200, "PUT", "/v1/calendar/events/1", event, event.Title)
	check(full, 201, "POST", "/v1/people", contact, contact.Name)
	check(full, 200, "GET", "/v1/contacts/1", nil, contact.Name)
	contact.Name = "Private person updated"
	check(full, 200, "PUT", "/v1/people/1", contact, contact.Name)
	check(full, 201, "POST", "/v1/people", workspaceContactInput{Name: "Private partner"}, "Private partner")
	check(full, 200, "GET", "/v1/people?q=private&limit=1", nil, `"next_cursor":"1"`)
	check(full, 200, "GET", "/v1/people?q=private&limit=1&cursor=1", nil, contact.Name)
	check(full, 200, "DELETE", "/v1/people/2", nil, `"deleted":true`)

	if err := cal.SetAutomation(t.Context(), calendar.LocalID, false); err != nil {
		t.Fatal(err)
	}
	if err := adr.SetAutomation(t.Context(), contacts.LocalBookID, false); err != nil {
		t.Fatal(err)
	}
	check(full, 200, "GET", "/v1/calendar/events?from=2026-11-27T00:00:00Z&to=2026-11-29T00:00:00Z", nil, `"data":[]`)
	check(full, 404, "GET", "/v1/calendar/events/1", nil, "not_found")
	check(full, 404, "PUT", "/v1/calendar/events/1", event, "not_found")
	check(full, 404, "DELETE", "/v1/calendar/events/1", nil, "not_found")
	check(full, 404, "POST", "/v1/calendar/events/1/rsvp", workspaceRSVP{Response: "accepted", Note: "Thanks for the invitation."}, "not_found")
	check(full, 200, "GET", "/v1/people", nil, `"data":[]`)
	check(full, 404, "GET", "/v1/people?book_id=1", nil, "not_found")
	check(full, 404, "GET", "/v1/people/1", nil, "not_found")
	check(full, 404, "PUT", "/v1/people/1", contact, "not_found")
	check(full, 404, "DELETE", "/v1/people/1", nil, "not_found")
}

func TestWorkspacePendingInvitationsRequireMailAndCalendarAccess(t *testing.T) {
	st := openStore(t)
	davtest.Calendar(t, st.DB, calendar.LocalID)
	ctx := t.Context()
	cfg := &config.Config{}
	m := mail.NewManager(cfg, st)
	cal := calendar.New(st, m)
	handler := routes(ext.Deps{Mail: m, Store: st, Cfg: cfg, Calendar: cal}).Handler
	client := func(scopes string) *testAPI {
		return &testAPI{h: handler, st: st, secret: mintToken(t, st, &store.APIToken{Label: scopes, Scopes: scopes})}
	}
	path := "/v1/calendar/invitations"
	for scopes, missing := range map[string]string{calendarRead: "mail:read", "mail:read": calendarRead} {
		resp := client(scopes).req(t, http.MethodGet, path, nil)
		if resp.Code != http.StatusForbidden || !strings.Contains(resp.Body.String(), missing) {
			t.Fatalf("scopes %q: %d %s", scopes, resp.Code, resp.Body.String())
		}
	}
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO calendar_sources (id,name,kind,writable) VALUES (2,'Private','caldav',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO calendar_defaults (account,calendar_id) VALUES ('private',2)`); err != nil {
		t.Fatal(err)
	}
	if err := cal.SetAutomation(ctx, calendar.LocalID, true); err != nil {
		t.Fatal(err)
	}
	seedInvitation := func(account, title string) (int64, int64) {
		t.Helper()
		folder := seedFolder(t, st, account, "INBOX", "inbox")
		id := seedMsg(t, st, store.Message{Account: account, FolderID: folder, UID: 1})
		if _, err := st.DB.ExecContext(ctx, `INSERT INTO calendar_mail (message_id,state,account,uid,organizer,attendee,title,sequence,starts,ends)
			VALUES (?,'pending',?,?,'organizer@example.test','guest@example.test',?,3,unixepoch()+3600,unixepoch()+7200)`,
			id, account, account+"@example.test", title); err != nil {
			t.Fatal(err)
		}
		return id, folder
	}
	visible, folder := seedInvitation("local", "Visible invitation")
	seedInvitation("private", "Private invitation")
	reader := client("calendar:read mail:read")
	list := func() []workspacePendingInvitation {
		t.Helper()
		resp := reader.req(t, http.MethodGet, path, nil)
		if resp.Code != http.StatusOK {
			t.Fatalf("pending invitations: %d %s", resp.Code, resp.Body.String())
		}
		var out workspaceList[workspacePendingInvitation]
		decodeBody(t, resp, &out)
		return out.Data
	}
	items := list()
	if len(items) != 1 || items[0].MessageID != visible || items[0].FolderID != folder || items[0].CalendarID != calendar.LocalID ||
		items[0].Title != "Visible invitation" || items[0].UID != "local@example.test" || items[0].Sequence != 3 {
		t.Fatalf("pending invitations = %+v", items)
	}
	if err := cal.SetAutomation(ctx, calendar.LocalID, false); err != nil {
		t.Fatal(err)
	}
	if items := list(); len(items) != 0 {
		t.Fatalf("pending invitations after opt-out = %+v", items)
	}
}

// seedMeetingMessage uses the Calendar field of the persisted parsed mail
// body. Gob fills the other cached fields with their zero values.
func seedMeetingMessage(t *testing.T, st *store.Store) (messageID, folderID int64) {
	t.Helper()
	const account = "a1"
	if err := st.UpsertAccount(config.Account{Name: account, Email: "me@example.test", IMAPHost: "imap.example.test", SMTPHost: "smtp.example.test"}); err != nil {
		t.Fatal(err)
	}
	folderID = seedFolder(t, st, account, "INBOX", "inbox")
	messageID = seedMsg(t, st, store.Message{
		Account: account, FolderID: folderID, UID: 1,
		FromAddress: "organizer@example.test", ToAddresses: "me@example.test",
	})
	const invitation = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//mimux test//EN\r\nMETHOD:REQUEST\r\n" +
		"BEGIN:VEVENT\r\nUID:meeting@example.test\r\nDTSTAMP:20261126T123000Z\r\nSEQUENCE:3\r\nDTSTART:20261201T093000Z\r\n" +
		"DTEND:20261201T103000Z\r\nRRULE:FREQ=DAILY;COUNT=2\r\nSUMMARY:Planning\r\nLOCATION:https://example.test/meeting\r\n" +
		"ORGANIZER:mailto:organizer@example.test\r\nATTENDEE;RSVP=TRUE:mailto:me@example.test\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	var body bytes.Buffer
	if err := gob.NewEncoder(&body).Encode(struct{ Calendar []byte }{[]byte(invitation)}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMessageBody(messageID, body.Bytes()); err != nil {
		t.Fatal(err)
	}
	return messageID, folderID
}

func TestWorkspaceAPIReadsInvitationMessageOnlyWithBothScopesAndOptIn(t *testing.T) {
	st := openStore(t)
	davtest.Calendar(t, st.DB, calendar.LocalID)
	ctx := t.Context()
	id, folder := seedMeetingMessage(t, st)
	cfg := &config.Config{}
	manager := mail.NewManager(cfg, st)
	cal := calendar.New(st, manager)
	handler := routes(ext.Deps{Mail: manager, Store: st, Cfg: cfg, Calendar: cal}).Handler
	client := func(scopes string) *testAPI {
		return &testAPI{h: handler, st: st, secret: mintToken(t, st, &store.APIToken{Label: scopes, Scopes: scopes})}
	}
	const occurrence = "20261202T093000Z"
	path := fmt.Sprintf("/v1/messages/%d/calendar-invitation?occurrence=%s", id, occurrence)
	for scopes, missing := range map[string]string{calendarRead: "mail:read", "mail:read": calendarRead} {
		resp := client(scopes).req(t, http.MethodGet, path, nil)
		if resp.Code != http.StatusForbidden || !strings.Contains(resp.Body.String(), missing) {
			t.Fatalf("scopes %q: %d %s", scopes, resp.Code, resp.Body.String())
		}
	}
	reader := client("calendar:read mail:read")
	resp := reader.req(t, http.MethodGet, path, nil)
	if resp.Code != http.StatusNotFound || strings.Contains(resp.Body.String(), "Planning") {
		t.Fatalf("opted-out calendar returned %d %s", resp.Code, resp.Body.String())
	}
	if err := cal.SetAutomation(ctx, calendar.LocalID, true); err != nil {
		t.Fatal(err)
	}
	resp = reader.req(t, http.MethodGet, path, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("invitation returned %d %s", resp.Code, resp.Body.String())
	}
	var out calendar.MessageInvitation
	decodeBody(t, resp, &out)
	event := out.Event
	if out.MessageID != id || out.FolderID != folder || out.Method != "REQUEST" || out.Sequence != 3 || !out.Current ||
		event.CalendarID != calendar.LocalID || event.ID != 0 || event.UID != "meeting@example.test" ||
		event.Occurrence != occurrence || event.Start.Format(time.RFC3339) != "2026-12-02T09:30:00Z" ||
		event.Location != "https://example.test/meeting" || !event.CanRespond || event.Response != "needs-action" {
		t.Fatalf("unexpected invitation response: %+v", out)
	}
}

func TestWorkspaceAPIAddressesMovedOccurrencesByOriginalKey(t *testing.T) {
	st := openStore(t)
	davtest.Calendar(t, st.DB, calendar.LocalID)
	cfg := &config.Config{}
	manager := mail.NewManager(cfg, st)
	cal := calendar.New(st, manager)
	if err := cal.SetAutomation(t.Context(), calendar.LocalID, true); err != nil {
		t.Fatal(err)
	}
	handler := routes(ext.Deps{Mail: manager, Store: st, Cfg: cfg, Calendar: cal}).Handler
	scope := "calendar:read calendar:write"
	client := &testAPI{h: handler, st: st, secret: mintToken(t, st, &store.APIToken{Label: scope, Scopes: scope})}
	exchange := func(method, path string, in, out any, status int) {
		t.Helper()
		rec := client.req(t, method, path, in)
		if rec.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, rec.Code, status, rec.Body.String())
		}
		decodeBody(t, rec, out)
	}

	start := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	in := workspaceEventInput{Title: "Review", Start: start, End: start.Add(time.Hour), RecurrenceRule: "FREQ=DAILY;COUNT=3"}
	const base = "/v1/calendar/events"
	var series, single calendar.Event
	exchange(http.MethodPost, base, in, &series, http.StatusCreated)
	if series.SeriesID != series.ID || series.ID != 1 {
		t.Fatalf("series = %+v", series)
	}
	const key = "20261128T090000Z"
	const seriesEndpoint = base + "/1"
	const occurrenceEndpoint = seriesEndpoint + "?occurrence=" + key
	exchange(http.MethodGet, occurrenceEndpoint, nil, &single, http.StatusOK)
	if single.Occurrence != key || !single.Start.Equal(start.AddDate(0, 0, 1)) {
		t.Fatalf("single occurrence = %+v", single)
	}
	edit := workspaceEventInput{Title: "Later review", Start: single.Start.Add(3 * time.Hour), End: single.End.Add(3 * time.Hour),
		Revision: single.Revision, Occurrence: key}
	exchange(http.MethodPut, seriesEndpoint, edit, &single, http.StatusOK)
	if single.ID == series.ID || single.SeriesID != series.ID || single.Occurrence != key || !single.Start.Equal(edit.Start) {
		t.Fatalf("move changed the original occurrence key: %+v", single)
	}
	exchange(http.MethodGet, seriesEndpoint, nil, &series, http.StatusOK)
	if series.Title != "Review" || !series.Start.Equal(start) {
		t.Fatalf("occurrence edit unexpectedly changed the master: %+v", series)
	}
	exchange(http.MethodDelete, occurrenceEndpoint, nil, &workspaceDeleted{}, http.StatusOK)
	var list workspaceList[calendar.Event]
	exchange(http.MethodGet, base+"?from=2026-11-27T00:00:00Z&to=2026-11-30T00:00:00Z", nil, &list, http.StatusOK)
	if len(list.Data) != 2 || list.Data[0].Occurrence != "20261127T090000Z" || list.Data[1].Occurrence != "20261129T090000Z" {
		t.Fatalf("occurrence list after deletion = %+v", list)
	}
}

func TestWorkspaceMCPRecurringOccurrence(t *testing.T) {
	cs, api, st := mcpSession(t, "calendar:read calendar:write")
	davtest.Calendar(t, st.DB, calendar.LocalID)
	if err := api.deps.Calendar.SetAutomation(t.Context(), calendar.LocalID, true); err != nil {
		t.Fatal(err)
	}
	var series, occurrence calendar.Event
	structuredOf(t, callTool(t, cs, "create_calendar_event", map[string]any{
		"title": "Monthly review", "start": "2026-11-10T10:00:00Z", "end": "2026-11-10T11:00:00Z",
		"recurrence_rule": "FREQ=MONTHLY;BYDAY=2TU;COUNT=3",
	}), &series)
	structuredOf(t, callTool(t, cs, "get_calendar_event", map[string]any{
		"id": series.ID, "occurrence": "20261208T100000Z",
	}), &occurrence)
	if occurrence.SeriesID != series.ID || occurrence.Occurrence != "20261208T100000Z" {
		t.Fatalf("MCP occurrence = %+v", occurrence)
	}
}

func TestWorkspaceMCPToolScopes(t *testing.T) {
	cs, a, st := mcpSession(t, "calendar:write calendar:rsvp contacts:read")
	davtest.Calendar(t, st.DB, calendar.LocalID)
	names := toolNames(t, cs)
	for _, allowed := range []string{"create_calendar_event", "respond_to_calendar_event", "search_people", "search_contacts", "get_person", "get_contact"} {
		if !names[allowed] {
			t.Errorf("missing tool %s", allowed)
		}
	}
	for _, forbidden := range []string{"list_calendars", "send_calendar_invitations", "respond_to_calendar_message", "copy_message_event", "update_person", "update_contact"} {
		if names[forbidden] {
			t.Errorf("exposed tool %s without scope", forbidden)
		}
	}
	input := map[string]any{"title": "MCP event", "start": "2026-11-27T10:00:00Z", "end": "2026-11-27T11:00:00Z"}
	if res := callTool(t, cs, "create_calendar_event", input); !res.IsError {
		t.Fatal("created an event on a calendar without automation")
	}
	if err := a.deps.Calendar.SetAutomation(t.Context(), calendar.LocalID, true); err != nil {
		t.Fatal(err)
	}
	var event calendar.Event
	structuredOf(t, callTool(t, cs, "create_calendar_event", input), &event)
	if event.ID <= 0 || event.Title != "MCP event" {
		t.Fatalf("calendar tool response: %+v", event)
	}
	input["notify"] = true
	if res := callTool(t, cs, "create_calendar_event", input); !res.IsError {
		t.Fatal("sent an event without the invitation scope")
	}
}

func TestWorkspaceMCPInvitationNoteIsOptional(t *testing.T) {
	cs, _, _ := mcpSession(t, "calendar:rsvp mail:read")
	result, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, tool := range result.Tools {
		if tool.Name != "respond_to_calendar_event" && tool.Name != "respond_to_calendar_message" {
			continue
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties map[string]json.RawMessage
			Required   []string
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		if len(schema.Properties["note"]) == 0 || slices.Contains(schema.Required, "note") {
			t.Fatalf("%s did not expose an optional note: %s", tool.Name, raw)
		}
		checked++
	}
	if checked != 2 {
		t.Fatalf("checked %d RSVP tools", checked)
	}
}

func TestWorkspacePendingInvitationsMCPToolScopes(t *testing.T) {
	const name = "list_pending_calendar_invitations"
	for _, scopes := range []string{calendarRead, "mail:read"} {
		cs, _, _ := mcpSession(t, scopes)
		if toolNames(t, cs)[name] {
			t.Errorf("exposed pending invitation tool with only %s", scopes)
		}
	}
	cs, _, _ := mcpSession(t, calendarRead+" mail:read")
	if !toolNames(t, cs)[name] {
		t.Fatal("pending invitation tool missing with both scopes")
	}
	if result := callTool(t, cs, name, map[string]any{}); result.IsError {
		t.Fatalf("pending invitation tool call: %+v", result)
	}
}

func TestWorkspaceCLIForwardsNestedCommands(t *testing.T) {
	var event workspaceEventInput
	create := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != calendarEventPath || r.Header.Get("Authorization") != "Bearer mimux_pat_test" {
			t.Errorf("unexpected calendar request: %s %s", r.Method, r.URL)
		}
		if decodeJSON(w, r, &event) {
			writeJSONStatus(w, http.StatusCreated, calendar.Event{ID: 7, Title: event.Title})
		}
	}
	input := `{"title":"Review","start":"2026-11-27T10:00:00Z","end":"2026-11-27T11:00:00Z"}`
	code, out, stderr := cliRun(t, create, input, "calendar", "create", "--json")
	if code != 0 || event.Title != "Review" || !strings.Contains(out, `"id":7`) {
		t.Fatalf("calendar create exit %d, event=%+v, out=%q, stderr=%q", code, event, out, stderr)
	}
	search := func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != peoplePath || q.Get("q") != "Ada Lovelace" || q.Get("limit") != "5" {
			t.Errorf("unexpected contact request: %s %s", r.Method, r.URL)
		}
		writeList(w, []contacts.Contact{{Name: "Ada Lovelace"}}, "")
	}
	code, out, stderr = cliRun(t, search, "", "people", "search", "Ada Lovelace", "--limit", "5")
	if code != 0 || !strings.Contains(out, "Ada Lovelace") {
		t.Fatalf("contact search exit %d, out=%q, stderr=%q", code, out, stderr)
	}
	legacySearch := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/contacts" {
			t.Errorf("unexpected legacy contact request: %s %s", r.Method, r.URL)
		}
		writeList(w, []contacts.Contact{{Name: "Ada Lovelace"}}, "")
	}
	code, out, stderr = cliRun(t, legacySearch, "", "contacts", "search", "Ada Lovelace")
	if code != 0 || !strings.Contains(out, "Ada Lovelace") {
		t.Fatalf("legacy contact search exit %d, out=%q, stderr=%q", code, out, stderr)
	}
	pending := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != calendarInvitationsPath {
			t.Errorf("unexpected pending invitation request: %s %s", r.Method, r.URL)
		}
		writeList(w, []workspacePendingInvitation{{MessageID: 23, Title: "Upcoming review"}}, "")
	}
	code, out, stderr = cliRun(t, pending, "", "calendar", "pending", "--json")
	if code != 0 || !strings.Contains(out, `"message_id":23`) {
		t.Fatalf("calendar pending exit %d, out=%q, stderr=%q", code, out, stderr)
	}
}
