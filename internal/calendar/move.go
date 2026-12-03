// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/mattmezza/mimux/internal/store"
)

type completedCalendarMove struct {
	original, destination source
	entry                 entry
	href, etag            string
	committed             bool
	store                 *store.Store
}

func (s *Service) moveRemoteEvent(ctx context.Context, original, destination source, old entry, raw string) (completedCalendarMove, error) {
	var move completedCalendarMove
	if original.Kind != "local" && old.etag == "" {
		return move, fmt.Errorf("%w: sync the original calendar before moving the event", ErrConflict)
	}
	name := url.PathEscape(old.uid) + ".ics"
	href, etag, err := putRemote(ctx, destination, name, "", raw, true)
	if err != nil {
		return move, err
	}
	move = completedCalendarMove{original: original, destination: destination, entry: old, href: href, etag: etag, store: s.store}
	// Some providers omit the ETag after PUT. Read it before deleting the
	// original so the newly written resource can still be edited or rolled back.
	if move.etag == "" {
		move.etag, err = remoteEventETag(ctx, destination, href)
		if err != nil || move.etag == "" {
			return completedCalendarMove{}, fmt.Errorf("the destination calendar did not confirm the copied event")
		}
	}
	if original.Kind == "local" {
		return move, nil
	}
	err = deleteRemote(ctx, original, old.href, old.etag, false)
	if err == nil {
		return move, nil
	}
	// A lost DELETE response may mean it succeeded. Keep the destination
	// copy unless the original is confirmed to still exist.
	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	switch _, check := remoteEventETag(recovery, original, old.href); {
	case errors.Is(check, ErrNotFound):
		return move, nil
	case check == nil:
		if rollback := deleteRemote(recovery, destination, href, move.etag, false); rollback != nil {
			return completedCalendarMove{}, errors.Join(err, rollback)
		}
	}
	return completedCalendarMove{}, err
}

func remoteEventETag(ctx context.Context, src source, href string) (string, error) {
	client, err := src.davClient()
	if err != nil {
		return "", err
	}
	target, err := client.Resolve(calendarObjectURL(src, href))
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	return response.Header.Get("ETag"), remoteStatus(response.StatusCode)
}

func (move *completedCalendarMove) restoreUnlessCommitted(ctx context.Context) {
	if move.href == "" || move.committed {
		return
	}
	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if move.original.Kind != "local" {
		_, etag, err := putRemote(recovery, move.original, move.entry.href, "", move.entry.data, true)
		if err != nil {
			slog.Warn("restore original after calendar move", "event_id", move.entry.id, "err", err)
			return
		}
		if etag != "" {
			if _, err := move.store.DB.ExecContext(recovery, `UPDATE calendar_objects SET etag=? WHERE calendar_id=? AND href=? AND etag=?`,
				etag, move.original.ID, move.entry.href, move.entry.etag); err != nil {
				slog.Warn("record restored calendar version", "event_id", move.entry.id, "err", err)
			}
		}
	}
	if err := deleteRemote(recovery, move.destination, move.href, move.etag, false); err != nil {
		slog.Warn("remove destination after calendar move", "event_id", move.entry.id, "err", err)
	}
}

func (move completedCalendarMove) relocate(ctx context.Context, tx *sql.Tx) error {
	// Keep the object and entry IDs so links, scoped reminders and delivery
	// history stay attached to the event after the move.
	if _, err := tx.ExecContext(ctx, `UPDATE calendar_objects SET calendar_id=?, href=? WHERE calendar_id=? AND href=?`,
		move.destination.ID, move.href, move.original.ID, move.entry.href); err != nil {
		return err
	}
	return invalidateSnapshot(ctx, tx, move.original, "mimux")
}
