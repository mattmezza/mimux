// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"context"
	"database/sql"
	"time"
)

// GoogleCardDAVEndpoint is the canonical discovery URL for Google Contacts.
const GoogleCardDAVEndpoint = "https://www.googleapis.com/.well-known/carddav"

type GoogleContactAccount struct {
	Subject, ClientID, ClientSecret string
	Token                           StoredToken
}

func (s *Store) GoogleContactAccount(ctx context.Context, subject string) (GoogleContactAccount, error) {
	var account GoogleContactAccount
	var expiry int64
	err := s.DB.QueryRowContext(ctx, `SELECT subject,client_id,client_secret,access_token,refresh_token,expiry
		FROM google_contact_accounts WHERE subject=?`, subject).Scan(&account.Subject, &account.ClientID,
		&account.ClientSecret, &account.Token.Access, &account.Token.Refresh, &expiry)
	if expiry != 0 {
		account.Token.Expiry = time.Unix(expiry, 0)
	}
	return account, err
}

func SaveGoogleContactAccount(ctx context.Context, tx *sql.Tx, account GoogleContactAccount) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO google_contact_accounts
		(subject,client_id,client_secret,access_token,refresh_token,expiry) VALUES(?,?,?,?,?,?)
		ON CONFLICT(subject) DO UPDATE SET client_id=excluded.client_id,client_secret=excluded.client_secret,
		access_token=excluded.access_token,refresh_token=excluded.refresh_token,expiry=excluded.expiry`,
		account.Subject, account.ClientID, account.ClientSecret, account.Token.Access, account.Token.Refresh, googleTokenExpiry(account.Token))
	return err
}

func DeleteUnusedGoogleContactAccount(ctx context.Context, tx *sql.Tx, subject string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM google_contact_accounts WHERE subject=?
		AND NOT EXISTS(SELECT 1 FROM contact_connections WHERE google_account=?)`, subject, subject)
	return err
}
