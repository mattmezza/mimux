// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"path/filepath"
	"testing"
)

func TestMigrateCalendarEmailReminderDeliveries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reminders.db")
	original, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string) {
		t.Helper()
		if _, err := original.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	// Restore the exact original reminder schema in a new database before
	// reopening it with the new migrator.
	exec(`DROP TABLE calendar_reminder_deliveries;
		DROP TABLE calendar_reminders;
		DROP TABLE calendar_agenda_deliveries;
		DELETE FROM schema_migrations WHERE name IN ('0297_calendar_multiple_email_reminders.sql', '0299_calendar_push_notifications.sql');`)
	migration, err := migrationsFS.ReadFile("migrations/0291_calendar_email_reminders.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(migration))
	migration, err = migrationsFS.ReadFile("migrations/0298_daily_calendar_agenda.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(migration))
	exec(`INSERT INTO calendar_objects (id,calendar_id,href,data) VALUES (10,1,'test.ics','test');
		INSERT INTO calendar_entries (id,object_id,uid) VALUES (10,10,'series');
		INSERT INTO calendar_email_reminders VALUES
			(10,'','home','me@example.net',5,'UTC',1),
			(10,'20261205T050000Z','work','me@example.com',1,'Europe/Zurich',2),
			(10,'20261212T050000Z','','',0,'',3);
		INSERT INTO calendar_email_reminder_deliveries VALUES
			(10,'20261128T050000Z','sent',0),
			(10,'20261205T050000Z','retry',101);
		INSERT INTO calendar_agenda_deliveries VALUES ('2026-12-03','sent',0);`)
	if err := original.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upgraded.Close() }()
	rows, err := upgraded.DB.Query(`SELECT days,account,recipient,state,next_attempt
		FROM calendar_reminder_deliveries ORDER BY occurrence`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	type delivery struct {
		days      int
		account   string
		recipient string
		state     string
		next      int
	}
	for _, want := range []delivery{{5, "home", "me@example.net", "sent", 0}, {1, "work", "me@example.com", "retry", 101}} {
		var got delivery
		if !rows.Next() {
			t.Fatalf("missing migrated delivery %v: %v", want, rows.Err())
		}
		if err := rows.Scan(&got.days, &got.account, &got.recipient, &got.state, &got.next); err != nil || got != want {
			t.Fatalf("migrated delivery = %v, %v; want %v", got, err, want)
		}
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatalf("unexpected migrated delivery: %v", rows.Err())
	}
	var rules, disabled, pushes, broken int
	err = upgraded.DB.QueryRow(`SELECT count(*), sum(days=0), sum(push), (SELECT count(*) FROM pragma_foreign_key_check)
		FROM calendar_reminders`).Scan(&rules, &disabled, &pushes, &broken)
	if err != nil || rules != 3 || disabled != 1 || pushes != 0 || broken != 0 {
		t.Fatalf("migrated rules = %d, disabled = %d, push = %d, broken references = %d, err = %v", rules, disabled, pushes, broken, err)
	}
	var channel, state string
	if err := upgraded.DB.QueryRow("SELECT channel,state FROM calendar_agenda_deliveries WHERE day='2026-12-03'").Scan(&channel, &state); err != nil || channel != "email" || state != "sent" {
		t.Fatalf("migrated agenda delivery = %q %q, %v", channel, state, err)
	}
}
