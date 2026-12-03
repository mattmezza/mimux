// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

func TestInvitationResponseOptions(t *testing.T) {
	ctx := t.Context()
	m := &calendarTestMail{data: map[int64]string{5: meetingRequest}}
	s := newCalendarTest(t, m)
	if err := s.store.UpsertAccount(config.Account{Name: "personal", Email: "other@example.org", IMAPHost: "imap.example.org", SMTPHost: "smtp.example.org"}); err != nil {
		t.Fatal(err)
	}
	uploaded := make(chan string, 2)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || !strings.HasPrefix(r.URL.Path, "/calendar/") {
			t.Errorf("unexpected provider request %s %s", r.Method, r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		uploaded <- string(body)
		w.Header().Set("ETag", `"created"`)
		w.WriteHeader(http.StatusCreated)
	}))
	defer provider.Close()
	var target, readOnly int64
	if err := s.store.DB.QueryRow(`INSERT INTO calendar_sources (name,kind,endpoint,collection,username,password,writable)
		VALUES ('Work meetings','caldav',?,'/calendar/','test','test',1) RETURNING id`, provider.URL).Scan(&target); err != nil {
		t.Fatal(err)
	}
	if err := s.store.DB.QueryRow(`INSERT INTO calendar_sources (name,kind) VALUES ('Read only','ics') RETURNING id`).Scan(&readOnly); err != nil {
		t.Fatal(err)
	}
	msg := &store.Message{ID: 5, Account: "work", ToAddresses: "alias@example.com", FromAddress: "host@example.net"}
	respond := func(id int64, from string) (Event, error) {
		return s.RespondToMessageWithOptions(ctx, msg, "", "accepted", ResponseOptions{CalendarID: id, From: from})
	}
	if _, err := respond(readOnly, "other@example.org"); !errors.Is(err, ErrNoWritableCalendar) {
		t.Fatalf("read-only destination = %v", err)
	}
	if _, err := respond(target, "not-configured@example.org"); !errors.Is(err, ErrInvalid) || len(uploaded) != 0 {
		t.Fatalf("unconfigured sender = %v; provider written: %t", err, len(uploaded) != 0)
	}
	ev, err := respond(target, "other@example.org")
	if err != nil || ev.CalendarID != target || ev.InvitationAttendee != "alias@example.com" || ev.MailAccount != "work" || ev.Response != "accepted" {
		t.Fatalf("response = %+v, %v", ev, err)
	}
	select {
	case body := <-uploaded:
		if !strings.Contains(body, "SCHEDULE-AGENT=CLIENT") || !strings.Contains(body, "PARTSTAT=ACCEPTED") {
			t.Fatalf("provider copy = %s", body)
		}
	default:
		t.Fatal("no provider copy was written")
	}
	if _, err := respond(LocalID, "other@example.org"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("moving an existing invitation = %v", err)
	}
	if again, err := respond(target, "other@example.org"); err != nil || again.ID != ev.ID {
		t.Fatalf("duplicate = %+v, %v", again, err)
	}
	if work, err := s.dispatch(ctx); !work || err != nil || len(m.sent) != 1 {
		t.Fatalf("dispatch = %v, %v; sent %d", work, err, len(m.sent))
	}
	got := m.sent[0]
	if got.from != "other@example.org" || got.account != "personal" || !strings.Contains(got.data, `SENT-BY="mailto:other@example.org":mailto:alias@example.com`) {
		t.Fatalf("reply = %+v", got)
	}
	if work, err := s.dispatch(ctx); work || err != nil {
		t.Fatalf("second dispatch = %v, %v", work, err)
	}
}

func TestRSVPToCalDAVInvitationWithDifferentTimestamp(t *testing.T) {
	for _, tc := range []struct {
		name, stamp, sequence string
		wantConflict          bool
	}{
		{name: "provider timestamp is later", stamp: "20261126T143000Z", sequence: "0"},
		{name: "request timestamp is later", stamp: "20261126T103000Z", sequence: "0"},
		{name: "provider has a newer revision", stamp: "20261126T143000Z", sequence: "1", wantConflict: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			m := &calendarTestMail{data: map[int64]string{}}
			s := newCalendarTest(t, m)
			folder, err := s.store.UpsertFolder("work", "Inbox", "inbox", 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.store.UpsertMessage(&store.Message{Account: "work", FolderID: folder, UID: 1,
				FromAddress: "host@example.net", Date: time.Now()}); err != nil {
				t.Fatal(err)
			}
			msg, err := s.store.MessageByFolderUID(folder, 1)
			if err != nil {
				t.Fatal(err)
			}
			m.data[msg.ID] = meetingRequest

			uploaded := make(chan string, 1)
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.wantConflict || r.Method != http.MethodPut || r.URL.Path != "/calendar/planning.ics" ||
					r.Header.Get("If-Match") != `"before"` {
					t.Errorf("unexpected provider request %s %s, If-Match = %q", r.Method, r.URL.Path, r.Header.Get("If-Match"))
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				uploaded <- string(body)
				w.Header().Set("ETag", `"after"`)
				w.WriteHeader(http.StatusNoContent)
			}))
			defer provider.Close()
			saved := strings.NewReplacer("METHOD:REQUEST\n", "", "DTSTAMP:20261126T123000Z", "DTSTAMP:"+tc.stamp,
				"SEQUENCE:0", "SEQUENCE:"+tc.sequence, "SUMMARY:Planning", "SUMMARY:Planning\nX-PROVIDER-PROPERTY:keep").Replace(meetingRequest)
			var sourceID, objectID, eventID int64
			if err := s.store.DB.QueryRow(`INSERT INTO calendar_sources
				(name,kind,endpoint,collection,username,password,writable,automation,auto_schedule,scheduling_addresses)
				VALUES('Work','caldav',?,'/calendar/','fixture','fixture',1,1,1,'alias@example.com') RETURNING id`, provider.URL).Scan(&sourceID); err != nil {
				t.Fatal(err)
			}
			if err := s.store.DB.QueryRow(`INSERT INTO calendar_objects(calendar_id,href,etag,data)
				VALUES(?,'/calendar/planning.ics','"before"',?) RETURNING id`, sourceID, saved).Scan(&objectID); err != nil {
				t.Fatal(err)
			}
			if err := s.store.DB.QueryRow(`INSERT INTO calendar_entries(object_id,uid)
				VALUES(?,'original-1') RETURNING id`, objectID).Scan(&eventID); err != nil {
				t.Fatal(err)
			}
			if err := s.processCalendarMail(ctx, msg.ID); err != nil {
				t.Fatal(err)
			}
			pending, err := s.MailInvitations(ctx)
			wantPending := 1
			if tc.wantConflict {
				wantPending = 0
			}
			if err != nil || len(pending) != wantPending {
				t.Fatalf("pending invitations = %v, %v", pending, err)
			}
			activity, err := s.AutomationMessageInvitation(ctx, msg, "")
			if err != nil || activity.Current == tc.wantConflict || activity.Event.CanRespond == tc.wantConflict {
				t.Fatalf("invitation activity = %+v, %v", activity, err)
			}
			event, err := s.RespondToMessageWithOptions(ctx, msg, "", "accepted", ResponseOptions{Note: "Thank you."})
			if tc.wantConflict {
				if !errors.Is(err, ErrConflict) {
					t.Fatalf("RSVP to older request = %v, want conflict", err)
				}
				return
			}
			if err != nil || event.ID != eventID || event.Response != "accepted" || event.ScheduleStatus != "pending" {
				t.Fatalf("RSVP = %+v, %v", event, err)
			}
			select {
			case body := <-uploaded:
				if !strings.Contains(body, "X-PROVIDER-PROPERTY:keep") || !strings.Contains(body, "PARTSTAT=ACCEPTED") ||
					!strings.Contains(body, "SCHEDULE-AGENT=CLIENT") {
					t.Fatalf("provider update = %s", body)
				}
			default:
				t.Fatal("no provider update")
			}
			if again, err := s.RespondToMessageWithOptions(ctx, msg, "", "accepted", ResponseOptions{Note: "Thank you."}); err != nil ||
				again.ID != event.ID || len(uploaded) != 0 {
				t.Fatalf("repeated RSVP = %+v, %v, additional provider writes = %d", again, err, len(uploaded))
			}
			for range 2 {
				if _, err := s.dispatch(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if len(m.sent) != 1 {
				t.Fatalf("replies sent = %d, want 1", len(m.sent))
			}
			reply, err := parseCalendar([]byte(m.sent[0].data))
			if err != nil {
				t.Fatal(err)
			}
			if comment := field(eventComponent(reply, event.UID, "").Props, ical.PropComment); comment != "Thank you." {
				t.Fatalf("reply comment = %q", comment)
			}
			pending, err = s.MailInvitations(ctx)
			if err != nil || len(pending) != 0 {
				t.Fatalf("pending invitations after response = %v, %v", pending, err)
			}
		})
	}
}
