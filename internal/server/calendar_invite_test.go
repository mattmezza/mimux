// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"bytes"
	"encoding/gob"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/store"
)

func TestMailInvitationPreviewAndActivity(t *testing.T) {
	s := testServer(t)
	folder, err := s.store.UpsertFolder("Personal", "Inbox", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	err = s.store.UpsertMessage(&store.Message{Account: "Personal", FolderID: folder, UID: 1,
		Subject: "Planning invitation", FromAddress: "host@example.com", Date: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := s.store.MessageByFolderUID(folder, 1)
	if err != nil || msg == nil {
		t.Fatalf("fixture message = %v, %v", msg, err)
	}
	ics := strings.Join([]string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Fixture//EN", "METHOD:REQUEST",
		"BEGIN:VEVENT", "UID:mail-invite-test", "DTSTAMP:20261126T123000Z", "DTSTART:20261127T123000Z", "DTEND:20261127T133000Z",
		"SUMMARY:Planning session", "DESCRIPTION:Review the release schedule.",
		"ORGANIZER:mailto:host@example.com", "ATTENDEE:mailto:me@gmail.com", "END:VEVENT", "END:VCALENDAR", ""}, "\r\n")
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(struct{ Calendar []byte }{[]byte(ics)}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.SaveMessageBody(msg.ID, buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	s.mountCalendarRoutes(r)
	request := func(method, path string, hx bool, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if hx {
			req.Header.Set("HX-Request", "true")
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s = %d, %s", method, path, rec.Code, rec.Body)
		}
		return rec
	}
	preview := request(http.MethodGet, "/messages/1/invite", true, nil).Body.String()
	if !strings.Contains(preview, "View invitation") || strings.Contains(preview, "<form") || strings.Contains(preview, "release schedule") {
		t.Fatalf("incorrect mail preview: %s", preview)
	}
	modal := request(http.MethodGet, "/messages/1/invite/activity", true, nil).Body.String()
	if !strings.Contains(modal, "<dialog ") || !strings.Contains(modal, "release schedule") || !strings.Contains(modal, "Forward invite") {
		t.Fatalf("incorrect activity dialog: %s", modal)
	}
	page := request(http.MethodGet, "/messages/1/invite/activity", false, nil).Body.String()
	if !strings.Contains(page, "<!DOCTYPE html>") || !strings.Contains(page, "Back to email") {
		t.Fatalf("incorrect standalone activity: %s", page)
	}
	rec := request(http.MethodPost, "/messages/1/rsvp", true, url.Values{"response": {"tentative"}, "note": {"I will try to join."}})
	if !strings.Contains(rec.Body.String(), "Response saved.") || strings.Contains(rec.Body.String(), "<dialog ") ||
		rec.Header().Get("HX-Trigger-After-Swap") != "mimux:invite-1" {
		t.Fatalf("incorrect activity update: %s, headers = %v", rec.Body, rec.Header())
	}
}
