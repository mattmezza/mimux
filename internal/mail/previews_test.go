// SPDX-License-Identifier: AGPL-3.0-only
package mail

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

func TestFetchPreviewReadsNestedBodyBeyondMIMEPreamble(t *testing.T) {
	const html = `<html><head><style>`
	preamble := html + strings.Repeat(".details{margin:0}", 170)
	body := preamble + `</style></head><body>Shipping &amp; delivery details</body></html>`
	structure := &imap.BodyStructureMultiPart{
		Subtype: "mixed",
		Children: []imap.BodyStructure{
			&imap.BodyStructureSinglePart{Type: "text", Subtype: "plain", Params: map[string]string{"name": "attached.txt"}},
			&imap.BodyStructureMultiPart{Subtype: "alternative", Children: []imap.BodyStructure{
				&imap.BodyStructureSinglePart{Type: "text", Subtype: "plain"},
				&imap.BodyStructureSinglePart{Type: "text", Subtype: "html"},
			}},
		},
	}
	if got := partSnippet([]byte("Confidential attachment content"), structure); got != "" {
		t.Fatal("first-part preview exposed a text attachment")
	}
	if got := snippetText([]byte(body[:2048]), "", "text/html"); got != "" {
		t.Fatal("fixture needs the initial prefix to contain only markup")
	}
	c := scriptedIMAP(t, func(line string) string {
		if !strings.Contains(line, "UID FETCH 9") {
			return ""
		}
		if !strings.Contains(line, "BODY.PEEK[2.1]<0.32768>") || !strings.Contains(line, "BODY.PEEK[2.2]<0.32768>") || strings.Contains(line, "BODY.PEEK[1]") {
			t.Errorf("fallback requested unexpected MIME sections: %s", line)
		}
		return fmt.Sprintf("* 1 FETCH (UID 9 BODY[2.1]<0> {0}\r\n BODY[2.2]<0> {%d}\r\n%s)\r\n", len(body), body)
	})
	got, err := fetchPreview(c, imap.UIDSetNum(9), structure)
	if err != nil || got != "Shipping & delivery details" {
		t.Fatalf("preview = %q, %v", got, err)
	}
}

func TestRepairCachedPreviewsFillsOnlyMissingText(t *testing.T) {
	st := testStore(t)
	folder, err := st.UpsertFolder("fixture", "Inbox", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(&config.Config{}, st)
	const existing = "Already extracted"
	for i, tc := range []struct{ preview, plain, html, want string }{
		{"", "", `<html><body>A cached preview</body></html>`, "A cached preview"},
		{"", "Readable plain text", "", "Readable plain text"},
		{"", "Named text attachment cached by an old version", "<p>Visible body</p>", "Visible body"},
		{existing, "Different text", "", existing},
		{"", "", "", ""},
	} {
		uid := uint32(i + 1)
		msg := &store.Message{Account: "fixture", FolderID: folder, UID: uid, Date: time.Now(), Snippet: tc.preview}
		if err := st.UpsertMessage(msg); err != nil {
			t.Fatal(err)
		}
		cached, err := st.MessageByFolderUID(folder, uid)
		if err != nil {
			t.Fatal(err)
		}
		body, err := encodeBody(&messageBody{textContent: tc.plain, htmlContent: tc.html, inline: map[string]inlinePart{"test": {mime: "image/png", data: []byte("fixture")}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SaveMessageBody(cached.ID, body); err != nil {
			t.Fatal(err)
		}
		m.repairCachedPreviews(context.Background())
		if err := st.UpsertMessage(&store.Message{Account: "fixture", FolderID: folder, UID: uid, Date: time.Now()}); err != nil {
			t.Fatal(err)
		}
		updated, err := st.MessageByFolderUID(folder, uid)
		if err != nil || updated.Snippet != tc.want {
			t.Fatalf("UID %d: updated = %+v, want preview %q, error = %v", uid, updated, tc.want, err)
		}
	}
	pending, err := st.CachedBodiesWithoutPreview(context.Background(), 0, 20)
	if err != nil || len(pending) != 0 {
		t.Fatalf("cached preview repairs still pending = %v, %v", pending, err)
	}
}

func TestPreviewSkipsNamedAndMultipartAttachments(t *testing.T) {
	raw := strings.ReplaceAll(`Content-Type: multipart/mixed; boundary=outer

--outer
Content-Type: text/plain; name=readme.txt

Named text attachment
--outer
Content-Type: multipart/alternative; boundary=attached
Content-Disposition: attachment

--attached
Content-Type: text/plain

Nested text attachment
--attached--
--outer
Content-Type: text/html

<p>Visible body</p>
--outer--
`, "\n", "\r\n")
	parsed := parseBody([]byte(raw))
	if parsed.textContent != "" || bodyPreview(parsed.textContent, parsed.htmlContent) != "Visible body" {
		t.Fatal("a raw cached body included an attachment")
	}
	if text := nestedSnippet([]byte(raw)); text != "Visible body" {
		t.Fatalf("nested preview = %q, want the visible body", text)
	}
}
