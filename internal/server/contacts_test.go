// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func decodePeople(t *testing.T, rec *httptest.ResponseRecorder) contactsPageView {
	t.Helper()
	var result struct{ Contacts contactsPageView }
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("invalid contacts response: %v", err)
	}
	return result.Contacts
}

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

	req := httptest.NewRequest(http.MethodGet, "/people?book=3&q=Bo%2BYang", nil)
	rec := httptest.NewRecorder()
	s.handleContactsPage(rec, req)
	view := decodePeople(t, rec)
	if view.Query != "Bo+Yang" || view.BookID != 3 || view.DirectoryURL != "/people?book=3&q=Bo%2BYang" {
		t.Fatal("book filter or search lost")
	}
	var work, checked int
	for _, group := range view.BookGroups {
		if group.Origin.Label == "Work Mail" {
			work++
			if group.Origin.Color != "#22c55e" || len(group.Books) != 2 {
				t.Errorf("work books = %+v", group)
			}
		}
		for _, book := range group.Books {
			if book.Checked {
				checked++
				if book.ID != 3 {
					t.Error("wrong book selected")
				}
			}
		}
	}
	if work != 1 || checked != 1 {
		t.Errorf("account grouping or selection: %+v", view.BookGroups)
	}
	for _, secret := range []string{"private-token", "private-secret"} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Error("credential leaked")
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
		path      string
		status    int
		selected  int64
		directory bool
	}{
		{"/people/1?book=1&page=2&q=mira&view=selection", 200, 1, false},
		{"/people?book=1&q=mira&view=selection", 200, 0, false},
		{"/people/1", 200, 1, true},
		{"/people/1000?view=selection", 404, 0, false},
	} {
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		v := decodePeople(t, rec)
		if rec.Code != tc.status || v.SelectedID != tc.selected || (tc.status == 200 && (len(v.Sections) > 0) != tc.directory) {
			t.Errorf("%s status=%d selected=%d sections=%d", tc.path, rec.Code, v.SelectedID, len(v.Sections))
		}
		if tc.selected > 0 && v.DisplayName != "Mira Person" {
			t.Errorf("missing contact: %s", v.DisplayName)
		}
		if tc.status == 404 && v.Error == "" {
			t.Error("missing error")
		}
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
		{"?filter=1&book=3&book=1&book=3&q=ann", "/people?book=1&book=3&q=ann", []string{"Ann Local", "Ann Friends"}, []string{"Ann Work", "Bob Friends"}},
		{"?filter=1&q=ann", "/people?filter=1&q=ann", []string{`"BooksFiltered":true`}, []string{"Ann Local", "Ann Work", "Ann Friends"}},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/people"+tt.query, nil)
			rec := httptest.NewRecorder()
			s.handleContactsPage(rec, req)
			if rec.Code != 200 || decodePeople(t, rec).DirectoryURL != tt.expectedURL {
				t.Fatalf("filter URL = %q, want %q", decodePeople(t, rec).DirectoryURL, tt.expectedURL)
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
	v := decodePeople(t, rec)
	var rows []contactRow
	for _, section := range v.Sections {
		rows = append(rows, section.Rows...)
	}
	if len(rows) != 2 || rows[0].ExportURL != "/people/1/export" || rows[0].EditURL != "/people/1/edit?q=mira" || rows[0].DeleteURL != "/people/1/delete?q=mira" {
		t.Fatalf("unexpected writable row: %+v", rows)
	}
	if rows[1].ExportURL != "/people/2/export" || rows[1].EditURL != "" || rows[1].DeleteURL != "" {
		t.Fatal("read-only row should only offer export")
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
	request := func(path string, chunk bool) contactsPageView {
		t.Helper()
		if chunk {
			path += "&view=chunk"
		}
		rec := httptest.NewRecorder()
		s.handleContactsPage(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("bad chunk headers")
		}
		if !chunk {
			return decodePeople(t, rec)
		}
		var page contactsPageView
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	const scope = "/people?book=1&book=2"
	first := request(scope+"&q=fixture", false)
	second := request(scope+"&page=2&q=fixture", true)
	last := request(scope+"&letter=Z&page=3&q=fixture", false)
	version := first.DirectoryVersion
	if version == "" || version != second.DirectoryVersion || version != last.DirectoryVersion {
		t.Fatal("pages should share a snapshot")
	}
	if first.NextURL != scope+"&page=2&q=fixture" || len(first.Sections) != 1 || len(first.Sections[0].Rows) != 250 {
		t.Fatal("first page or filters lost")
	}
	if second.Page != 2 || len(second.Sections) != 2 || second.Sections[0].Start || !second.Sections[1].Start || second.Sections[0].Rows[0].URL != "/people/251?book=1&book=2&page=2&q=fixture" {
		t.Fatal("bad continuation or filtered URL")
	}
	if last.JumpLetter != "Z" || len(last.Sections) != 1 || last.PrevURL == "" || last.NextURL != "" {
		t.Fatal("bad last page")
	}
	if _, err := s.store.DB.Exec(`UPDATE contacts SET revision=revision+1 WHERE uid='fixture-251'`); err != nil {
		t.Fatal(err)
	}
	if version == request(scope+"&page=2&q=fixture", true).DirectoryVersion {
		t.Fatal("stale directory version")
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
	if formPage.Code != 200 || decodePeople(t, formPage).Mode != "new" {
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
	v := decodePeople(t, detail)
	if !strings.Contains(detail.Body.String(), "second@example.net") || v.ListURL != "/people?q=zoe" || v.Notice != "Contact saved." {
		t.Fatalf("saved contact missing fields or back link: %s %s", v.ListURL, v.Notice)
	}
	const primaryAvatar = "https://gravatar.com/avatar/e81c76cb385b65d78536b57bfb3fe908d7c0634c40ca36ed78396905f71d5dc8?s=96&d=blank"
	if v.AvatarURL != primaryAvatar || len(v.Sections) != 1 || v.Sections[0].Rows[0].AvatarURL != primaryAvatar {
		t.Error("contact list and detail should use the normalized primary avatar")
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
	if settings.Code != 200 || !strings.Contains(settings.Body.String(), `"NameFormat":"saved"`) {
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
	if list.Code != http.StatusOK || first < 0 || last < first || !strings.Contains(body, `"JumpLetter":"Z"`) ||
		!strings.Contains(body, "#contact-letter-A") || !strings.Contains(body, "#contact-letter-Z") {
		t.Fatalf("directory names, order or jump links missing from list, status = %d", list.Code)
	}
}

func TestContactAPIKeepsRejectedInputAndRevision(t *testing.T) {
	s := serverWith(t, nil, nil)
	davtest.AddressBook(t, s.store.DB, 1)
	routes := chi.NewRouter()
	routes.Use(limitContactImport, auth.CSRF)
	s.mountContactRoutes(routes)

	request := func(method, path string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		return rec
	}
	editor := request("GET", "/people/new?q=mira", nil, nil)
	if editor.Code != 200 || decodePeople(t, editor).Mode != "new" {
		t.Fatal("missing contact editor")
	}
	cookie := editor.Result().Cookies()[0]
	form := url.Values{"csrf_token": {cookie.Value}, "book_id": {"1"}, "name": {"Mira Example"}, "emails": {"bad-email"}}
	rejected := request("POST", "/people?q=mira", form, cookie)
	input := decodePeople(t, rejected)
	if rejected.Code != 400 || input.Contact.Name != "Mira Example" || !strings.Contains(rejected.Body.String(), "bad-email") {
		t.Fatalf("invalid form lost: %s", rejected.Body)
	}
	form.Set("emails", "mira@example.net")
	saved := request("POST", "/people?q=mira", form, cookie)
	var result workspaceSettingsFeedback
	if err := json.Unmarshal(saved.Body.Bytes(), &result); err != nil || saved.Code != 200 || result.URL != "/people/1?q=mira" || result.Notice != "Contact saved." {
		t.Fatalf("save failed: %s", saved.Body)
	}
	fromDetail := decodePeople(t, request("GET", "/people/new?q=mira&from=1", nil, cookie))
	if fromDetail.Backdrop == nil || fromDetail.ListURL != result.URL || fromDetail.SaveURL != "/people?q=mira&from=1" {
		t.Fatalf("lost previous contact: %s %s", fromDetail.ListURL, fromDetail.SaveURL)
	}
	stale := request("POST", "/people/1/delete", url.Values{"csrf_token": {cookie.Value}, "revision": {"999"}}, cookie)
	if stale.Code != 409 || decodePeople(t, stale).Contact.Revision != 999 {
		t.Errorf("stale revision accepted or lost: %s", stale.Body)
	}
	live := decodePeople(t, request("GET", "/people?q=mir&book=0", nil, cookie))
	if live.DirectoryURL != "/people?q=mir" || len(live.Sections) == 0 {
		t.Fatal("invalid live search")
	}
}
