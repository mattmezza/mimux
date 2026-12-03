// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"context"
	"database/sql"
	"time"
)

// GoogleCalDAVOrigin identifies connection records that can use Google credentials.
const GoogleCalDAVOrigin = "https://apidata.googleusercontent.com"

type GoogleCalendarAccount struct {
	Subject, ClientID, ClientSecret string
	Token                           StoredToken
}

func (s *Store) GoogleCalendarAccount(ctx context.Context, subject string) (GoogleCalendarAccount, error) {
	var account GoogleCalendarAccount
	var expiry int64
	err := s.DB.QueryRowContext(ctx, `SELECT subject,client_id,client_secret,access_token,refresh_token,expiry
		FROM google_calendar_accounts WHERE subject=?`, subject).Scan(&account.Subject, &account.ClientID,
		&account.ClientSecret, &account.Token.Access, &account.Token.Refresh, &expiry)
	if expiry != 0 {
		account.Token.Expiry = time.Unix(expiry, 0)
	}
	return account, err
}

func SaveGoogleCalendarAccount(ctx context.Context, tx *sql.Tx, account GoogleCalendarAccount) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO google_calendar_accounts
		(subject,client_id,client_secret,access_token,refresh_token,expiry) VALUES(?,?,?,?,?,?)
		ON CONFLICT(subject) DO UPDATE SET client_id=excluded.client_id,client_secret=excluded.client_secret,
		access_token=excluded.access_token,refresh_token=excluded.refresh_token,expiry=excluded.expiry`,
		account.Subject, account.ClientID, account.ClientSecret, account.Token.Access, account.Token.Refresh,
		googleTokenExpiry(account.Token))
	return err
}

// UpdateGoogleCalendarToken prevents a refresh that started before the user
// reauthorized from replacing the newer credentials.
func (s *Store) UpdateGoogleCalendarToken(ctx context.Context, account GoogleCalendarAccount, token StoredToken) (bool, error) {
	result, err := s.DB.ExecContext(ctx, `UPDATE google_calendar_accounts SET access_token=?,refresh_token=?,expiry=?
		WHERE subject=? AND client_id=? AND client_secret=? AND access_token=? AND refresh_token=? AND expiry=?`,
		token.Access, token.Refresh, googleTokenExpiry(token), account.Subject, account.ClientID, account.ClientSecret,
		account.Token.Access, account.Token.Refresh, googleTokenExpiry(account.Token))
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func DeleteUnusedGoogleCalendarAccount(ctx context.Context, tx *sql.Tx, subject string) error {
	if subject == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM google_calendar_accounts WHERE subject=?
		AND NOT EXISTS (SELECT 1 FROM calendar_sources WHERE google_account=?)`, subject, subject)
	return err
}
func googleTokenExpiry(token StoredToken) int64 {
	if token.Expiry.IsZero() {
		return 0
	}
	return token.Expiry.Unix()
}
