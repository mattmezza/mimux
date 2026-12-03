// SPDX-License-Identifier: AGPL-3.0-only
package contacts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/emersion/go-webdav/carddav"
)

var ErrMailCredentials = errors.New("linked Mail credentials unavailable")

const MailCredentialsHelp = "Reconnect the linked Mail account or set up CardDAV manually."

type DiscoveredBook struct {
	Path, Name string
	Writable   bool
}

// SetupFromMailAccount returns connection details without retaining a copy of
// the Mail password in the setup or the saved CardDAV connection.
func (s *Service) SetupFromMailAccount(name string) (ConnectionConfig, error) {
	account, err := s.store.GetAccount(name)
	if err != nil {
		return ConnectionConfig{}, err
	}
	if account == nil || account.CardDAVEndpoint() == "" {
		return ConnectionConfig{}, ErrMailCredentials
	}
	return ConnectionConfig{
		Name: account.DisplayLabel(), URL: account.CardDAVEndpoint(),
		Username: strings.TrimSpace(account.Email), mailAccount: account.Name,
	}, nil
}

func (s *Service) remoteConnection(cfg ConnectionConfig) (remoteBookClient, error) {
	if cfg.googleAccount != "" {
		return s.googleRemote(cfg)
	}
	if cfg.mailAccount != "" {
		account, err := s.store.GetAccount(cfg.mailAccount)
		if err != nil {
			return remoteBookClient{}, err
		}
		if account == nil || cfg.URL == "" || account.CardDAVEndpoint() != cfg.URL || strings.TrimSpace(account.Email) != cfg.Username {
			return remoteBookClient{}, ErrMailCredentials
		}
		cfg.Password = account.Password
	}
	return newRemoteBook(cfg)
}

func (s *Service) Preview(ctx context.Context, cfg ConnectionConfig) ([]DiscoveredBook, error) {
	remote, err := s.remoteConnection(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	books, err := remote.discover(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]DiscoveredBook, 0, len(books))
	seen := make(map[string]bool, len(books))
	for _, book := range books {
		if !validAddressBookPath(book.Path) || seen[book.Path] {
			continue
		}
		seen[book.Path] = true
		name := strings.TrimSpace(book.Name)
		if name == "" {
			name = path.Base(book.Path)
		}
		result = append(result, DiscoveredBook{Path: book.Path, Name: name, Writable: !book.ReadOnly})
	}
	if len(result) == 0 {
		return nil, errors.New("the CardDAV server did not list any valid address books")
	}
	return result, nil
}

func (s *Service) ConnectSelected(ctx context.Context, cfg ConnectionConfig, selected []string) (Connection, error) {
	if (cfg.mailAccount == "" && cfg.google == nil) || len(selected) == 0 {
		return Connection{}, fmt.Errorf("%w: choose at least one address book", ErrInvalid)
	}
	return s.connect(ctx, cfg, selected)
}

func booksAvailable(books []carddav.AddressBook, selected []string) bool {
	available := make(map[string]bool, len(books))
	for _, book := range books {
		if validAddressBookPath(book.Path) {
			available[book.Path] = true
		}
	}
	for _, value := range selected {
		if !available[value] {
			return false
		}
	}
	return true
}

func linkedBooks(ctx context.Context, tx *sql.Tx, id int64, books []carddav.AddressBook, selected []string) ([]carddav.AddressBook, error) {
	wanted := make(map[string]bool, len(selected))
	for _, value := range selected {
		wanted[value] = true
	}
	rows, err := tx.QueryContext(ctx, `SELECT remote_path FROM contact_books WHERE connection_id=?`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		wanted[value] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result := make([]carddav.AddressBook, 0, len(wanted))
	for _, book := range books {
		if wanted[book.Path] {
			result = append(result, book)
			delete(wanted, book.Path)
		}
	}
	for value := range wanted {
		if _, err := tx.ExecContext(ctx, `UPDATE contact_books SET sync_error=? WHERE connection_id=? AND remote_path=?`,
			"The provider no longer lists this address book. The last synced contacts are still available.", id, value); err != nil {
			return nil, err
		}
	}
	return result, nil
}
