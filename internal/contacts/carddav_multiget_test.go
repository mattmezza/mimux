// SPDX-License-Identifier: AGPL-3.0-only
package contacts

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCardDAVMultigetBatchesChangedContacts(t *testing.T) {
	const bookPath = "/people/"
	for _, tc := range []struct {
		name          string
		modified      int
		unsupported   bool
		alterResponse func([]string) []string
		wantReports   int32
		wantGets      int32
	}{
		{name: "batched results", modified: addressBookMultigetBatchSize + 2, wantReports: 2},
		{name: "unsupported report falls back to GET", modified: 3, unsupported: true, wantReports: 1, wantGets: 3},
		{name: "partial result", modified: 3, alterResponse: func(paths []string) []string { return paths[:1] }, wantReports: 1},
		{name: "duplicate result", modified: 3, alterResponse: func(paths []string) []string { paths[0] = paths[1]; return paths }, wantReports: 1},
		{name: "out of book result", modified: 3, alterResponse: func(paths []string) []string { paths[0] = "/other.vcf"; return paths }, wantReports: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reports, gets atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodGet:
					gets.Add(1)
					w.Header().Set("ETag", `"get"`)
					w.Header().Set("Content-Type", "text/vcard; charset=utf-8")
					_, _ = io.WriteString(w, vcardFixture(path.Base(r.URL.Path), "A contact")) // #nosec G705 -- a test fixture sent as vCard to the DAV client
				case "REPORT":
					reports.Add(1)
					if tc.unsupported {
						w.WriteHeader(http.StatusMethodNotAllowed)
						return
					}
					var request struct {
						XMLName xml.Name `xml:"urn:ietf:params:xml:ns:carddav addressbook-multiget"`
						Paths   []string `xml:"DAV: href"`
					}
					if err := xml.NewDecoder(r.Body).Decode(&request); err != nil || r.URL.Path != bookPath || r.Header.Get("Depth") != "0" || len(request.Paths) < 2 || len(request.Paths) > addressBookMultigetBatchSize {
						t.Errorf("invalid multiget request, paths = %d, error = %v", len(request.Paths), err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					paths := request.Paths
					if tc.alterResponse != nil {
						paths = tc.alterResponse(paths)
					}
					w.Header().Set("Content-Type", "application/xml")
					w.WriteHeader(http.StatusMultiStatus)
					_, _ = fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:carddav">`)
					for _, href := range paths {
						_, _ = fmt.Fprintf(w, `<d:response><d:href>%s</d:href><d:propstat><d:prop><d:getetag>"batch"</d:getetag><c:address-data>`, href)
						_ = xml.EscapeText(w, []byte(vcardFixture(path.Base(href), "A contact")))
						_, _ = fmt.Fprint(w, `</c:address-data></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`)
					}
					_, _ = fmt.Fprint(w, `</d:multistatus>`)
				default:
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			remote, err := newRemoteBook(ConnectionConfig{URL: server.URL + bookPath})
			if err != nil {
				t.Fatal(err)
			}
			var changed []listedCard
			for i := range tc.modified {
				changed = append(changed, listedCard{path: fmt.Sprintf("%s%d.vcf", bookPath, i), etag: `"listing"`})
			}
			result, err := remote.fetchChanged(t.Context(), bookRecord{Book: Book{ID: 7}, remotePath: bookPath}, changed)
			if reports.Load() != tc.wantReports || gets.Load() != tc.wantGets {
				t.Fatalf("made %d REPORT and %d GET requests, expected %d REPORT and %d GET", reports.Load(), gets.Load(), tc.wantReports, tc.wantGets)
			}
			if tc.alterResponse != nil {
				if err == nil || result != nil {
					t.Fatal("accepted an incomplete or mis-scoped report")
				}
				return
			}
			if err != nil || len(result) != tc.modified {
				t.Fatalf("got %d cards, err = %v", len(result), err)
			}
			for _, card := range result {
				if card.BookID != 7 || card.UID != path.Base(card.remotePath) || !strings.Contains(card.raw, "\r\nX-PROVIDER:keep-me\r\n") || card.etag == "" {
					t.Fatal("multiget did not preserve the contact identity, source fields and ETag")
				}
			}
		})
	}
}
