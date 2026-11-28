// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestMigrateIdempotent(t *testing.T) {
	s := open(t)
	if err := s.migrate(); err != nil { // second run must be a no-op
		t.Fatal(err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Errorf("no migrations recorded")
	}
}

func TestMigrateCalendarMailMethod(t *testing.T) {
	s := open(t)
	folder, err := s.UpsertFolder("test", "Inbox", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertMessage(&Message{FolderID: folder, UID: 1, Account: "test", Date: time.Now()}); err != nil {
		t.Fatal(err)
	}
	msg, err := s.MessageByFolderUID(folder, 1)
	if err != nil || msg == nil {
		t.Fatalf("fixture message = %+v, %v", msg, err)
	}
	_, err = s.DB.Exec(`ALTER TABLE calendar_mail DROP COLUMN method;
		DELETE FROM schema_migrations WHERE name='0275_calendar_mail_method.sql';
		INSERT INTO calendar_mail (message_id,state,uid,attempts,next_attempt)
		VALUES (?,'done','fixture-invitation',6,123)`, msg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(); err != nil {
		t.Fatal(err)
	}
	var method, state, uid string
	var attempts, next int
	err = s.DB.QueryRow(`SELECT method,state,uid,attempts,next_attempt FROM calendar_mail WHERE message_id=?`, msg.ID).
		Scan(&method, &state, &uid, &attempts, &next)
	if err != nil || method != "" || state != "queued" || uid != "fixture-invitation" || attempts != 0 || next != 0 {
		t.Fatalf("repaired row = (%q %q %q %d %d), %v", method, state, uid, attempts, next, err)
	}
}

func TestUsersAndSessions(t *testing.T) {
	s := open(t)
	if n, _ := s.UserCount(); n != 0 {
		t.Fatalf("fresh db has %d users", n)
	}
	if err := s.CreateUser("matteo", "hash"); err != nil {
		t.Fatal(err)
	}
	u, err := s.UserByName("matteo")
	if err != nil || u == nil || u.PasswordHash != "hash" {
		t.Fatalf("UserByName = %+v, %v", u, err)
	}
	if missing, _ := s.UserByName("nobody"); missing != nil {
		t.Error("nonexistent user found")
	}

	// live session
	if err := s.CreateSession("tok", u.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if id, _ := s.SessionUserID("tok"); id != u.ID {
		t.Errorf("SessionUserID = %d, want %d", id, u.ID)
	}
	// expired session
	_ = s.CreateSession("old", u.ID, time.Now().Add(-time.Hour))
	if id, _ := s.SessionUserID("old"); id != 0 {
		t.Error("expired session accepted")
	}
	// deleted session
	_ = s.DeleteSession("tok")
	if id, _ := s.SessionUserID("tok"); id != 0 {
		t.Error("deleted session accepted")
	}
}
