// SPDX-License-Identifier: AGPL-3.0-only
package contacts

import (
	"context"
	"net/url"

	"github.com/mattmezza/mimux/internal/dav"
)

func (s *Service) SyncAccounts(ctx context.Context) ([]dav.SyncAccount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,connection_account,url,username,google_account<>'' FROM contact_connections ORDER BY name COLLATE NOCASE,id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	accounts := make([]dav.SyncAccount, 0)
	byConnection := make(map[int64]int)
	for rows.Next() {
		var account dav.SyncAccount
		var rawURL string
		if err := rows.Scan(&account.ID, &account.Name, &account.MailAccount, &rawURL, &account.Login, &account.Google); err != nil {
			return nil, err
		}
		if endpoint, err := url.Parse(rawURL); err == nil {
			account.Server = endpoint.Host
		}
		byConnection[account.ID] = len(accounts)
		accounts = append(accounts, account)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	books, err := s.db.QueryContext(ctx, `SELECT `+bookColumns+` FROM contact_books WHERE connection_id IS NOT NULL ORDER BY name COLLATE NOCASE,id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = books.Close() }()
	for books.Next() {
		book, err := scanBook(books)
		if err != nil {
			return nil, err
		}
		i, ok := byConnection[book.connectionID]
		if !ok {
			continue
		}
		accounts[i].Collections = append(accounts[i].Collections, dav.SyncCollection{
			ID: book.ID, Name: book.Name, LastSynced: book.LastSynced, Error: book.SyncError,
			Syncing: s.syncing.Active(book.connectionID),
		})
	}
	return accounts, books.Err()
}
