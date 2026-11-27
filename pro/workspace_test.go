//go:build pro

// SPDX-License-Identifier: LicenseRef-Elastic-2.0

package pro

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/contacts"
	"github.com/mattmezza/mimux/internal/ext"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

func TestWorkspaceAPIRequiresScopeAndSourceOptIn(t *testing.T) {
	st := openStore(t)
	cfg := &config.Config{}
	m := mail.NewManager(cfg, st)
	cal, adr := calendar.New(st, m), contacts.New(st)
	handler := routes(ext.Deps{Mail: m, Store: st, Cfg: cfg, Calendar: cal, Contacts: adr}).Handler
	request := func(scopes string) *testAPI {
		return &testAPI{h: handler, st: st, secret: mintToken(t, st, &store.APIToken{Label: scopes, Scopes: scopes})}
	}
	full := request("calendar:read calendar:write calendar:rsvp contacts:read contacts:write")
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
	check(room, 403, "GET", "/v1/contacts", nil, contactsRead)
	check(full, 200, "GET", "/v1/calendars", nil, `"data":[]`)
	check(full, 200, "GET", "/v1/contacts", nil, `"data":[]`)
	check(full, 404, "POST", "/v1/calendar/events", event, "not_found")
	check(full, 404, "POST", "/v1/contacts", contact, "not_found")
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
	check(full, 201, "POST", "/v1/contacts", contact, contact.Name)
	contact.Name = "Private person updated"
	check(full, 200, "PUT", "/v1/contacts/1", contact, contact.Name)
	check(full, 201, "POST", "/v1/contacts", workspaceContactInput{Name: "Private partner"}, "Private partner")
	check(full, 200, "GET", "/v1/contacts?q=private&limit=1", nil, `"next_cursor":"1"`)
	check(full, 200, "GET", "/v1/contacts?q=private&limit=1&cursor=1", nil, contact.Name)
	check(full, 200, "DELETE", "/v1/contacts/2", nil, `"deleted":true`)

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
	check(full, 404, "POST", "/v1/calendar/events/1/rsvp", workspaceRSVP{Response: "accepted"}, "not_found")
	check(full, 200, "GET", "/v1/contacts", nil, `"data":[]`)
	check(full, 404, "GET", "/v1/contacts?book_id=1", nil, "not_found")
	check(full, 404, "GET", "/v1/contacts/1", nil, "not_found")
	check(full, 404, "PUT", "/v1/contacts/1", contact, "not_found")
	check(full, 404, "DELETE", "/v1/contacts/1", nil, "not_found")
}

func TestWorkspaceMCPToolScopes(t *testing.T) {
	cs, a, _ := mcpSession(t, "calendar:write calendar:rsvp contacts:read")
	names := toolNames(t, cs)
	for _, allowed := range []string{"create_calendar_event", "respond_to_calendar_event", "search_contacts"} {
		if !names[allowed] {
			t.Errorf("missing tool %s", allowed)
		}
	}
	for _, forbidden := range []string{"list_calendars", "send_calendar_invitations", "respond_to_calendar_message", "copy_message_event", "update_contact"} {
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
		if r.Method != http.MethodGet || r.URL.Path != contactPath || q.Get("q") != "Ada Lovelace" || q.Get("limit") != "5" {
			t.Errorf("unexpected contact request: %s %s", r.Method, r.URL)
		}
		writeList(w, []contacts.Contact{{Name: "Ada Lovelace"}}, "")
	}
	code, out, stderr = cliRun(t, search, "", "contacts", "search", "Ada Lovelace", "--limit", "5")
	if code != 0 || !strings.Contains(out, "Ada Lovelace") {
		t.Fatalf("contact search exit %d, out=%q, stderr=%q", code, out, stderr)
	}
}
