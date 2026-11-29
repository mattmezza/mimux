// SPDX-License-Identifier: AGPL-3.0-only
package contacts

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mattmezza/mimux/internal/config"
)

type mailDiscoveryTransport func(*http.Request) (*http.Response, error)

func (f mailDiscoveryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCardDAVWithMailCredentials(t *testing.T) {
	ctx := t.Context()
	s := openTestService(t)
	account := config.Account{Name: "work", Label: "Work Mail", Email: "work@example.net", Provider: "purelymail", Password: "mail-fixture"}
	if err := s.store.UpsertAccount(account); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.SetupFromMailAccount(account.Name)
	if err != nil || cfg.Password != "" || cfg.URL != "https://purelymail.com/" || cfg.Name != account.Label {
		t.Fatalf("could not build password-free Mail setup, err = %v", err)
	}

	const shared = "/home/shared/"
	const personal = "/home/personal/"
	entry := func(href, properties string) string {
		return "<d:response><d:href>" + href + "</d:href><d:propstat><d:prop>" + properties +
			"</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>"
	}
	book := func(href, name, privilege string) string {
		return entry(href, `<d:resourcetype><d:collection/><c:addressbook/></d:resourcetype><d:displayname>`+name+
			`</d:displayname><d:current-user-privilege-set><d:privilege><d:`+privilege+`/></d:privilege></d:current-user-privilege-set>`)
	}
	requests := 0
	oldTransport := http.DefaultTransport
	http.DefaultTransport = mailDiscoveryTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		user, password, ok := r.BasicAuth()
		if r.URL.Scheme != "https" || r.URL.Host != "purelymail.com" || !ok || user != account.Email || password != account.Password {
			t.Error("CardDAV request did not use the approved provider and current Mail credentials")
			return nil, errors.New("invalid fixture request")
		}
		w := httptest.NewRecorder()
		var payload string
		switch r.URL.Path {
		case "/":
			http.NotFound(w, r)
		case "/.well-known/carddav":
			http.Redirect(w, r, "/dav/", http.StatusMovedPermanently)
		case "/dav/":
			if r.Method != "PROPFIND" || r.Body == nil {
				t.Error("redirected discovery lost its DAV request")
				return nil, errors.New("invalid fixture request")
			}
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), "current-user-principal") {
				t.Error("redirected discovery lost its DAV request body")
			}
			payload = entry("/dav/", `<d:current-user-principal><d:href>/principal/</d:href></d:current-user-principal>`)
		case "/principal/":
			payload = entry("/principal/", `<c:addressbook-home-set><d:href>/home/</d:href></c:addressbook-home-set>`)
		case "/home/":
			payload = book(shared, "Shared book", "read") + book(personal, "Personal book", "write")
		case shared:
			payload = book(shared, "Shared book", "read") + entry(shared+"person.vcf", `<d:resourcetype/><d:getetag>"fixture"</d:getetag>`)
		case shared + "person.vcf":
			w.Header().Set("ETag", `"fixture"`)
			_, _ = io.WriteString(w, vcardFixture("person", "Test Person"))
		default:
			t.Errorf("received an unexpected CardDAV request for %s", r.URL.Path)
			http.NotFound(w, r)
		}
		if payload != "" {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:carddav">`, payload, "</d:multistatus>")
		}
		return w.Result(), nil
	})
	t.Cleanup(func() { http.DefaultTransport = oldTransport })

	books, err := s.Preview(ctx, cfg)
	if err != nil || len(books) != 2 || books[0].Path != shared || books[0].Writable || !books[1].Writable {
		t.Fatalf("address book discovery = %+v, err = %v", books, err)
	}
	if _, err := s.ConnectSelected(ctx, cfg, []string{"/not-listed/"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("connecting an unavailable address book returned %v", err)
	}
	link, err := s.ConnectSelected(ctx, cfg, []string{shared})
	if err != nil || link.ConnectionAccount != account.Name {
		t.Fatalf("Mail CardDAV connection = %+v, err = %v", link, err)
	}
	verifySynced := func(svc *Service, id int64) {
		t.Helper()
		if err := svc.Sync(ctx, id); err != nil {
			t.Fatal(err)
		}
		books, err := svc.Books(ctx)
		if err != nil || len(books) != 2 || books[1].Writable || books[1].Name != account.Label+" · Shared book" {
			t.Fatalf("selected address books = %+v, err = %v", books, err)
		}
		card, err := svc.List(ctx, books[1].ID, "", 10)
		if err != nil || len(card) != 1 || card[0].Name != "Test Person" {
			t.Fatalf("synced contacts = %+v, err = %v", card, err)
		}
	}
	verifySynced(s, link.ID)
	var password string
	if err := s.db.QueryRow(`SELECT password FROM contact_connections WHERE id=?`, link.ID).Scan(&password); err != nil || password != "" {
		t.Fatalf("linked connection did not leave the password empty, err = %v", err)
	}
	backup, err := s.store.Export()
	if err != nil || backup.Workspace == nil || len(backup.Workspace.AddressBooks) != 1 {
		t.Fatalf("could not export CardDAV backup, err = %v", err)
	}
	saved := backup.Workspace.AddressBooks[0]
	if saved.Password != "" || saved.ConnectionAccount != account.Name || len(saved.Books) != 1 || saved.Books[0].Path != shared {
		t.Fatal("backup did not preserve the Mail link and selection without a duplicate password")
	}
	restored := openTestService(t)
	if _, err := restored.store.Import(backup); err != nil {
		t.Fatal(err)
	}
	connections, err := restored.Connections(ctx)
	if err != nil || len(connections) != 1 || connections[0].ConnectionAccount != account.Name {
		t.Fatalf("restored Mail links = %+v, err = %v", connections, err)
	}
	verifySynced(restored, connections[0].ID)
	account.Password = "rotated"
	if err := s.store.UpsertAccount(account); err != nil {
		t.Fatal(err)
	}
	verifySynced(s, link.ID)
	before := requests
	if _, err := s.db.Exec(`UPDATE contact_connections SET url=? WHERE id=?`, "https://other.example.net/", link.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(ctx, link.ID); !errors.Is(err, ErrMailCredentials) || before != requests {
		t.Fatal("a mismatched connection allowed Mail credentials to reach a different host")
	}
	if err := s.store.DeleteAccount(account.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Preview(ctx, cfg); !errors.Is(err, ErrMailCredentials) || before != requests {
		t.Fatal("old setup retained the removed account credentials")
	}
}
