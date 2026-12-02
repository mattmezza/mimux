// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/mattmezza/mimux/internal/dav"
)

var ErrUnsupported = errors.New("the calendar provider does not support this action")

var Palette = [...]string{"Indigo", "Green", "Sky", "Orange", "Fuchsia", "Teal", "Rose", "Amber", "Violet", "Blue", "Mint", "Slate"}

type CollectionPermissions struct {
	Rename, Share bool
}

func (c Calendar) ColorIndex(position int) int {
	if c.PaletteColor > 0 {
		return c.PaletteColor - 1
	}
	return position % 6
}

func validCalendarName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 120 && strings.IndexFunc(name, unicode.IsControl) == -1
}

func (s *Service) SetCalendarColor(ctx context.Context, id int64, color int) error {
	if color < 0 || color > len(Palette) {
		return ErrInvalid
	}
	result, err := s.store.DB.ExecContext(ctx, "UPDATE calendar_sources SET palette_color=? WHERE id=?", color, id)
	return requireUpdated(result, err)
}

func (s *Service) CreateCalendar(ctx context.Context, accountCalendar int64, name string, color int, key string) (Calendar, error) {
	name = strings.TrimSpace(name)
	attempt, err := uuid.Parse(key)
	if err != nil || attempt.String() != key || !validCalendarName(name) || color < 0 || color > len(Palette) || accountCalendar < 0 {
		return Calendar{}, ErrInvalid
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	if accountCalendar == 0 {
		path := "/local/" + key + "/"
		existing, err := s.calendarByCollection(ctx, source{Calendar: Calendar{Kind: "local"}}, path)
		if !errors.Is(err, ErrNotFound) {
			return existing.Calendar, err
		}
		src, err := scanSource(s.store.DB.QueryRowContext(ctx, `INSERT INTO calendar_sources (name,kind,collection,writable,palette_color)
			VALUES(?,'local',?,1,?) RETURNING `+sourceColumns, name, path, color))
		return src.Calendar, err
	}

	src, err := s.source(ctx, accountCalendar)
	if err != nil {
		return Calendar{}, err
	}
	if src.GoogleCalendar {
		return Calendar{}, ErrUnsupported
	}
	created, err := createRemoteCalendar(ctx, src, name, key)
	if err != nil {
		return Calendar{}, err
	}
	existing, err := s.calendarByCollection(ctx, src, created.path)
	if !errors.Is(err, ErrNotFound) {
		return existing.Calendar, err
	}
	password := src.password
	if src.ConnectionAccount != "" {
		password = ""
	}
	connected, err := scanSource(s.store.DB.QueryRowContext(ctx, `INSERT INTO calendar_sources
		(name,kind,endpoint,collection,username,password,connection_account,writable,auto_schedule,scheduling_addresses,palette_color)
		VALUES(?,'caldav',?,?,?,?,?,?,?,?,?) RETURNING `+sourceColumns,
		name, src.endpoint, created.path, src.username, password, src.ConnectionAccount,
		created.permissions.writable, created.autoSchedule, src.schedulingAddresses, color))
	if err != nil {
		return Calendar{}, fmt.Errorf("the provider created the calendar; reconnect it to finish adding it: %w", err)
	}
	s.ScheduleRefresh()
	return connected.Calendar, nil
}

func (s *Service) calendarByCollection(ctx context.Context, account source, path string) (source, error) {
	return scanSource(s.store.DB.QueryRowContext(ctx, "SELECT "+sourceColumns+
		" FROM calendar_sources WHERE kind=? AND endpoint=? AND collection=? AND username=?",
		account.Kind, account.endpoint, path, account.username))
}

func (s *Service) CollectionPermissions(ctx context.Context, id int64) (CollectionPermissions, error) {
	src, err := s.source(ctx, id)
	if err != nil {
		return CollectionPermissions{}, err
	}
	if src.Kind != "caldav" {
		return CollectionPermissions{Rename: true}, nil
	}
	client, err := src.davClient()
	if err != nil {
		return CollectionPermissions{}, err
	}
	info, err := probeCollection(ctx, client, src.collection)
	if err != nil {
		return CollectionPermissions{}, err
	}
	if !info.calendar {
		return CollectionPermissions{}, ErrNotFound
	}
	return CollectionPermissions{
		Rename: info.writeProperties,
		Share:  info.share && hasDAVCapability(ctx, client, src.collection, "resource-sharing"),
	}, nil
}

func (s *Service) RenameCalendar(ctx context.Context, id int64, name string) error {
	name = strings.TrimSpace(name)
	if !validCalendarName(name) {
		return ErrInvalid
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	src, err := s.source(ctx, id)
	if err != nil {
		return err
	}
	if src.Kind == "caldav" {
		client, err := src.davClient()
		if err != nil {
			return err
		}
		info, err := probeCollection(ctx, client, src.collection)
		if err != nil {
			return err
		}
		if !info.calendar || !info.writeProperties {
			return ErrReadOnly
		}
		body := `<D:propertyupdate xmlns:D="DAV:"><D:set><D:prop><D:displayname>` + xmlText(name) + `</D:displayname></D:prop></D:set></D:propertyupdate>`
		if err := changeCollection(ctx, client, "PROPPATCH", src.collection, "application/xml", body, "displayname"); err != nil {
			return err
		}
	}
	result, err := s.store.DB.ExecContext(ctx, "UPDATE calendar_sources SET name=? WHERE id=?", name, id)
	return requireUpdated(result, err)
}

func (s *Service) ShareCalendar(ctx context.Context, id int64, address, access string) error {
	if access != "read" && access != "read-write" && access != "no-access" {
		return ErrInvalid
	}
	address = mailbox(address)
	if address == "" {
		return ErrInvalid
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	src, err := s.source(ctx, id)
	if err != nil {
		return err
	}
	if src.Kind != "caldav" {
		return ErrUnsupported
	}
	client, err := src.davClient()
	if err != nil {
		return err
	}
	info, err := probeCollection(ctx, client, src.collection)
	if err != nil {
		return err
	}
	if !info.calendar || !info.share {
		return ErrReadOnly
	}
	if !hasDAVCapability(ctx, client, src.collection, "resource-sharing") {
		return ErrUnsupported
	}
	// WebDAV Resource Sharing draft 04, advertised as DAV: resource-sharing.
	href := "mailto:" + strings.NewReplacer("%40", "@", "+", "%20").Replace(url.QueryEscape(address))
	body := `<D:share-resource xmlns:D="DAV:"><D:sharee><D:href>` + xmlText(href) +
		`</D:href><D:share-access><D:` + access + `/></D:share-access></D:sharee></D:share-resource>`
	return changeCollection(ctx, client, http.MethodPost, src.collection, "application/davsharing+xml", body, "")
}

func xmlText(value string) string {
	var out strings.Builder
	_ = xml.EscapeText(&out, []byte(value)) // strings.Builder writes cannot fail.
	return out.String()
}

func managementRequest(ctx context.Context, client *dav.Client, method, href, contentType, body string) (*http.Response, error) {
	target, err := client.Resolve(href)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if method == "PROPFIND" {
		req.Header.Set("Depth", "0")
		return client.Do(req)
	}
	if method == "MKCALENDAR" {
		req.Header.Set("If-None-Match", "*")
	}
	return client.DoUnredirected(req)
}

func hasDAVCapability(ctx context.Context, client *dav.Client, href, capability string) bool {
	resp, err := managementRequest(ctx, client, http.MethodOptions, href, "", "")
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	if remoteStatus(resp.StatusCode) != nil {
		return false
	}
	for _, line := range resp.Header.Values("DAV") {
		for _, candidate := range strings.Split(line, ",") {
			if strings.EqualFold(strings.TrimSpace(candidate), capability) {
				return true
			}
		}
	}
	return false
}

func changeCollection(ctx context.Context, client *dav.Client, method, href, contentType, body, property string) error {
	resp, err := managementRequest(ctx, client, method, href, contentType, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := remoteStatus(resp.StatusCode); err != nil {
		return err
	}
	if property == "" && resp.StatusCode != http.StatusMultiStatus {
		return nil
	}
	if resp.StatusCode != http.StatusMultiStatus {
		return ErrUnsupported
	}
	// propstat must be parsed at the property level so a 207 cannot conceal
	// a forbidden or failed property update.
	var result struct {
		Responses []struct {
			Href   string `xml:"DAV: href"`
			Status string `xml:"DAV: status"`
			Stats  []struct {
				Status string `xml:"DAV: status"`
				Prop   struct {
					Names []struct{ XMLName xml.Name } `xml:",any"`
				} `xml:"DAV: prop"`
			} `xml:"DAV: propstat"`
		} `xml:"DAV: response"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&result); err != nil {
		return ErrUnsupported
	}
	for _, entry := range result.Responses {
		if property == "" && len(result.Responses) == 1 && davSuccess(entry.Status) {
			return nil
		}
		if !sameCollectionHref(client, href, entry.Href) {
			continue
		}
		for _, stat := range entry.Stats {
			for _, prop := range stat.Prop.Names {
				if prop.XMLName == (xml.Name{Space: "DAV:", Local: property}) && davSuccess(stat.Status) {
					return nil
				}
			}
		}
	}
	return ErrReadOnly
}

func davSuccess(status string) bool {
	parts := strings.Fields(status)
	if len(parts) < 2 {
		return false
	}
	code, err := strconv.Atoi(parts[1])
	return err == nil && code >= 200 && code < 300
}

func sameCollectionHref(client *dav.Client, expected, reported string) bool {
	if reported == "" {
		return false
	}
	a, err := client.Resolve(expected)
	if err != nil {
		return false
	}
	b, err := client.Resolve(reported)
	return err == nil && strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

const principalProperty = "<D:current-user-principal/>"
const homeProperty = "<C:calendar-home-set/>"

func davCollectionLinks(ctx context.Context, client *dav.Client, href, property string) ([]string, error) {
	body := `<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:prop>` + property + `</D:prop></D:propfind>`
	resp, err := managementRequest(ctx, client, "PROPFIND", href, "application/xml", body)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusMultiStatus {
		return nil, ErrUnsupported
	}
	var result struct {
		Responses []struct {
			Stats []struct {
				Status string `xml:"DAV: status"`
				Prop   struct {
					Principal struct {
						Hrefs []string `xml:"DAV: href"`
					} `xml:"DAV: current-user-principal"`
					Homes struct {
						Hrefs []string `xml:"DAV: href"`
					} `xml:"urn:ietf:params:xml:ns:caldav calendar-home-set"`
				} `xml:"DAV: prop"`
			} `xml:"DAV: propstat"`
		} `xml:"DAV: response"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, ErrUnsupported
	}
	var links []string
	for _, entry := range result.Responses {
		for _, stat := range entry.Stats {
			if !davSuccess(stat.Status) {
				continue
			}
			link := stat.Prop.Homes.Hrefs
			if property == principalProperty {
				link = stat.Prop.Principal.Hrefs
			}
			for _, candidate := range link {
				if destination, err := client.Resolve(strings.TrimSpace(candidate)); err == nil && candidate != "" {
					u, _ := url.Parse(destination)
					if u.RawQuery == "" && u.EscapedPath() != "" {
						links = append(links, u.EscapedPath())
					}
				}
			}
		}
	}
	if len(links) == 0 {
		return nil, ErrUnsupported
	}
	return links, nil
}

type newRemoteCollection struct {
	path         string
	permissions  collectionInfo
	autoSchedule bool
}

func createRemoteCalendar(ctx context.Context, src source, name, key string) (newRemoteCollection, error) {
	if src.Kind != "caldav" {
		return newRemoteCollection{}, ErrUnsupported
	}
	client, err := src.davClient()
	if err != nil {
		return newRemoteCollection{}, err
	}
	principals, err := davCollectionLinks(ctx, client, client.Endpoint(), principalProperty)
	if err != nil {
		principals, err = davCollectionLinks(ctx, client, "/.well-known/caldav", principalProperty)
		if err != nil {
			return newRemoteCollection{}, err
		}
	}
	homes, err := davCollectionLinks(ctx, client, principals[0], homeProperty)
	if err != nil {
		return newRemoteCollection{}, err
	}
	for _, home := range homes {
		permissions, err := probeCollection(ctx, client, home)
		if err != nil || permissions.calendar || !permissions.bind {
			continue
		}
		candidate := strings.TrimRight(home, "/") + "/" + key + "/"
		body := `<C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:set><D:prop><D:displayname>` + xmlText(name) +
			`</D:displayname><C:supported-calendar-component-set><C:comp name="VEVENT"/></C:supported-calendar-component-set></D:prop></D:set></C:mkcalendar>`
		err = changeCollection(ctx, client, "MKCALENDAR", candidate, "application/xml", body, "")
		if err != nil && !errors.Is(err, ErrConflict) && !errors.Is(err, ErrReadOnly) {
			return newRemoteCollection{}, err
		}
		info, _ := probeCollection(ctx, client, candidate)
		if err != nil && (!info.calendar || info.name != name) {
			return newRemoteCollection{}, err
		}
		auto := src.schedulingAddresses != "" && autoScheduling(ctx, client, candidate)
		return newRemoteCollection{candidate, info, auto}, nil
	}
	return newRemoteCollection{}, ErrReadOnly
}
