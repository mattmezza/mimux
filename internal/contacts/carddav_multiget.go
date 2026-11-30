// SPDX-License-Identifier: AGPL-3.0-only
package contacts

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

const addressBookMultigetBatchSize = 32

var errMultigetUnsupported = errors.New("CardDAV server does not support addressbook-multiget")
var errMultigetSize = errors.New("CardDAV multiget response exceeds the size limit")

func (r remoteBookClient) fetchChanged(ctx context.Context, book bookRecord, changed []listedCard) ([]contactRecord, error) {
	records := make([]contactRecord, 0, len(changed))
	multiget := true
	for batch := range slices.Chunk(changed, addressBookMultigetBatchSize) {
		if multiget && len(batch) > 1 {
			updated, err := r.multiget(ctx, book, batch)
			switch {
			case err == nil:
				records = append(records, updated...)
				continue
			case errors.Is(err, errMultigetUnsupported):
				multiget = false
			case errors.Is(err, errMultigetSize):
				// Large cards or photos can exceed the DAV limit as a group.
			default:
				return nil, err
			}
		}
		for _, file := range batch {
			record, err := r.fetch(ctx, file.path, book.ID)
			if err != nil {
				return nil, err
			}
			records = append(records, record)
		}
	}
	return records, nil
}

func (r remoteBookClient) multiget(ctx context.Context, book bookRecord, batch []listedCard) ([]contactRecord, error) {
	resource, err := r.transport.Resolve((&url.URL{Path: book.remotePath}).EscapedPath())
	if err != nil {
		return nil, err
	}
	var body strings.Builder
	body.WriteString(`<c:addressbook-multiget xmlns:c="urn:ietf:params:xml:ns:carddav" xmlns:d="DAV:"><d:prop><d:getetag/><c:address-data/></d:prop>`)
	wanted := make(map[string]string, len(batch))
	for _, card := range batch {
		wanted[card.path] = card.etag
		body.WriteString(`<d:href>`)
		_ = xml.EscapeText(&body, []byte((&url.URL{Path: card.path}).EscapedPath()))
		body.WriteString(`</d:href>`)
	}
	body.WriteString(`</c:addressbook-multiget>`)
	req, err := http.NewRequestWithContext(ctx, "REPORT", resource, strings.NewReader(body.String()))
	if err != nil {
		return nil, errors.New("couldn't build the CardDAV contact request")
	}
	req.Header.Set("Depth", "0")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	res, err := r.transport.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusMultiStatus:
	case http.StatusBadRequest, http.StatusForbidden, http.StatusMethodNotAllowed, http.StatusUnsupportedMediaType, http.StatusNotImplemented:
		return nil, errMultigetUnsupported
	case http.StatusRequestEntityTooLarge:
		return nil, errMultigetSize
	default:
		return nil, errCardDAVListing
	}
	var listing struct {
		XMLName   xml.Name `xml:"DAV: multistatus"`
		Responses []struct {
			Href   string `xml:"DAV: href"`
			Status string `xml:"DAV: status"`
			Props  []struct {
				Status string `xml:"DAV: status"`
				Values struct {
					Data string `xml:"urn:ietf:params:xml:ns:carddav address-data"`
					ETag string `xml:"DAV: getetag"`
				} `xml:"DAV: prop"`
			} `xml:"DAV: propstat"`
		} `xml:"DAV: response"`
	}
	if err := xml.NewDecoder(res.Body).Decode(&listing); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, errMultigetSize
		}
		return nil, errCardDAVListing
	}
	if len(listing.Responses) != len(wanted) {
		return nil, errCardDAVListing
	}
	records := make([]contactRecord, 0, len(batch))
	for _, entry := range listing.Responses {
		href, err := r.listedPath(entry.Href, entry.Status)
		if err != nil {
			return nil, err
		}
		listedETag, ok := wanted[href]
		if !ok {
			return nil, errCardDAVListing
		}
		delete(wanted, href)
		var etag, raw string
		for _, props := range entry.Props {
			switch davStatus(props.Status) {
			case "200":
				if props.Values.Data != "" {
					raw = props.Values.Data
				}
				if props.Values.ETag != "" {
					etag = strings.TrimSpace(props.Values.ETag)
				}
			case "404":
			default:
				return nil, errCardDAVListing
			}
		}
		if raw == "" {
			return nil, errCardDAVListing
		}
		if etag == "" {
			etag = listedETag
		}
		// XML normalizes line endings. Restore vCard's CRLF before caching it.
		raw = strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\n", "\r\n")
		record, err := parseRemoteContact(book.ID, href, etag, raw)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}
