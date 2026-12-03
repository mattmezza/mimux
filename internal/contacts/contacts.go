// SPDX-License-Identifier: AGPL-3.0-only
// Package contacts manages local address books and mirrors remote CardDAV collections.
package contacts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/mattmezza/mimux/internal/dav"
	"github.com/mattmezza/mimux/internal/store"
)

var (
	ErrNotFound           = errors.New("contact or address book not found")
	ErrReadOnly           = errors.New("address book is read-only")
	ErrNoWritableBook     = errors.New("connect a writable CardDAV address book to add contacts")
	ErrInvalid            = errors.New("invalid contact or address book")
	ErrConflict           = errors.New("contact changed since it was opened")
	ErrVersionUnavailable = errors.New("the CardDAV provider did not supply a usable contact version")
)

const LocalBookID int64 = 1

type Book struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
	Writable   bool      `json:"writable"`
	Automation bool      `json:"automation"`
	LastSynced time.Time `json:"last_synced,omitempty"`
	SyncError  string    `json:"sync_error,omitempty"`
}

func (b Book) CanAddContacts() bool { return b.Kind == "carddav" && b.Writable }

type Contact struct {
	ID           int64    `json:"id"`
	BookID       int64    `json:"book_id"`
	Revision     int64    `json:"revision"`
	UID          string   `json:"uid"`
	Name         string   `json:"name"`
	GivenName    string   `json:"given_name,omitempty"`
	FamilyName   string   `json:"family_name,omitempty"`
	Organization string   `json:"organization,omitempty"`
	Title        string   `json:"title,omitempty"`
	Nickname     string   `json:"nickname,omitempty"`
	Website      string   `json:"website,omitempty"`
	Birthday     string   `json:"birthday,omitempty"`
	Address      string   `json:"address,omitempty"`
	Note         string   `json:"note,omitempty"`
	Emails       []string `json:"emails"`
	Phones       []string `json:"phones"`
}

type Service struct {
	db      *sql.DB
	store   *store.Store
	start   sync.Once
	refresh dav.RefreshWorker

	// Changes to a book and provider refreshes share a lock so a slow
	// snapshot cannot overwrite a more recent successful write.
	mutations sync.Mutex
	syncing   dav.SyncActivity
}

func New(st *store.Store) *Service {
	return &Service{db: st.DB, store: st, refresh: dav.NewRefreshWorker()}
}

type bookRecord struct {
	Book
	connectionID int64
	remotePath   string
	version      string
	syncToken    string
}

type contactRecord struct {
	Contact
	raw, remotePath, etag string
	importUID             string
}

type rowScanner interface {
	Scan(...any) error
}

const bookColumns = `id, name, kind, writable, automation, last_synced, sync_error, COALESCE(connection_id,0), remote_path, vcard_version, sync_token`

func scanBook(row rowScanner) (bookRecord, error) {
	var b bookRecord
	var last string
	err := row.Scan(&b.ID, &b.Name, &b.Kind, &b.Writable, &b.Automation, &last, &b.SyncError, &b.connectionID, &b.remotePath, &b.version, &b.syncToken)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	b.LastSynced, _ = time.Parse(time.RFC3339Nano, last)
	return b, err
}

func (s *Service) Books(ctx context.Context) ([]Book, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+bookColumns+` FROM contact_books
		WHERE kind <> 'local' OR EXISTS (SELECT 1 FROM contacts WHERE book_id=contact_books.id)
		ORDER BY kind DESC, name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	books := []Book{}
	for rows.Next() {
		b, err := scanBook(rows)
		if err != nil {
			return nil, err
		}
		if b.Kind == "carddav" && b.connectionID == 0 {
			b.Writable = false
		}
		books = append(books, b.Book)
	}
	return books, rows.Err()
}

func (s *Service) book(ctx context.Context, id int64) (bookRecord, error) {
	return scanBook(s.db.QueryRowContext(ctx, `SELECT `+bookColumns+` FROM contact_books WHERE id = ?`, id))
}

func (s *Service) Book(ctx context.Context, id int64) (Book, error) {
	b, err := s.book(ctx, id)
	return b.Book, err
}

func (s *Service) contactDestination(ctx context.Context, id int64) (bookRecord, error) {
	if id == 0 {
		books, err := s.Books(ctx)
		if err != nil {
			return bookRecord{}, err
		}
		for _, book := range books {
			if book.CanAddContacts() {
				id = book.ID
				break
			}
		}
		if id == 0 {
			return bookRecord{}, ErrNoWritableBook
		}
	}
	b, err := s.book(ctx, id)
	if err == nil && (!b.CanAddContacts() || b.connectionID == 0) {
		return bookRecord{}, ErrNoWritableBook
	}
	return b, err
}

func (s *Service) SetAutomation(ctx context.Context, id int64, enabled bool) error {
	result, err := s.db.ExecContext(ctx, `UPDATE contact_books SET automation = ? WHERE id = ?`, enabled, id)
	return affected(result, err)
}

const contactColumns = `id, book_id, uid, fields, raw, remote_path, etag, revision`

func scanContact(row rowScanner) (contactRecord, error) {
	var r contactRecord
	var fields string
	var id, book, revision int64
	var uid string
	err := row.Scan(&id, &book, &uid, &fields, &r.raw, &r.remotePath, &r.etag, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal([]byte(fields), &r.Contact); err != nil {
		return r, err
	}
	r.ID, r.BookID, r.UID, r.Revision = id, book, uid, revision
	return r, nil
}

func (s *Service) record(ctx context.Context, id int64) (contactRecord, error) {
	return scanContact(s.db.QueryRowContext(ctx, `SELECT `+contactColumns+` FROM contacts WHERE id = ?`, id))
}

func (s *Service) Get(ctx context.Context, id int64) (Contact, error) {
	r, err := s.record(ctx, id)
	return r.Contact, err
}

func (s *Service) List(ctx context.Context, bookID int64, query string, limit int) ([]Contact, error) {
	return s.list(ctx, bookID, query, limit, 0, false)
}

func (s *Service) ListAutomation(ctx context.Context, bookID int64, query string, limit int) ([]Contact, error) {
	return s.ListAutomationPage(ctx, bookID, query, limit, 0)
}

func (s *Service) ListAutomationPage(ctx context.Context, bookID int64, query string, limit, offset int) ([]Contact, error) {
	return s.list(ctx, bookID, query, limit, offset, true)
}

func (s *Service) ListPage(ctx context.Context, bookID int64, query string, limit, offset int) ([]Contact, error) {
	return s.list(ctx, bookID, query, limit, offset, false)
}

func (s *Service) list(ctx context.Context, bookID int64, query string, limit, offset int, automation bool) ([]Contact, error) {
	limit = min(max(limit, 1), 1000)
	rows, err := s.db.QueryContext(ctx, `SELECT `+contactColumns+` FROM contacts
		WHERE (? = 0 OR book_id = ?) AND instr(search_key, ?) > 0
			AND (? = 0 OR book_id IN (SELECT id FROM contact_books WHERE automation = 1))
		ORDER BY name COLLATE NOCASE, id LIMIT ? OFFSET ?`, bookID, bookID, searchKey(query), automation, limit, max(offset, 0))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []Contact{}
	for rows.Next() {
		r, err := scanContact(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, r.Contact)
	}
	return result, rows.Err()
}

func searchKey(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func (r contactRecord) fields() (data string, search string, err error) {
	// The IDs and revision live in SQL. The editable values are stored
	// together so one update cannot leave the display and search out of step.
	c := r.Contact
	c.ID, c.BookID, c.Revision, c.UID = 0, 0, 0, ""
	body, err := json.Marshal(c)
	index := []string{c.Name, c.GivenName, c.FamilyName, c.Organization, c.Title, c.Nickname, c.Website, c.Address, c.Note}
	index = append(index, c.Emails...)
	index = append(index, c.Phones...)
	return string(body), searchKey(strings.Join(index, " ")), err
}

func (s *Service) Save(ctx context.Context, c Contact) (Contact, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	var old contactRecord
	if c.ID > 0 {
		var err error
		old, err = s.record(ctx, c.ID)
		if err != nil {
			return Contact{}, err
		}
		if c.Revision > 0 && c.Revision != old.Revision {
			return Contact{}, ErrConflict
		}
		if c.BookID != 0 && c.BookID != old.BookID {
			return Contact{}, fmt.Errorf("%w: the address book cannot be changed for an existing contact", ErrInvalid)
		}
		c.BookID, c.UID, c.Revision = old.BookID, old.UID, old.Revision
	} else {
		if c.ID < 0 {
			return Contact{}, ErrInvalid
		}
		c.UID = uuid.NewString()
	}
	var b bookRecord
	var err error
	if c.ID == 0 {
		b, err = s.contactDestination(ctx, c.BookID)
	} else {
		b, err = s.book(ctx, c.BookID)
	}
	if err != nil {
		return Contact{}, err
	}
	c.BookID = b.ID
	if !b.Writable {
		return Contact{}, ErrReadOnly
	}
	if err := validateContact(&c); err != nil {
		return Contact{}, err
	}
	r := old
	r.Contact = c
	raw, err := encodeEditedCard(c, r.raw, b.version)
	if err != nil {
		return Contact{}, err
	}
	r.raw = raw
	if b.Kind == "carddav" {
		return s.saveRemote(ctx, b, r)
	}
	return s.saveRecord(ctx, r, "mimux")
}

func (s *Service) saveRecord(ctx context.Context, r contactRecord, origin string) (Contact, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Contact{}, err
	}
	defer func() { _ = tx.Rollback() }()
	contact, err := saveRecordTx(ctx, tx, r, origin)
	if err != nil {
		return Contact{}, err
	}
	return contact, tx.Commit()
}

func saveRecordTx(ctx context.Context, tx *sql.Tx, r contactRecord, origin string) (Contact, error) {
	data, search, err := r.fields()
	if err != nil {
		return Contact{}, err
	}
	if r.ID == 0 {
		result, err := tx.ExecContext(ctx, `INSERT INTO contacts
			(book_id,uid,name,search_key,fields,raw,remote_path,etag,import_uid) VALUES (?,?,?,?,?,?,?,?,?)`,
			r.BookID, r.UID, r.Name, search, data, r.raw, r.remotePath, r.etag, r.importUID)
		if err != nil {
			return Contact{}, err
		}
		r.ID, err = result.LastInsertId()
		if err != nil {
			return Contact{}, err
		}
		r.Revision = 1
		return r.Contact, recordChange(ctx, tx, "people.contact.created", r.BookID, r.ID, origin)
	}
	result, err := tx.ExecContext(ctx, `UPDATE contacts
		SET name=?, search_key=?, fields=?, raw=?, remote_path=?, etag=?, revision=revision+1 WHERE id=?`,
		r.Name, search, data, r.raw, r.remotePath, r.etag, r.ID)
	if err := affected(result, err); err != nil {
		return Contact{}, err
	}
	r.Revision++
	return r.Contact, recordChange(ctx, tx, "people.contact.updated", r.BookID, r.ID, origin)
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	return s.DeleteRevision(ctx, id, 0)
}

func (s *Service) DeleteRevision(ctx context.Context, id, revision int64) error {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	r, err := s.record(ctx, id)
	if err != nil {
		return err
	}
	if revision > 0 && r.Revision != revision {
		return ErrConflict
	}
	b, err := s.book(ctx, r.BookID)
	if err != nil {
		return err
	}
	if !b.Writable {
		return ErrReadOnly
	}
	if b.Kind == "carddav" {
		if err := s.deleteRemote(ctx, b, r); err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := deleteRecordTx(ctx, tx, r, "mimux"); err != nil {
		return err
	}
	return tx.Commit()
}

func deleteRecordTx(ctx context.Context, tx *sql.Tx, r contactRecord, origin string) error {
	result, err := tx.ExecContext(ctx, `DELETE FROM contacts WHERE id = ?`, r.ID)
	if err := affected(result, err); err != nil {
		return err
	}
	return recordChange(ctx, tx, "people.contact.deleted", r.BookID, r.ID, origin)
}

func recordChange(ctx context.Context, tx *sql.Tx, event string, bookID, contactID int64, origin string) error {
	if origin == "" {
		return nil
	}
	var enabled bool
	if err := tx.QueryRowContext(ctx, `SELECT automation FROM contact_books WHERE id = ?`, bookID).Scan(&enabled); err != nil {
		return err
	}
	if enabled {
		return store.RecordWorkspaceChange(ctx, tx, event, bookID, contactID, origin)
	}
	return nil
}

func affected(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

func validateContact(c *Contact) error {
	for _, value := range []*string{&c.Name, &c.GivenName, &c.FamilyName, &c.Organization, &c.Title, &c.Nickname, &c.Website, &c.Birthday, &c.Address, &c.Note} {
		*value = strings.TrimSpace(*value)
		if len(*value) > 16000 || strings.IndexByte(*value, 0) >= 0 {
			return fmt.Errorf("%w: contact fields are too long or contain control characters", ErrInvalid)
		}
	}
	for _, value := range []string{c.Name, c.GivenName, c.FamilyName, c.Organization, c.Title, c.Nickname, c.Website, c.Birthday} {
		if strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("%w: enter each single-line field on one line", ErrInvalid)
		}
	}
	if len(c.Emails) > 40 || len(c.Phones) > 40 {
		return fmt.Errorf("%w: a contact can have at most 40 email addresses and 40 phone numbers", ErrInvalid)
	}
	var err error
	c.Emails, err = validateMultivalue(c.Emails, true)
	if err != nil {
		return err
	}
	c.Phones, err = validateMultivalue(c.Phones, false)
	if err != nil {
		return err
	}
	if c.Name == "" {
		c.Name = strings.TrimSpace(c.GivenName + " " + c.FamilyName)
	}
	if c.Name == "" {
		c.Name = c.Organization
	}
	if c.Name == "" && len(c.Emails) > 0 {
		c.Name = c.Emails[0]
	}
	if c.Name == "" {
		return fmt.Errorf("%w: enter a name, organization or email address", ErrInvalid)
	}
	if c.Website != "" {
		u, err := url.Parse(c.Website)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return fmt.Errorf("%w: enter a website starting with https:// or http://", ErrInvalid)
		}
	}
	return nil
}

func validateMultivalue(values []string, email bool) ([]string, error) {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if len(value) > 320 || strings.ContainsFunc(value, unicode.IsControl) {
			return nil, fmt.Errorf("%w: contact email addresses and phone numbers must be single-line values", ErrInvalid)
		}
		if email {
			addr, err := mail.ParseAddress(value)
			if err != nil || !strings.Contains(addr.Address, "@") {
				return nil, fmt.Errorf("%w: enter a valid email address on each line", ErrInvalid)
			}
			value = addr.Address
		}
		key := strings.ToLower(value)
		if !seen[key] {
			out = append(out, value)
			seen[key] = true
		}
	}
	return out, nil
}
