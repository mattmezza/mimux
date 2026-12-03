// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/contacts"
	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/store"
)

func TestPeopleSidebarGroupsAddressBooksAndKeepsSearch(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		for _, account := range []config.Account{
			{Name: "work", Label: "Work Mail", Provider: "purelymail", Email: "work@example.test"},
			{Name: "empty-account", Provider: "purelymail", Email: "empty@example.test"},
		} {
			if err := st.UpsertAccount(account); err != nil {
				t.Fatal(err)
			}
		}
		prefs := st.GetPrefs()
		prefs.AccountColors["work"] = "#22c55e"
		if err := st.SavePrefs(prefs); err != nil {
			t.Fatal(err)
		}
	})
	_, err := s.store.DB.Exec(`INSERT INTO contact_connections (id,name,url,username,password,connection_account) VALUES
		(10,'Former Work label','https://carddav.example.test/','work@example.test','','work'),
		(11,'Work shared link','https://shared.example.test/','work@example.test','','work'),
		(12,'Family provider','https://family.example.test/?key=private-token','api-admin','private-secret','')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.store.DB.Exec(`INSERT INTO contact_books (id,name,kind,connection_id,remote_path,writable,sync_error) VALUES
		(2,'Former Work label · Coworkers','carddav',10,'/coworkers/',1,''),
		(3,'Directory','carddav',11,'/directory/',0,'Provider unavailable'),
		(4,'Family provider · Relatives','carddav',12,'/family/',1,'')`)
	if err != nil {
		t.Fatal(err)
	}

	for _, fragment := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodGet, "/people?book=3&q=Bo%2BYang", nil)
		if fragment {
			req.Header.Set("HX-Request", "true")
			req.Header.Set("HX-Target", "contacts-workspace")
			req.Header.Set("X-Mimux-Contacts-Search", "book")
		}
		rec := httptest.NewRecorder()
		s.handleContactsPage(rec, req)
		if rec.Code != http.StatusOK || (fragment && rec.Header().Get("HX-Push-Url") != "/people?book=3&q=Bo%2BYang") {
			t.Fatalf("People (fragment %t) returned %d, HX-Push-Url %q", fragment, rec.Code, rec.Header().Get("HX-Push-Url"))
		}
		body := rec.Body.String()
		sidebar := regexp.MustCompile(`(?s)<form id="contacts-book-filter".*?</form>`).FindString(body)
		for _, want := range []string{
			`hx-trigger="submit, change"`, `hx-headers='{"X-Mimux-Contacts-Search":"book"}'`,
			`title="Work Mail"`, `background-color:#22c55e`, "Coworkers", `id="contacts-book-3" name="book" value="3" checked`,
			"Directory", "Read-only", "Sync issue", `>Family provider</legend>`, "Relatives",
			`id="contacts-book-4" name="book" value="4"`,
		} {
			if !strings.Contains(sidebar, want) {
				t.Errorf("sidebar missing %q (fragment %t)", want, fragment)
			}
		}
		if strings.Count(sidebar, `title="Work Mail"`) != 1 || strings.Count(sidebar, ` checked`) != 1 {
			t.Errorf("sidebar should group linked collections together and check one address book (fragment %t)", fragment)
		}
		if !strings.Contains(body, `name="book" value="3"`) || !strings.Contains(body, `id="workspace-sync-mobile"`) {
			t.Errorf("People should keep the search scope and mobile sync controls (fragment %t)", fragment)
		}
		for _, hidden := range []string{"Former Work label", "Work shared link", "empty-account", "Family provider · ", "private-token", "api-admin", "private-secret"} {
			if strings.Contains(sidebar, hidden) {
				t.Errorf("sidebar exposed %q (fragment %t)", hidden, fragment)
			}
		}
	}
}

func TestPeopleReadingPaneNavigation(t *testing.T) {
	s := serverWith(t, nil, nil)
	davtest.AddressBook(t, s.store.DB, 1)
	if _, err := s.contacts.Save(t.Context(), contacts.Contact{Name: "Mira Person", Emails: []string{"mira@example.test"}}); err != nil {
		t.Fatal(err)
	}
	routes := chi.NewRouter()
	s.mountContactRoutes(routes)

	for _, tc := range []struct {
		name, path      string
		target, history string
		status          int
		want, absent    []string
	}{
		{
			name: "switch contact", path: "/people/1?book=1&page=2&q=mira", target: "contacts-reading-pane", status: http.StatusOK,
			want: []string{`data-selected-contact="1"`, "mira@example.test",
				`href="/people?book=1&amp;page=2&amp;q=mira"`, `data-contact-new-url="/people/new?book=1&amp;page=2&amp;q=mira&amp;from=1"`},
			absent: []string{`id="contacts-results"`, "<!DOCTYPE html>"},
		},
		{
			name: "mobile back", path: "/people?book=1&q=mira", target: "contacts-reading-pane", status: http.StatusOK,
			want:   []string{`data-selected-contact="0"`, "Select a contact", `data-contact-import-url="/people/import?book=1&amp;q=mira"`},
			absent: []string{`id="contacts-results"`, "<!DOCTYPE html>"},
		},
		{
			name: "history restore", path: "/people/1", target: "contacts-reading-pane", history: "true", status: http.StatusOK,
			want: []string{"<title>People — mimux</title>", `id="contacts-results"`, `id="contact-row-1" href="/people/1" aria-current="page"`, "mira@example.test"},
		},
		{
			name: "missing contact", path: "/people/1000", target: "contacts-reading-pane", status: http.StatusNotFound,
			want: []string{"This contact is no longer available."}, absent: []string{`id="contacts-reading-pane"`, `id="contacts-results"`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("HX-Request", "true")
			req.Header.Set("HX-Target", tc.target)
			req.Header.Set("HX-History-Restore-Request", tc.history)
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			wantFragment := tc.history == "" && tc.status == http.StatusOK
			if (rec.Header().Get("X-Mimux-Contacts-Fragment") == "true") != wantFragment {
				t.Errorf("fragment header = %q, want fragment %t", rec.Header().Get("X-Mimux-Contacts-Fragment"), wantFragment)
			}
			body := rec.Body.String()
			for _, want := range tc.want {
				if !strings.Contains(body, want) {
					t.Errorf("response is missing %q", want)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(body, absent) {
					t.Errorf("response includes %q", absent)
				}
			}
		})
	}
}

func TestPeopleAddressBookFilterCombinesSelectionWithSearch(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		if _, err := st.DB.Exec(`INSERT INTO contact_connections (id,name,url) VALUES (10,'Fixture','https://carddav.example.test/');
			INSERT INTO contact_books (id,name,kind,connection_id,remote_path) VALUES
				(2,'Work','carddav',10,'/work/'),(3,'Friends','carddav',10,'/friends/');
			INSERT INTO contacts (book_id,uid,name,search_key,fields) VALUES
				(1,'ann-local','Ann Local','ann local','{}'),(2,'ann-work','Ann Work','ann work','{}'),
				(3,'ann-friends','Ann Friends','ann friends','{}'),(3,'bob-friends','Bob Friends','bob friends','{}');`); err != nil {
			t.Fatal(err)
		}
	})
	tests := []struct {
		query, expectedURL string
		want, absent       []string
	}{
		{"?q=ann", "/people?q=ann", []string{"Ann Local", "Ann Work", "Ann Friends"}, []string{"Bob Friends"}},
		{"?filter=1&book=3&book=1&book=3&q=ann", "/people?book=1&book=3&q=ann", []string{"Ann Local", "Ann Friends", `name="book" value="1" checked`, `name="book" value="3" checked`}, []string{"Ann Work", "Bob Friends", `name="book" value="2" checked`}},
		{"?filter=1&q=ann", "/people?filter=1&q=ann", []string{"No address books selected"}, []string{"Ann Local", "Ann Work", "Ann Friends"}},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/people"+tt.query, nil)
			req.Header.Set("HX-Request", "true")
			req.Header.Set("HX-Target", "contacts-workspace")
			req.Header.Set("X-Mimux-Contacts-Search", "book")
			rec := httptest.NewRecorder()
			s.handleContactsPage(rec, req)
			if rec.Code != http.StatusOK || rec.Header().Get("HX-Push-Url") != tt.expectedURL {
				t.Fatalf("People returned status %d, HX-Push-Url = %q", rec.Code, rec.Header().Get("HX-Push-Url"))
			}
			body := rec.Body.String()
			for _, want := range tt.want {
				if !strings.Contains(body, want) {
					t.Errorf("People is missing %q", want)
				}
			}
			for _, absent := range tt.absent {
				if strings.Contains(body, absent) {
					t.Errorf("People should omit %q", absent)
				}
			}
		})
	}
}

func TestPeopleRowMenuUsesScopedActionsAndBookPermissions(t *testing.T) {
	s := serverWith(t, nil, nil)
	if _, err := s.store.DB.Exec(`INSERT INTO contacts (book_id,uid,name,search_key,fields)
		VALUES (1,'mira-local','Mira Local','mira local','{"name":"Mira Local"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.DB.Exec(`INSERT INTO contact_books (id, name, kind, writable) VALUES (2, 'Read-only book', 'carddav', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.DB.Exec(`INSERT INTO contacts (book_id, uid, name, search_key, fields)
		VALUES (2, 'mira-remote', 'Mira Remote', 'mira remote', '{"name":"Mira Remote"}')`); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/people?q=mira", nil)
	rec := httptest.NewRecorder()
	s.handleContactsPage(rec, req)
	body := rec.Body.String()
	links := regexp.MustCompile(`(?s)<a id="contact-row-[12]"[^>]*>`).FindAllString(body, -1)
	if rec.Code != http.StatusOK || len(links) != 2 || strings.Count(body, `id="contacts-row-menu"`) != 1 {
		t.Fatalf("People should render one menu shared by its two rows, got status %d and %d rows", rec.Code, len(links))
	}
	for _, want := range []string{`data-contacts-export-url="/people/1/export"`, `data-contacts-edit-url="/people/1/edit?q=mira"`, `data-contacts-delete-url="/people/1/delete?q=mira"`} {
		if !strings.Contains(links[0], want) {
			t.Errorf("writable row lacks %s", want)
		}
	}
	if !strings.Contains(links[1], `data-contacts-export-url="/people/2/export"`) || strings.Contains(links[1], `data-contacts-edit-url`) || strings.Contains(links[1], `data-contacts-delete-url`) {
		t.Error("read-only row should only offer export")
	}
}

func TestPeopleDirectoryChunksKeepFiltersAndLetterStarts(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		_, err := st.DB.Exec(`INSERT INTO contact_books (id,name,kind) VALUES (2,'Work','local'),(3,'Other','local');
			WITH RECURSIVE fixture(n) AS (
				SELECT 1 UNION ALL SELECT n+1 FROM fixture WHERE n < 501
			)
			INSERT INTO contacts (book_id,uid,name,search_key,fields)
			SELECT 1+n%2, 'fixture-'||n,
				CASE WHEN n <= 260 THEN printf('Alice %03d',n)
					WHEN n < 501 THEN printf('Bob %03d',n)
					ELSE 'Zebra' END,
				'fixture','{}'
			FROM fixture;
			INSERT INTO contacts (book_id,uid,name,search_key,fields) VALUES
				(3,'excluded-book','Aaron','fixture','{}'),(1,'excluded-search','Alfie','elsewhere','{}');`)
		if err != nil {
			t.Fatal(err)
		}
	})
	request := func(path string, chunk bool) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if chunk {
			req.Header.Set("X-Mimux-Contacts-Chunk", "true")
		}
		rec := httptest.NewRecorder()
		s.handleContactsPage(rec, req)
		if rec.Code != http.StatusOK || (rec.Header().Get("X-Mimux-Contacts-Chunk") == "true") != chunk ||
			!strings.Contains(rec.Header().Get("Vary"), "X-Mimux-Contacts-Chunk") || rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("People %s returned status %d, headers %v", path, rec.Code, rec.Header())
		}
		return rec.Body.String()
	}
	const scope = "/people?book=1&book=2"
	first := request(scope+"&q=fixture", false)
	second := request(scope+"&page=2&q=fixture", true)
	last := request(scope+"&letter=Z&page=3&q=fixture", false)
	revision := regexp.MustCompile(`data-directory-version="[0-9a-f]+"`)
	version := revision.FindString(first)
	if version == "" || version != revision.FindString(second) || version != revision.FindString(last) {
		t.Fatal("directory pages should share a snapshot identity")
	}
	if strings.Contains(first, "Contact pages") || !strings.Contains(first, `href="/people?book=1&amp;book=2&amp;page=2&amp;q=fixture" hx-boost="false" data-contacts-load>Load more contacts`) ||
		!strings.Contains(first, `href="/people?book=1&amp;book=2&amp;letter=Z&amp;page=3&amp;q=fixture#contact-letter-Z"`) ||
		strings.Contains(first, "Alice 251") || strings.Contains(first, "Aaron") || strings.Contains(first, "Alfie") {
		t.Fatal("People should load the first matching chunk with a fallback link and a direct rail jump")
	}
	if !strings.Contains(second, `data-contacts-chunk="2"`) || strings.Contains(second, `id="contacts-workspace"`) ||
		!strings.Contains(second, "Alice 251") || !strings.Contains(second, "Bob 500") ||
		strings.Contains(second, `data-contact-section="A" data-contacts-letter-start`) ||
		!strings.Contains(second, `data-contact-section="B" data-contacts-letter-start`) ||
		!strings.Contains(second, `href="/people/251?book=1&amp;book=2&amp;page=2&amp;q=fixture"`) {
		t.Fatal("People chunks should keep filtered row URLs and distinguish continued letters")
	}
	if !strings.Contains(last, `data-jump-letter="Z"`) || !strings.Contains(last, "Zebra") ||
		!strings.Contains(last, "Load earlier contacts") || strings.Contains(last, "Load more contacts") {
		t.Fatal("legacy People links should land directly at the requested letter")
	}
	if _, err := s.store.DB.Exec(`UPDATE contacts SET revision=revision+1 WHERE uid='fixture-251'`); err != nil {
		t.Fatal(err)
	}
	if version == revision.FindString(request(scope+"&page=2&q=fixture", true)) {
		t.Fatal("the snapshot identity should change after a contact update")
	}
}

func TestLegacyContactRoutesRedirectToPeople(t *testing.T) {
	s := serverWith(t, nil, nil)
	davtest.AddressBook(t, s.store.DB, 1)
	if err := s.store.CreateUser("people", "unused"); err != nil {
		t.Fatal(err)
	}
	user, err := s.store.UserByName("people")
	if err != nil {
		t.Fatal(err)
	}
	const session = "people-redirect-test"
	if err := s.store.CreateSession(session, user.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	authenticate := func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
		req.AddCookie(&http.Cookie{Name: auth.CSRFCookie, Value: "test-token"})
	}
	for _, tc := range []struct{ method, old, want string }{
		{http.MethodGet, "/contacts?q=Ann%2BYang&book=1&book=2", "/people?q=Ann%2BYang&book=1&book=2"},
		{http.MethodGet, "/contacts/1/export", "/people/1/export"},
		{http.MethodGet, "/contacts/sync/status", "/people/sync/status"},
		{http.MethodGet, "/settings/contacts/?result=display", "/settings/people?result=display"},
		{http.MethodPost, "/contacts/import", "/people/import"},
		{http.MethodPost, "/contacts/1/delete", "/people/1/delete"},
		{http.MethodPost, "/contacts/sync/account/13", "/people/sync/account/13"},
		{http.MethodPost, "/settings/contacts/connections/13/disconnect", "/settings/people/connections/13/disconnect"},
	} {
		req := httptest.NewRequest(tc.method, tc.old, nil)
		authenticate(req)
		req.Header.Set("X-CSRF-Token", "test-token")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != tc.want {
			t.Errorf("%s %s redirected with %d to %q, want 308 to %q", tc.method, tc.old, rec.Code, rec.Header().Get("Location"), tc.want)
		}
	}

	// Follow the redirect through the HTTP client to verify that the original
	// form fields and method reach the canonical route before its 303 response.
	server := httptest.NewServer(handler)
	defer server.Close()
	form := url.Values{"csrf_token": {"test-token"}, "book_id": {"1"}, "name": {"Contact via old form"}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/contacts?q=Contact", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	authenticate(req)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := server.Client()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 1 {
			return http.ErrUseLastResponse
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/people/1?q=Contact&result=saved" {
		t.Fatalf("legacy contact form returned %d and %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	saved, err := s.contacts.Get(t.Context(), 1)
	if err != nil || saved.Name != "Contact via old form" {
		t.Fatalf("legacy contact form did not save the original fields, err = %v", err)
	}
}

func TestContactsEditorPreservesSearchAndProvidesAddressSuggestions(t *testing.T) {
	s := serverWith(t, nil, nil)
	davtest.AddressBook(t, s.store.DB, 1)
	routes := chi.NewRouter()
	routes.Use(limitContactImport, auth.CSRF)
	s.mountContactRoutes(routes)
	routes.Get("/compose/suggest", s.handleAddressSuggest)

	formPage := httptest.NewRecorder()
	routes.ServeHTTP(formPage, httptest.NewRequest(http.MethodGet, "/people/new?q=zoe", nil))
	if formPage.Code != http.StatusOK || !strings.Contains(formPage.Body.String(), "Save contact") ||
		!strings.Contains(formPage.Body.String(), "<title>People — mimux</title>") {
		t.Fatalf("editor response = %d, %s", formPage.Code, formPage.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range formPage.Result().Cookies() {
		if c.Name == auth.CSRFCookie {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("missing contact form CSRF cookie")
	}
	form := url.Values{
		"csrf_token": {cookie.Value}, "book_id": {"1"},
		"name": {"Zoe Person"}, "emails": {"ZOE@example.net\nsecond@example.net"},
	}
	req := httptest.NewRequest(http.MethodPost, "/people?q=zoe", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	saved := httptest.NewRecorder()
	routes.ServeHTTP(saved, req)
	location := saved.Header().Get("Location")
	if saved.Code != http.StatusSeeOther || !strings.Contains(location, "q=zoe") {
		t.Fatalf("save response = %d, location %q, %s", saved.Code, location, saved.Body.String())
	}
	detail := httptest.NewRecorder()
	routes.ServeHTTP(detail, httptest.NewRequest(http.MethodGet, location, nil))
	if !strings.Contains(detail.Body.String(), "second@example.net") || !strings.Contains(detail.Body.String(), "Back to People") {
		t.Fatalf("contact detail missing saved fields or back link: %s", detail.Body.String())
	}
	if !strings.Contains(detail.Body.String(), `<noscript data-contacts-notice="Contact saved.">`) {
		t.Fatal("redirected save should include the success toast message and no-script fallback")
	}
	const primaryAvatar = `src="https://gravatar.com/avatar/e81c76cb385b65d78536b57bfb3fe908d7c0634c40ca36ed78396905f71d5dc8?s=96&amp;d=blank"`
	if strings.Count(detail.Body.String(), primaryAvatar) != 2 || strings.Count(detail.Body.String(), `src="https://gravatar.com/avatar/`) != 2 {
		t.Fatalf("contact list and detail should use the same normalized primary email avatar")
	}

	export := httptest.NewRecorder()
	routes.ServeHTTP(export, httptest.NewRequest(http.MethodGet, strings.SplitN(location, "?", 2)[0]+"/export", nil))
	if export.Code != http.StatusOK || export.Header().Get("Content-Type") != "text/vcard; charset=utf-8" ||
		!strings.Contains(export.Body.String(), "EMAIL:ZOE@example.net") {
		t.Fatalf("vCard export = %d, %s", export.Code, export.Body.String())
	}

	var upload bytes.Buffer
	multipartForm := multipart.NewWriter(&upload)
	if err := multipartForm.WriteField("csrf_token", cookie.Value); err != nil {
		t.Fatal(err)
	}
	if err := multipartForm.WriteField("book_id", "1"); err != nil {
		t.Fatal(err)
	}
	file, err := multipartForm.CreateFormFile("vcard", "contact.vcf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(export.Body.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := multipartForm.Close(); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "/people/import", &upload)
	req.Header.Set("Content-Type", multipartForm.FormDataContentType())
	req.AddCookie(cookie)
	imported := httptest.NewRecorder()
	routes.ServeHTTP(imported, req)
	if imported.Code != http.StatusSeeOther || !strings.Contains(imported.Header().Get("Location"), "skipped=1") {
		t.Fatalf("vCard import = %d, %s", imported.Code, imported.Body.String())
	}

	suggest := httptest.NewRecorder()
	routes.ServeHTTP(suggest, httptest.NewRequest(http.MethodGet, "/compose/suggest?attendees=zoe", nil))
	if !strings.Contains(strings.ToLower(suggest.Body.String()), "zoe@example.net") {
		t.Fatalf("address suggestion missing contact: %s", suggest.Body.String())
	}
}

func TestContactsDisplayPreferencesAndLetterLinks(t *testing.T) {
	s := serverWith(t, nil, nil)
	davtest.AddressBook(t, s.store.DB, 1)
	routes := chi.NewRouter()
	routes.Use(auth.CSRF)
	s.mountContactRoutes(routes)
	routes.Get("/settings/{section}", s.handleSettingsSection)
	for _, c := range []contacts.Contact{
		{Name: "Saved as Zoe", GivenName: "Zoe", FamilyName: "Álvarez"},
		{GivenName: "Abigail", FamilyName: "Ziemer"},
	} {
		if _, err := s.contacts.Save(t.Context(), c); err != nil {
			t.Fatal(err)
		}
	}
	settings := httptest.NewRecorder()
	routes.ServeHTTP(settings, httptest.NewRequest(http.MethodGet, "/settings/people", nil))
	if settings.Code != http.StatusOK || !strings.Contains(settings.Body.String(), `value="saved" selected`) ||
		!strings.Contains(settings.Body.String(), "<title>People · Settings — mimux</title>") {
		t.Fatalf("settings didn't default to display names as saved, status = %d", settings.Code)
	}
	cookies := settings.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != auth.CSRFCookie {
		t.Fatal("settings did not include a CSRF token")
	}
	form := url.Values{"csrf_token": {cookies[0].Value}, "name_format": {"last-comma-first"}}
	req := httptest.NewRequest(http.MethodPost, "/settings/people/display", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookies[0])
	posted := httptest.NewRecorder()
	routes.ServeHTTP(posted, req)
	if posted.Code != http.StatusSeeOther || posted.Header().Get("Location") != "/settings/people?result=display" {
		t.Fatalf("settings save status = %d, location = %q", posted.Code, posted.Header().Get("Location"))
	}

	list := httptest.NewRecorder()
	routes.ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/people?letter=Z", nil))
	body := list.Body.String()
	first, last := strings.Index(body, "Álvarez, Zoe"), strings.Index(body, "Ziemer, Abigail")
	if list.Code != http.StatusOK || first < 0 || last < first || !strings.Contains(body, `data-jump-letter="Z"`) ||
		!strings.Contains(body, `href="#contact-letter-A">A</a>`) || !strings.Contains(body, `href="#contact-letter-Z">Z</a>`) {
		t.Fatalf("directory names, order or jump links missing from list, status = %d", list.Code)
	}
}

func TestContactsHTMXReturnsRoutableScreensAndKeepsRejectedInput(t *testing.T) {
	s := serverWith(t, nil, nil)
	davtest.AddressBook(t, s.store.DB, 1)
	routes := chi.NewRouter()
	routes.Use(limitContactImport, auth.CSRF)
	s.mountContactRoutes(routes)

	request := func(method, path string, form url.Values, cookie *http.Cookie, fragment bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if fragment {
			req.Header.Set("HX-Request", "true")
			req.Header.Set("HX-Target", "contacts-workspace")
		}
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		return rec
	}
	editor := request(http.MethodGet, "/people/new?q=mira", nil, nil, true)
	if editor.Code != http.StatusOK || editor.Header().Get("X-Mimux-Contacts-Fragment") != "true" ||
		strings.Contains(editor.Body.String(), "<!DOCTYPE") || !strings.Contains(editor.Body.String(), `id="contacts-dialog"`) {
		t.Fatalf("HTMX editor response = %d, %s", editor.Code, editor.Body.String())
	}
	markup := editor.Body.String()
	moreFields := strings.Index(markup, "More fields")
	if moreFields < 0 || strings.Index(markup, `name="name"`) < moreFields ||
		!strings.Contains(markup, `data-contacts-discard-dialog`) || !strings.Contains(markup, `name="given_name" value="" maxlength="240" data-contacts-editor-focus`) {
		t.Fatalf("contact editor should prioritize first name and offer a discard prompt")
	}
	cookies := editor.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != auth.CSRFCookie {
		t.Fatal("editor did not obtain CSRF token")
	}
	form := url.Values{"csrf_token": {cookies[0].Value}, "book_id": {"1"}, "name": {"Mira Example"}, "emails": {"bad-email"}}
	rejected := request(http.MethodPost, "/people?q=mira", form, cookies[0], true)
	if rejected.Code != http.StatusBadRequest || rejected.Header().Get("X-Mimux-Contacts-Fragment") != "true" ||
		rejected.Header().Get("HX-Replace-Url") != "" ||
		!strings.Contains(rejected.Body.String(), "bad-email") || !strings.Contains(rejected.Body.String(), "Mira Example") {
		t.Fatalf("rejected HTMX save = %d, %s", rejected.Code, rejected.Body.String())
	}
	form.Set("emails", "mira@example.net")
	saved := request(http.MethodPost, "/people?q=mira", form, cookies[0], true)
	path := saved.Header().Get("HX-Replace-Url")
	if saved.Code != http.StatusOK || !strings.HasPrefix(path, "/people/") || !strings.HasSuffix(path, "?q=mira") ||
		!strings.Contains(saved.Body.String(), `<noscript data-contacts-notice="Contact saved.">`) || !strings.Contains(saved.Body.String(), "mira@example.net") {
		t.Fatalf("HTMX save did not return a routable contact: %d %q, %s", saved.Code, path, saved.Body.String())
	}
	id := strings.TrimPrefix(strings.SplitN(path, "?", 2)[0], "/people/")
	fromDetail := request(http.MethodGet, "/people/new?q=mira&from="+id, nil, cookies[0], true)
	if fromDetail.Code != http.StatusOK || !strings.Contains(fromDetail.Body.String(), "Mira Example") ||
		!strings.Contains(fromDetail.Body.String(), `href="/people/`+id+`?q=mira"`) ||
		!strings.Contains(fromDetail.Body.String(), `action="/people?q=mira&amp;from=`+id+`"`) {
		t.Fatalf("new contact editor lost its previous contact: %d, %s", fromDetail.Code, fromDetail.Body.String())
	}
	remove := url.Values{"csrf_token": {cookies[0].Value}, "revision": {"999"}}
	stale := request(http.MethodPost, "/people/"+id+"/delete", remove, cookies[0], true)
	if stale.Code != http.StatusConflict || !strings.Contains(stale.Body.String(), `name="revision" value="999"`) ||
		stale.Header().Get("HX-Replace-Url") != "" {
		t.Fatalf("stale deletion discarded the revision guard: %d, %s", stale.Code, stale.Body.String())
	}

	live := httptest.NewRequest(http.MethodGet, "/people?q=mir&book=0", nil)
	live.Header.Set("HX-Request", "true")
	live.Header.Set("HX-Target", "contacts-workspace")
	live.Header.Set("X-Mimux-Contacts-Search", "replace")
	results := httptest.NewRecorder()
	routes.ServeHTTP(results, live)
	if results.Code != http.StatusOK || results.Header().Get("HX-Replace-Url") != "/people?q=mir" ||
		!strings.Contains(results.Body.String(), "Mira Example") {
		t.Fatalf("live search did not replace the in-progress search URL: %d, %s", results.Code, results.Body.String())
	}

	restore := httptest.NewRequest(http.MethodGet, path, nil)
	restore.Header.Set("HX-Request", "true")
	restore.Header.Set("HX-Target", "contacts-workspace")
	restore.Header.Set("HX-History-Restore-Request", "true")
	restored := httptest.NewRecorder()
	routes.ServeHTTP(restored, restore)
	if restored.Code != http.StatusOK || restored.Header().Get("X-Mimux-Contacts-Fragment") != "" ||
		!strings.Contains(restored.Body.String(), "<!DOCTYPE html>") || !strings.Contains(restored.Body.String(), "mira@example.net") {
		t.Fatalf("history miss did not return the requested full page: %d, %s", restored.Code, restored.Body.String())
	}
}
