// SPDX-License-Identifier: AGPL-3.0-only
package mail

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/emersion/go-sasl"
	"golang.org/x/oauth2"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

// ErrNoToken means the account needs the user to grant offline access.
var ErrNoToken = errors.New("OAuth authorization needed")

// --- XOAUTH2 SASL client ---
//
// Gmail and Zoho want AUTH XOAUTH2, whose initial response is the literal
// "user=<email>\x01auth=Bearer <token>\x01\x01" (base64-encoded by the
// transport). go-sasl only ships OAUTHBEARER (RFC 7628), a different wire
// format, so we implement the ~15-line XOAUTH2 client by hand.
type xoauth2Client struct {
	username, token string
}

func newXOAUTH2Client(username, token string) sasl.Client {
	return &xoauth2Client{username: username, token: token}
}

func (c *xoauth2Client) Start() (mech string, ir []byte, err error) {
	return "XOAUTH2", xoauth2InitialResponse(c.username, c.token), nil
}

func (c *xoauth2Client) Next(challenge []byte) ([]byte, error) {
	// A challenge here means the server rejected the token and sent a base64
	// JSON error; per the spec the client sends an empty response, but returning
	// the error surfaces the reason.
	return nil, fmt.Errorf("xoauth2: %s", strings.TrimSpace(string(challenge)))
}

func xoauth2InitialResponse(username, token string) []byte {
	return []byte("user=" + username + "\x01auth=Bearer " + token + "\x01\x01")
}

// --- OAuth2 provider config + token sourcing ---

// OAuthConfig builds the provider's oauth2.Config for an account. It is
// exported so the HTTP layer can drive the consent/callback flow.
func OAuthConfig(cfg config.Account, baseURL string) (*oauth2.Config, error) {
	c := &oauth2.Config{
		ClientID:     cfg.OAuth2ClientID,
		ClientSecret: cfg.OAuth2ClientSecret,
		RedirectURL:  strings.TrimRight(baseURL, "/") + "/oauth/callback",
	}
	switch cfg.Provider {
	case "gmail":
		c.Endpoint = auth.GoogleOAuthEndpoint()
		c.Scopes = []string{"https://mail.google.com/"}
	case "zoho":
		// Zoho is region-specific; .com is the default. See README OAuth setup.
		c.Endpoint = oauth2.Endpoint{
			AuthURL:  "https://accounts.zoho.com/oauth/v2/auth",
			TokenURL: "https://accounts.zoho.com/oauth/v2/token",
		}
		c.Scopes = []string{"ZohoMail.accounts.READ", "ZohoMail.messages.ALL"}
	default:
		return nil, fmt.Errorf("oauth2 not supported for provider %q", cfg.Provider)
	}
	return c, nil
}

// accessToken returns a currently-valid access token for an oauth2 account,
// refreshing and persisting it as needed.
func (m *Manager) accessToken(ctx context.Context, accountName string) (string, error) {
	a := m.account(accountName)
	if a == nil {
		return "", fmt.Errorf("unknown account %q", accountName)
	}
	// IMAP, its warmer, and SMTP can all need a token at the same time.
	a.oauthRefresh.Lock()
	defer a.oauthRefresh.Unlock()
	oc, err := OAuthConfig(a.cfg, m.cfg.Server.BaseURL)
	if err != nil {
		return "", err
	}
	if a.cfg.Provider == "gmail" {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, auth.GoogleOAuthClient())
	}
	for m.account(accountName) == a {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		stored, err := m.st.GetToken(accountName)
		if err != nil {
			return "", err
		}
		if stored == nil {
			return "", ErrNoToken
		}
		current := &oauth2.Token{AccessToken: stored.Access, Expiry: stored.Expiry}
		if current.Valid() && (a.cfg.Provider != "gmail" || !current.Expiry.IsZero()) {
			return current.AccessToken, nil
		}
		if stored.Refresh == "" {
			return "", ErrNoToken
		}

		next, refreshErr := refreshMailToken(ctx, oc, stored.Refresh)
		if refreshErr != nil && !errors.Is(refreshErr, ErrNoToken) {
			return "", refreshErr
		}
		// Commit any rotation even if the request was cancelled after the
		// provider issued the new refresh token.
		updated, err := m.st.UpdateToken(accountName, *stored, next)
		if err != nil {
			return "", fmt.Errorf("save OAuth token: %w", err)
		}
		if updated {
			return next.Access, refreshErr
		}
	}
	return "", errors.New("mail account changed during OAuth refresh")
}

func refreshMailToken(ctx context.Context, cfg *oauth2.Config, refresh string) (store.StoredToken, error) {
	fresh, err := cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: refresh}).Token()
	if err != nil {
		var provider *oauth2.RetrieveError
		if errors.As(err, &provider) {
			if provider.ErrorCode == "invalid_grant" && provider.Response.StatusCode == http.StatusBadRequest {
				return store.StoredToken{}, ErrNoToken
			}
			return store.StoredToken{}, fmt.Errorf("OAuth refresh failed (HTTP %d)", provider.Response.StatusCode)
		}
		return store.StoredToken{}, fmt.Errorf("OAuth refresh: %w", err)
	}
	return store.StoredToken{Access: fresh.AccessToken, Refresh: fresh.RefreshToken, Expiry: fresh.Expiry}, nil
}
