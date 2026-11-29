// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/contacts"
)

func TestLegacyContactRoutesRedirectToPeople(t *testing.T) {
	s := serverWith(t, nil, nil)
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
	const primaryAvatar = `src="https://gravatar.com/avatar/e81c76cb385b65d78536b57bfb3fe908d7c0634c40ca36ed78396905f71d5dc8?s=96&amp;d=404"`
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
		!strings.Contains(saved.Body.String(), "Contact saved.") || !strings.Contains(saved.Body.String(), "mira@example.net") {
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
