// SPDX-License-Identifier: AGPL-3.0-only
package contacts

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/dav"
	"github.com/mattmezza/mimux/internal/store"
)

var (
	ErrGoogleReauthorize = errors.New("authorization for Google Contacts expired")
	ErrGoogleAccount     = errors.New("choose the Google Account already connected to these address books")
)

const GoogleCredentialsHelp = "Reconnect Google Contacts to resume syncing this address book."

func GoogleOAuthConfig(clientID, clientSecret, redirectURL string) *oauth2.Config {
	return &oauth2.Config{
		ClientID: clientID, ClientSecret: clientSecret, RedirectURL: redirectURL,
		Endpoint: auth.GoogleOAuthEndpoint(),
		Scopes:   []string{"openid", "email", "https://www.googleapis.com/auth/carddav"},
	}
}

// AuthorizeGoogle holds the authorization in the setup until the user chooses
// address books. Reconnecting must use the same verified Google subject.
func (s *Service) AuthorizeGoogle(ctx context.Context, cfg *oauth2.Config, code, verifier, expectedSubject string) (ConnectionConfig, error) {
	profile, token, err := auth.ExchangeGoogleIdentity(ctx, cfg, code, verifier)
	if err != nil {
		return ConnectionConfig{}, err
	}
	if expectedSubject != "" && profile.Subject != expectedSubject {
		return ConnectionConfig{}, ErrGoogleAccount
	}
	address, err := mail.ParseAddress(profile.Email)
	if err != nil || address.Address == "" || len(address.Address) > 512 {
		return ConnectionConfig{}, errors.New("could not verify an email address for Google Contacts")
	}
	if token.RefreshToken == "" {
		saved, err := s.store.GoogleContactAccount(ctx, profile.Subject)
		if err != nil || saved.ClientID != cfg.ClientID || saved.ClientSecret != cfg.ClientSecret || saved.Token.Refresh == "" {
			return ConnectionConfig{}, errors.New("offline Google Contacts access was not granted")
		}
		token.RefreshToken = saved.Token.Refresh
	}
	account := store.GoogleContactAccount{Subject: profile.Subject, ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, Token: storedGoogleToken(token)}
	username := strings.ToLower(address.Address)
	name := username
	if len(name) > 120 {
		name = "Google Contacts"
	}
	return ConnectionConfig{
		Name: name, URL: store.GoogleCardDAVEndpoint, Username: username,
		googleAccount: profile.Subject, google: &account,
	}, nil
}

func (s *Service) GoogleAuthorization(ctx context.Context, id int64) (store.GoogleContactAccount, string, error) {
	connection, err := s.connection(ctx, id)
	if err != nil {
		return store.GoogleContactAccount{}, "", err
	}
	if connection.googleAccount == "" || connection.URL != store.GoogleCardDAVEndpoint {
		return store.GoogleContactAccount{}, "", ErrInvalid
	}
	saved, err := s.store.GoogleContactAccount(ctx, connection.googleAccount)
	if errors.Is(err, sql.ErrNoRows) {
		saved.Subject = connection.googleAccount
		err = nil // A portable backup preserves the identity, not its grant.
	}
	return saved, connection.Username, err
}

func (s *Service) ReauthorizeGoogle(ctx context.Context, id int64, input ConnectionConfig) error {
	if input.google == nil {
		return ErrInvalid
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	connection, err := s.connection(ctx, id)
	if err != nil {
		return err
	}
	if connection.googleAccount != input.googleAccount || connection.URL != input.URL {
		return ErrGoogleAccount
	}
	connection.google = input.google
	remote, err := s.remoteConnection(connection.ConnectionConfig)
	if err != nil {
		return err
	}
	books, err := remote.discover(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := store.SaveGoogleContactAccount(ctx, tx, *input.google); err != nil {
		return err
	}
	if _, err := registerBooks(ctx, tx, connection, books, nil); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE contact_books SET sync_error='' WHERE connection_id=? AND sync_error=?",
		id, GoogleCredentialsHelp); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.ScheduleRefresh()
	return nil
}

func storedGoogleToken(token *oauth2.Token) store.StoredToken {
	return store.StoredToken{Access: token.AccessToken, Refresh: token.RefreshToken, Expiry: token.Expiry.Truncate(time.Second)}
}

func (s *Service) googleRemote(cfg ConnectionConfig) (remoteBookClient, error) {
	if cfg.URL != store.GoogleCardDAVEndpoint || cfg.Password != "" || cfg.mailAccount != "" {
		return remoteBookClient{}, ErrInvalid
	}
	transport, err := dav.NewBearerClient(cfg.URL, func(ctx context.Context) (string, error) {
		if cfg.google != nil {
			return cfg.google.Token.Access, nil
		}
		return s.googleAccessToken(ctx, cfg.googleAccount)
	})
	if err != nil {
		return remoteBookClient{}, err
	}
	return remoteBookClient{transport: transport, google: true}, nil
}

// All live contact mutations and syncs hold mutations while this runs, so
// refreshing and persisting rotating tokens is serialized with reconnects.
func (s *Service) googleAccessToken(ctx context.Context, subject string) (string, error) {
	account, err := s.store.GoogleContactAccount(ctx, subject)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && account.Token.Refresh == "") {
		return "", ErrGoogleReauthorize
	}
	if err != nil {
		return "", errors.New("could not load Google Contacts authorization")
	}
	if account.Token.Access != "" && account.Token.Expiry.After(time.Now().Add(time.Minute)) {
		return account.Token.Access, nil
	}
	cfg := GoogleOAuthConfig(account.ClientID, account.ClientSecret, "")
	ctx = context.WithValue(ctx, oauth2.HTTPClient, auth.GoogleOAuthClient())
	token, err := cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: account.Token.Refresh}).Token()
	// Once Google responds, persist any token rotation even if the caller disconnects.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err != nil {
		var provider *oauth2.RetrieveError
		if errors.As(err, &provider) {
			switch provider.ErrorCode {
			case "invalid_grant":
				_, _ = s.db.ExecContext(saveCtx, "UPDATE google_contact_accounts SET access_token='',refresh_token='',expiry=0 WHERE subject=?", subject)
				return "", ErrGoogleReauthorize
			case "invalid_client", "unauthorized_client":
				return "", ErrGoogleReauthorize
			}
		}
		return "", errors.New("could not refresh Google Contacts authorization")
	}
	if token.AccessToken == "" || token.RefreshToken == "" || token.Expiry.IsZero() {
		return "", errors.New("invalid Google Contacts token")
	}
	saved := storedGoogleToken(token)
	_, err = s.db.ExecContext(saveCtx, "UPDATE google_contact_accounts SET access_token=?,refresh_token=?,expiry=? WHERE subject=?",
		saved.Access, saved.Refresh, saved.Expiry.Unix(), subject)
	if err != nil {
		return "", errors.New("could not save Google Contacts authorization")
	}
	return token.AccessToken, nil
}
