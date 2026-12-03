// SPDX-License-Identifier: AGPL-3.0-only
package store

import "context"

// CalendarInvitationVersion identifies an invitation independently of message
// and calendar row IDs, which can change after resync or backup restore.
type CalendarInvitationVersion struct {
	Account      string `json:"account"`
	UID          string `json:"uid"`
	RecurrenceID string `json:"recurrence_id,omitempty"`
	Organizer    string `json:"organizer"`
	Attendee     string `json:"attendee"`
	Sequence     int    `json:"sequence"`
	Stamp        int64  `json:"stamp"`
}

func (v CalendarInvitationVersion) args() []any {
	return []any{v.Account, v.UID, v.RecurrenceID, v.Organizer, v.Attendee, v.Sequence, v.Stamp}
}

func (v *CalendarInvitationVersion) destinations() []any {
	return []any{&v.Account, &v.UID, &v.RecurrenceID, &v.Organizer, &v.Attendee, &v.Sequence, &v.Stamp}
}

const calendarInvitationColumns = "account,uid,recurrence_id,organizer,attendee,sequence,stamp"

const setCalendarIgnored = `INSERT INTO calendar_ignored_invitations (` + calendarInvitationColumns + `)
	SELECT ?,?,?,?,?,?,? WHERE EXISTS (SELECT 1 FROM accounts WHERE name=?)
	ON CONFLICT(account,uid,recurrence_id,organizer,attendee) DO UPDATE SET sequence=excluded.sequence,stamp=excluded.stamp`

func (s *Store) SetCalendarInvitationIgnored(ctx context.Context, v CalendarInvitationVersion, ignored bool) error {
	if ignored {
		_, err := s.DB.ExecContext(ctx, setCalendarIgnored, append(v.args(), v.Account)...)
		return err
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM calendar_ignored_invitations
		WHERE (account,uid,recurrence_id,organizer,attendee,sequence,stamp)=(?,?,?,?,?,?,?)`, v.args()...)
	return err
}

func (s *Store) CalendarInvitationIgnored(ctx context.Context, v CalendarInvitationVersion) (bool, error) {
	var ignored bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM calendar_ignored_invitations
		WHERE (account,uid,recurrence_id,organizer,attendee,sequence,stamp)=(?,?,?,?,?,?,?))`, v.args()...).Scan(&ignored)
	return ignored, err
}

func (s *Store) IgnoredCalendarInvitations(ctx context.Context) (map[CalendarInvitationVersion]bool, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+calendarInvitationColumns+` FROM calendar_ignored_invitations`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ignored := make(map[CalendarInvitationVersion]bool)
	for rows.Next() {
		var v CalendarInvitationVersion
		if err := rows.Scan(v.destinations()...); err != nil {
			return nil, err
		}
		ignored[v] = true
	}
	return ignored, rows.Err()
}
