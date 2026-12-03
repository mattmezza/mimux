// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/mail"
	"slices"
	"strings"

	"github.com/mattmezza/mimux/internal/config"
)

type calendarSourceGroup struct {
	Label, Detail string
	Origin        workspaceMailOrigin
	HideLabel     bool
	Sources       []calendarSourceView
}

func calendarSourceGroups(sources []calendarSourceView, accounts []config.Account, origins workspaceOrigins) []calendarSourceGroup {
	groups := []calendarSourceGroup{{Label: "Local"}}
	mailGroups := make(map[string]int, len(accounts))
	for _, account := range accounts {
		mailGroups[account.Name] = len(groups)
		groups = append(groups, calendarSourceGroup{Label: account.DisplayLabel(), Origin: origins.accounts[account.Name]})
	}
	type connection struct {
		host, login string
		google      bool
	}
	standaloneGroups := make(map[connection]int)
	subscriptions := calendarSourceGroup{Label: "Subscriptions"}
	for _, source := range sources {
		switch {
		case source.Kind == "ics":
			subscriptions.Sources = append(subscriptions.Sources, source)
		case source.Origin.Account != "":
			index := mailGroups[source.Origin.Account]
			groups[index].Sources = append(groups[index].Sources, source)
		case source.ConnectionAccount != "":
			index, exists := mailGroups[source.ConnectionAccount]
			if !exists {
				index = len(groups)
				mailGroups[source.ConnectionAccount] = index
				groups = append(groups, calendarSourceGroup{Label: source.ConnectionAccount})
			}
			groups[index].Sources = append(groups[index].Sources, source)
		case source.Kind == "caldav":
			key := connection{source.ConnectionHost, source.ConnectionLogin, source.GoogleCalendar}
			index, exists := standaloneGroups[key]
			if !exists {
				index = len(groups)
				standaloneGroups[key] = index
				label := source.ConnectionHost
				if source.GoogleCalendar {
					label = "Google Calendar"
				} else if label == "" {
					label = "CalDAV"
				}
				detail := ""
				if address, err := mail.ParseAddress(source.ConnectionLogin); err == nil && address.Address == source.ConnectionLogin {
					detail = address.Address
				}
				groups = append(groups, calendarSourceGroup{Label: label, Detail: detail})
			}
			groups[index].Sources = append(groups[index].Sources, source)
		default:
			groups[0].Sources = append(groups[0].Sources, source)
		}
	}
	groups = append(groups, subscriptions)
	groups = slices.DeleteFunc(groups, func(group calendarSourceGroup) bool { return len(group.Sources) == 0 })
	for i := range groups {
		group := &groups[i]
		group.HideLabel = len(group.Sources) == 1 && group.Origin.Account == "" && group.Detail == "" && strings.EqualFold(group.Label, group.Sources[0].Name)
	}
	return groups
}
