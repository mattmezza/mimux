// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"strings"
	"testing"
)

// The Preview button is rendered only for Kind != "other", so attachmentKind is
// the whole "is this previewable" decision: MIME first, extension as fallback.
func TestAttachmentKind(t *testing.T) {
	cases := []struct {
		media, name, want string
	}{
		{"image/png", "shot.png", "image"},
		{"image/jpeg", "photo.jpg", "image"},
		{"application/pdf", "invoice.pdf", "pdf"},
		{"text/plain", "notes.txt", "text"},
		{"application/zip", "bundle.zip", "other"},
		{"application/vnd.openxmlformats-officedocument.wordprocessingml.document", "cv.docx", "other"},
		{"application/octet-stream", "bundle.zip", "other"},
		// Extension fallback: senders that label everything octet-stream.
		{"application/octet-stream", "invoice.pdf", "pdf"},
		{"application/octet-stream", "shot.PNG", "image"},
		{"application/octet-stream", "server.log", "text"},
		{"", "readme.md", "text"},
		{"", "setup.exe", "other"},
		// A declared type wins over a misleading extension.
		{"image/png", "weird.zip", "image"},
	}
	for _, c := range cases {
		if got := attachmentKind(c.media, c.name); got != c.want {
			t.Errorf("attachmentKind(%q, %q) = %q, want %q", c.media, c.name, got, c.want)
		}
	}
}

func TestAttachmentStripHidesPreviewForOther(t *testing.T) {
	strip := mailSource(t, "src/mail/Attachments.svelte")
	if !strings.Contains(strip, `item.Kind !== 'other'`) || !strings.Contains(strip, "?dl=1") {
		t.Fatal("unpreviewable attachments should have only a download action")
	}
}
