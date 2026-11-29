// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCalendarCollectionOperationsRespectDAVPermissions(t *testing.T) {
	const (
		key      = "4f22d5fb-067b-4a4a-a74f-20bbd2886290"
		home     = "/home/calendars/"
		existing = home + "existing/"
		readonly = home + "shared/"
		newPath  = home + key + "/"
		name     = "Projects & Operations"
	)
	var created, rejectName, redirectShare atomic.Bool
	var renameRequests, shareRequests, accidentalWrites atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); user != "fixture" || pass != "password" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodOptions {
			w.Header().Set("DAV", "calendar-access, resource-sharing")
			w.WriteHeader(http.StatusOK)
			return
		}
		multi := func(props, code string) {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = fmt.Fprintf(w, `<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:response><D:href>%s</D:href><D:propstat><D:prop>%s</D:prop><D:status>HTTP/1.1 %s</D:status></D:propstat></D:response></D:multistatus>`, xmlText(r.URL.EscapedPath()), props, code) // #nosec G705 -- fixture XML with escaped href and fixed property fragments
		}
		if r.Method == "PROPFIND" {
			const calendarType = "<D:resourcetype><C:calendar/></D:resourcetype>"
			switch r.URL.Path {
			case "/":
				multi("<D:current-user-principal><D:href>/principals/fixture/</D:href></D:current-user-principal>", "200 OK")
			case "/principals/fixture/":
				// The first home must never be visited or used for a write.
				multi("<C:calendar-home-set><D:href>https://foreign.example/</D:href><D:href>"+home+"</D:href></C:calendar-home-set>", "200 OK")
			case home:
				multi("<D:current-user-privilege-set><D:privilege><D:bind/></D:privilege></D:current-user-privilege-set>", "200 OK")
			case existing:
				multi(calendarType+"<D:current-user-privilege-set><D:privilege><D:write-properties/></D:privilege><D:privilege><D:share/></D:privilege></D:current-user-privilege-set>", "200 OK")
			case readonly:
				multi(calendarType+"<D:current-user-privilege-set><D:privilege><D:read/></D:privilege></D:current-user-privilege-set>", "200 OK")
			case newPath:
				if !created.Load() {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				multi(calendarType+"<D:displayname>Projects &amp; Operations</D:displayname><D:current-user-privilege-set><D:privilege><D:write/></D:privilege></D:current-user-privilege-set>", "200 OK")
			default:
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == "MKCALENDAR" && r.URL.Path == newPath:
			if !strings.Contains(string(body), "Projects &amp; Operations") || r.Header.Get("If-None-Match") != "*" {
				t.Errorf("invalid create request %s", body)
			}
			if created.Swap(true) {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			w.WriteHeader(http.StatusCreated)
		case r.Method == "PROPPATCH" && r.URL.Path == existing:
			renameRequests.Add(1)
			if !strings.Contains(string(body), "<D:displayname>Work &amp; Home</D:displayname>") {
				t.Errorf("invalid rename request %s", body)
			}
			if rejectName.Load() {
				multi("<D:displayname/>", "403 Forbidden")
			} else {
				multi("<D:displayname/>", "200 OK")
			}
		case r.Method == http.MethodPost && r.URL.Path == existing:
			shareRequests.Add(1)
			if !strings.Contains(string(body), "<D:href>mailto:person%2Bhome@example.net</D:href>") ||
				!strings.Contains(string(body), "<D:read-write/>") || r.Header.Get("Content-Type") != "application/davsharing+xml" {
				t.Errorf("invalid share request %s", body)
			}
			if redirectShare.Load() {
				http.Redirect(w, r, home+"elsewhere/", http.StatusTemporaryRedirect)
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			accidentalWrites.Add(1)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer provider.Close()
	s := newCalendarTest(t, nil)
	for _, candidate := range []struct {
		id   int
		path string
	}{{2, existing}, {3, readonly}} {
		if _, err := s.store.DB.Exec(`INSERT INTO calendar_sources (id,name,kind,endpoint,collection,username,password)
			VALUES(?,'Original','caldav',?,?,'fixture','password')`, candidate.id, provider.URL, candidate.path); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	capabilities, err := s.CollectionPermissions(ctx, 2)
	if err != nil || !capabilities.Rename || !capabilities.Share {
		t.Fatalf("management permission = %+v, %v", capabilities, err)
	}
	if err := s.RenameCalendar(ctx, 3, "Work & Home"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only rename = %v", err)
	}
	if err := s.ShareCalendar(ctx, 3, "person+home@example.net", "read-write"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only share = %v", err)
	}
	rejectName.Store(true)
	if err := s.RenameCalendar(ctx, 2, "Work & Home"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("failed provider propstat was accepted: %v", err)
	}
	if src, err := s.Calendar(ctx, 2); err != nil || src.Name != "Original" {
		t.Fatalf("failed rename altered mirror: %+v, %v", src, err)
	}
	rejectName.Store(false)
	if err := s.RenameCalendar(ctx, 2, "Work & Home"); err != nil {
		t.Fatal(err)
	}
	if err := s.ShareCalendar(ctx, 2, "person+home@example.net", "read-write"); err != nil {
		t.Fatal(err)
	}
	redirectShare.Store(true)
	if err := s.ShareCalendar(ctx, 2, "person+home@example.net", "read-write"); err == nil {
		t.Fatal("accepted a redirected share mutation")
	}
	remote, err := s.CreateCalendar(ctx, 2, name, 9, key)
	if err != nil || remote.Name != name || !remote.Writable || remote.ColorIndex(0) != 8 {
		t.Fatalf("created remote calendar = %+v, %v", remote, err)
	}
	retry, err := s.CreateCalendar(ctx, 2, name, 9, key)
	if err != nil || retry.ID != remote.ID {
		t.Fatalf("retried provider creation should use the same calendar: %+v, %v", retry, err)
	}
	if renameRequests.Load() != 2 || shareRequests.Load() != 2 || accidentalWrites.Load() != 0 {
		t.Fatalf("unexpected provider writes, rename=%d share=%d accidental=%d",
			renameRequests.Load(), shareRequests.Load(), accidentalWrites.Load())
	}
	local, err := s.CreateCalendar(ctx, 0, "Local", 2, key)
	if err != nil || local.ID == LocalID || local.Kind != "local" || !local.Writable {
		t.Fatalf("created local calendar = %+v, %v", local, err)
	}
	if again, err := s.CreateCalendar(ctx, 0, "Local", 2, key); err != nil || again.ID != local.ID {
		t.Fatalf("retried local creation = %+v, %v", again, err)
	}
	if err := s.Disconnect(ctx, local.ID); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("disconnecting a local collection = %v", err)
	}
}
