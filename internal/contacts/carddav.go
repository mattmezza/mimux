// SPDX-License-Identifier: AGPL-3.0-only
package contacts

import (
	"context"
	"database/sql"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/emersion/go-webdav/carddav"

	"github.com/mattmezza/mimux/internal/dav"
	"github.com/mattmezza/mimux/internal/store"
)

type Connection struct {
	ID                int64
	Name              string
	ReadOnly          bool
	ConnectionAccount string
}

type ConnectionConfig struct {
	Name, URL, Username, Password string
	ReadOnly                      bool
	mailAccount, googleAccount    string
	google                        *store.GoogleContactAccount
}

type connectionRecord struct {
	id int64
	ConnectionConfig
}

func (s *Service) Connections(ctx context.Context) ([]Connection, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,read_only,connection_account FROM contact_connections ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []Connection{}
	for rows.Next() {
		var v Connection
		if err := rows.Scan(&v.ID, &v.Name, &v.ReadOnly, &v.ConnectionAccount); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

func (s *Service) connection(ctx context.Context, id int64) (connectionRecord, error) {
	v := connectionRecord{id: id}
	err := s.db.QueryRowContext(ctx, `SELECT name,url,username,password,read_only,connection_account,google_account FROM contact_connections WHERE id=?`, id).
		Scan(&v.Name, &v.URL, &v.Username, &v.Password, &v.ReadOnly, &v.mailAccount, &v.googleAccount)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return v, err
}

type remoteBookClient struct {
	transport *dav.Client
	carddav   *carddav.Client
	google    bool
}

func newRemoteBook(cfg ConnectionConfig) (remoteBookClient, error) {
	transport, err := dav.NewClient(cfg.URL, cfg.Username, cfg.Password)
	if err != nil {
		return remoteBookClient{}, fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	client, err := carddav.NewClient(transport, transport.Endpoint())
	return remoteBookClient{transport: transport, carddav: client}, err
}

func (r remoteBookClient) discover(ctx context.Context) ([]carddav.AddressBook, error) {
	if r.google {
		return r.discoverGoogle(ctx)
	}
	// An explicit collection URL keeps its scope even if the credentials
	// grant access to other collections through the principal.
	endpoint, err := url.Parse(r.transport.Endpoint())
	if err != nil {
		return nil, err
	}
	direct, _ := r.carddav.FindAddressBooks(ctx, endpoint.Path)
	for _, book := range direct {
		if path.Clean(book.Path) == path.Clean(endpoint.Path) {
			return []carddav.AddressBook{book}, nil
		}
	}
	if books := r.discoverHome(ctx, r.carddav); len(books) > 0 {
		return books, nil
	}
	const wellKnown = "/.well-known/carddav"
	if endpoint.Path != wellKnown && len(direct) == 0 {
		if discoveryURL, err := r.transport.Resolve(wellKnown); err == nil {
			if client, err := carddav.NewClient(r.transport, discoveryURL); err == nil {
				if books := r.discoverHome(ctx, client); len(books) > 0 {
					return books, nil
				}
			}
		}
	}
	if len(direct) > 0 {
		return direct, nil
	}
	return nil, errors.New("couldn't find an address book at that CardDAV URL. Check the URL and credentials")
}

func (r remoteBookClient) discoverHome(ctx context.Context, client *carddav.Client) []carddav.AddressBook {
	principal, err := client.FindCurrentUserPrincipal(ctx)
	if err != nil || !validAddressBookPath(principal) {
		return nil
	}
	home, err := client.FindAddressBookHomeSet(ctx, principal)
	if err != nil || !validAddressBookPath(home) {
		return nil
	}
	books, err := client.FindAddressBooks(ctx, home)
	if err != nil {
		return nil
	}
	return books
}

func validAddressBookPath(value string) bool {
	return strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//")
}

func (s *Service) Connect(ctx context.Context, cfg ConnectionConfig) (Connection, error) {
	return s.connect(ctx, cfg, nil)
}

func (s *Service) connect(ctx context.Context, cfg ConnectionConfig, selected []string) (Connection, error) {
	cfg.Name = strings.TrimSpace(cfg.Name)
	cfg.URL = strings.TrimSpace(cfg.URL)
	cfg.Username = strings.TrimSpace(cfg.Username)
	if cfg.Name == "" || len(cfg.Name) > 120 || len(cfg.URL) > 4096 || len(cfg.Username) > 512 || len(cfg.Password) > 1024 {
		return Connection{}, fmt.Errorf("%w: enter a name and valid CardDAV connection details", ErrInvalid)
	}
	remote, err := s.remoteConnection(cfg)
	if err != nil {
		return Connection{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	books, err := remote.discover(ctx)
	if err != nil {
		return Connection{}, err
	}
	if cfg.mailAccount != "" || cfg.googleAccount != "" {
		if !booksAvailable(books, selected) {
			return Connection{}, fmt.Errorf("%w: choose available address books", ErrInvalid)
		}
		cfg.Password = ""
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Connection{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if cfg.google != nil {
		// The verified subject is stable across Google address changes.
		err := tx.QueryRowContext(ctx, "SELECT username FROM contact_connections WHERE google_account=?", cfg.googleAccount).Scan(&cfg.Username)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Connection{}, err
		}
		if err := store.SaveGoogleContactAccount(ctx, tx, *cfg.google); err != nil {
			return Connection{}, err
		}
	}
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO contact_connections (name,url,username,password,read_only,connection_account,google_account)
		VALUES (?,?,?,?,?,?,?) ON CONFLICT(url,username) DO UPDATE SET name=excluded.name,password=excluded.password,
		read_only=excluded.read_only,connection_account=excluded.connection_account,google_account=excluded.google_account
		WHERE contact_connections.google_account='' OR contact_connections.google_account=excluded.google_account RETURNING id`,
		cfg.Name, cfg.URL, cfg.Username, cfg.Password, cfg.ReadOnly, cfg.mailAccount, cfg.googleAccount).Scan(&id)
	if err != nil {
		return Connection{}, err
	}
	if _, err := registerBooks(ctx, tx, connectionRecord{id: id, ConnectionConfig: cfg}, books, selected); err != nil {
		return Connection{}, err
	}
	if err := tx.Commit(); err != nil {
		return Connection{}, err
	}
	s.ScheduleRefresh()
	return Connection{ID: id, Name: cfg.Name, ReadOnly: cfg.ReadOnly, ConnectionAccount: cfg.mailAccount}, nil
}

func registerBooks(ctx context.Context, tx *sql.Tx, connection connectionRecord, books []carddav.AddressBook, selected []string) ([]carddav.AddressBook, error) {
	if connection.googleAccount != "" && len(books) == 1 {
		// Google can change the URL returned by well-known discovery.
		var movedBookID int64
		err := tx.QueryRowContext(ctx, `UPDATE contact_books SET remote_path=?,sync_token=''
			WHERE connection_id=? AND remote_path<>? AND (SELECT COUNT(*) FROM contact_books WHERE connection_id=?)=1 RETURNING id`,
			books[0].Path, connection.id, books[0].Path, connection.id).Scan(&movedBookID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if movedBookID != 0 {
			if _, err := tx.ExecContext(ctx, "UPDATE contacts SET remote_path='',etag='' WHERE book_id=?", movedBookID); err != nil {
				return nil, err
			}
		}
	}
	if connection.mailAccount != "" || connection.googleAccount != "" {
		var err error
		books, err = linkedBooks(ctx, tx, connection.id, books, selected)
		if err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE contact_books SET writable=0 WHERE connection_id=?`, connection.id); err != nil {
		return nil, err
	}
	for _, b := range books {
		if !validAddressBookPath(b.Path) {
			return nil, errors.New("CardDAV returned an invalid address book path")
		}
		name := strings.TrimSpace(b.Name)
		if name == "" {
			name = path.Base(b.Path)
		}
		if name != connection.Name {
			name = connection.Name + " · " + name
		}
		version := "3.0"
		if !b.SupportsAddressData("text/vcard", "3.0") && b.SupportsAddressData("text/vcard", "4.0") {
			version = "4.0"
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO contact_books
			(connection_id,name,kind,writable,remote_path,vcard_version) VALUES (?,?,'carddav',?,?,?)
			ON CONFLICT(connection_id,remote_path) DO UPDATE SET name=excluded.name,writable=excluded.writable,vcard_version=excluded.vcard_version`,
			connection.id, name, !connection.ReadOnly && !b.ReadOnly, b.Path, version); err != nil {
			return nil, err
		}
	}
	return books, nil
}

func (s *Service) Disconnect(ctx context.Context, id int64) error {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var subject string
	err = tx.QueryRowContext(ctx, "DELETE FROM contact_connections WHERE id=? RETURNING google_account", id).Scan(&subject)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if subject != "" {
		if err := store.DeleteUnusedGoogleContactAccount(ctx, tx, subject); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Start starts the single background address book worker. Connections are
// mirrored at startup, when added, and on the periodic refresh.
func (s *Service) Start(ctx context.Context) {
	s.start.Do(func() {
		go s.refresh.Run(ctx, s.scheduledRefreshes, func(ctx context.Context, id int64) { _ = s.Sync(ctx, id) })
	})
}

// ScheduleRefresh asks the worker to refresh the configured address books.
func (s *Service) ScheduleRefresh() {
	s.refresh.Wake()
}

func (s *Service) ReloadRefreshSchedule() { s.refresh.Reconfigure() }

func (s *Service) scheduledRefreshes(ctx context.Context) ([]dav.RefreshJob, error) {
	interval, err := s.store.WorkspaceSyncIntervals(ctx, "people")
	if err != nil {
		return nil, err
	}
	accounts, err := s.SyncAccounts(ctx)
	if err != nil {
		return nil, err
	}
	var jobs []dav.RefreshJob
	for _, account := range accounts {
		var oldest time.Time
		for i, book := range account.Collections {
			if i == 0 || book.LastSynced.Before(oldest) {
				oldest = book.LastSynced
			}
		}
		jobs = append(jobs, dav.RefreshJob{ID: account.ID, Interval: interval(account.MailAccount), LastSynced: oldest})
	}
	return jobs, nil
}

func (s *Service) Sync(ctx context.Context, id int64) error {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	connection, err := s.connection(ctx, id)
	if err != nil {
		return err
	}
	defer s.syncing.Begin(id)()
	remote, err := s.remoteConnection(connection.ConnectionConfig)
	if err != nil {
		return s.recordConnectionSyncError(ctx, id, err)
	}
	remoteCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	books, err := remote.discover(remoteCtx)
	if err != nil {
		if googleAuthorizationError(connection.googleAccount, err) {
			err = ErrGoogleReauthorize
		}
		return s.recordConnectionSyncError(ctx, id, err)
	}
	books, err = s.updateBooks(ctx, connection, books)
	if err != nil {
		return err
	}
	if len(books) == 0 {
		return s.recordConnectionSyncError(ctx, id, errors.New("the provider no longer lists the linked address books"))
	}
	var syncErr error
	for _, book := range books {
		b, err := scanBook(s.db.QueryRowContext(ctx, `SELECT `+bookColumns+` FROM contact_books WHERE connection_id=? AND remote_path=?`, id, book.Path))
		if err == nil {
			err = s.syncBook(remoteCtx, b, remote)
		}
		if err != nil {
			if googleAuthorizationError(connection.googleAccount, err) {
				return s.recordConnectionSyncError(ctx, id, ErrGoogleReauthorize)
			}
			if _, statusErr := s.db.ExecContext(ctx, `UPDATE contact_books SET sync_error=? WHERE connection_id=? AND remote_path=?`,
				"Couldn't refresh this address book. The last synced contacts are still available.", id, book.Path); statusErr != nil {
				return statusErr
			}
			syncErr = err
		}
	}
	return syncErr
}

func (s *Service) recordConnectionSyncError(ctx context.Context, id int64, err error) error {
	message := "Couldn't reach the address book. Check the CardDAV connection."
	if errors.Is(err, ErrMailCredentials) {
		message = MailCredentialsHelp
	}
	if errors.Is(err, ErrGoogleReauthorize) {
		message = GoogleCredentialsHelp
		if _, statusErr := s.db.ExecContext(ctx, "UPDATE contact_books SET writable=0,sync_error=? WHERE connection_id=?", message, id); statusErr != nil {
			return statusErr
		}
		return err
	}
	if _, statusErr := s.db.ExecContext(ctx, `UPDATE contact_books SET sync_error=? WHERE connection_id=?`, message, id); statusErr != nil {
		return statusErr
	}
	return err
}

func googleAuthorizationError(subject string, err error) bool {
	return subject != "" && (errors.Is(err, ErrGoogleReauthorize) || errors.Is(err, dav.ErrUnauthorized))
}

func (s *Service) updateBooks(ctx context.Context, c connectionRecord, books []carddav.AddressBook) ([]carddav.AddressBook, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	books, err = registerBooks(ctx, tx, c, books, nil)
	if err != nil {
		return nil, err
	}
	return books, tx.Commit()
}

func (s *Service) bookRecords(ctx context.Context, bookID int64) ([]contactRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+contactColumns+` FROM contacts WHERE book_id=?`, bookID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []contactRecord
	for rows.Next() {
		r, err := scanContact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) syncBook(ctx context.Context, b bookRecord, remote remoteBookClient) error {
	current, err := s.bookRecords(ctx, b.ID)
	if err != nil {
		return err
	}
	var incoming map[string]contactRecord
	token := ""
	if remote.google {
		incoming, token, err = remote.googleBookSnapshot(ctx, b, current)
	} else {
		incoming, err = remote.snapshot(ctx, b, current)
	}
	if err != nil {
		return err
	}
	// Apply the whole verified collection together. Interrupted or partial
	// listings never turn against the existing cache as false deletions.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	origin := "provider"
	if b.LastSynced.IsZero() {
		origin = ""
	}
	existing := make(map[string]contactRecord, len(current))
	for _, old := range current {
		existing[old.UID] = old
		new, seen := incoming[old.UID]
		if !seen {
			if err := deleteRecordTx(ctx, tx, old, origin); err != nil {
				return err
			}
		} else if new.remotePath != old.remotePath {
			if _, err := tx.ExecContext(ctx, `UPDATE contacts SET remote_path='' WHERE id=?`, old.ID); err != nil {
				return err
			}
		}
	}
	for uid, r := range incoming {
		old, exists := existing[uid]
		if exists && r.raw == old.raw && r.etag == old.etag && r.remotePath == old.remotePath {
			continue
		}
		if exists {
			r.ID, r.Revision = old.ID, old.Revision
		}
		if _, err := saveRecordTx(ctx, tx, r, origin); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE contact_books SET last_synced=?,sync_error='',sync_token=? WHERE id=?`, time.Now().UTC().Format(time.RFC3339Nano), token, b.ID); err != nil {
		return err
	}
	return tx.Commit()
}

type listedCard struct {
	path, etag string
}

func (r remoteBookClient) snapshot(ctx context.Context, b bookRecord, current []contactRecord) (map[string]contactRecord, error) {
	listing, rootListed, err := r.listCards(ctx, b.remotePath)
	if err != nil {
		return nil, err
	}
	previous := make(map[string]contactRecord, len(current))
	for _, item := range current {
		if item.remotePath != "" {
			previous[item.remotePath] = item
		}
	}
	out := make(map[string]contactRecord, len(listing))
	var changed []listedCard
	for _, file := range listing {
		record := previous[file.path]
		delete(previous, file.path)
		if record.etag == "" || record.etag != file.etag {
			changed = append(changed, file)
			continue
		}
		if _, exists := out[record.UID]; exists {
			return nil, errors.New("CardDAV returned duplicate contact identifiers")
		}
		out[record.UID] = record
	}
	if !rootListed {
		// A server that lists only children provides less evidence that the
		// listing is complete. Confirm each omitted card before deleting it.
		for href := range previous {
			res, err := r.request(ctx, http.MethodGet, href, "", "", false)
			if err == nil {
				_ = res.Body.Close()
				return nil, errors.New("CardDAV listing omitted an existing contact")
			}
			if !errors.Is(err, ErrNotFound) {
				return nil, err
			}
		}
	}
	records, err := r.fetchChanged(ctx, b, changed)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if _, exists := out[record.UID]; exists {
			return nil, errors.New("CardDAV returned duplicate contact identifiers")
		}
		out[record.UID] = record
	}
	return out, nil
}

var errCardDAVListing = errors.New("couldn't read a complete CardDAV address book")

func (r remoteBookClient) listCards(ctx context.Context, collection string) ([]listedCard, bool, error) {
	listing, err := r.readCardListing(ctx, collection, "1")
	if err != nil {
		return nil, false, err
	}
	root := path.Clean(collection)
	var files []listedCard
	hasRoot := false
	seen := make(map[string]bool, len(listing.Responses))
	for _, entry := range listing.Responses {
		resource, err := r.listedPath(entry.Href, entry.Status)
		if err != nil {
			return nil, false, err
		}
		clean := path.Clean(resource)
		if seen[clean] {
			return nil, false, errCardDAVListing
		}
		seen[clean] = true
		hasType, missingType, isCollection, etag := false, false, false, ""
		for _, props := range entry.Props {
			switch davStatus(props.Status) {
			case "200":
			case "404":
				missingType = missingType || props.Resource != nil
				continue
			default:
				return nil, false, errCardDAVListing
			}
			if props.Resource != nil {
				hasType = true
				isCollection = props.Resource.Collection != nil || props.Resource.AddressBook != nil
			}
			if props.ETag != "" {
				etag = strings.TrimSpace(props.ETag)
			}
		}
		switch {
		case clean == root:
			if !isCollection && !r.google {
				return nil, false, errCardDAVListing
			}
			hasRoot = isCollection
		case path.Dir(clean) != root:
			return nil, false, errors.New("CardDAV returned a contact outside its address book")
		case !hasType && ((!missingType && !r.google) || etag == ""):
			return nil, false, errCardDAVListing
		case !isCollection:
			files = append(files, listedCard{path: resource, etag: etag})
		}
	}
	if !hasRoot && !r.confirmAddressBook(ctx, collection) {
		return nil, false, errors.New("CardDAV address book listing omitted the collection")
	}
	return files, hasRoot, nil
}

type cardListingReport struct {
	XMLName   xml.Name `xml:"DAV: multistatus"`
	SyncToken string   `xml:"DAV: sync-token"`
	Responses []struct {
		Href   string `xml:"DAV: href"`
		Status string `xml:"DAV: status"`
		Props  []struct {
			Status   string `xml:"DAV: status"`
			Resource *struct {
				Collection  *struct{} `xml:"DAV: collection"`
				AddressBook *struct{} `xml:"urn:ietf:params:xml:ns:carddav addressbook"`
			} `xml:"DAV: prop>resourcetype"`
			ETag string `xml:"DAV: prop>getetag"`
		} `xml:"DAV: propstat"`
	} `xml:"DAV: response"`
}

func (r remoteBookClient) readCardListing(ctx context.Context, collection, depth string) (cardListingReport, error) {
	var listing cardListingReport
	resource, err := r.transport.Resolve((&url.URL{Path: collection}).EscapedPath())
	if err != nil {
		return listing, err
	}
	body := `<propfind xmlns="DAV:"><prop><resourcetype/><getetag/></prop></propfind>`
	if depth == "0" {
		// Some servers dispatch the listing by the property list rather than
		// by Depth. Ask for just the type when confirming the address book.
		body = `<propfind xmlns="DAV:"><prop><resourcetype/></prop></propfind>`
	}
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", resource, strings.NewReader(body))
	if err != nil {
		return listing, errors.New("couldn't build the CardDAV address book request")
	}
	req.Header.Set("Depth", depth)
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	res, err := r.transport.Do(req)
	if err != nil {
		return listing, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusMultiStatus || xml.NewDecoder(res.Body).Decode(&listing) != nil {
		return listing, errCardDAVListing
	}
	return listing, nil
}

func (r remoteBookClient) listedPath(href, status string) (string, error) {
	if href == "" || (status != "" && !davOK(status)) {
		return "", errCardDAVListing
	}
	resolved, err := r.transport.Resolve(href)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(resolved)
	if err != nil || !validAddressBookPath(u.Path) || (r.google && u.RawQuery != "") {
		return "", errCardDAVListing
	}
	return u.Path, nil
}

func (r remoteBookClient) confirmAddressBook(ctx context.Context, collection string) bool {
	if r.google {
		books, _, err := r.googleProperties(ctx, (&url.URL{Path: collection}).EscapedPath(), "0")
		if err != nil {
			return false
		}
		for _, book := range r.googleBooks(books) {
			if path.Clean(book.Path) == path.Clean(collection) {
				return true
			}
		}
		return false
	}
	listing, err := r.readCardListing(ctx, collection, "0")
	if err != nil || len(listing.Responses) != 1 {
		return false
	}
	entry := listing.Responses[0]
	resource, err := r.listedPath(entry.Href, entry.Status)
	if err != nil || path.Clean(resource) != path.Clean(collection) {
		return false
	}
	confirmed := false
	for _, props := range entry.Props {
		switch davStatus(props.Status) {
		case "200":
			confirmed = confirmed || (props.Resource != nil && props.Resource.AddressBook != nil)
		case "404":
		default:
			return false
		}
	}
	return confirmed
}

func davOK(status string) bool { return davStatus(status) == "200" }

func davStatus(status string) string {
	fields := strings.Fields(status)
	if len(fields) < 2 {
		return ""
	}
	return fields[1]
}

func (r remoteBookClient) fetch(ctx context.Context, href string, bookID int64) (contactRecord, error) {
	res, err := r.request(ctx, http.MethodGet, href, "", "", false)
	if err != nil {
		return contactRecord{}, err
	}
	defer func() { _ = res.Body.Close() }()
	buf, err := io.ReadAll(io.LimitReader(res.Body, MaxVCardImportBytes+1))
	if err != nil {
		return contactRecord{}, errors.New("couldn't read the CardDAV contact")
	}
	return parseRemoteContact(bookID, href, res.Header.Get("ETag"), string(buf))
}

func parseRemoteContact(bookID int64, href, etag, raw string) (contactRecord, error) {
	if len(raw) > MaxVCardImportBytes {
		return contactRecord{}, errors.New("couldn't read the CardDAV contact")
	}
	card, err := decodeCard(raw)
	if err != nil {
		return contactRecord{}, errors.New("CardDAV returned an unreadable vCard")
	}
	c := fromCard(card)
	if c.UID == "" {
		return contactRecord{}, errors.New("CardDAV returned a contact without an identifier")
	}
	c.BookID = bookID
	return contactRecord{Contact: c, raw: raw, remotePath: href, etag: etag}, nil
}

func (r remoteBookClient) request(ctx context.Context, method, href, raw, tag string, create bool) (*http.Response, error) {
	safePath := (&url.URL{Path: href}).EscapedPath()
	resource, err := r.transport.Resolve(safePath)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, resource, strings.NewReader(raw))
	if err != nil {
		return nil, errors.New("couldn't build the CardDAV request")
	}
	if method == http.MethodPut || method == http.MethodPost {
		req.Header.Set("Content-Type", "text/vcard; charset=utf-8")
	}
	if create {
		req.Header.Set("If-None-Match", "*")
	} else if tag != "" {
		req.Header.Set("If-Match", tag)
	}
	send := r.transport.Do
	if r.google && method != http.MethodGet {
		send = r.transport.DoUnredirected
	}
	res, err := send(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return res, nil
	}
	_ = res.Body.Close()
	switch res.StatusCode {
	case http.StatusForbidden:
		return nil, ErrReadOnly
	case http.StatusNotFound:
		return nil, ErrNotFound
	case http.StatusConflict, http.StatusPreconditionFailed:
		return nil, ErrConflict
	case http.StatusUnauthorized:
		return nil, errors.New("the CardDAV server rejected the credentials")
	default:
		return nil, fmt.Errorf("the CardDAV server returned HTTP %d", res.StatusCode)
	}
}

func (s *Service) saveRemote(ctx context.Context, b bookRecord, r contactRecord) (Contact, error) {
	connection, err := s.connection(ctx, b.connectionID)
	if err != nil {
		return Contact{}, err
	}
	remote, err := s.remoteConnection(connection.ConnectionConfig)
	if err != nil {
		return Contact{}, err
	}
	create := r.ID == 0
	importing := create && r.remotePath != ""
	if create && remote.google {
		created, err := remote.createGoogleContact(ctx, b, r.raw)
		if err != nil {
			return Contact{}, err
		}
		if importing {
			created.importUID = r.UID
		}
		return s.saveRecord(ctx, created, "mimux")
	}
	if create && !importing {
		r.remotePath = strings.TrimRight(b.remotePath, "/") + "/" + r.UID + ".vcf"
	} else if !create && !validWriteETag(r.etag) {
		return Contact{}, ErrVersionUnavailable
	}
	res, err := remote.request(ctx, http.MethodPut, r.remotePath, r.raw, r.etag, create)
	if importing && errors.Is(err, ErrConflict) {
		// Recover the mirror if a previous import wrote to the provider
		// successfully but the local save or response was interrupted.
		if saved, fetchErr := remote.fetch(ctx, r.remotePath, r.BookID); fetchErr == nil && saved.UID == r.UID {
			return s.saveRecord(ctx, saved, "provider")
		}
	}
	if err != nil {
		return Contact{}, err
	}
	r.etag = res.Header.Get("ETag")
	_ = res.Body.Close()
	if !validWriteETag(r.etag) {
		if updated, err := remote.fetch(ctx, r.remotePath, r.BookID); err == nil && updated.UID == r.UID {
			updated.ID, updated.Revision = r.ID, r.Revision
			r = updated
		}
	}
	return s.saveRecord(ctx, r, "mimux")
}

func (s *Service) deleteRemote(ctx context.Context, b bookRecord, r contactRecord) error {
	if !validWriteETag(r.etag) {
		return ErrVersionUnavailable
	}
	connection, err := s.connection(ctx, b.connectionID)
	if err != nil {
		return err
	}
	remote, err := s.remoteConnection(connection.ConnectionConfig)
	if err != nil {
		return err
	}
	res, err := remote.request(ctx, http.MethodDelete, r.remotePath, "", r.etag, false)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	return nil
}

func validWriteETag(etag string) bool {
	if len(etag) >= 2 && etag[0] == '"' && etag[len(etag)-1] == '"' {
		for i := 1; i < len(etag)-1; i++ {
			if etag[i] == '"' || etag[i] < '!' || etag[i] == 0x7f {
				return false
			}
		}
		return true
	}
	// Zoho CardDAV also returns bare RFC3339 timestamps in DAV:getetag.
	// Use the provider's exact value in If-Match, without admitting weak
	// validators, wildcards or a list of alternatives.
	_, err := time.Parse(time.RFC3339Nano, etag)
	return err == nil
}
