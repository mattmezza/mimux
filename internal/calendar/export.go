// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"

	"github.com/emersion/go-ical"
)

func (s *Service) ExportLocalCalendar(ctx context.Context, id int64) (string, error) {
	src, err := s.source(ctx, id)
	if err != nil {
		return "", err
	}
	if src.Kind != "local" {
		return "", ErrNotFound
	}
	rows, err := s.store.DB.QueryContext(ctx, "SELECT data FROM calendar_objects WHERE calendar_id=? ORDER BY id", id)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	all := newCalendar()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return "", err
		}
		cal, err := parseCalendar([]byte(raw))
		if err != nil {
			return "", err
		}
		mergeTimezones(all, cal)
		for _, c := range cal.Children {
			if c.Name == ical.CompEvent {
				all.Children = append(all.Children, c)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return encodeCalendar(all)
}
