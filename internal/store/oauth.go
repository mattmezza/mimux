// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"database/sql"
	"time"
)

// StoredToken is a persisted OAuth2 token. It is intentionally decoupled from
// golang.org/x/oauth2 so the store layer stays dependency-free; the mail layer
// converts to/from oauth2.Token.
type StoredToken struct {
	Access  string
	Refresh string
	Expiry  time.Time // zero = unknown
}

// SaveToken upserts the OAuth2 token for an account. A blank refresh token
// (providers only return it on first consent) does not overwrite a stored one.
func (s *Store) SaveToken(account string, t StoredToken) error {
	_, err := s.DB.Exec(`
		INSERT INTO oauth_tokens (account, access_token, refresh_token, expiry, updated_at)
		VALUES (?, ?, ?, ?, datetime('now'))
		ON CONFLICT(account) DO UPDATE SET
			access_token = excluded.access_token,
			refresh_token = CASE WHEN excluded.refresh_token = '' THEN oauth_tokens.refresh_token ELSE excluded.refresh_token END,
			expiry = excluded.expiry,
			updated_at = datetime('now')`,
		account, t.Access, t.Refresh, mailTokenExpiry(t))
	return err
}

// UpdateToken replaces the token only if it still matches the one used for
// the refresh. A reconnect or account removal may have happened in the meantime.
func (s *Store) UpdateToken(account string, previous, next StoredToken) (bool, error) {
	result, err := s.DB.Exec(`UPDATE oauth_tokens SET access_token=?, refresh_token=?, expiry=?, updated_at=datetime('now')
		WHERE account=? AND access_token=? AND refresh_token=?`,
		next.Access, next.Refresh, mailTokenExpiry(next), account, previous.Access, previous.Refresh)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func mailTokenExpiry(t StoredToken) string {
	if t.Expiry.IsZero() {
		return ""
	}
	return t.Expiry.UTC().Format(time.RFC3339)
}

// GetToken returns the stored token for an account, or nil if none.
func (s *Store) GetToken(account string) (*StoredToken, error) {
	var t StoredToken
	var expiry string
	err := s.DB.QueryRow(`SELECT access_token, refresh_token, expiry FROM oauth_tokens WHERE account = ?`, account).
		Scan(&t.Access, &t.Refresh, &expiry)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if expiry != "" {
		t.Expiry, _ = time.Parse(time.RFC3339, expiry)
	}
	return &t, nil
}
