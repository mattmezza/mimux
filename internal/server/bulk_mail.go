// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mattmezza/mimux/internal/store"
)

type bulkTarget struct {
	ID       int64  `json:"id,string"`
	FolderID int64  `json:"folder,string"`
	Account  string `json:"account"`
	Key      string `json:"key"`
}

func bulkTargets(msgs []store.Message) string {
	targets := make([]bulkTarget, 0, len(msgs))
	for _, msg := range msgs {
		targets = append(targets, bulkTarget{ID: msg.ID, FolderID: msg.FolderID, Account: msg.Account, Key: msg.InstanceKey})
	}
	return toJSON(targets)
}

func (s *Server) handleBulkMail(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid message selection.", http.StatusBadRequest)
		return
	}
	targets := parseBulkTargets(w, r.PostForm["message"])
	if targets == nil {
		return
	}
	action := r.PostForm.Get("action")
	switch action {
	case "read", "unread":
		s.markBulkRead(w, targets, action == "read")
	case "delete", "archive", "spam", "move":
		s.moveBulk(w, targets, action, r.PostForm.Get("folder"))
	default:
		http.Error(w, "Unknown bulk action.", http.StatusBadRequest)
	}
}

func parseBulkTargets(w http.ResponseWriter, values []string) []store.MessageLocation {
	if len(values) == 0 {
		http.Error(w, "Select at least one message.", http.StatusBadRequest)
		return nil
	}
	targets := make([]store.MessageLocation, 0, len(values))
	seen := make(map[int64]store.MessageLocation, len(values))
	for _, value := range values {
		parts := strings.SplitN(value, ":", 3)
		if len(parts) != 3 {
			http.Error(w, "Invalid message selection.", http.StatusBadRequest)
			return nil
		}
		id, idErr := strconv.ParseInt(parts[0], 10, 64)
		folder, folderErr := strconv.ParseInt(parts[1], 10, 64)
		location := store.MessageLocation{ID: id, FolderID: folder, InstanceKey: parts[2]}
		previous, duplicate := seen[id]
		if idErr != nil || id <= 0 || folderErr != nil || folder <= 0 || (duplicate && previous != location) {
			http.Error(w, "Invalid message selection.", http.StatusBadRequest)
			return nil
		}
		if !duplicate {
			seen[id] = location
			targets = append(targets, location)
		}
	}
	return targets
}

func (s *Server) moveBulk(w http.ResponseWriter, targets []store.MessageLocation, action, folder string) {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()

	ids := make([]int64, 0, len(targets))
	for _, target := range targets {
		ids = append(ids, target.ID)
	}
	msgs, err := s.store.MessagesByIDs(ids)
	if err != nil {
		writeMoveError(w, err)
		return
	}
	if len(msgs) != len(targets) {
		http.Error(w, store.ErrMessageLocationChanged.Error(), http.StatusConflict)
		return
	}
	for i, msg := range msgs {
		if msg.FolderID != targets[i].FolderID || msg.InstanceKey != targets[i].InstanceKey {
			http.Error(w, store.ErrMessageLocationChanged.Error(), http.StatusConflict)
			return
		}
	}
	var moves []store.MessageMove
	if action == "move" {
		folderID, _ := strconv.ParseInt(folder, 10, 64)
		destination, err := s.store.FolderByID(folderID)
		if err != nil || destination == nil {
			http.Error(w, "Choose an available destination folder.", http.StatusBadRequest)
			return
		}
		for _, msg := range msgs {
			if msg.Account != destination.Account {
				http.Error(w, "Choose messages from the destination folder's account.", http.StatusBadRequest)
				return
			}
			if !appendMove(w, &moves, &msg, destination.ID) {
				return
			}
		}
	} else {
		if action == "delete" {
			action = "trash"
		}
		var ok bool
		if moves, ok = s.planSpecialMoves(w, msgs, action); !ok {
			return
		}
	}
	var token string
	if len(moves) != 0 {
		token = rand.Text()
		if err := s.queueMoves(moves, token); err != nil {
			writeMoveError(w, err)
			return
		}
	}
	writeMoveResult(w, moves, token)
}

func (s *Server) handleBulkFolders(w http.ResponseWriter, r *http.Request) {
	account := r.URL.Query().Get("account")
	folders, err := s.store.ListFolders(account)
	if err != nil {
		http.Error(w, "Couldn't load folders.", http.StatusInternalServerError)
		return
	}
	type option struct {
		ID    int64  `json:"id,string"`
		Label string `json:"label"`
	}
	options := make([]option, 0, len(folders))
	for _, folder := range folders {
		label := folder.Name
		if folder.SpecialUse != "" {
			label = store.FolderLabel(folder)
		}
		options = append(options, option{ID: folder.ID, Label: label})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(options)
}

type pendingReadUndo struct {
	changes []store.MessageReadChange
	read    bool
}

type bulkReadResult struct {
	IDs       []string               `json:"ids"`
	Read      bool                   `json:"read"`
	Versions  map[string]readVersion `json:"versions"`
	UndoToken string                 `json:"undo_token,omitempty"`
}

type readVersion struct {
	Key      string `json:"key"`
	Revision int64  `json:"revision"`
}

func (s *Server) markBulkRead(w http.ResponseWriter, targets []store.MessageLocation, read bool) {
	changes, err := s.store.MarkMessagesRead(targets, read)
	if err != nil {
		if errors.Is(err, store.ErrMessageLocationChanged) {
			http.Error(w, err.Error(), http.StatusConflict)
		} else {
			http.Error(w, "Couldn't update read status.", http.StatusInternalServerError)
		}
		return
	}
	var token string
	if len(changes) != 0 {
		token = rand.Text()
		s.pendingMu.Lock()
		if s.pendingReadUndos == nil {
			s.pendingReadUndos = make(map[string]pendingReadUndo)
		}
		s.pendingReadUndos[token] = pendingReadUndo{changes: changes, read: !read}
		s.pendingMu.Unlock()
		time.AfterFunc(undoGrace, func() {
			s.pendingMu.Lock()
			delete(s.pendingReadUndos, token)
			s.pendingMu.Unlock()
		})
	}
	s.finishBulkRead(w, changes, read, token)
}

func (s *Server) handleBulkReadUndo(w http.ResponseWriter, r *http.Request) {
	token := r.FormValue("undo_token")
	s.pendingMu.Lock()
	undo, ok := s.pendingReadUndos[token]
	if !ok {
		s.pendingMu.Unlock()
		http.Error(w, "The Undo window has expired.", http.StatusConflict)
		return
	}
	changes, err := s.store.RestoreMessagesRead(undo.changes, undo.read)
	if err == nil {
		delete(s.pendingReadUndos, token)
	}
	s.pendingMu.Unlock()
	if err != nil {
		http.Error(w, "Couldn't restore read status.", http.StatusInternalServerError)
		return
	}
	s.finishBulkRead(w, changes, undo.read, "")
}

func (s *Server) finishBulkRead(w http.ResponseWriter, changes []store.MessageReadChange, read bool, token string) {
	byAccount := make(map[string][]int64)
	result := bulkReadResult{IDs: make([]string, 0, len(changes)), Read: read, UndoToken: token, Versions: make(map[string]readVersion, len(changes))}
	for _, change := range changes {
		id := strconv.FormatInt(change.ID, 10)
		result.IDs = append(result.IDs, id)
		result.Versions[id] = readVersion{Key: change.InstanceKey, Revision: change.Revision}
		byAccount[change.Account] = append(byAccount[change.Account], change.ID)
	}
	for account, ids := range byAccount {
		s.pushReadChanges(account, ids)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func (s *Server) pushReadChanges(account string, ids []int64) {
	s.background(func(ctx context.Context) error { return s.mail.PushReadChanges(ctx, account, ids) })
}
