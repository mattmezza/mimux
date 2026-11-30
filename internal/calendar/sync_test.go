// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestCalDAVDiscoveryDistinguishesServerAndCollectionURLs(t *testing.T) {
	const (
		principal      = "/account/"
		primary        = "/account/my%20calendar/"
		shared         = "/account/shared/"
		rootProperties = `<d:resourcetype><d:collection/></d:resourcetype><d:current-user-principal><d:href>/account/</d:href></d:current-user-principal>`
		homeProperties = `<c:calendar-home-set><d:href>/account/</d:href></c:calendar-home-set>
			<c:calendar-user-address-set><d:href>mailto:person@example.net</d:href></c:calendar-user-address-set>`
		calendarType = `<d:resourcetype><d:collection/><c:calendar/></d:resourcetype>`
		writeAccess  = `<d:current-user-privilege-set><d:privilege><d:write/></d:privilege></d:current-user-privilege-set>`
		readAccess   = `<d:current-user-privilege-set><d:privilege><d:read/></d:privilege></d:current-user-privilege-set>`
	)
	entry := func(href, properties string) string {
		return "<d:response><d:href>" + href + "</d:href><d:propstat><d:prop>" + properties +
			"</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>"
	}
	first := entry(primary, calendarType+writeAccess+"<d:displayname>My calendar</d:displayname>")
	second := entry(shared, calendarType+readAccess+"<d:displayname>Shared calendar</d:displayname>")
	var completeReport atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if username, password, _ := r.BasicAuth(); username != "person" || password != "fixture" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == "REPORT" {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			if completeReport.Load() {
				_, _ = fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:"><d:sync-token>complete</d:sync-token></d:multistatus>`)
			} else {
				_, _ = fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:"><d:sync-token>incomplete</d:sync-token><d:response><d:href>/account/my%20calendar/truncated.ics</d:href><d:status>HTTP/1.1 507 Insufficient Storage</d:status></d:response></d:multistatus>`)
			}
			return
		}
		if r.Method == http.MethodOptions {
			w.Header().Set("DAV", "calendar-access, calendar-auto-schedule")
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Method != "PROPFIND" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var properties string
		switch r.URL.EscapedPath() {
		case "/":
			properties = entry("/", rootProperties)
		case principal:
			properties = entry(principal, rootProperties+homeProperties)
			if r.Header.Get("Depth") == "1" {
				properties += first + second
			}
		case primary:
			properties = first
		case shared:
			properties = second
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">`, properties, "</d:multistatus>")
	}))
	defer provider.Close()

	setup := Setup{Kind: "caldav", URL: provider.URL + "/", Username: "person", Password: "fixture"}
	all, err := discover(t.Context(), setup)
	if err != nil || len(all.calendars) != 2 || all.calendars[0].Path != primary || !all.calendars[0].Writable || all.calendars[1].Writable {
		t.Fatalf("CalDAV account discovery = %+v, err = %v", all.calendars, err)
	}
	setup.URL = provider.URL + primary
	direct, err := discover(t.Context(), setup)
	if err != nil || len(direct.calendars) != 1 || direct.calendars[0] != all.calendars[0] {
		t.Fatalf("CalDAV escaped collection discovery = %+v, err = %v", direct.calendars, err)
	}
	setup.URL = provider.URL + shared
	direct, err = discover(t.Context(), setup)
	if err != nil || len(direct.calendars) != 1 || direct.calendars[0] != all.calendars[1] {
		t.Fatalf("CalDAV read-only shared calendar discovery = %+v, err = %v", direct.calendars, err)
	}

	restored := source{
		Calendar: Calendar{Kind: "caldav"}, endpoint: provider.URL, collection: primary,
		username: "person", password: "fixture",
	}
	snapshot, err := pullSnapshot(t.Context(), restored)
	if err == nil || snapshot.full || snapshot.token != "" {
		t.Fatalf("a partial CalDAV result must never replace the local calendar or advance its sync token: %+v, err = %v", snapshot, err)
	}
	completeReport.Store(true)
	snapshot, err = pullSnapshot(t.Context(), restored)
	if err != nil || !snapshot.writable || !snapshot.autoSchedule || snapshot.addresses != "person@example.net" {
		t.Fatalf("initial sync did not re-discover scheduling capabilities: %+v, err = %v", snapshot, err)
	}
}
