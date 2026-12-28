// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSparseCalendarReports(t *testing.T) {
	const collection = "/dav/My%20Calendar/"
	const batched = collection + "batched.ics"
	const downloaded = collection + "direct%20download.ics"
	const event = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//mimux//EN\r\nBEGIN:VEVENT\r\nUID:test\r\n" +
		"DTSTAMP:20261129T080000Z\r\nDTSTART:20261129T090000Z\r\nDTEND:20261129T100000Z\r\nSUMMARY:Fixture\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	entry := func(href, properties string) string {
		return "<D:response><D:href>" + href + "</D:href><D:propstat><D:prop>" +
			properties + "</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>"
	}
	for _, tc := range []struct {
		name  string
		token string
	}{
		{name: "incremental sync", token: "fixture&token"},
		{name: "full calendar query"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.EscapedPath() == downloaded {
					// The calendar data itself is valid even without a DAV-specific content type.
					w.Header().Set("Content-Type", "application/octet-stream")
					w.Header().Set("ETag", `"fresh-direct"`)
					_, _ = fmt.Fprint(w, event)
					return
				}
				if r.URL.EscapedPath() != collection {
					http.NotFound(w, r)
					return
				}
				var properties string
				switch r.Method {
				case "PROPFIND":
					properties = entry(collection, `<D:resourcetype><D:collection/><C:calendar/></D:resourcetype>
						<D:current-user-privilege-set><D:privilege><D:write/></D:privilege></D:current-user-privilege-set>`)
				case "REPORT":
					var query struct {
						XMLName xml.Name
						Token   string   `xml:"DAV: sync-token"`
						Hrefs   []string `xml:"DAV: href"`
					}
					if err := xml.NewDecoder(r.Body).Decode(&query); err != nil {
						t.Error("fixture received invalid calendar request")
						http.Error(w, "bad request", http.StatusBadRequest)
						return
					}
					switch query.XMLName.Local {
					case "sync-collection":
						if tc.token == "" {
							w.WriteHeader(http.StatusNotImplemented)
							return
						}
						if query.Token == tc.token {
							properties = `<D:response><D:href>` + batched + `</D:href><D:status>HTTP/1.1 404 Not Found</D:status></D:response>
								<D:sync-token>later</D:sync-token>`
							break
						}
						properties = `<D:sync-token>fixture&amp;token</D:sync-token>`
						fallthrough
					case "calendar-query":
						// Zoho omits timestamp and data fields. Purelymail may send a
						// non-HTTP timestamp and a 404 for inline calendar data.
						properties += entry(collection, `<D:resourcetype><C:calendar/></D:resourcetype>`)
						properties += entry(batched, `<D:getetag>"listed"</D:getetag>`)
						properties += entry(downloaded, `<D:getetag>"old-direct"</D:getetag><D:getlastmodified>2026-11-29T08:00:00Z</D:getlastmodified>`)
					case "calendar-multiget":
						if strings.Join(query.Hrefs, ",") != batched+","+downloaded {
							t.Error("multiget did not request both missing calendar objects as one batch")
						}
						properties = entry(batched, `<D:getlastmodified>2026-11-29T08:00:00Z</D:getlastmodified>
							<C:calendar-data><![CDATA[`+event+`]]></C:calendar-data>`)
						properties += `<D:response><D:href>` + downloaded + `</D:href><D:propstat><D:prop><C:calendar-data/></D:prop>
							<D:status>HTTP/1.1 404 Not Found</D:status></D:propstat></D:response>`
					default:
						t.Error("unexpected calendar report")
						http.Error(w, "bad request", http.StatusBadRequest)
						return
					}
				default:
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusMultiStatus)
				_, _ = fmt.Fprint(w, "<D:multistatus ", calendarReportNamespaces, ">", properties, "</D:multistatus>")
			}))
			defer provider.Close()
			src := source{Calendar: Calendar{Kind: "caldav"}, endpoint: provider.URL, collection: collection, autoSchedule: true}
			snap, err := pullSnapshot(t.Context(), src)
			if err != nil || !snap.full || snap.token != tc.token || !snap.writable || len(snap.items) != 2 {
				t.Fatalf("sparse provider report produced %d events, token %q, err = %v", len(snap.items), snap.token, err)
			}
			if snap.items[0].href != batched || snap.items[0].etag != `"listed"` ||
				snap.items[1].href != downloaded || snap.items[1].etag != `"fresh-direct"` {
				t.Fatal("the calendar snapshot lost a resource path or ETag")
			}
			if tc.token != "" {
				src.syncToken = snap.token
				changed, err := pullSnapshot(t.Context(), src)
				if err != nil || changed.full || changed.token != "later" || len(changed.items) != 0 ||
					len(changed.deleted) != 1 || changed.deleted[0] != batched {
					t.Fatalf("incremental report failed to remove its deleted resource, err = %v", err)
				}
			}
		})
	}
}

func TestCalendarReportConfirmsEmptyResourceDeletion(t *testing.T) {
	const collection = "/calendar/"
	const emptyEvent = collection + "empty.ics"
	const liveEvent = collection + "live.ics"
	const goodEvent = "BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//test//mimux//EN\nBEGIN:VEVENT\nUID:live\n" +
		"DTSTAMP:20261228T080000Z\nDTSTART:20261228T090000Z\nSUMMARY:Updated event\nEND:VEVENT\nEND:VCALENDAR\n"
	for _, test := range []struct {
		name        string
		probeStatus int
	}{
		{"missing resource", http.StatusNotFound},
		{"resource still exists", http.StatusMultiStatus},
		{"probe unavailable", http.StatusBadGateway},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var properties string
				switch {
				case r.Method == "PROPFIND" && r.URL.Path == collection:
					properties = `<D:response><D:href>` + collection + `</D:href><D:propstat><D:prop>
						<D:resourcetype><D:collection/><C:calendar/></D:resourcetype>
						</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
				case r.Method == "REPORT" && r.URL.Path == collection:
					var report struct{ XMLName xml.Name }
					if err := xml.NewDecoder(r.Body).Decode(&report); err != nil {
						t.Error("invalid report request")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if report.XMLName.Local == "sync-collection" {
						properties = `<D:sync-token>next</D:sync-token>
							<D:response><D:href>` + emptyEvent + `</D:href><D:propstat><D:prop><D:getetag>"stale"</D:getetag></D:prop>
							<D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
							<D:response><D:href>` + liveEvent + `</D:href><D:propstat><D:prop><D:getetag>"updated"</D:getetag>
							<C:calendar-data><![CDATA[` + goodEvent + `]]></C:calendar-data></D:prop>
							<D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
					}
				case r.Method == http.MethodGet && r.URL.Path == emptyEvent:
					// Zoho returns HTTP 200 without a body for a missing event.
					w.WriteHeader(http.StatusOK)
					return
				case r.Method == "PROPFIND" && r.URL.Path == emptyEvent:
					if r.Header.Get("Depth") != "0" {
						t.Error("existence probe should be scoped to the event")
					}
					if test.probeStatus != http.StatusMultiStatus {
						w.WriteHeader(test.probeStatus)
						return
					}
					properties = `<D:response><D:href>` + emptyEvent + `</D:href><D:propstat><D:prop><D:getetag>"current"</D:getetag>
						</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusMultiStatus)
				_, _ = fmt.Fprint(w, "<D:multistatus ", calendarReportNamespaces, ">", properties, "</D:multistatus>")
			}))
			defer provider.Close()

			src := source{Calendar: Calendar{Kind: "caldav"}, endpoint: provider.URL, collection: collection, syncToken: "before", autoSchedule: true}
			snap, err := pullSnapshot(t.Context(), src)
			if test.probeStatus != http.StatusNotFound {
				if err == nil || snap.token != "" || snap.full || len(snap.deleted) != 0 {
					t.Fatalf("unconfirmed deletion must not advance the snapshot: %+v, %v", snap, err)
				}
				return
			}
			if err != nil || snap.full || snap.token != "next" || len(snap.deleted) != 1 || snap.deleted[0] != emptyEvent ||
				len(snap.items) != 1 || snap.items[0].href != liveEvent {
				t.Fatalf("confirmed deletion should let other changes sync: %+v, %v", snap, err)
			}
		})
	}
}
