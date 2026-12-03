// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"net/url"

	"github.com/mattmezza/mimux/internal/dav"
)

func (s *Service) SyncAccounts(ctx context.Context) ([]dav.SyncAccount, error) {
	sources, err := s.sources(ctx)
	if err != nil {
		return nil, err
	}
	type connectionKey struct {
		endpoint, identity string
		subscriptionID     int64
	}
	var accounts []dav.SyncAccount
	byConnection := make(map[connectionKey]int)
	for _, src := range sources {
		if src.Kind == "local" {
			continue
		}
		key := connectionKey{endpoint: src.endpoint, identity: src.username}
		if src.Kind != "caldav" {
			key.subscriptionID = src.ID
		} else if src.ConnectionAccount != "" {
			key.identity = src.ConnectionAccount
		}
		i, ok := byConnection[key]
		if !ok {
			i = len(accounts)
			byConnection[key] = i
			account := dav.SyncAccount{ID: src.ID, Name: src.Name, MailAccount: src.ConnectionAccount, Google: src.GoogleCalendar, Login: src.username}
			if endpoint, err := url.Parse(src.endpoint); err == nil {
				account.Server = endpoint.Host
			}
			accounts = append(accounts, account)
		}
		accounts[i].Collections = append(accounts[i].Collections, dav.SyncCollection{
			ID: src.ID, Name: src.Name, LastSynced: src.LastSynced, Error: src.SyncError, Syncing: s.syncing.Active(src.ID),
		})
	}
	return accounts, nil
}
