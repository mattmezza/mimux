// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/url"
	"strings"
)

type workspaceMailOrigin struct {
	Account, Label, Color string
}

type workspaceProviderIdentity struct{ host, user string }

type workspaceOrigins struct {
	accounts map[string]workspaceMailOrigin
	provider map[workspaceProviderIdentity]workspaceMailOrigin
}

func (s *Server) workspaceOrigins(workspace string) workspaceOrigins {
	colors := s.store.AccountColors()
	origins := workspaceOrigins{make(map[string]workspaceMailOrigin), make(map[workspaceProviderIdentity]workspaceMailOrigin)}
	for _, account := range s.accounts() {
		color := colors[account.Name]
		if color == "" {
			color = "#6366f1"
		}
		origin := workspaceMailOrigin{account.Name, account.DisplayLabel(), color}
		origins.accounts[account.Name] = origin
		endpoint := account.CardDAVEndpoint()
		if workspace == "calendar" {
			endpoint = account.CalDAVEndpoint()
		}
		if u, err := url.Parse(endpoint); err == nil && u.Host != "" {
			key := workspaceProviderKey(u.Host, account.Email)
			if _, ambiguous := origins.provider[key]; ambiguous {
				origins.provider[key] = workspaceMailOrigin{}
			} else {
				origins.provider[key] = origin
			}
		}
	}
	return origins
}

func workspaceProviderKey(host, username string) workspaceProviderIdentity {
	host = strings.TrimSuffix(strings.ToLower(host), ":443")
	return workspaceProviderIdentity{host, strings.ToLower(strings.TrimSpace(username))}
}

func (o workspaceOrigins) find(account, host, username string) workspaceMailOrigin {
	if account != "" {
		return o.accounts[account]
	}
	return o.provider[workspaceProviderKey(host, username)]
}
