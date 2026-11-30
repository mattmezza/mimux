// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"context"
	"encoding/json"
	"strconv"
	"time"
)

const workspaceSyncSetting = "workspace_sync_intervals"

type WorkspaceSyncFrequency struct {
	Calendar int `json:"calendar,omitempty"`
	People   int `json:"people,omitempty"`
}

type WorkspaceSyncSettings struct {
	Default  WorkspaceSyncFrequency            `json:"default"`
	Accounts map[string]WorkspaceSyncFrequency `json:"accounts,omitempty"`
}

func ValidWorkspaceSyncMinutes(n int) bool { return n >= 1 && n <= int((1<<63-1)/time.Minute) }

func (s *Store) WorkspaceSyncSettings() WorkspaceSyncSettings {
	if raw, ok := s.Setting(workspaceSyncSetting); ok {
		var settings WorkspaceSyncSettings
		if json.Unmarshal([]byte(raw), &settings) == nil {
			return settings
		}
	}
	// Preserve the established polling interval for existing workspaces.
	return WorkspaceSyncSettings{Default: WorkspaceSyncFrequency{Calendar: 2, People: 5}}
}

func (s *Store) SaveWorkspaceSyncSettings(settings WorkspaceSyncSettings) error {
	encoded, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	return s.SetSetting(workspaceSyncSetting, string(encoded))
}

// WorkspaceSyncIntervals resolves the current workspace and per-account
// settings against the persisted Mail cadence, without loading credentials.
func (s *Store) WorkspaceSyncIntervals(ctx context.Context, workspace string) (func(string) time.Duration, error) {
	settings := s.WorkspaceSyncSettings()
	mailDefault := defaultPrefs().SyncIntervalMin
	if value, ok := s.Setting("sync_interval_min"); ok {
		if interval, err := strconv.Atoi(value); err == nil && ValidWorkspaceSyncMinutes(interval) {
			mailDefault = interval
		}
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT name,sync_interval_min FROM accounts WHERE sync_interval_min IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	mailOverrides := make(map[string]int)
	for rows.Next() {
		var account string
		var interval int
		if err := rows.Scan(&account, &interval); err != nil {
			return nil, err
		}
		mailOverrides[account] = interval
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	workspaceInterval := func(frequency WorkspaceSyncFrequency) int {
		if workspace == "calendar" {
			return frequency.Calendar
		}
		return frequency.People
	}
	return func(account string) time.Duration {
		for _, interval := range [...]int{workspaceInterval(settings.Accounts[account]), workspaceInterval(settings.Default), mailOverrides[account], mailDefault} {
			if ValidWorkspaceSyncMinutes(interval) {
				return time.Duration(interval) * time.Minute
			}
		}
		return time.Minute
	}, nil
}
