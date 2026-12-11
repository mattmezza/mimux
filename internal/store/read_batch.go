// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"database/sql"
	"errors"
)

type MessageLocation struct {
	ID          int64
	FolderID    int64
	InstanceKey string
}

type MessageReadChange struct {
	ID          int64
	Account     string
	Revision    int64
	InstanceKey string
}

var ErrMessageLocationChanged = errors.New("a selected message has moved or is no longer available")

// MarkMessagesRead marks the selection in one transaction. The expected folder
// protects the original list scope if the mail moved while the user selected it.
func (s *Store) MarkMessagesRead(locations []MessageLocation, read bool) ([]MessageReadChange, error) {
	targets := make([]readTarget, 0, len(locations))
	for _, loc := range locations {
		targets = append(targets, readTarget{id: loc.ID, folderID: loc.FolderID, key: loc.InstanceKey})
	}
	return s.updateReadBatch(targets, read)
}

// RestoreMessagesRead restores the previous state of the messages that the
// batch changed, skipping messages whose read state was edited again.
func (s *Store) RestoreMessagesRead(changes []MessageReadChange, read bool) ([]MessageReadChange, error) {
	targets := make([]readTarget, 0, len(changes))
	for _, change := range changes {
		targets = append(targets, readTarget{id: change.ID, revision: change.Revision, key: change.InstanceKey})
	}
	return s.updateReadBatch(targets, read)
}

type readTarget struct {
	id, folderID, revision int64
	key                    string
}

func (s *Store) updateReadBatch(targets []readTarget, read bool) ([]MessageReadChange, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	folders := make(map[int64]bool)
	changes := make([]MessageReadChange, 0, len(targets))
	for _, target := range targets {
		var folderID, revision int64
		var wasRead bool
		var account, key string
		err := tx.QueryRow(`SELECT COALESCE(pending_folder_id, folder_id), is_read, read_revision, account, instance_key
			FROM messages WHERE id = ?`, target.id).Scan(&folderID, &wasRead, &revision, &account, &key)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if target.folderID != 0 && (errors.Is(err, sql.ErrNoRows) || folderID != target.folderID || key != target.key) {
			return nil, ErrMessageLocationChanged
		}
		if errors.Is(err, sql.ErrNoRows) || (target.revision != 0 && (revision != target.revision || key != target.key)) || wasRead == read {
			continue
		}
		if _, err := tx.Exec(`UPDATE messages SET is_read = ?, seen_dirty = 1, read_revision = read_revision + 1
			WHERE id = ?`, b2i(read), target.id); err != nil {
			return nil, err
		}
		folders[folderID] = true
		changes = append(changes, MessageReadChange{ID: target.id, Account: account, Revision: revision + 1, InstanceKey: key})
	}
	for id := range folders {
		if _, err := tx.Exec(recountUnreadSQL, id, id); err != nil {
			return nil, err
		}
	}
	return changes, tx.Commit()
}

// PendingRead loads the current state just before the account worker pushes it.
func (s *Store) PendingRead(account string, id int64) (*Message, error) {
	m, err := scanMessage(s.DB.QueryRow(`SELECT `+messageCols+` FROM messages WHERE id = ? AND account = ? AND seen_dirty = 1`, id, account))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return m, err
}
