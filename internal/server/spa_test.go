// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/mattmezza/mimux/web"
)

func TestSPACacheBoundary(t *testing.T) {
	handler := testServer(t).Handler()
	request := func(path, accept, encoding string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Accept", accept)
		r.Header.Set("Accept-Encoding", encoding)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	shell := request("/app-shell", "*/*", "")
	if shell.Code != 200 || !strings.Contains(shell.Body.String(), "id=\"app\"") || shell.Header().Get("Cache-Control") != "no-cache" {
		t.Fatal("missing public app shell")
	}
	for _, path := range []string{"/", "/calendar/events/2/edit", "/people/5", "/settings/accounts", "/drafts", "/compose?to=private@example.test", "/messages/23", "/login"} {
		w := request(path, "text/html", "")
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), shell.Body.Bytes()) || len(w.Result().Cookies()) > 0 || !strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "Accept") {
			t.Errorf("%s must serve the same public shell without setting cookies", path)
		}
	}
	for _, path := range []string{"/", "/app", "/calendar", "/people", "/settings/accounts", "/compose", "/drafts"} {
		w := request(path, "application/json", "")
		if w.Code != 401 || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || !strings.Contains(w.Body.String(), `"Redirect":"/setup"`) {
			t.Errorf("unprotected %s (%d)", path, w.Code)
		}
	}
	for _, path := range []string{"/settings/export", "/messages/23/body", "/settings/people/google/callback"} {
		if w := request(path, "text/html", ""); w.Code == 200 {
			t.Errorf("%s intercepted as shell", path)
		}
	}
	sw := request("/sw.js", "*/*", "")
	if sw.Code != 200 || sw.Header().Get("Cache-Control") != "no-cache" || strings.Contains(sw.Body.String(), "__VERSION__") || !strings.Contains(sw.Body.String(), "/app-shell") {
		t.Fatal("service worker missing revision or cache policy")
	}
	paths := regexp.MustCompile(`"/assets/[^"]+\.(?:js|css)"`).FindAllString(shell.Body.String(), -1)
	if len(paths) < 2 {
		t.Fatal("missing startup assets")
	}
	for _, quoted := range paths {
		path := strings.Trim(quoted, `"`)
		if !strings.Contains(sw.Body.String(), quoted) {
			t.Errorf("worker doesn't reference %s", path)
		}
		w := request(path, "*/*", "gzip, deflate")
		if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") || !strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "Accept-Encoding") {
			t.Fatalf("invalid cache headers %s: %v", path, w.Header())
		}
		reader, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := io.ReadAll(reader)
		_ = reader.Close()
		plain := request(path, "*/*", "gzip;q=0")
		if err != nil || !bytes.Equal(decoded, plain.Body.Bytes()) {
			t.Errorf("compressed %s differs from original", path)
		}
	}
	modules, err := fs.Glob(web.FS, "dist/assets/*.mjs")
	if err != nil || len(modules) == 0 {
		t.Fatal("missing PDF modules")
	}
	for _, file := range modules {
		if w := request(strings.TrimPrefix(file, "dist"), "*/*", ""); !strings.Contains(w.Header().Get("Content-Type"), "javascript") {
			t.Errorf("bad MIME type for %s", file)
		}
	}
	if w := request("/assets/outdated.js", "*/*", ""); w.Code != 404 || strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatal("missing chunks must be retriable")
	}
}
