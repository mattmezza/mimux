//go:build pro

// SPDX-License-Identifier: LicenseRef-Elastic-2.0

package pro

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/contacts"
	"github.com/mattmezza/mimux/internal/store"
)

const workspaceWebhookBatch = 100

type workspaceWebhookData struct {
	SourceID   int64                   `json:"source_id"`
	ResourceID int64                   `json:"resource_id"`
	Origin     string                  `json:"origin"`
	SeriesID   int64                   `json:"series_id,omitempty"`
	Occurrence string                  `json:"occurrence,omitempty"`
	Invitation *store.InvitationChange `json:"invitation,omitempty"`
}

func (e *webhooks) workspaceGrant(ctx context.Context, event string, sourceID int64) (bool, error) {
	switch {
	case strings.HasPrefix(event, "calendar.") && e.calendar != nil:
		src, err := e.calendar.Calendar(ctx, sourceID)
		if errors.Is(err, calendar.ErrNotFound) {
			return false, nil
		}
		return src.Automation, err
	case strings.HasPrefix(store.CanonicalWebhookEvent(event), "people.") && e.contacts != nil:
		book, err := e.contacts.Book(ctx, sourceID)
		if errors.Is(err, contacts.ErrNotFound) {
			return false, nil
		}
		return book.Automation, err
	}
	return false, nil
}

func (e *webhooks) collectWorkspace(ctx context.Context) {
	if err := e.queueWorkspace(ctx); err != nil && ctx.Err() == nil {
		slog.Error("webhooks: consume workspace changes", "err", err)
	}
}

func (e *webhooks) queueWorkspace(ctx context.Context) error {
	changes, err := e.store.WorkspaceChangesAfter(ctx, 0, workspaceWebhookBatch)
	if err != nil || len(changes) == 0 {
		return err
	}
	endpoints, err := e.store.ListWebhookEndpoints()
	if err != nil {
		return err
	}
	var deliveries []store.WebhookDelivery
	var live []struct{ current, legacy liveEvent }
	for _, change := range changes {
		allowed, err := e.workspaceGrant(ctx, change.Event, change.SourceID)
		if err != nil {
			return err
		}
		if !allowed {
			continue
		}
		created := time.Unix(change.OccurredAt, 0).UTC()
		data := workspaceWebhookData{SourceID: change.SourceID, ResourceID: change.ResourceID, Origin: change.Origin,
			SeriesID: change.SeriesID, Occurrence: change.Occurrence, Invitation: change.Invitation}
		event := store.CanonicalWebhookEvent(change.Event)
		id, body, err := envelopeAt(event, data, created)
		if err != nil {
			return err
		}
		current := liveEvent{Event: event, ID: id, Payload: json.RawMessage(body)}
		var legacy liveEvent
		if alias := store.LegacyWebhookEvent(event); alias != "" {
			body, err := webhookPayload(id, alias, data, created)
			if err != nil {
				return err
			}
			legacy = liveEvent{Event: alias, ID: id, Payload: json.RawMessage(body)}
		}
		live = append(live, struct{ current, legacy liveEvent }{current, legacy})
		for _, endpoint := range endpoints {
			if !endpoint.Active {
				continue
			}
			selected := current
			if !endpoint.Wants(current.Event) {
				if legacy.Event == "" || !endpoint.Wants(legacy.Event) {
					continue
				}
				selected = legacy
			}
			deliveries = append(deliveries, store.WebhookDelivery{
				EndpointID: endpoint.ID, EventType: selected.Event, DeliveryID: id, Payload: string(selected.Payload), CreatedAt: created,
			})
		}
	}
	if err := e.store.QueueWorkspaceChanges(ctx, changes[len(changes)-1].ID, deliveries); err != nil {
		return err
	}
	for _, event := range live {
		e.teeEnvelope(event.current, event.legacy)
	}
	return nil
}

func (e *webhooks) checkWorkspaceDelivery(ctx context.Context, delivery *store.WebhookDelivery) bool {
	var envelope struct {
		Data workspaceWebhookData `json:"data"`
	}
	if err := json.Unmarshal([]byte(delivery.Payload), &envelope); err != nil {
		slog.Error("webhooks: read workspace delivery", "id", delivery.ID, "err", err)
	} else {
		allowed, err := e.workspaceGrant(ctx, delivery.EventType, envelope.Data.SourceID)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("webhooks: read workspace automation grant", "id", delivery.ID, "err", err)
			}
			return false
		}
		if allowed {
			return true
		}
	}
	delivery.Status = store.WebhookDead
	delivery.LastError = "Workspace automation access is unavailable."
	if err := e.store.SaveWebhookDelivery(delivery); err != nil {
		slog.Error("webhooks: close workspace delivery", "id", delivery.ID, "err", err)
	} else if err := e.store.PruneWorkspaceWebhookLog(ctx, delivery.EndpointID); err != nil {
		slog.Error("webhooks: prune workspace delivery log", "endpoint", delivery.EndpointID, "err", err)
	}
	return false
}
