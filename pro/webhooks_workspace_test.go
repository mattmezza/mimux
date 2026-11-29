//go:build pro

// SPDX-License-Identifier: LicenseRef-Elastic-2.0

package pro

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/contacts"
)

func TestWorkspaceWebhookGrantAndDelivery(t *testing.T) {
	e, st, mgr := testEngine(t)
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
