// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav/caldav"

	"github.com/mattmezza/mimux/internal/dav"
	"github.com/mattmezza/mimux/internal/store"
)

type Setup struct {
	Kind, Name, URL, Username, Password string
	mailAccount                         string
	google                              *store.GoogleCalendarAccount
}

type DiscoveredCalendar struct {
	Name, Path string
	Writable   bool
}

type discovery struct {
	client    *dav.Client
	calendars []DiscoveredCalendar
	auto      bool
	addresses string
}

const collectionProps = `<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:prop><D:resourcetype/><D:displayname/><D:current-user-privilege-set/><C:calendar-user-address-set/></D:prop></D:propfind>`

type davProperties struct {
	Href      string `xml:"DAV: href"`
	PropStats []struct {
		Status string `xml:"DAV: status"`
		Prop   struct {
			Name     string `xml:"DAV: displayname"`
			Resource struct {
				Calendar *struct{} `xml:"urn:ietf:params:xml:ns:caldav calendar"`
			} `xml:"DAV: resourcetype"`
			Privileges []struct {
				Write           *struct{} `xml:"DAV: write"`
				WriteContent    *struct{} `xml:"DAV: write-content"`
				All             *struct{} `xml:"DAV: all"`
				Bind            *struct{} `xml:"DAV: bind"`
				WriteProperties *struct{} `xml:"DAV: write-properties"`
				Share           *struct{} `xml:"DAV: share"`
			} `xml:"DAV: current-user-privilege-set>privilege"`
			HomeSet struct {
				Hrefs []string `xml:"DAV: href"`
			} `xml:"urn:ietf:params:xml:ns:caldav calendar-home-set"`
			AddressSet struct {
				Hrefs []string `xml:"DAV: href"`
			} `xml:"urn:ietf:params:xml:ns:caldav calendar-user-address-set"`
		} `xml:"DAV: prop"`
	} `xml:"DAV: propstat"`
}

type collectionInfo struct {
	calendar, writable, bind, writeProperties, share bool
	addresses, href, name                            string
	homes                                            []string
}

func readDAVProperties(ctx context.Context, client *dav.Client, path, depth, body string) ([]davProperties, error) {
	target, err := client.Resolve(path)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", target, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", depth)
	req.Header.Set("Content-Type", "application/xml")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusMultiStatus {
		if err := remoteStatus(resp.StatusCode); err != nil {
			return nil, err
		}
		return nil, errors.New("the calendar server did not return DAV permissions")
	}
	var result struct {
		Responses []davProperties `xml:"DAV: response"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("invalid calendar permission response")
	}
	return result.Responses, nil
}

func probeCollection(ctx context.Context, client *dav.Client, path string) (collectionInfo, error) {
	responses, err := readDAVProperties(ctx, client, path, "0", collectionProps)
	if err != nil {
		return collectionInfo{}, err
	}
	return readCollectionInfo(responses), nil
}

func readCollectionInfo(responses []davProperties) collectionInfo {
	var info collectionInfo
	var addresses []string
	for _, item := range responses {
		for _, status := range item.PropStats {
			if !strings.Contains(status.Status, " 200 ") {
				continue
			}
			if status.Prop.Resource.Calendar != nil {
				info.calendar = true
				info.href = item.Href
			}
			if status.Prop.Name != "" {
				info.name = status.Prop.Name
			}
			for _, p := range status.Prop.Privileges {
				info.writable = info.writable || p.Write != nil || p.WriteContent != nil || p.All != nil
				info.bind = info.bind || p.Bind != nil || p.Write != nil || p.All != nil
				info.writeProperties = info.writeProperties || p.WriteProperties != nil || p.Write != nil || p.All != nil
				info.share = info.share || p.Share != nil
			}
			info.homes = append(info.homes, status.Prop.HomeSet.Hrefs...)
			for _, href := range status.Prop.AddressSet.Hrefs {
				if address := mailbox(href); address != "" {
					addresses = append(addresses, address)
				}
			}
		}
	}
	info.addresses = strings.Join(addresses, " ")
	return info
}

func autoScheduling(ctx context.Context, client *dav.Client, path string) bool {
	target, err := client.Resolve(path)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodOptions, target, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	for _, header := range resp.Header.Values("DAV") {
		for _, capability := range strings.Split(header, ",") {
			if strings.TrimSpace(capability) == "calendar-auto-schedule" {
				return true
			}
		}
	}
	return false
}

func discover(ctx context.Context, input Setup) (discovery, error) {
	client, err := dav.NewClient(input.URL, input.Username, input.Password)
	if err != nil {
		return discovery{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	d := discovery{client: client}
	if input.Kind == "ics" {
		_, _, err := subscriptionData(ctx, client, "")
		if err != nil {
			return discovery{}, err
		}
		name := strings.TrimSpace(input.Name)
		if name == "" {
			name = "Subscribed calendar"
		}
		d.calendars = []DiscoveredCalendar{{Name: name}}
		return d, nil
	}
	if input.Kind != "caldav" {
		return discovery{}, fmt.Errorf("%w: choose CalDAV or an iCalendar subscription", ErrInvalid)
	}
	c, err := caldav.NewClient(client, client.Endpoint())
	if err != nil {
		return discovery{}, fmt.Errorf("%w: invalid CalDAV endpoint", ErrInvalid)
	}
	endpoint, _ := url.Parse(client.Endpoint())
	path := endpoint.EscapedPath()
	if path == "" {
		path = "/"
	}
	info, _ := probeCollection(ctx, client, path)
	if !info.calendar && !strings.HasSuffix(path, "/") {
		path += "/"
		info, _ = probeCollection(ctx, client, path)
	}
	var calendars []caldav.Calendar
	var principal string
	if info.calendar {
		directPath, _ := url.PathUnescape(path)
		if info.href != "" {
			if resolved, err := client.Resolve(info.href); err == nil {
				if actual, err := url.Parse(resolved); err == nil && strings.TrimRight(actual.Path, "/") == strings.TrimRight(directPath, "/") {
					directPath = actual.Path
					path = actual.EscapedPath()
				}
			}
		}
		remote, err := c.FindCalendar(ctx, directPath)
		if err != nil {
			return discovery{}, fmt.Errorf("could not read the calendar collection")
		}
		calendars = []caldav.Calendar{*remote}
		principal, _ = c.FindCurrentUserPrincipal(ctx)
	} else {
		principal, err = c.FindCurrentUserPrincipal(ctx)
		discoveryClient := c
		if err != nil && (path == "/" || path == "") {
			wellKnown, resolveErr := client.Resolve("/.well-known/caldav")
			if resolveErr == nil {
				discoveryClient, err = caldav.NewClient(client, wellKnown)
				if err == nil {
					principal, err = discoveryClient.FindCurrentUserPrincipal(ctx)
				}
			}
		}
		if err != nil {
			return discovery{}, fmt.Errorf("could not discover calendars, check the address and credentials")
		}
		home, err := discoveryClient.FindCalendarHomeSet(ctx, principal)
		if err != nil {
			return discovery{}, fmt.Errorf("could not find the calendar home")
		}
		calendars, err = discoveryClient.FindCalendars(ctx, home)
		if err != nil {
			return discovery{}, fmt.Errorf("could not list calendars")
		}
	}
	if principal != "" {
		props, _ := probeCollection(ctx, client, escapedDAVPath(principal))
		d.addresses = props.addresses
	}
	for _, item := range calendars {
		matches := len(item.SupportedComponentSet) == 0
		for _, name := range item.SupportedComponentSet {
			matches = matches || name == ical.CompEvent
		}
		if !matches {
			continue
		}
		calendarPath := escapedDAVPath(item.Path)
		props := info
		if !info.calendar || calendarPath != path {
			props, _ = probeCollection(ctx, client, calendarPath)
		}
		if item.Name == "" {
			item.Name = "CalDAV calendar"
		}
		d.calendars = append(d.calendars, DiscoveredCalendar{item.Name, calendarPath, props.writable})
	}
	if len(d.calendars) == 0 {
		return discovery{}, fmt.Errorf("the server did not provide any calendars")
	}
	d.auto = d.addresses != "" && autoScheduling(ctx, client, d.calendars[0].Path)
	return d, nil
}

func (s *Service) Preview(ctx context.Context, input Setup) ([]DiscoveredCalendar, error) {
	d, err := s.discoverCalendars(ctx, input)
	return d.calendars, err
}

func (s *Service) Connect(ctx context.Context, input Setup, paths []string) ([]Calendar, error) {
	discovered, err := s.discoverCalendars(ctx, input)
	if err != nil {
		return nil, err
	}
	selection := make(map[string]bool)
	for _, path := range paths {
		selection[path] = true
	}
	var chosen []DiscoveredCalendar
	for _, c := range discovered.calendars {
		if selection[c.Path] || len(paths) == 0 && len(discovered.calendars) == 1 {
			chosen = append(chosen, c)
		}
	}
	if len(chosen) == 0 || len(selection) > len(chosen) {
		return nil, fmt.Errorf("%w: select calendars from this server", ErrInvalid)
	}
	password := input.Password
	if input.mailAccount != "" {
		password = ""
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var googleAccount string
	if input.google != nil {
		googleAccount = input.google.Subject
		if err := saveGoogleAuthorization(ctx, tx, *input.google); err != nil {
			return nil, err
		}
	}
	result := make([]Calendar, 0, len(chosen))
	for _, c := range chosen {
		if len(chosen) == 1 && strings.TrimSpace(input.Name) != "" {
			c.Name = strings.TrimSpace(input.Name)
		}
		connected, err := scanSource(tx.QueryRowContext(ctx, `INSERT INTO calendar_sources
			(name,kind,endpoint,collection,username,password,connection_account,writable,auto_schedule,scheduling_addresses,google_account)
			VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(kind,endpoint,collection,username) DO UPDATE SET
			name=excluded.name,password=excluded.password,connection_account=excluded.connection_account,
			writable=excluded.writable,auto_schedule=excluded.auto_schedule,
			scheduling_addresses=excluded.scheduling_addresses,sync_token='',generation=generation+1
			WHERE calendar_sources.google_account=excluded.google_account
			RETURNING `+sourceColumns, c.Name, input.Kind, discovered.client.Endpoint(), c.Path, input.Username,
			password, input.mailAccount, c.Writable, discovered.auto, discovered.addresses, googleAccount))
		if err != nil {
			return nil, err
		}
		result = append(result, connected.Calendar)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.ScheduleRefresh()
	return result, nil
}

// go-webdav returns decoded DAV paths and expects decoded paths for its
// requests. Store the escaped paths used by our raw HTTP requests.
func escapedDAVPath(path string) string {
	return (&url.URL{Path: path}).EscapedPath()
}

func calendarChildPath(collection, href string) (string, error) {
	if !strings.HasPrefix(href, "/") || path.Dir(path.Clean(href)) != path.Clean(collection) {
		return "", errors.New("calendar server returned an event outside its collection")
	}
	return escapedDAVPath(href), nil
}

type syncedItem struct {
	href, etag, raw string
	cal             *ical.Calendar
}

type snapshot struct {
	items        []syncedItem
	deleted      []string
	token        string
	full         bool
	writable     bool
	autoSchedule bool
	addresses    string
}

func subscriptionData(ctx context.Context, client *dav.Client, etag string) (*ical.Calendar, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, client.Endpoint(), nil)
	if err != nil {
		return nil, "", err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotModified {
		return nil, etag, nil
	}
	if err := remoteStatus(resp.StatusCode); err != nil {
		return nil, "", err
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("could not read the calendar subscription")
	}
	cal, err := parseCalendar(raw)
	if err != nil {
		return nil, "", fmt.Errorf("the subscription URL must return an iCalendar feed")
	}
	return cal, resp.Header.Get("ETag"), nil
}

func pullSnapshot(ctx context.Context, src source) (snapshot, error) {
	client, err := src.davClient()
	if err != nil {
		return snapshot{}, err
	}
	if src.Kind == "ics" {
		cal, etag, err := subscriptionData(ctx, client, src.syncToken)
		if err != nil || cal == nil {
			return snapshot{token: etag}, err
		}
		delta := snapshot{token: etag, full: true}
		if len(cal.Events()) > 0 {
			data, err := encodeCalendar(cal)
			if err != nil {
				return snapshot{}, err
			}
			delta.items = []syncedItem{{"subscription", etag, data, cal}}
		}
		return delta, nil
	}
	info, err := probeCollection(ctx, client, src.collection)
	if err != nil {
		return snapshot{}, err
	}
	if !info.calendar {
		return snapshot{}, ErrNotFound
	}
	collection, err := url.PathUnescape(src.collection)
	if err != nil {
		return snapshot{}, err
	}
	c, err := caldav.NewClient(client, client.Endpoint())
	if err != nil {
		return snapshot{}, err
	}
	resources, token, syncErr := readCalendarReport(ctx, client, collection, collectionSyncReport(src.syncToken), "")
	full := src.syncToken == ""
	if syncErr != nil && !full && ctx.Err() == nil {
		resources, token, syncErr = readCalendarReport(ctx, client, collection, collectionSyncReport(""), "")
		full = true
	}
	if syncErr != nil || token == "" {
		resources, _, err = readCalendarReport(ctx, client, collection, calendarQueryReport, "1")
		if err != nil {
			return snapshot{}, fmt.Errorf("could not download calendar changes: %w", err)
		}
		token, full = "", true
	}

	if err := fillCalendarData(ctx, client, collection, resources); err != nil {
		return snapshot{}, fmt.Errorf("could not download a changed calendar event: %w", err)
	}
	snap := snapshot{full: full, token: token, writable: info.writable, autoSchedule: src.autoSchedule, addresses: src.schedulingAddresses}
	for _, resource := range resources {
		if resource.deleted {
			snap.deleted = append(snap.deleted, resource.href)
			continue
		}
		cal, err := parseCalendar([]byte(resource.data))
		if err != nil {
			return snapshot{}, errors.New("calendar server returned an invalid event")
		}
		if len(cal.Events()) == 0 {
			snap.deleted = append(snap.deleted, resource.href)
			continue
		}
		etag, err := calendarETag(resource.etag)
		if err != nil {
			return snapshot{}, err
		}
		data, err := encodeCalendar(cal)
		if err != nil {
			return snapshot{}, err
		}
		snap.items = append(snap.items, syncedItem{resource.href, etag, data, cal})
	}
	// A restored source has no trusted scheduling claims. Discover them from
	// the provider before enabling server-side invitation delivery.
	if src.googleAccount == "" && src.LastSynced.IsZero() && info.writable && !src.autoSchedule {
		probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if principal, err := c.FindCurrentUserPrincipal(probeCtx); err == nil {
			if props, err := probeCollection(probeCtx, client, escapedDAVPath(principal)); err == nil {
				snap.addresses = props.addresses
				snap.autoSchedule = props.addresses != "" && autoScheduling(probeCtx, client, src.collection)
			}
		}
	}
	return snap, nil
}

func calendarETag(raw string) (string, error) {
	if raw == "" || strings.HasPrefix(raw, "W/") {
		return "", nil
	}
	if strings.ContainsAny(raw, "\r\n") {
		return "", errors.New("invalid calendar ETag")
	}
	if strings.HasPrefix(raw, "\"") {
		return raw, nil
	}
	return strconv.Quote(raw), nil
}

func (s *Service) Sync(ctx context.Context, id int64) error {
	src, err := s.source(ctx, id)
	if err != nil || src.Kind == "local" {
		return err
	}
	defer s.syncing.Begin(id)()
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	snap, err := pullSnapshot(ctx, src)
	if err != nil {
		if ctx.Err() == nil {
			if src.googleAccount != "" && errors.Is(err, dav.ErrUnauthorized) {
				err = ErrGoogleReauthorize
			}
			message := err.Error()
			if errors.Is(err, ErrGoogleReauthorize) {
				message = "Google Calendar authorization expired. Reconnect Google Calendar to resume sync."
			}
			if errors.Is(err, ErrReadOnly) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrGoogleReauthorize) {
				_, _ = s.store.DB.ExecContext(ctx, "UPDATE calendar_sources SET sync_error=?,writable=0 WHERE id=? AND generation=?", message, id, src.generation)
			} else {
				_, _ = s.store.DB.ExecContext(ctx, "UPDATE calendar_sources SET sync_error=? WHERE id=? AND generation=?", err.Error(), id, src.generation)
			}
		}
		return err
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	current, err := s.source(ctx, id)
	if err != nil {
		return err
	}
	if current.generation != src.generation || current.syncToken != src.syncToken || current.password != src.password {
		return ErrConflict
	}
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	emit := !src.LastSynced.IsZero()
	seen := make(map[string]bool, len(snap.items))
	for _, item := range snap.items {
		seen[item.href] = true
		if _, err := persistObject(ctx, tx, current, item.href, item.etag, item.raw, item.cal, nil, emit, "provider"); err != nil {
			return err
		}
	}
	if snap.full {
		rows, err := tx.QueryContext(ctx, "SELECT href FROM calendar_objects WHERE calendar_id=?", id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var href string
			if err := rows.Scan(&href); err != nil {
				_ = rows.Close()
				return err
			}
			if !seen[href] {
				snap.deleted = append(snap.deleted, href)
			}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
	}
	for _, href := range snap.deleted {
		if err := removeObject(ctx, tx, current, href, "provider", emit); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE calendar_sources SET sync_token=?,writable=?,auto_schedule=?,scheduling_addresses=?,
		last_synced=unixepoch(),sync_error='',generation=generation+1 WHERE id=?`,
		snap.token, snap.writable, snap.autoSchedule, snap.addresses, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ScheduleRefresh asks the worker to refresh the configured sources.
func (s *Service) ScheduleRefresh() {
	s.refresh.Wake()
}

func (s *Service) ReloadRefreshSchedule() { s.refresh.Reconfigure() }

func (s *Service) startSync(ctx context.Context) {
	go s.refresh.Run(ctx, s.scheduledRefreshes, func(ctx context.Context, id int64) {
		if err := s.Sync(ctx, id); err != nil && ctx.Err() == nil && !errors.Is(err, ErrConflict) {
			slog.Warn("calendar sync", "id", id, "err", err)
		}
	})
}

func (s *Service) scheduledRefreshes(ctx context.Context) ([]dav.RefreshJob, error) {
	interval, err := s.store.WorkspaceSyncIntervals(ctx, "calendar")
	if err != nil {
		return nil, err
	}
	sources, err := s.sources(ctx)
	if err != nil {
		return nil, err
	}
	var jobs []dav.RefreshJob
	for _, src := range sources {
		if src.Kind != "local" {
			jobs = append(jobs, dav.RefreshJob{ID: src.ID, Interval: interval(src.ConnectionAccount), LastSynced: src.LastSynced})
		}
	}
	return jobs, nil
}
