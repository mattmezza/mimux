// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"context"
	"database/sql"
)

const setCalendarDeclineHidden = `INSERT INTO calendar_hidden_declines (` + calendarInvitationColumns + `)
	SELECT ?,?,?,?,?,?,? WHERE EXISTS (SELECT 1 FROM accounts WHERE name=?)
	ON CONFLICT(account,uid,recurrence_id,organizer,attendee) DO UPDATE SET sequence=excluded.sequence,stamp=excluded.stamp`

const hiddenCalendarDeclineMatch = ` FROM calendar_hidden_declines
	WHERE (account,uid,recurrence_id,organizer,attendee,sequence,stamp)=(?,?,?,?,?,?,?)`

func (s *Store) SetCalendarDeclineHidden(ctx context.Context, v CalendarInvitationVersion, hidden bool) error {
	if hidden {
		_, err := s.DB.ExecContext(ctx, setCalendarDeclineHidden, append(v.args(), v.Account)...)
		return err
	}
	_, err := s.DB.ExecContext(ctx, "DELETE"+hiddenCalendarDeclineMatch, v.args()...)
	return err
}

func (s *Store) CalendarDeclineHidden(ctx context.Context, v CalendarInvitationVersion) (bool, error) {
	var hidden bool
	err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1"+hiddenCalendarDeclineMatch+")", v.args()...).Scan(&hidden)
	return hidden, err
}

func (s *Store) HiddenCalendarDeclines(ctx context.Context) (map[CalendarInvitationVersion]bool, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+calendarInvitationColumns+" FROM calendar_hidden_declines")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := make(map[CalendarInvitationVersion]bool)
	for rows.Next() {
		var version CalendarInvitationVersion
		if err := rows.Scan(version.destinations()...); err != nil {
			return nil, err
		}
		result[version] = true
	}
	return result, rows.Err()
}

func exportHiddenCalendarDeclines(tx *sql.Tx) ([]CalendarInvitationVersion, error) {
	return portableRows(tx, "SELECT "+calendarInvitationColumns+" FROM calendar_hidden_declines ORDER BY account,uid,recurrence_id,organizer,attendee",
		func(rows *sql.Rows, version *CalendarInvitationVersion) error {
			return rows.Scan(version.destinations()...)
		})
}
