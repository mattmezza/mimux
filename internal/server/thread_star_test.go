// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/store"
)

func TestMailThreadStarIncludesSentAndHiddenCopies(t *testing.T) {
	s := serverWith(t, nil, nil)
	now := time.Now().UTC()
	newMessage := func(account, folder, msgID, replyTo string, starred bool, date time.Time) int64 {
		t.Helper()
		folderID, err := s.store.UpsertFolder(account, folder, strings.ToLower(folder), 0)
		if err != nil {
			t.Fatal(err)
		}
		err = s.store.UpsertMessage(&store.Message{
			FolderID: folderID, Account: account, UID: 1, MessageID: msgID, InReplyTo: replyTo,
			Date: date, Subject: "Thread star fixture", IsRead: true, IsStarred: starred,
		})
		if err != nil {
			t.Fatal(err)
		}
		msg, err := s.store.MessageByFolderUID(folderID, 1)
		if err != nil || msg == nil {
			t.Fatalf("seed %s: %v", msgID, err)
		}
		return msg.ID
	}
	root := newMessage("work", "Inbox", "root@fixture", "", false, now)
	copyID := newMessage("work", "Archive", "root@fixture", "", false, now)
	sent := newMessage("work", "Sent", "reply@fixture", "root@fixture", true, now.Add(time.Minute))
	other := newMessage("personal", "Inbox", "separate@fixture", "", true, now)
	r := chi.NewRouter()
	r.Get("/u", s.handleUnified)
	r.Get("/t/{id}", s.handleThread)
	r.Post("/t/{id}/star", s.handleThreadStar(true))
	r.Post("/t/{id}/unstar", s.handleThreadStar(false))
	r.Post("/messages/{id}/unstar", s.handleStar(false))

	send := func(method, path string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		if method == http.MethodPost {
			req.Header.Set("Accept", "application/json")
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s returned %d: %s", method, path, rec.Code, rec.Body.String())
		}
		return rec
	}
	threadURL := "/t/" + strconv.FormatInt(root, 10)
	list := mailResponse[struct{ Threads []threadListView }](t, send(http.MethodGet, "/u"))
	var row *threadListView
	for _, candidate := range list.Threads {
		if candidate.RootID == root {
			row = &candidate
		}
	}
	reader := mailResponse[struct{ Thread threadListView }](t, send(http.MethodGet, threadURL+"?src=u"))
	if row == nil || !row.Starred || row.AllStarred || !reader.Thread.Starred || reader.Thread.AllStarred {
		t.Fatalf("mixed thread star state: row=%+v reader=%+v", row, reader.Thread)
	}

	for _, step := range []struct {
		path              string
		root, copy, reply bool
	}{
		{threadURL + "/star", true, true, true},
		{"/messages/" + strconv.FormatInt(sent, 10) + "/unstar", true, true, false},
		{threadURL + "/unstar", false, false, false},
	} {
		rec := send(http.MethodPost, step.path)
		var state mailStarState
		if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		if len(state.Messages) != 3 || state.Starred != (step.root || step.copy || step.reply) ||
			state.AllStarred != (step.root && step.copy && step.reply) {
			t.Fatalf("%s returned incorrect aggregate star state: %+v", step.path, state)
		}
		for id, want := range map[int64]bool{root: step.root, copyID: step.copy, sent: step.reply, other: true} {
			stored, err := s.store.MessageByID(id)
			if err != nil || stored == nil || stored.IsStarred != want {
				t.Fatalf("%s, id %d: stored=%+v err=%v want star=%t", step.path, id, stored, err, want)
			}
		}
	}
}
