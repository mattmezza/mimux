// SPDX-License-Identifier: AGPL-3.0-only
package contacts

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mattmezza/mimux/internal/dav/davtest"
)

func vcardFixture(uid, name string) string {
	return "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:" + uid + "\r\nFN:" + name + "\r\nN:" + name + ";;;;\r\nX-PROVIDER:keep-me\r\nEND:VCARD\r\n"
}

func TestCardDAVMirrorsAndWritesWithRevision(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		first, second, changed, saved string
	}{
		{"quoted ETags", `"one"`, `"two"`, `"changed"`, `"saved"`},
		{"Zoho timestamp ETags", "2026-11-20T14:20:06Z", "2026-11-20T14:30:04Z", "2026-11-22T09:00:00Z", "2026-11-29T14:30:00Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testCardDAVMirrorsAndWritesWithRevision(t, tc.first, tc.second, tc.changed, tc.saved)
		})
	}
}

func testCardDAVMirrorsAndWritesWithRevision(t *testing.T, first, second, changed, saved string) {
	t.Helper()
	ctx := t.Context()
	s := openTestService(t)
	type resource struct{ raw, etag string }
	resources := map[string]resource{
		"/user/personal/one.vcf": {vcardFixture("one", "Ada"), first},
		"/user/personal/two.vcf": {vcardFixture("two", "Berta"), second},
	}
	var mutex sync.Mutex
	partial := false
	const bookPath = "/user/personal/"
	response := func(href, properties string) string {
		return "<d:response><d:href>" + href + "</d:href><d:propstat><d:prop>" + properties +
			"</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>"
	}
	book := response(bookPath, "<d:resourcetype><d:collection/><a:addressbook/></d:resourcetype>"+
		"<d:displayname>People</d:displayname><d:current-user-privilege-set><d:privilege><d:write/></d:privilege></d:current-user-privilege-set>")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, _ := r.BasicAuth()
		if user != "user" || password != "fixture" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mutex.Lock()
		defer mutex.Unlock()
		switch r.Method {
		case "PROPFIND":
			if r.URL.Path != bookPath {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:" xmlns:a="urn:ietf:params:xml:ns:carddav">`, book)
			for href, item := range resources {
				_, _ = fmt.Fprint(w, response(href, "<d:resourcetype/><d:getetag>"+item.etag+"</d:getetag>"))
			}
			if partial {
				_, _ = fmt.Fprint(w, `<d:response><d:href>/user/personal/unreadable.vcf</d:href><d:status>HTTP/1.1 403 Forbidden</d:status></d:response>`)
			}
			_, _ = fmt.Fprint(w, "</d:multistatus>")
		case http.MethodGet:
			found, ok := resources[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("ETag", found.etag)
			_, _ = fmt.Fprint(w, found.raw)
		case http.MethodPut:
			old, exists := resources[r.URL.Path]
			if (exists && r.Header.Get("If-Match") != old.etag) || (!exists && r.Header.Get("If-None-Match") != "*") {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			data, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			resources[r.URL.Path] = resource{string(data), saved}
			w.Header().Set("ETag", saved)
			w.WriteHeader(http.StatusCreated)
		case http.MethodDelete:
			old, exists := resources[r.URL.Path]
			if !exists || r.Header.Get("If-Match") != old.etag {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			delete(resources, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	cfg := ConnectionConfig{Name: "Work", URL: server.URL + bookPath, Username: "user", Password: "fixture"}
	link, err := s.Connect(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	books, err := s.Books(ctx)
	if err != nil || len(books) != 1 || !books[0].Writable {
		t.Fatalf("books = %+v, err = %v", books, err)
	}
	bookID := books[0].ID
	if err := s.SetAutomation(ctx, bookID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(ctx, link.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.List(ctx, bookID, "", 10)
	if err != nil || len(got) != 2 || got[0].Name != "Ada" {
		t.Fatalf("contacts after initial sync = %+v, err = %v", got, err)
	}
	ada := got[0]
	if err := s.Sync(ctx, link.ID); err != nil {
		t.Fatal(err)
	}
	if refreshed, err := s.Get(ctx, ada.ID); err != nil || refreshed.Revision != ada.Revision {
		t.Fatalf("an unchanged sync replaced the open revision: %+v, err = %v", refreshed, err)
	}
	mutex.Lock()
	resources["/user/personal/one.vcf"] = resource{vcardFixture("one", "Ada revised"), changed}
	delete(resources, "/user/personal/two.vcf")
	partial = true
	mutex.Unlock()
	if _, err := s.Save(ctx, ada); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale write = %v", err)
	}
	if err := s.DeleteRevision(ctx, ada.ID, ada.Revision); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale delete = %v", err)
	}
	if err := s.Sync(ctx, link.ID); err == nil {
		t.Fatal("partial collection unexpectedly succeeded")
	}
	if got, err := s.List(ctx, bookID, "", 10); err != nil || len(got) != 2 {
		t.Fatalf("partial listing dropped contacts: %+v, err = %v", got, err)
	}
	mutex.Lock()
	partial = false
	mutex.Unlock()
	if err := s.Sync(ctx, link.ID); err != nil {
		t.Fatal(err)
	}
	got, err = s.List(ctx, bookID, "", 10)
	if err != nil || len(got) != 1 || got[0].ID != ada.ID || got[0].Name != "Ada revised" {
		t.Fatalf("contacts after complete refresh = %+v, err = %v", got, err)
	}
	ada = got[0]
	ada.Title = "Engineer"
	if ada, err = s.Save(ctx, ada); err != nil {
		t.Fatal(err)
	}
	raw, err := s.ExportContact(ctx, ada.ID)
	if err != nil || !strings.Contains(raw, "X-PROVIDER:keep-me") || !strings.Contains(raw, "TITLE:Engineer") {
		t.Fatalf("edited vCard = %q, err = %v", raw, err)
	}
	created, err := s.Save(ctx, Contact{BookID: bookID, Name: "New"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRevision(ctx, ada.ID, ada.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE contacts SET etag=? WHERE id=?`, `W/"weak"`, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(ctx, created); !errors.Is(err, ErrVersionUnavailable) {
		t.Fatalf("weak version edit = %v", err)
	}
	if err := s.DeleteRevision(ctx, created.ID, created.Revision); !errors.Is(err, ErrVersionUnavailable) {
		t.Fatalf("weak version delete = %v", err)
	}
	cfg.ReadOnly = true
	if _, err := s.Connect(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, created.ID); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("delete from read-only book = %v", err)
	}
	if err := s.Disconnect(ctx, link.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("disconnected contact = %v", err)
	}
	mutex.Lock()
	defer mutex.Unlock()
	if len(resources) != 1 {
		t.Fatalf("remote collection after disconnect = %+v", resources)
	}
}

func TestCardDAVWriteETagRequiresOneUsableVersion(t *testing.T) {
	for _, value := range []string{`"tag"`, `"opaque,tag"`, "2026-11-29T14:30:00Z", "2026-11-29T14:30:00.123456+01:00"} {
		if !validWriteETag(value) {
			t.Errorf("valid provider version %q rejected", value)
		}
	}
	for _, value := range []string{"", "*", `W/"weak"`, `"first","second"`, "2026-11-29T14:30:00Z,*", "\"broken\r\n\""} {
		if validWriteETag(value) {
			t.Errorf("invalid provider version %q accepted", value)
		}
	}
}

func TestSparseCardDAVListingVerifiesAddressBookAndOmissions(t *testing.T) {
	const bookPath = "/user/people/"
	const knownPath = bookPath + "known.vcf"
	const removedPath = bookPath + "removed.vcf"
	const collection = `<d:response><d:href>` + bookPath + `</d:href><d:propstat><d:prop>
		<d:resourcetype><d:collection/><c:addressbook/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`
	const sparseCard = `<d:response><d:href>` + knownPath + `</d:href>
		<d:propstat><d:prop><d:getetag>"known"</d:getetag></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat>
		<d:propstat><d:prop><d:resourcetype/></d:prop><d:status>HTTP/1.1 404 Not Found</d:status></d:propstat></d:response>`

	for _, tc := range []struct {
		name, listing, root string
		missingStatus       int
		wantErr             bool
	}{
		{"verified deletion", sparseCard, collection, http.StatusNotFound, false},
		{"valid empty book", "", collection, http.StatusNotFound, false},
		{"live card missing from listing", sparseCard, collection, http.StatusOK, true},
		{"permissions changed", sparseCard, collection, http.StatusForbidden, true},
		{"root not confirmed", sparseCard, "", http.StatusNotFound, true},
		{"partial property response", strings.Replace(sparseCard, "404 Not Found", "507 Insufficient Storage", 1), collection, http.StatusNotFound, true},
		{"path outside address book", strings.Replace(sparseCard, knownPath, "/other/known.vcf", 1), collection, http.StatusNotFound, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					if r.URL.Path == knownPath && tc.listing == "" {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					if r.URL.Path != removedPath {
						t.Error("expected the current ETag to avoid refetching the known card")
					}
					w.WriteHeader(tc.missingStatus)
					return
				}
				if r.Method != "PROPFIND" || r.URL.Path != bookPath {
					t.Error("unexpected CardDAV request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				entries := tc.listing
				if r.Header.Get("Depth") == "0" {
					entries = tc.root
				}
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusMultiStatus)
				_, _ = fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:carddav">`, entries, `</d:multistatus>`)
			}))
			defer server.Close()
			remote, err := newRemoteBook(ConnectionConfig{URL: server.URL + bookPath})
			if err != nil {
				t.Fatal(err)
			}
			current := []contactRecord{
				{Contact: Contact{UID: "known"}, remotePath: knownPath, etag: `"known"`},
				{Contact: Contact{UID: "removed"}, remotePath: removedPath, etag: `"removed"`},
			}
			result, err := remote.snapshot(t.Context(), bookRecord{remotePath: bookPath}, current)
			if (err != nil) != tc.wantErr {
				t.Fatalf("snapshot error = %v, expected an error = %t", err, tc.wantErr)
			}
			if tc.wantErr {
				if result != nil {
					t.Fatal("an incomplete listing returned a partial contact snapshot")
				}
			} else if _, found := result["known"]; found != (tc.listing != "") || len(result) > 1 {
				t.Fatal("snapshot did not match the verified listing")
			}
		})
	}
}

func TestVCardImportRetainsExtensionsAndSkipsKnownUID(t *testing.T) {
	s := openTestService(t)
	davtest.AddressBook(t, s.db, LocalBookID)
	ctx := t.Context()
	data := vcardFixture("name", "Original")
	if count, skipped, err := s.Import(ctx, LocalBookID, strings.NewReader(data+data)); count != 1 || skipped != 1 || err != nil {
		t.Fatalf("imported = %d, skipped = %d, err = %v", count, skipped, err)
	}
	got, err := s.List(ctx, LocalBookID, "", 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("imported contacts = %+v, err = %v", got, err)
	}
	contact := got[0]
	contact.Name = "Edited"
	if contact, err = s.Save(ctx, contact); err != nil {
		t.Fatal(err)
	}
	raw, err := s.ExportContact(ctx, contact.ID)
	if err != nil || !strings.Contains(raw, "X-PROVIDER:keep-me") || !strings.Contains(raw, "FN:Edited") {
		t.Fatalf("edited vCard = %q, err = %v", raw, err)
	}
}
