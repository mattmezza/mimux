// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/config"
)

func TestWorkspaceSyncCadenceDefaultsOverridesAndRestore(t *testing.T) {
	s := open(t)
	account := config.Account{Name: "work", Email: "work@example.test", Provider: "purelymail", Password: "fixture"}
	if err := s.UpsertAccount(account); err != nil {
		t.Fatal(err)
	}
	if prefs := s.WorkspaceSyncSettings(); prefs.Default.Calendar != 2 || prefs.Default.People != 5 {
		t.Fatalf("existing workspace cadence = %+v", prefs.Default)
	}
	mailInterval := 11
	if err := s.SetAccountSyncOverrides(account.Name, &mailInterval, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("sync_interval_min", "8"); err != nil {
		t.Fatal(err)
	}
	prefs := WorkspaceSyncSettings{
		Default:  WorkspaceSyncFrequency{Calendar: 9},
		Accounts: map[string]WorkspaceSyncFrequency{account.Name: {Calendar: 4}},
	}
	if err := s.SaveWorkspaceSyncSettings(prefs); err != nil {
		t.Fatal(err)
	}
	backup, err := s.Export()
	if err != nil {
		t.Fatal(err)
	}
	restored := open(t)
	if _, err := restored.Import(backup); err != nil {
		t.Fatal(err)
	}
	for _, db := range []*Store{s, restored} {
		for _, tc := range []struct {
			area, account string
			minutes       time.Duration
		}{
			{"calendar", "work", 4}, {"calendar", "", 9}, {"people", "work", 11}, {"people", "", 8},
		} {
			interval, err := db.WorkspaceSyncIntervals(t.Context(), tc.area)
			if err != nil {
				t.Fatal(err)
			}
			if got := interval(tc.account); got != tc.minutes*time.Minute {
				t.Errorf("%s %q cadence = %s, want %d minutes", tc.area, tc.account, got, tc.minutes)
			}
		}
	}
}
