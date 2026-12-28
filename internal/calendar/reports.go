// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/mattmezza/mimux/internal/dav"
)

const calendarReportNamespaces = `xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"`
const calendarReportProps = `<D:prop><D:getetag/><C:calendar-data/></D:prop>`

type calendarResource struct {
	href, etag, data string
	deleted          bool
}

type calendarReportReply struct {
	XMLName   xml.Name `xml:"DAV: multistatus"`
	SyncToken string   `xml:"DAV: sync-token"`
	Responses []struct {
		Href     string `xml:"DAV: href"`
		Status   string `xml:"DAV: status"`
		PropStat []struct {
			Status string `xml:"DAV: status"`
			Prop   struct {
				ETag string `xml:"DAV: getetag"`
				Data string `xml:"urn:ietf:params:xml:ns:caldav calendar-data"`
			} `xml:"DAV: prop"`
		} `xml:"DAV: propstat"`
	} `xml:"DAV: response"`
}

func collectionSyncReport(token string) string {
	var escaped strings.Builder
	_ = xml.EscapeText(&escaped, []byte(token))
	return `<D:sync-collection ` + calendarReportNamespaces + `><D:sync-token>` + escaped.String() +
		`</D:sync-token><D:sync-level>1</D:sync-level>` + calendarReportProps + `</D:sync-collection>`
}

const calendarQueryReport = `<C:calendar-query ` + calendarReportNamespaces + `>` + calendarReportProps +
	`<C:filter><C:comp-filter name="VCALENDAR"><C:comp-filter name="VEVENT"/></C:comp-filter></C:filter></C:calendar-query>`

func calendarMultigetReport(resources []calendarResource, indexes []int) string {
	var b strings.Builder
	b.WriteString(`<C:calendar-multiget ` + calendarReportNamespaces + `>` + calendarReportProps)
	for _, index := range indexes {
		b.WriteString(`<D:href>`)
		_ = xml.EscapeText(&b, []byte(resources[index].href))
		b.WriteString(`</D:href>`)
	}
	b.WriteString(`</C:calendar-multiget>`)
	return b.String()
}

func reportStatus(raw string) int {
	parts := strings.Fields(raw)
	if len(parts) < 2 {
		return 0
	}
	code, _ := strconv.Atoi(parts[1])
	return code
}

// Some CalDAV servers return only an ETag for a changed event or include
// invalid Last-Modified values. Neither the timestamp nor inline event data
// is required to enumerate changes.
func readCalendarReport(ctx context.Context, client *dav.Client, collection, body, depth string) ([]calendarResource, string, error) {
	target, err := client.Resolve(escapedDAVPath(collection))
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, "REPORT", target, strings.NewReader(body))
	if err != nil {
		return nil, "", errors.New("could not construct calendar report request")
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	if depth != "" {
		req.Header.Set("Depth", depth)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusMultiStatus {
		return nil, "", fmt.Errorf("calendar report returned HTTP %d", resp.StatusCode)
	}
	var report calendarReportReply
	if err := xml.NewDecoder(resp.Body).Decode(&report); err != nil {
		return nil, "", errors.New("calendar server returned an invalid change list")
	}
	resources := make([]calendarResource, 0, len(report.Responses))
	for _, item := range report.Responses {
		href := strings.TrimSpace(item.Href)
		target, err := client.Resolve(href)
		if err != nil || href == "" {
			return nil, "", errors.New("calendar server returned an invalid resource")
		}
		u, err := url.Parse(target)
		if err != nil || u.RawQuery != "" || u.ForceQuery {
			return nil, "", errors.New("calendar server returned an invalid resource")
		}
		code := reportStatus(item.Status)
		if path.Clean(u.Path) == path.Clean(collection) {
			if item.Status != "" && code != http.StatusOK {
				return nil, "", errors.New("calendar server returned an incomplete change list")
			}
			continue
		}
		child, err := calendarChildPath(collection, u.Path)
		if err != nil {
			return nil, "", err
		}
		resource := calendarResource{href: child}
		switch {
		case code == http.StatusNotFound:
			resource.deleted = true
		case code == http.StatusOK || item.Status == "" && len(item.PropStat) > 0:
			for _, prop := range item.PropStat {
				switch reportStatus(prop.Status) {
				case http.StatusOK:
					if prop.Prop.ETag != "" {
						resource.etag = prop.Prop.ETag
					}
					if strings.TrimSpace(prop.Prop.Data) != "" {
						resource.data = prop.Prop.Data
					}
				case http.StatusNotFound:
					// An optional property was omitted, not the resource.
				default:
					return nil, "", errors.New("calendar server returned an incomplete change list")
				}
			}
		default:
			return nil, "", errors.New("calendar server returned an incomplete change list")
		}
		resources = append(resources, resource)
	}
	return resources, strings.TrimSpace(report.SyncToken), nil
}

func fillCalendarData(ctx context.Context, client *dav.Client, collection string, resources []calendarResource) error {
	var missing []int
	for index, resource := range resources {
		if !resource.deleted && resource.data == "" {
			missing = append(missing, index)
		}
	}
	// Batch requests to keep first sync fast without requesting an unbounded
	// calendar-multiget response. Some servers require individual GETs.
	const batchSize = 40
	for start := 0; start < len(missing); start += batchSize {
		batch := missing[start:min(start+batchSize, len(missing))]
		results, _, err := readCalendarReport(ctx, client, collection, calendarMultigetReport(resources, batch), "1")
		if err != nil {
			break
		}
		byHref := make(map[string]calendarResource, len(results))
		for _, result := range results {
			byHref[result.href] = result
		}
		for _, index := range batch {
			if result, ok := byHref[resources[index].href]; ok && (result.data != "" || result.deleted) {
				if result.etag == "" {
					result.etag = resources[index].etag
				}
				resources[index] = result
			}
		}
	}
	for _, index := range missing {
		resource := &resources[index]
		if resource.deleted || resource.data != "" {
			continue
		}
		if err := loadCalendarData(ctx, client, resource); err != nil {
			return err
		}
	}
	return nil
}

func loadCalendarData(ctx context.Context, client *dav.Client, resource *calendarResource) error {
	target, err := client.Resolve(resource.href)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return errors.New("could not construct calendar event request")
	}
	req.Header.Set("Accept", "text/calendar")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		resource.deleted = true
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("calendar event request returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return errors.New("could not read a calendar event")
	}
	resource.data = string(data)
	if strings.TrimSpace(resource.data) == "" {
		// Zoho can return HTTP 200 with an empty body for a deleted item
		// that still appears in a report. Confirm the deletion separately.
		const etagProps = `<D:propfind xmlns:D="DAV:"><D:prop><D:getetag/></D:prop></D:propfind>`
		_, err := readDAVProperties(ctx, client, resource.href, "0", etagProps)
		if errors.Is(err, ErrNotFound) {
			resource.deleted = true
			return nil
		}
		return errors.New("calendar server returned an empty event")
	}
	if etag := resp.Header.Get("ETag"); etag != "" {
		resource.etag = etag
	}
	return nil
}
