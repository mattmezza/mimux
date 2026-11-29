// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

type calendarTestTransport func(*http.Request) (*http.Response, error)

func (f calendarTestTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestDiscoverCalendarsWithMailCredentials(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "calendars.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := New(st, nil)
	account := config.Account{Name: "work", Provider: "purelymail", Email: "work@example.net", Password: "fixture"}
	if err := st.UpsertAccount(account); err != nil {
		t.Fatal(err)
	}
	setup, err := svc.SetupFromMailAccount(account.Name)
	if err != nil || setup.Password != "" || setup.URL != "https://purelymail.com/" {
		t.Fatalf("Mail setup failed, err = %v", err)
	}

	const shared = "/home/shared/"
	entry := func(href, properties string) string {
		return "<d:response><d:href>" + href + "</d:href><d:propstat><d:prop>" + properties +
			"</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>"
	}
	collection := entry(shared, `<d:displayname>Shared calendar</d:displayname><d:resourcetype><d:collection/><c:calendar/></d:resourcetype>`)
	requests := 0
	oldTransport := http.DefaultTransport
	http.DefaultTransport = calendarTestTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		user, password, ok := r.BasicAuth()
		if r.URL.Scheme != "https" || r.URL.Host != "purelymail.com" || !ok || user != account.Email || password != account.Password {
			t.Error("calendar request did not use the approved provider and current Mail credentials")
			return nil, errors.New("invalid fixture request")
		}
		w := httptest.NewRecorder()
		var response string
		switch {
		case r.URL.Path == "/":
			http.NotFound(w, r)
		case r.URL.Path == "/.well-known/caldav":
			http.Redirect(w, r, "/dav/", http.StatusMovedPermanently)
		case r.URL.Path == "/dav/":
			if r.Body == nil {
				t.Fatal("redirected discovery lost its body")
			}
			body, _ := io.ReadAll(r.Body)
			if r.Method != "PROPFIND" || !strings.Contains(string(body), "current-user-principal") {
				t.Fatal("redirected discovery lost its DAV request")
			}
			response = entry("/dav/", `<d:current-user-principal><d:href>/principal/</d:href></d:current-user-principal>`)
		case r.URL.Path == "/principal/":
			response = entry("/principal/", `<c:calendar-home-set><d:href>/home/</d:href></c:calendar-home-set>`)
		case r.URL.Path == "/home/":
			response = collection
		case r.URL.Path == shared && r.Method == "REPORT":
			response = "<d:sync-token>fixture-token</d:sync-token>"
		case r.URL.Path == shared:
			response = collection
		default:
			http.NotFound(w, r)
		}
		if response != "" {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">`, response, "</d:multistatus>")
		}
		return w.Result(), nil
	})
	t.Cleanup(func() { http.DefaultTransport = oldTransport })

	found, err := svc.Preview(t.Context(), setup)
	if err != nil || len(found) != 1 || found[0].Name != "Shared calendar" || found[0].Writable {
		t.Fatalf("shared calendar discovery = %+v, err = %v", found, err)
	}
	linked, err := svc.Connect(t.Context(), setup, []string{shared})
	if err != nil || len(linked) != 1 || linked[0].ConnectionAccount != account.Name {
		t.Fatalf("linked calendars = %+v, err = %v", linked, err)
	}
	portable, err := st.Export()
	if err != nil || portable.Workspace == nil || len(portable.Workspace.Calendars) != 1 {
		t.Fatalf("calendar backup failed, err = %v", err)
	}
	link := portable.Workspace.Calendars[0]
	if link.Password != "" || link.ConnectionAccount != account.Name {
		t.Fatal("backup did not preserve the Mail account link without a duplicate password")
	}
	restored, err := store.Open(filepath.Join(t.TempDir(), "restored.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restored.Close() })
	if _, err := restored.Import(portable); err != nil {
		t.Fatal(err)
	}
	restoredSvc := New(restored, nil)
	restoredCalendars, err := restoredSvc.Calendars(t.Context())
	if err != nil || len(restoredCalendars) != 2 || restoredCalendars[1].ConnectionAccount != account.Name {
		t.Fatalf("restored calendar link is invalid, err = %v", err)
	}
	if err := restoredSvc.Sync(t.Context(), restoredCalendars[1].ID); err != nil {
		t.Fatalf("restored calendar could not authenticate, err = %v", err)
	}

	account.Password = "rotated"
	if err := st.UpsertAccount(account); err != nil {
		t.Fatal(err)
	}
	if err := svc.Sync(t.Context(), linked[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec("UPDATE calendar_sources SET endpoint=? WHERE id=?", "https://example.org/", linked[0].ID); err != nil {
		t.Fatal(err)
	}
	before := requests
	if err := svc.Sync(t.Context(), linked[0].ID); !errors.Is(err, ErrReadOnly) || requests != before {
		t.Fatal("sync sent Mail credentials to a different calendar endpoint")
	}
	if err := st.DeleteAccount(account.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Preview(t.Context(), setup); !errors.Is(err, ErrInvalid) || requests != before {
		t.Fatal("a stale discovery ticket retained the removed Mail account credentials")
	}
}
