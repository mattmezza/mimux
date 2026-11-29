// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"context"
	"database/sql"
	"time"
)

// WorkspaceChange describes a committed calendar or contact mutation. The
// writer checks the source's automation grant before recording the change.
type WorkspaceChange struct {
	ID, SourceID, ResourceID, OccurredAt int64
	Event, Origin                        string
	SeriesID                             int64
	Occurrence                           string
}

func RecordWorkspaceChange(ctx context.Context, tx *sql.Tx, event string, sourceID, resourceID int64, origin string) error {
	return RecordScopedWorkspaceChange(ctx, tx, event, sourceID, resourceID, origin, 0, "")
}

func RecordScopedWorkspaceChange(ctx context.Context, tx *sql.Tx, event string, sourceID, resourceID int64, origin string, seriesID int64, occurrence string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO workspace_changes(event, source_id, resource_id, origin, series_id, occurrence) VALUES (?, ?, ?, ?, ?, ?)`,
		event, sourceID, resourceID, origin, seriesID, occurrence)
	return err
}

func RecordCalendarChange(ctx context.Context, tx *sql.Tx, event string, sourceID, resourceID int64, origin string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO workspace_changes(event, source_id, resource_id, origin, series_id, occurrence)
		VALUES (?, ?, ?, ?, COALESCE((SELECT master.id FROM calendar_entries e JOIN calendar_entries master
			ON master.object_id=e.object_id AND master.uid=e.uid AND master.recurrence_id=''
			WHERE e.id=? AND e.recurrence_id<>''),0),
			COALESCE((SELECT recurrence_id FROM calendar_entries WHERE id=?),''))`,
		event, sourceID, resourceID, origin, resourceID, resourceID)
	return err
}

func (s *Store) WorkspaceChangesAfter(ctx context.Context, after int64, limit int) ([]WorkspaceChange, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, event, source_id, resource_id, origin, occurred_at, series_id, occurrence
		FROM workspace_changes WHERE id > ? ORDER BY id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var changes []WorkspaceChange
	for rows.Next() {
		var c WorkspaceChange
		if err := rows.Scan(&c.ID, &c.Event, &c.SourceID, &c.ResourceID, &c.Origin, &c.OccurredAt, &c.SeriesID, &c.Occurrence); err != nil {
			return nil, err
		}
		changes = append(changes, c)
	}
	return changes, rows.Err()
}

// QueueWorkspaceChanges consumes a journal batch and records all associated
// deliveries in one transaction, so an interrupted drain can replay the batch.
func (s *Store) QueueWorkspaceChanges(ctx context.Context, through int64, deliveries []WebhookDelivery) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, d := range deliveries {
		created := d.CreatedAt.UTC().Format(time.RFC3339)
		if _, err := tx.ExecContext(ctx, `INSERT INTO webhook_deliveries
			(endpoint_id,event_type,delivery_id,payload,status,next_attempt_at,created_at)
			VALUES(?,?,?,?,?,?,?)`, d.EndpointID, d.EventType, d.DeliveryID, d.Payload, WebhookPending, created, created); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM workspace_changes WHERE id <= ?`, through); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) PruneWorkspaceWebhookLog(ctx context.Context, endpoint int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM webhook_deliveries WHERE id IN (
		SELECT id FROM webhook_deliveries WHERE endpoint_id=? AND status IN (?,?)
		AND (event_type GLOB 'calendar.*' OR event_type GLOB 'contacts.*' OR event_type GLOB 'people.*')
		ORDER BY id DESC LIMIT -1 OFFSET ?)`, endpoint, WebhookOK, WebhookDead, webhookDeliveryKeep)
	return err
}
