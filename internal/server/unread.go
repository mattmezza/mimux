// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"encoding/json"
	"net/http"
	"strconv"
)

type unreadCounts struct {
	Inbox   int           `json:"inbox"`
	Folders map[int64]int `json:"folders"`
}

// handleUnread serves both the plain inbox total and the counts for live badges.
func (s *Server) handleUnread(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Vary", "Accept")
	if r.Header.Get("Accept") == "application/json" {
		inbox, folders, err := s.store.UnreadCounts()
		if err != nil {
			http.Error(w, "Could not load unread counts.", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(unreadCounts{Inbox: inbox, Folders: folders})
		return
	}
	n, err := s.store.TotalInboxUnread()
	if err != nil {
		http.Error(w, "Could not load unread counts.", http.StatusInternalServerError)
		return
	}
	_, _ = w.Write([]byte(strconv.Itoa(n)))
}
