// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/dav"
	"github.com/mattmezza/mimux/internal/store"
)

var (
	ErrGoogleReauthorize = errors.New("authorization for Google Calendar expired")
	ErrGoogleAccount     = errors.New("choose the Google Account already connected to these calendars")
)

func GoogleOAuthConfig(clientID, clientSecret, redirectURL string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURL:  redirectURL,
		Endpoint:     auth.GoogleOAuthEndpoint(),
		Scopes:       []string{"openid", "email", "https://www.googleapis.com/auth/calendar"},
	}
}

func googleHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func storedGoogleToken(token *oauth2.Token) store.StoredToken {
	return store.StoredToken{Access: token.AccessToken, Refresh: token.RefreshToken, Expiry: token.Expiry.Truncate(time.Second)}
}

// AuthorizeGoogle builds a setup from the verified Google identity. Credentials
// are retained only in the setup ticket until the user connects a calendar.
func (s *Service) AuthorizeGoogle(ctx context.Context, cfg *oauth2.Config, code, verifier, expectedSubject string) (Setup, error) {
	client := googleHTTPClient()
	ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
	token, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil || token.AccessToken == "" || token.Expiry.IsZero() {
		return Setup{}, errors.New("could not exchange the Google authorization code")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://openidconnect.googleapis.com/v1/userinfo", nil)
	if err != nil {
		return Setup{}, err
	}
	token.SetAuthHeader(req)
	resp, err := client.Do(req)
	if err != nil {
		return Setup{}, errors.New("could not verify the Google Account")
	}
	defer func() { _ = resp.Body.Close() }()
	var profile struct {
		Subject  string `json:"sub"`
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
	}
	const maxProfileSize = 16 << 10
	if resp.StatusCode != http.StatusOK || json.NewDecoder(http.MaxBytesReader(nil, resp.Body, maxProfileSize)).Decode(&profile) != nil ||
		profile.Subject == "" || len(profile.Subject) > 255 || !profile.Verified {
		return Setup{}, errors.New("could not verify the Google Account")
	}
	if expectedSubject != "" && profile.Subject != expectedSubject {
		return Setup{}, ErrGoogleAccount
	}
	address := mailbox(profile.Email)
	if address == "" || strings.ContainsAny(address, "/?#%") {
		return Setup{}, errors.New("no usable Google calendar address was returned")
	}
	if token.RefreshToken == "" {
		existing, err := s.store.GoogleCalendarAccount(ctx, profile.Subject)
		if err != nil || existing.ClientID != cfg.ClientID || existing.ClientSecret != cfg.ClientSecret || existing.Token.Refresh == "" {
			return Setup{}, errors.New("offline Google Calendar access was not granted")
		}
		token.RefreshToken = existing.Token.Refresh
	}
	account := store.GoogleCalendarAccount{Subject: profile.Subject, ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, Token: storedGoogleToken(token)}
	return Setup{Kind: "caldav", URL: store.GoogleCalDAVOrigin, Username: address, google: &account}, nil
}

// GoogleCalendarAuthorization returns the saved credentials for reconnecting an
// existing source. The credentials are used on the server and stay out of HTML.
func (s *Service) GoogleCalendarAuthorization(ctx context.Context, id int64) (store.GoogleCalendarAccount, string, error) {
	src, err := s.source(ctx, id)
	if err != nil {
		return store.GoogleCalendarAccount{}, "", err
	}
	if src.googleAccount == "" {
		return store.GoogleCalendarAccount{}, "", ErrInvalid
	}
	credentials, err := s.store.GoogleCalendarAccount(ctx, src.googleAccount)
	return credentials, src.username, err
}

func saveGoogleAuthorization(ctx context.Context, tx *sql.Tx, account store.GoogleCalendarAccount) error {
	if err := store.SaveGoogleCalendarAccount(ctx, tx, account); err != nil {
		return err
	}
	// Invalidate any in-flight sync for the previous credentials.
	_, err := tx.ExecContext(ctx, "UPDATE calendar_sources SET generation=generation+1,sync_error='' WHERE google_account=?", account.Subject)
	return err
}

func (s *Service) ReauthorizeGoogle(ctx context.Context, input Setup) error {
	if input.google == nil {
		return ErrInvalid
	}
	if _, err := s.Preview(ctx, input); err != nil {
		return err
	}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var present int
	err = tx.QueryRowContext(ctx, "SELECT 1 FROM calendar_sources WHERE google_account=? LIMIT 1", input.google.Subject).Scan(&present)
	if err != nil {
		return err
	}
	if err := saveGoogleAuthorization(ctx, tx, *input.google); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.ScheduleRefresh()
	return nil
}

func (s *Service) googleAccessToken(ctx context.Context, subject string) (string, error) {
	account, err := s.store.GoogleCalendarAccount(ctx, subject)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrGoogleReauthorize
	}
	if err != nil {
		return "", errors.New("could not load Google Calendar authorization")
	}
	if account.Token.Access != "" && account.Token.Expiry.After(time.Now().Add(time.Minute)) {
		return account.Token.Access, nil
	}

	// Recheck under a separate lock so simultaneous DAV requests share a
	// refresh, including when Google rotates the refresh token.
	s.googleRefresh.Lock()
	defer s.googleRefresh.Unlock()
	account, err = s.store.GoogleCalendarAccount(ctx, subject)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrGoogleReauthorize
	}
	if err != nil {
		return "", errors.New("could not load Google Calendar authorization")
	}
	if account.Token.Refresh == "" {
		return "", ErrGoogleReauthorize
	}
	cfg := GoogleOAuthConfig(account.ClientID, account.ClientSecret, "")
	current := &oauth2.Token{AccessToken: account.Token.Access, RefreshToken: account.Token.Refresh, Expiry: account.Token.Expiry}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, googleHTTPClient())
	fresh, err := oauth2.ReuseTokenSourceWithExpiry(current, cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: current.RefreshToken}), time.Minute).Token()
	if err != nil {
		var provider *oauth2.RetrieveError
		if errors.As(err, &provider) {
			switch provider.ErrorCode {
			case "invalid_grant":
				// A later consent response cannot reuse a revoked refresh token.
				_, _ = s.store.UpdateGoogleCalendarToken(ctx, account, store.StoredToken{})
				return "", ErrGoogleReauthorize
			case "invalid_client", "unauthorized_client":
				return "", ErrGoogleReauthorize
			}
		}
		return "", errors.New("could not refresh Google Calendar authorization")
	}
	if fresh == current {
		return current.AccessToken, nil
	}
	if fresh.AccessToken == "" || fresh.RefreshToken == "" || fresh.Expiry.IsZero() {
		return "", errors.New("invalid Google Calendar token")
	}
	updated, err := s.store.UpdateGoogleCalendarToken(ctx, account, storedGoogleToken(fresh))
	if err != nil {
		return "", errors.New("could not save Google Calendar authorization")
	}
	if !updated {
		account, err = s.store.GoogleCalendarAccount(ctx, subject)
		if err != nil {
			return "", ErrGoogleReauthorize
		}
		return account.Token.Access, nil
	}
	return fresh.AccessToken, nil
}

func googleDAVClient(endpoint string, token func(context.Context) (string, error)) (*dav.Client, error) {
	if endpoint != store.GoogleCalDAVOrigin {
		return nil, ErrInvalid
	}
	return dav.NewBearerClient(endpoint, token)
}

func discoverGoogle(ctx context.Context, input Setup) (discovery, error) {
	client, err := googleDAVClient(input.URL, func(context.Context) (string, error) {
		return input.google.Token.Access, nil
	})
	if err != nil {
		return discovery{}, err
	}
	principal := "/caldav/v2/" + url.PathEscape(input.Username) + "/user"
	const homeProps = `<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:prop><C:calendar-home-set/><C:calendar-user-address-set/></D:prop></D:propfind>`
	principals, err := readDAVProperties(ctx, client, principal, "0", homeProps)
	if err != nil {
		return discovery{}, err
	}
	profile := readCollectionInfo(principals)
	addresses := profile.addresses
	if addresses == "" {
		addresses = input.Username
	}
	d := discovery{client: client, addresses: addresses}
	seen := make(map[string]bool)
	for _, home := range profile.homes {
		collections, err := readDAVProperties(ctx, client, home, "1", collectionProps)
		if err != nil {
			return discovery{}, err
		}
		for _, item := range collections {
			info := readCollectionInfo([]davProperties{item})
			if !info.calendar || info.href == "" {
				continue
			}
			target, err := client.Resolve(info.href)
			if err != nil {
				continue
			}
			location, err := url.Parse(target)
			if err != nil || location.RawQuery != "" || !strings.HasPrefix(location.Path, "/caldav/v2/") {
				continue
			}
			path := location.EscapedPath()
			if seen[path] {
				continue
			}
			seen[path] = true
			if info.name == "" {
				info.name = "Google Calendar"
			}
			d.calendars = append(d.calendars, DiscoveredCalendar{info.name, path, info.writable})
		}
	}
	if len(d.calendars) == 0 {
		return discovery{}, errors.New("no calendars were returned by Google")
	}
	d.auto = autoScheduling(ctx, client, d.calendars[0].Path)
	return d, nil
}
