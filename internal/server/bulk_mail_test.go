// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/store"
)

func TestBulkMoveStagesAllAccountsAndUndoesOnce(t *testing.T) {
	s := serverWith(t, nil, nil)
	inboxA := bulkFolder(t, s, "A", "inbox")
	inboxB := bulkFolder(t, s, "B", "inbox")
	replyFolder := bulkFolder(t, s, "A", "sent")
	trashA := bulkFolder(t, s, "A", "trash")
	first := bulkMessage(t, s, "A", inboxA, 1, false, "")
	reply := bulkMessage(t, s, "A", replyFolder, 1, true, first.MessageID)
	second := bulkMessage(t, s, "B", inboxB, 2, true, "")
	post := bulkPost(s)
	form := url.Values{"action": {"delete"}, "message": {bulkValue(first), bulkValue(second), bulkValue(first)}}

	// Account B has no Trash. The batch should leave both accounts untouched.
	if res := post("/messages/bulk", form); res.Code != http.StatusBadRequest {
		t.Fatalf("missing destination: %d %s", res.Code, res.Body)
	}
	assertBulkPlacement(t, s, first, inboxA)
	assertBulkPlacement(t, s, second, inboxB)
	trashB := bulkFolder(t, s, "B", "trash")

	res := post("/messages/bulk", form)
	var moved threadMoveResult
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &moved) != nil ||
		!slices.Equal(moved.IDs, []string{bulkID(first), bulkID(second)}) || moved.UndoToken == "" {
		t.Fatalf("move: %d %s", res.Code, res.Body)
	}
	assertBulkPlacement(t, s, first, trashA)
	assertBulkPlacement(t, s, second, trashB)
	assertBulkPlacement(t, s, reply, replyFolder)

	res = post("/messages/undo-moves", url.Values{"id": moved.IDs, "undo_token": {moved.UndoToken}})
	if res.Code != http.StatusOK {
		t.Fatalf("undo: %d %s", res.Code, res.Body)
	}
	assertBulkPlacement(t, s, first, inboxA)
	assertBulkPlacement(t, s, second, inboxB)

	form.Set("action", "move")
	form.Set("folder", strconv.FormatInt(trashA, 10))
	if res := post("/messages/bulk", form); res.Code != http.StatusBadRequest {
		t.Fatalf("cross-account folder move: %d %s", res.Code, res.Body)
	}
	assertBulkPlacement(t, s, first, inboxA)
	assertBulkPlacement(t, s, second, inboxB)

	form["message"] = []string{bulkValue(first)}
	if res := post("/messages/bulk", form); res.Code != http.StatusOK {
		t.Fatalf("same-account folder move: %d %s", res.Code, res.Body)
	}
	assertBulkPlacement(t, s, first, trashA)
}

func TestBulkReadUndoRestoresOnlyTheUnchangedReadEdits(t *testing.T) {
	s := serverWith(t, nil, nil)
	inbox := bulkFolder(t, s, "A", "inbox")
	first := bulkMessage(t, s, "A", inbox, 1, false, "")
	second := bulkMessage(t, s, "A", inbox, 2, false, "")
	alreadyRead := bulkMessage(t, s, "A", inbox, 3, true, "")
	post := bulkPost(s)

	// A row moved after selection. That stale location aborts the whole batch.
	stale := fmt.Sprintf("%d:%d:%s", second.ID, inbox+1, second.InstanceKey)
	res := post("/messages/bulk", url.Values{"action": {"read"}, "message": {bulkValue(first), stale}})
	if res.Code != http.StatusConflict {
		t.Fatalf("stale batch: %d %s", res.Code, res.Body)
	}
	assertBulkRead(t, s, first, false)

	res = post("/messages/bulk", url.Values{
		"action": {"read"}, "message": {bulkValue(first), bulkValue(second), bulkValue(alreadyRead)},
	})
	var result bulkReadResult
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &result) != nil ||
		!result.Read || !slices.Equal(result.IDs, []string{bulkID(first), bulkID(second)}) || result.UndoToken == "" {
		t.Fatalf("read batch: %d %s", res.Code, res.Body)
	}
	assertBulkRead(t, s, first, true)
	assertBulkRead(t, s, second, true)

	// A later unread/read round trip ends up with the same flag but represents
	// a newer decision. Undo must leave that message alone.
	if err := s.store.SetRead(second.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetRead(second.ID, true); err != nil {
		t.Fatal(err)
	}
	res = post("/messages/bulk/undo-read", url.Values{"undo_token": {result.UndoToken}})
	var undone bulkReadResult
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &undone) != nil ||
		undone.Read || !slices.Equal(undone.IDs, []string{bulkID(first)}) {
		t.Fatalf("read undo: %d %s", res.Code, res.Body)
	}
	assertBulkRead(t, s, first, false)
	assertBulkRead(t, s, second, true)
	assertBulkRead(t, s, alreadyRead, true)

	folder, err := s.store.FolderByID(inbox)
	if err != nil || folder == nil || folder.UnreadCount != 1 {
		t.Fatalf("folder after undo: %+v, %v", folder, err)
	}
	if replay := post("/messages/bulk/undo-read", url.Values{"undo_token": {result.UndoToken}}); replay.Code != http.StatusConflict {
		t.Fatalf("replayed undo: %d %s", replay.Code, replay.Body)
	}
}

func TestBulkActionsAndUndoRejectAReusedMessageID(t *testing.T) {
	s := serverWith(t, nil, nil)
	inbox := bulkFolder(t, s, "A", "inbox")
	_ = bulkFolder(t, s, "A", "trash")
	original := bulkMessage(t, s, "A", inbox, 1, false, "")
	post := bulkPost(s)

	form := url.Values{"action": {"read"}, "message": {bulkValue(original)}}
	res := post("/messages/bulk", form)
	var result bulkReadResult
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &result) != nil || result.UndoToken == "" {
		t.Fatalf("read batch: %d %s", res.Code, res.Body)
	}
	if err := s.store.DeleteMessage(original.ID); err != nil {
		t.Fatal(err)
	}
	replacement := bulkMessage(t, s, "A", inbox, 2, false, "")
	if replacement.ID != original.ID || replacement.InstanceKey == original.InstanceKey {
		t.Fatalf("expected a reused id with a fresh key, got %+v", replacement)
	}
	if err := s.store.SetRead(replacement.ID, true); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"unread", "delete"} {
		form.Set("action", action)
		if res := post("/messages/bulk", form); res.Code != http.StatusConflict {
			t.Fatalf("stale %s: %d %s", action, res.Code, res.Body)
		}
	}
	res = post("/messages/bulk/undo-read", url.Values{"undo_token": {result.UndoToken}})
	var undone bulkReadResult
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &undone) != nil || len(undone.IDs) != 0 {
		t.Fatalf("stale Undo: %d %s", res.Code, res.Body)
	}
	assertBulkRead(t, s, replacement, true)
	assertBulkPlacement(t, s, replacement, inbox)
}

func bulkPost(s *Server) func(string, url.Values) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	router.Post("/messages/bulk", s.handleBulkMail)
	router.Post("/messages/undo-moves", s.handleUndoMoves)
	router.Post("/messages/bulk/undo-read", s.handleBulkReadUndo)
	return func(path string, values url.Values) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}
}

func bulkFolder(t *testing.T, s *Server, account, special string) int64 {
	t.Helper()
	id, err := s.store.UpsertFolder(account, special, special, 0)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func bulkMessage(t *testing.T, s *Server, account string, folder int64, uid uint32, read bool, replyTo string) *store.Message {
	t.Helper()
	if err := s.store.UpsertMessage(&store.Message{
		Account: account, FolderID: folder, UID: uid, MessageID: fmt.Sprintf("%d-%d@example.test", folder, uid),
		InReplyTo: replyTo, Date: time.Now(), IsRead: read,
	}); err != nil {
		t.Fatal(err)
	}
	msg, err := s.store.MessageByFolderUID(folder, uid)
	if err != nil || msg == nil {
		t.Fatalf("couldn't load seeded message: %v", err)
	}
	return msg
}

func assertBulkPlacement(t *testing.T, s *Server, before *store.Message, folder int64) {
	t.Helper()
	msg := bulkMessageByID(t, s, before.ID)
	if msg.FolderID != folder || msg.IMAPFolderID() != before.FolderID {
		t.Fatalf("message %d: visible in %d with IMAP source %d, want %d and %d", msg.ID, msg.FolderID, msg.IMAPFolderID(), folder, before.FolderID)
	}
}

func assertBulkRead(t *testing.T, s *Server, before *store.Message, read bool) {
	t.Helper()
	if msg := bulkMessageByID(t, s, before.ID); msg.IsRead != read {
		t.Fatalf("message %d read = %t, want %t", msg.ID, msg.IsRead, read)
	}
}

func bulkMessageByID(t *testing.T, s *Server, id int64) *store.Message {
	t.Helper()
	msg, err := s.store.MessageByID(id)
	if err != nil || msg == nil {
		t.Fatalf("message %d: %v, %v", id, msg, err)
	}
	return msg
}

func bulkID(msg *store.Message) string { return strconv.FormatInt(msg.ID, 10) }
func bulkValue(msg *store.Message) string {
	return fmt.Sprintf("%d:%d:%s", msg.ID, msg.FolderID, msg.InstanceKey)
}
