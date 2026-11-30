// SPDX-License-Identifier: AGPL-3.0-only
package mail

import (
	"bytes"
	"context"
	"encoding/gob"
	"io"
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message"
	"github.com/mattmezza/mimux/internal/store"
)

func bodyPreview(plain, html string) string {
	if preview := snippetText([]byte(html), "", "text/html"); preview != "" {
		return preview
	}
	return snippetText([]byte(plain), "", "text/plain")
}

func (m *Manager) saveMissingPreview(msg *store.Message, body *messageBody) bool {
	if preview := bodyPreview(body.textContent, body.htmlContent); preview != "" {
		changed, _ := m.st.FillMessagePreview(msg, preview)
		return changed
	}
	_ = m.st.MarkCachedPreviewChecked(msg)
	return false
}

// Recover existing previews locally. Only the text fields are decoded, so
// embedded images are skipped and never enter the reading pane's cache.
func (m *Manager) repairCachedPreviews(ctx context.Context) {
	const batch = 64
	var cursor int64
	for ctx.Err() == nil {
		messages, err := m.st.CachedBodiesWithoutPreview(ctx, cursor, batch)
		if err != nil || len(messages) == 0 {
			return
		}
		changed := false
		for i := range messages {
			if ctx.Err() != nil {
				return
			}
			msg := &messages[i]
			blob, ok, _ := m.st.GetMessageBody(msg.ID)
			if !ok {
				continue
			}
			var body struct{ Text, HTML string }
			if err := gob.NewDecoder(bytes.NewReader(blob)).Decode(&body); err != nil {
				_ = m.st.MarkCachedPreviewChecked(msg)
				continue
			}
			changed = m.saveMissingPreview(msg, &messageBody{textContent: body.Text, htmlContent: body.HTML}) || changed
		}
		if changed {
			m.Broadcast("new-mail", "")
		}
		cursor = messages[len(messages)-1].ID
	}
}

func previewPartText(raw []byte, part *imap.BodyStructureSinglePart) string {
	decoded := decodeTransfer(raw, part.Encoding)
	if charset := part.Params["charset"]; charset != "" {
		if reader, err := message.CharsetReader(charset, bytes.NewReader(decoded)); err == nil {
			if converted, err := io.ReadAll(reader); err == nil {
				decoded = converted
			}
		}
	}
	return snippetText(decoded, "", part.MediaType())
}

type previewPart struct {
	section *imap.FetchItemBodySection
	part    *imap.BodyStructureSinglePart
}

// Most messages have readable text in the initial 2 KiB. For the rest, fetch a
// bounded prefix of the readable MIME leaves directly. This skips attachments,
// large inline images and the MIME headers surrounding a nested alternative.
func fetchPreview(c *imapclient.Client, set imap.UIDSet, structure imap.BodyStructure) (string, error) {
	var plain, html []previewPart
	structure.Walk(func(path []int, item imap.BodyStructure) bool {
		if multi, ok := item.(*imap.BodyStructureMultiPart); ok {
			return multi.Extended == nil || multi.Extended.Disposition == nil || !strings.EqualFold(multi.Extended.Disposition.Value, "attachment")
		}
		part, ok := item.(*imap.BodyStructureSinglePart)
		if !ok || isAttachmentPart(part) || part.Filename() != "" {
			return false
		}
		var target *[]previewPart
		switch part.MediaType() {
		case "text/plain":
			target = &plain
		case "text/html":
			target = &html
		default:
			return false
		}
		if len(*target) < 2 {
			section := &imap.FetchItemBodySection{Part: slices.Clone(path), Peek: true, Partial: &imap.SectionPartial{Size: 32 * 1024}}
			*target = append(*target, previewPart{section: section, part: part})
		}
		return false
	})
	parts := append(plain, html...)
	if len(parts) == 0 {
		return "", nil
	}
	sections := make([]*imap.FetchItemBodySection, 0, len(parts))
	for _, part := range parts {
		sections = append(sections, part.section)
	}
	data, err := c.Fetch(set, &imap.FetchOptions{UID: true, BodySection: sections}).Collect()
	if err != nil || len(data) == 0 {
		return "", err
	}
	for _, part := range parts {
		if raw := data[0].FindBodySection(part.section); len(raw) > 0 {
			if preview := previewPartText(raw, part.part); preview != "" {
				return preview, nil
			}
		}
	}
	return "", nil
}
