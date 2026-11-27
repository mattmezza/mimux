// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"context"
	"database/sql"
)

// WorkspaceChange describes a committed calendar or contact mutation. The
// writer checks the source's automation grant before recording the change.
type WorkspaceChange struct {
	ID, SourceID, ResourceID, OccurredAt int64
	Event, Origin                        string
}

func RecordWorkspaceChange(ctx context.Context, tx *sql.Tx, event string, sourceID, resourceID int64, origin string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO workspace_changes(event, source_id, resource_id, origin) VALUES (?, ?, ?, ?)`,
		event, sourceID, resourceID, origin)
	return err
}

func (s *Store) WorkspaceChangesAfter(ctx context.Context, after int64, limit int) ([]WorkspaceChange, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, event, source_id, resource_id, origin, occurred_at
		FROM workspace_changes WHERE id > ? ORDER BY id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var changes []WorkspaceChange
	for rows.Next() {
		var c WorkspaceChange
		if err := rows.Scan(&c.ID, &c.Event, &c.SourceID, &c.ResourceID, &c.Origin, &c.OccurredAt); err != nil {
			return nil, err
		}
		changes = append(changes, c)
	}
	return changes, rows.Err()
}

func (s *Store) PruneWorkspaceChanges(ctx context.Context, through int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM workspace_changes WHERE id <= ?`, through)
	return err
}
