// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

func workspaceSyncForm(form url.Values, accounts []config.Account, settings store.WorkspaceSyncSettings) (store.WorkspaceSyncSettings, bool, error) {
	changed := false
	read := func(key string, interval *int) error {
		if !form.Has(key) {
			return nil
		}
		minutes := 0
		if raw := strings.TrimSpace(form.Get(key)); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || !store.ValidWorkspaceSyncMinutes(n) {
				return errors.New("enter a positive whole number of minutes for Calendar and People, or leave the field blank")
			}
			minutes = n
		}
		changed = changed || *interval != minutes
		*interval = minutes
		return nil
	}
	applyFrequency := func(suffix string, frequency *store.WorkspaceSyncFrequency) error {
		if err := read("calendar_sync_interval_min"+suffix, &frequency.Calendar); err != nil {
			return err
		}
		return read("people_sync_interval_min"+suffix, &frequency.People)
	}
	if err := applyFrequency("", &settings.Default); err != nil {
		return settings, false, err
	}
	if settings.Accounts == nil {
		settings.Accounts = make(map[string]store.WorkspaceSyncFrequency)
	}
	for _, account := range accounts {
		frequency := settings.Accounts[account.Name]
		if err := applyFrequency(":"+account.Name, &frequency); err != nil {
			return settings, false, err
		}
		if frequency == (store.WorkspaceSyncFrequency{}) {
			delete(settings.Accounts, account.Name)
		} else {
			settings.Accounts[account.Name] = frequency
		}
	}
	return settings, changed, nil
}
