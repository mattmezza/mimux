// SPDX-License-Identifier: AGPL-3.0-only
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"golang.org/x/oauth2"
)

func GoogleOAuthEndpoint() oauth2.Endpoint {
	return oauth2.Endpoint{
		AuthURL:   "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:  "https://oauth2.googleapis.com/token",
		AuthStyle: oauth2.AuthStyleInParams,
	}
}

type GoogleProfile struct {
	Subject  string `json:"sub"`
	Email    string `json:"email"`
	Verified bool   `json:"email_verified"`
}

// GoogleOAuthClient uses a fixed endpoint without following redirects that
// could expose the OAuth code, client credentials or access token.
func GoogleOAuthClient() *http.Client {
	return &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func ExchangeGoogleIdentity(ctx context.Context, cfg *oauth2.Config, code, verifier string) (GoogleProfile, *oauth2.Token, error) {
	client := GoogleOAuthClient()
	ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
	token, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil || token.AccessToken == "" || token.Expiry.IsZero() {
		return GoogleProfile{}, nil, errors.New("could not exchange the Google authorization code")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://openidconnect.googleapis.com/v1/userinfo", nil)
	if err != nil {
		return GoogleProfile{}, nil, err
	}
	token.SetAuthHeader(req)
	resp, err := client.Do(req)
	if err != nil {
		return GoogleProfile{}, nil, errors.New("could not verify the Google Account")
	}
	defer func() { _ = resp.Body.Close() }()
	var profile GoogleProfile
	const maxProfileSize = 16 << 10
	if resp.StatusCode != http.StatusOK || json.NewDecoder(http.MaxBytesReader(nil, resp.Body, maxProfileSize)).Decode(&profile) != nil ||
		profile.Subject == "" || len(profile.Subject) > 255 || !profile.Verified {
		return GoogleProfile{}, nil, errors.New("could not verify the Google Account")
	}
	return profile, token, nil
}
