// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/dav/davtest"
)

func TestWorkspaceCreationRequiresWritableConnections(t *testing.T) {
	s := serverWith(t, nil, nil)
	router := chi.NewRouter()
	s.mountCalendarRoutes(router)
	s.mountCalendarSettings(router)
	s.mountContactRoutes(router)
	request := func(method, path string, form url.Values, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if form != nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s status = %d, want %d", method, path, w.Code, status)
		}
		return w.Body.String()
	}
	check := func(body, want, absent string) {
		t.Helper()
		if !strings.Contains(body, want) || strings.Contains(body, absent) {
			t.Errorf("want %q and no %q", want, absent)
		}
	}
	event := url.Values{
		"calendar": {"1"}, "title": {"Local event"}, "start_date": {"2027-01-05"}, "end_date": {"2027-01-05"},
		"start_time": {"10:00"}, "end_time": {"11:00"},
	}
	contact := url.Values{"book_id": {"0"}, "name": {"Local contact"}}

	check(request(http.MethodGet, "/calendar", nil, 200), "Connect a writable calendar", `id="calendar-source-1"`)
	check(request(http.MethodGet, "/people", nil, 200), "Connect a writable CardDAV", `id="contacts-book-1"`)
	check(request(http.MethodGet, "/calendar/events/new", nil, 200), "Connect a writable calendar", "data-calendar-editor ")
	check(request(http.MethodGet, "/people/import", nil, 200), "Connect a writable CardDAV", `name="vcard"`)

	davtest.Calendar(t, s.store.DB, 2)
	davtest.AddressBook(t, s.store.DB, 2)
	if _, err := s.store.DB.Exec("UPDATE calendar_sources SET writable=0 WHERE id=2; UPDATE contact_books SET writable=0 WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	request(http.MethodPost, "/calendar/events", url.Values{"title": {"No destination"}}, http.StatusUnprocessableEntity)
	request(http.MethodPost, "/people", contact, http.StatusForbidden)
	for _, id := range []string{"1", "2"} {
		event.Set("calendar", id)
		contact.Set("book_id", id)
		request(http.MethodPost, "/calendar/events", event, http.StatusForbidden)
		request(http.MethodPost, "/people", contact, http.StatusForbidden)
	}

	ics := strings.Join([]string{
		"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Fixture//EN", "BEGIN:VEVENT", "UID:legacy-series",
		"DTSTAMP:20261126T123000Z", "DTSTART:20270105T100000Z", "DTEND:20270105T110000Z",
		"SUMMARY:Legacy series", "RRULE:FREQ=WEEKLY;COUNT=3", "END:VEVENT", "END:VCALENDAR", "",
	}, "\r\n")
	if _, err := s.store.DB.Exec(`INSERT INTO calendar_objects(calendar_id,href,data) VALUES(1,'legacy.ics',?);
		INSERT INTO calendar_entries(object_id,uid) SELECT id,'legacy-series' FROM calendar_objects WHERE href='legacy.ics';
		INSERT INTO contacts(book_id,uid,name,search_key,fields) VALUES(1,'legacy-contact','Legacy contact','legacy contact','{"name":"Legacy contact"}');
		UPDATE calendar_sources SET writable=1 WHERE id=2;
		UPDATE contact_books SET writable=1 WHERE id=2`, ics); err != nil {
		t.Fatal(err)
	}
	check(request(http.MethodGet, "/calendar?date=2027-01-05&view=day", nil, 200), "Legacy series", "Connect a writable calendar to add events.")
	check(request(http.MethodGet, "/calendar/events/new", nil, 200), `value="2" data-calendar-color="1" selected`, `option value="1" data-calendar-color`)
	check(request(http.MethodGet, "/people", nil, 200), "Legacy contact", "Connect a writable CardDAV address book to add contacts.")
	check(request(http.MethodGet, "/people/import", nil, 200), `<option value="2" `, `<option value="1" `)
	check(request(http.MethodGet, "/settings/calendar/1/export", nil, 200), "RRULE:FREQ=WEEKLY;COUNT=3", "Test calendar")
	check(request(http.MethodGet, "/settings/people/books/1/export", nil, 200), "FN:Legacy contact", "Test address book")
}
