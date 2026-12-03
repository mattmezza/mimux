//go:build pro

// SPDX-License-Identifier: LicenseRef-Elastic-2.0

package pro

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/contacts"
	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/store"
)

func TestWorkspaceWebhookGrantAndDelivery(t *testing.T) {
	e, st, mgr := testEngine(t)
	davtest.Calendar(t, st.DB, calendar.LocalID)
	e.calendar = calendar.New(st, mgr)
	rc := newRecorder(http.StatusNoContent)
	srv := httptest.NewServer(rc)
	defer srv.Close()
	ep := seedEndpoint(t, st, srv.URL, "calendar.event.created")
	listener, unsubscribe := e.addListener([]string{"calendar.event.created"})
	defer unsubscribe()
	ctx := t.Context()

	create := func(title string) calendar.Event {
		t.Helper()
		start := time.Now().Add(time.Hour).UTC()
		event, err := e.calendar.SaveEvent(ctx, calendar.Event{Title: title, CalendarID: calendar.LocalID, Start: start, End: start.Add(time.Hour)}, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.queueWorkspace(ctx); err != nil {
			t.Fatal(err)
		}
		return event
	}
	create("Private event")
	e.drain(ctx)
	if rc.count() != 0 || len(listener.ch) != 0 {
		t.Fatal("a disabled calendar emitted an event")
	}

	if err := e.calendar.SetAutomation(ctx, calendar.LocalID, true); err != nil {
		t.Fatal(err)
	}
	create("Meeting details stay private")
	e.drain(ctx)
	if rc.count() != 1 {
		t.Fatalf("got %d deliveries, want 1", rc.count())
	}
	body, headers := rc.last()
	live := <-listener.ch
	if body != string(live.Payload) || headers.Get("X-Mimux-Delivery-Id") != live.ID ||
		headers.Get("X-Mimux-Event") != "calendar.event.created" || strings.Contains(body, "Meeting details") ||
		!strings.Contains(body, `"source_id":1`) || !strings.Contains(body, `"resource_id":`) {
		t.Fatalf("unexpected delivery %v %s", headers, body)
	}
	verify(t, ep.Secret, headers.Get("X-Mimux-Signature"), body)

	create("Access revoked after transfer")
	if err := e.calendar.SetAutomation(ctx, calendar.LocalID, false); err != nil {
		t.Fatal(err)
	}
	e.drain(ctx)
	if rc.count() != 1 {
		t.Fatal("a revoked calendar event was delivered")
	}
}

func TestPeopleWebhookDeliversSubscribedNameOnce(t *testing.T) {
	const current = "people.contact.created"
	const legacy = "contacts.contact.created"
	e, st, _ := testEngine(t)
	davtest.AddressBook(t, st.DB, contacts.LocalBookID)
	e.contacts = contacts.New(st)
	ctx := t.Context()
	if err := e.contacts.SetAutomation(ctx, contacts.LocalBookID, true); err != nil {
		t.Fatal(err)
	}
	person, err := e.contacts.Save(ctx, contacts.Contact{BookID: contacts.LocalBookID, Name: "Private contact"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE workspace_changes SET event=? WHERE resource_id=?`, legacy, person.ID); err != nil {
		t.Fatal(err)
	}
	type subscription struct {
		events, want string
	}
	subscriptions := []subscription{{legacy, legacy}, {current, current}, {current + " " + legacy, current}}
	checks := make([]func(), 0, len(subscriptions))
	for _, sub := range subscriptions {
		endpoint := seedEndpoint(t, st, "https://example.test/hook", sub.events)
		listener, unsubscribe := e.addListener(strings.Fields(sub.events))
		t.Cleanup(unsubscribe)
		checks = append(checks, func() {
			deliveries, err := st.ListWebhookDeliveries(endpoint.ID, 10)
			if err != nil || len(deliveries) != 1 || len(listener.ch) != 1 {
				t.Fatalf("subscription %q deliveries=%v, live=%d, err=%v", sub.events, deliveries, len(listener.ch), err)
			}
			delivery, live := deliveries[0], <-listener.ch
			if delivery.EventType != sub.want || live.Event != sub.want || live.ID != delivery.DeliveryID ||
				string(live.Payload) != delivery.Payload || !strings.Contains(delivery.Payload, `"event":"`+sub.want+`"`) ||
				strings.Contains(delivery.Payload, "Private contact") || !e.checkWorkspaceDelivery(ctx, &delivery) {
				t.Fatalf("subscription %q delivered %v and live=%v", sub.events, delivery, live)
			}
		})
	}
	if err := e.queueWorkspace(ctx); err != nil {
		t.Fatal(err)
	}
	for _, check := range checks {
		check()
	}
}

func TestInvitationWebhookKeepsMessageAndOccurrenceScope(t *testing.T) {
	const event = "calendar.invitation.cancelled"
	e, st, manager := testEngine(t)
	e.calendar = calendar.New(st, manager)
	ep := seedEndpoint(t, st, "https://example.test/calendar", event)
	listener, unsubscribe := e.addListener([]string{event})
	defer unsubscribe()
	ctx := t.Context()
	if err := e.calendar.SetAutomation(ctx, calendar.LocalID, true); err != nil {
		t.Fatal(err)
	}
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	const occurrence = "20261128T090000Z"
	const messageID = 42
	change := store.InvitationChange{Method: "CANCEL", Sequence: 3, MessageID: messageID}
	if err := store.RecordInvitationChange(ctx, tx, event, calendar.LocalID, messageID, "mail", 0, occurrence, change); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := e.queueWorkspace(ctx); err != nil {
		t.Fatal(err)
	}
	deliveries, err := st.ListWebhookDeliveries(ep.ID, 10)
	if err != nil || len(deliveries) != 1 || len(listener.ch) != 1 {
		t.Fatalf("deliveries = %+v, live = %d, %v", deliveries, len(listener.ch), err)
	}
	var envelope struct {
		Event string               `json:"event"`
		Data  workspaceWebhookData `json:"data"`
	}
	if err := json.Unmarshal([]byte(deliveries[0].Payload), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Event != event || envelope.Data.ResourceID != messageID || envelope.Data.Occurrence != occurrence ||
		envelope.Data.Invitation == nil || *envelope.Data.Invitation != change {
		t.Fatalf("unexpected payload: %s", deliveries[0].Payload)
	}
	if current := <-listener.ch; string(current.Payload) != deliveries[0].Payload {
		t.Fatalf("live payload differs from queued payload: %s", current.Payload)
	}
}
