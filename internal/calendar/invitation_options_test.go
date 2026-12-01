// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
	if _, err := respond(readOnly, "other@example.org"); !errors.Is(err, ErrReadOnly) {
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
