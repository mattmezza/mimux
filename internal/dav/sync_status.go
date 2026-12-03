// SPDX-License-Identifier: AGPL-3.0-only
package dav

import (
	"sync"
	"time"
)

// SyncAccount is the status of a connected account and its collections.
type SyncAccount struct {
	ID          int64
	Name        string
	MailAccount string
	Google      bool
	Server      string
	Login       string
	Collections []SyncCollection
}

type SyncCollection struct {
	ID         int64
	Name       string
	LastSynced time.Time
	Error      string
	Syncing    bool
}

// SyncActivity counts in-flight syncs so overlapping requests cannot clear a
// collection's syncing status before all of them finish.
type SyncActivity struct {
	mu     sync.Mutex
	active map[int64]int
}

func (s *SyncActivity) Begin(id int64) func() {
	s.mu.Lock()
	if s.active == nil {
		s.active = make(map[int64]int)
	}
	s.active[id]++
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.active[id]--
		if s.active[id] == 0 {
			delete(s.active, id)
		}
	}
}

func (s *SyncActivity) Active(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active[id] > 0
}
