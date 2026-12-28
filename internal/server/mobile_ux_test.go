// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	webassets "github.com/mattmezza/mimux/web"
)

func mailSource(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../../web", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBodyReloadsReplaceIframeHistory(t *testing.T) {
	frame := mailSource(t, "src/mail/BodyFrame.svelte")
	if !strings.Contains(frame, "contentWindow?.location.replace(url)") || strings.Contains(frame, "src={url}") {
		t.Fatal("email body changes must replace the iframe's history entry")
	}
}

func TestReadingSkeletonSurvivesPaneChanges(t *testing.T) {
	app := mailSource(t, "src/mail/Mail.svelte")
	if !strings.Contains(app, "readPending = true") || !strings.Contains(app, "{#if readPending}") || !strings.Contains(app, "Loading message…") {
		t.Fatal("reader loading state must replace the previous message immediately")
	}
}

func TestPDFJSIsVendoredAndLazy(t *testing.T) {
	for _, name := range []string{"pdf.min.mjs", "pdf.worker.min.mjs", "pdfjs-LICENSE.txt", "pdfjs-README.txt"} {
		if _, err := os.Stat(filepath.Join("../../web/static/js", name)); err != nil {
			t.Errorf("missing %s: %v", name, err)
		}
	}
	attachments := mailSource(t, "src/mail/Attachments.svelte")
	if !strings.Contains(attachments, `import('./PdfPreview.svelte')`) {
		t.Fatal("attachment strip eagerly imports the PDF preview")
	}
	preview := mailSource(t, "src/mail/PdfPreview.svelte")
	for _, want := range []string{"pdf.min.mjs?url", "pdf.worker.min.mjs?url", "doc.getPage(number)", "loading?.destroy()", "render?.cancel()", "12_000_000", "Open in accessible PDF viewer"} {
		if !strings.Contains(preview, want) {
			t.Errorf("bounded PDF preview missing %q", want)
		}
	}
}

func TestDayGroupsDependOnVisibleRows(t *testing.T) {
	app := mailSource(t, "src/mail/Mail.svelte")
	if !strings.Contains(app, "for (const row of visibleRows)") || !strings.Contains(app, "{#each groups as group (group.key)}") {
		t.Fatal("day headers must disappear when every row in the group is filtered or removed")
	}
}

func TestPDFModulesServedAsJavaScript(t *testing.T) {
	files, err := fs.Glob(webassets.FS, "dist/assets/pdf*.mjs")
	if err != nil || len(files) < 2 {
		t.Fatalf("hashed PDF renderer and worker assets are missing: %v, %v", files, err)
	}
	s := serverWith(t, nil, nil)
	for _, file := range files {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/"+strings.TrimPrefix(file, "dist/"), nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
			t.Errorf("%s status=%d type=%q", file, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
}

func TestUnreadFilterKeepsThreadContext(t *testing.T) {
	app := mailSource(t, "src/mail/Mail.svelte")
	if !strings.Contains(app, "filter === 'unread' ? row.Unread : row.Starred") || !strings.Contains(app, "{#each state.data.Msgs as message (message.ID)}") {
		t.Fatal("quick filters must apply to conversations and keep their open sub-rows visible")
	}
}
