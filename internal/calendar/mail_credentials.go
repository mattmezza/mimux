// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"fmt"
	"strings"

	"github.com/mattmezza/mimux/internal/dav"
)

// SetupFromMailAccount builds a discovery input without retaining the mail
// password in the discovery ticket or copying it into the calendar source.
func (s *Service) SetupFromMailAccount(name string) (Setup, error) {
	account, err := s.store.GetAccount(name)
	if err != nil {
		return Setup{}, err
	}
	if account == nil {
		return Setup{}, ErrNotFound
	}
	endpoint := account.CalDAVEndpoint()
	if endpoint == "" {
		return Setup{}, fmt.Errorf("%w: this Mail account needs a separate calendar connection", ErrInvalid)
	}
	return Setup{Kind: "caldav", URL: endpoint, Username: strings.TrimSpace(account.Email), mailAccount: name}, nil
}

func (s *Service) mailCalendarPassword(name, endpoint, username string) string {
	account, err := s.store.GetAccount(name)
	if err != nil || account == nil || endpoint == "" || account.CalDAVEndpoint() != endpoint || strings.TrimSpace(account.Email) != username {
		return ""
	}
	return account.Password
}

func (s *Service) discoverCalendars(ctx context.Context, input Setup) (discovery, error) {
	if input.google != nil {
		return discoverGoogle(ctx, input)
	}
	if input.mailAccount != "" {
		input.Password = s.mailCalendarPassword(input.mailAccount, input.URL, input.Username)
		if input.Kind != "caldav" || input.Password == "" {
			return discovery{}, fmt.Errorf("%w: the Mail account changed, find its calendars again", ErrInvalid)
		}
	}
	return discover(ctx, input)
}

func (src source) davClient() (*dav.Client, error) {
	if src.googleAccount != "" {
		return googleDAVClient(src.endpoint, src.googleAccessToken)
	}
	if src.ConnectionAccount != "" && src.password == "" {
		return nil, fmt.Errorf("%w: reconnect the Mail account or set up the calendar manually", ErrReadOnly)
	}
	return dav.NewClient(src.endpoint, src.username, src.password)
}
