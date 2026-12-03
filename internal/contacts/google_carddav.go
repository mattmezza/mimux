// SPDX-License-Identifier: AGPL-3.0-only
package contacts

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/emersion/go-webdav/carddav"
)

var errGoogleSyncToken = errors.New("the Google Contacts sync token was rejected")

type googleProperties struct {
	Principal    googleDAVHref `xml:"DAV: current-user-principal"`
	PrincipalURL googleDAVHref `xml:"DAV: principal-URL"`
	Home         googleDAVHref `xml:"urn:ietf:params:xml:ns:carddav addressbook-home-set"`
	Name         string        `xml:"DAV: displayname"`
	Resource     struct {
		AddressBook *struct{} `xml:"urn:ietf:params:xml:ns:carddav addressbook"`
	} `xml:"DAV: resourcetype"`
	SyncToken string `xml:"DAV: sync-token"`
}

type googleDAVHref struct {
	Href string `xml:"DAV: href"`
}

type googlePropertyReport struct {
	XMLName   xml.Name `xml:"DAV: multistatus"`
	Responses []struct {
		Href   string `xml:"DAV: href"`
		Status string `xml:"DAV: status"`
		Props  []struct {
			Status string           `xml:"DAV: status"`
			Values googleProperties `xml:"DAV: prop"`
		} `xml:"DAV: propstat"`
	} `xml:"DAV: response"`
}

func (r remoteBookClient) googleProperties(ctx context.Context, href, depth string) (googlePropertyReport, string, error) {
	var report googlePropertyReport
	const body = `<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav"><D:prop>
		<D:current-user-principal/><D:principal-URL/><C:addressbook-home-set/><D:displayname/><D:resourcetype/><D:sync-token/>
		</D:prop></D:propfind>`
	resp, err := r.googleDAVRequest(ctx, "PROPFIND", href, depth, body)
	if err != nil {
		return report, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusMultiStatus || xml.NewDecoder(resp.Body).Decode(&report) != nil {
		return report, "", errCardDAVListing
	}
	resource := href
	if resp.Request != nil {
		resource = resp.Request.URL.String()
	}
	return report, resource, nil
}

func (r remoteBookClient) discoverGoogle(ctx context.Context) ([]carddav.AddressBook, error) {
	report, target, err := r.googleProperties(ctx, r.transport.Endpoint(), "0")
	if err != nil {
		return nil, err
	}
	books := r.googleBooks(report)
	if len(books) != 0 {
		return books, nil
	}
	// The well-known redirect can lead to either a principal or an address
	// book. Discover the home set when the redirect did not return a book.
	var principal, home string
	for _, entry := range report.Responses {
		for _, prop := range entry.Props {
			if !davOK(prop.Status) {
				continue
			}
			principal = firstNonempty(principal, prop.Values.Principal.Href, prop.Values.PrincipalURL.Href)
			home = firstNonempty(home, prop.Values.Home.Href)
		}
	}
	if home == "" && principal != "" {
		report, _, err = r.googleProperties(ctx, principal, "0")
		if err != nil && !errors.Is(err, errCardDAVListing) {
			return nil, err
		}
		for _, entry := range report.Responses {
			for _, prop := range entry.Props {
				if davOK(prop.Status) {
					home = firstNonempty(home, prop.Values.Home.Href)
				}
			}
		}
	}
	if home != "" {
		target = home
	}
	// Some accounts redirect straight to their default book, with no
	// principal or resourcetype. The depth-one listing can expose its token.
	report, _, err = r.googleProperties(ctx, target, "1")
	if err != nil {
		return nil, err
	}
	books = r.googleBooks(report)
	if len(books) == 0 {
		return nil, errors.New("no address books were returned by Google Contacts")
	}
	return books, nil
}

func firstNonempty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (r remoteBookClient) googleBooks(report googlePropertyReport) []carddav.AddressBook {
	var books []carddav.AddressBook
	seen := make(map[string]bool)
	for _, entry := range report.Responses {
		resource, err := r.listedPath(entry.Href, entry.Status)
		if err != nil || seen[resource] {
			continue
		}
		var book bool
		var name string
		for _, prop := range entry.Props {
			if davOK(prop.Status) {
				name = firstNonempty(name, strings.TrimSpace(prop.Values.Name))
				book = book || prop.Values.Resource.AddressBook != nil || strings.TrimSpace(prop.Values.SyncToken) != ""
			}
		}
		if book {
			books = append(books, carddav.AddressBook{Path: resource, Name: firstNonempty(name, "Google Contacts")})
			seen[resource] = true
		}
	}
	return books
}

func (r remoteBookClient) googleBookSnapshot(ctx context.Context, b bookRecord, current []contactRecord) (map[string]contactRecord, string, error) {
	// Google issues sync tokens for 29 days.
	if b.syncToken != "" && time.Since(b.LastSynced) < 29*24*time.Hour {
		records, token, err := r.googleBookChanges(ctx, b, current)
		if !errors.Is(err, errGoogleSyncToken) {
			return records, token, err
		}
	}
	// Google requires a nonempty token. Read it before the first listing so
	// edits that occur during that listing are included when syncing again.
	report, _, err := r.googleProperties(ctx, (&url.URL{Path: b.remotePath}).EscapedPath(), "0")
	if err != nil {
		return nil, "", err
	}
	var token string
	for _, entry := range report.Responses {
		resource, err := r.listedPath(entry.Href, entry.Status)
		if err != nil || path.Clean(resource) != path.Clean(b.remotePath) {
			continue
		}
		for _, prop := range entry.Props {
			if davOK(prop.Status) && strings.TrimSpace(prop.Values.SyncToken) != "" {
				token = strings.TrimSpace(prop.Values.SyncToken)
			}
		}
	}
	if token == "" {
		return nil, "", errCardDAVListing
	}
	records, err := r.snapshot(ctx, b, current)
	return records, token, err
}

func (r remoteBookClient) googleBookChanges(ctx context.Context, b bookRecord, current []contactRecord) (map[string]contactRecord, string, error) {
	var body strings.Builder
	body.WriteString(`<D:sync-collection xmlns:D="DAV:"><D:sync-token>`)
	_ = xml.EscapeText(&body, []byte(b.syncToken))
	body.WriteString(`</D:sync-token><D:sync-level>1</D:sync-level><D:prop><D:getetag/></D:prop></D:sync-collection>`)
	// Google uses the Depth header for the change listing, even when
	// sync-level is supplied in the request body.
	resp, err := r.googleDAVRequest(ctx, "REPORT", (&url.URL{Path: b.remotePath}).EscapedPath(), "1", body.String())
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusConflict {
		var provider struct {
			InvalidToken *struct{} `xml:"DAV: valid-sync-token"`
		}
		if xml.NewDecoder(resp.Body).Decode(&provider) == nil && provider.InvalidToken != nil {
			return nil, "", errGoogleSyncToken
		}
	}
	var report cardListingReport
	if resp.StatusCode != http.StatusMultiStatus || xml.NewDecoder(resp.Body).Decode(&report) != nil || strings.TrimSpace(report.SyncToken) == "" {
		return nil, "", errCardDAVListing
	}

	byPath := make(map[string]contactRecord, len(current))
	root := path.Clean(b.remotePath)
	for _, record := range current {
		byPath[record.remotePath] = record
	}
	var changed []listedCard
	seen := make(map[string]bool, len(report.Responses))
	for _, entry := range report.Responses {
		deleted := davStatus(entry.Status) == "404"
		status := entry.Status
		if deleted {
			status = ""
		}
		href, err := r.listedPath(entry.Href, status)
		if err != nil || seen[href] {
			return nil, "", errCardDAVListing
		}
		seen[href] = true
		if path.Clean(href) == root && !deleted {
			continue
		}
		if path.Dir(path.Clean(href)) != root {
			return nil, "", errCardDAVListing
		}
		if deleted {
			delete(byPath, href)
			continue
		}
		var etag string
		for _, prop := range entry.Props {
			switch davStatus(prop.Status) {
			case "200":
				etag = firstNonempty(etag, strings.TrimSpace(prop.ETag))
			case "404":
			default:
				return nil, "", errCardDAVListing
			}
		}
		if etag == "" {
			return nil, "", errCardDAVListing
		}
		if byPath[href].etag != etag {
			changed = append(changed, listedCard{path: href, etag: etag})
		}
	}
	updates, err := r.fetchChanged(ctx, b, changed)
	if err != nil {
		return nil, "", err
	}
	for _, record := range updates {
		byPath[record.remotePath] = record
	}
	records := make(map[string]contactRecord, len(byPath))
	for _, record := range byPath {
		if _, exists := records[record.UID]; exists {
			return nil, "", errors.New("CardDAV returned duplicate contact identifiers")
		}
		records[record.UID] = record
	}
	return records, strings.TrimSpace(report.SyncToken), nil
}

func (r remoteBookClient) googleDAVRequest(ctx context.Context, method, href, depth, body string) (*http.Response, error) {
	resource, err := r.transport.Resolve(href)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, resource, strings.NewReader(body))
	if err != nil {
		return nil, errCardDAVListing
	}
	req.Header.Set("Depth", depth)
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	return r.transport.Do(req)
}

func (r remoteBookClient) createGoogleContact(ctx context.Context, b bookRecord, raw string) (contactRecord, error) {
	resp, err := r.request(ctx, http.MethodPost, b.remotePath, raw, "", false)
	if err != nil {
		return contactRecord{}, err
	}
	_ = resp.Body.Close()
	location := resp.Header.Get("Location")
	if location == "" {
		return contactRecord{}, errors.New("no location was returned for the new Google contact")
	}
	// Google owns the new resource name and UID. Resolve the response
	// relative to the book and keep it on the same authorized collection.
	bookURL := &url.URL{Path: strings.TrimRight(b.remotePath, "/") + "/"}
	ref, err := bookURL.Parse(location)
	if err != nil || ref.RawQuery != "" {
		return contactRecord{}, errCardDAVListing
	}
	href, err := r.listedPath(ref.String(), "")
	if err != nil || path.Dir(path.Clean(href)) != path.Clean(b.remotePath) {
		return contactRecord{}, errCardDAVListing
	}
	return r.fetch(ctx, href, b.ID)
}
