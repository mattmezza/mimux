// SPDX-License-Identifier: AGPL-3.0-only
package store

import "database/sql"

type Folder struct {
	ID            int64
	Account       string
	Name          string
	SpecialUse    string
	UIDValidity   uint32
	HighestModSeq uint64
	UnreadCount   int
	Sort          int
	// Sync is "the steady-state loop visits this folder every cycle" (see
	// migration 0220). Set on discovery for inbox/sent/drafts, changed only from
	// Settings → Syncing.
	Sync bool
}

// UpsertFolder inserts or updates a folder by (account, name), preserving the
// id and returning it. UIDVALIDITY/HIGHESTMODSEQ are managed separately by sync.
func (s *Store) UpsertFolder(account, name, specialUse string, sort int) (int64, error) {
	// sync is set on INSERT only: a re-LIST must not resurrect a folder the user
	// deselected in Settings → Syncing.
	_, err := s.DB.Exec(`
		INSERT INTO folders (account, name, special_use, sort, sync)
		VALUES (?, ?, ?, ?, `+defaultFolderSyncParamSQL+`)
		ON CONFLICT(account, name) DO UPDATE SET special_use = excluded.special_use, sort = excluded.sort`,
		account, name, specialUse, sort, specialUse)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.DB.QueryRow(`SELECT id FROM folders WHERE account = ? AND name = ?`, account, name).Scan(&id)
	return id, err
}

// DeleteFolder drops a mailbox's cache and clears its drafts' server UIDs before
// the folder ID can be reused. Their local content stays available.
func (s *Store) DeleteFolder(f *Folder) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.Exec(`DELETE FROM folders WHERE id = ? AND account = ? AND name = ?`, f.ID, f.Account, f.Name)
	if err != nil {
		return err
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if deleted == 0 {
		return nil
	}
	if _, err := tx.Exec(`UPDATE drafts SET folder_id = 0, uid = 0 WHERE account = ? AND folder_id = ?`, f.Account, f.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FolderByID(id int64) (*Folder, error) {
	f := &Folder{}
	err := s.DB.QueryRow(`SELECT id, account, name, special_use, uidvalidity, highestmodseq, unread_count, sort, sync
		FROM folders WHERE id = ?`, id).
		Scan(&f.ID, &f.Account, &f.Name, &f.SpecialUse, &f.UIDValidity, &f.HighestModSeq, &f.UnreadCount, &f.Sort, &f.Sync)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return f, err
}

// FolderByName returns the account's folder with the exact IMAP mailbox
// name, nil if none. Used to resolve filter "move" actions that name a
// folder rather than a special-use role.
func (s *Store) FolderByName(account, name string) (*Folder, error) {
	f := &Folder{}
	err := s.DB.QueryRow(`SELECT id, account, name, special_use, uidvalidity, highestmodseq, unread_count, sort, sync
		FROM folders WHERE account = ? AND name = ?`, account, name).
		Scan(&f.ID, &f.Account, &f.Name, &f.SpecialUse, &f.UIDValidity, &f.HighestModSeq, &f.UnreadCount, &f.Sort, &f.Sync)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return f, err
}

// FolderBySpecial returns the account's folder with the given special-use, nil if none.
func (s *Store) FolderBySpecial(account, special string) (*Folder, error) {
	f := &Folder{}
	err := s.DB.QueryRow(`SELECT id, account, name, special_use, uidvalidity, highestmodseq, unread_count, sort, sync
		FROM folders WHERE account = ? AND special_use = ?`, account, special).
		Scan(&f.ID, &f.Account, &f.Name, &f.SpecialUse, &f.UIDValidity, &f.HighestModSeq, &f.UnreadCount, &f.Sort, &f.Sync)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return f, err
}

// ListFolders returns an account's folders, special-use ones first (by a fixed
// order), then the rest alphabetically.
func (s *Store) ListFolders(account string) ([]Folder, error) {
	return s.folderQuery(`SELECT id, account, name, special_use, uidvalidity, highestmodseq, unread_count, sort, sync
		FROM folders WHERE account = ? ORDER BY sort, name COLLATE NOCASE`, account)
}

// folderQuery runs a folder SELECT with the standard column list and scans the
// rows.
func (s *Store) folderQuery(query string, args ...any) ([]Folder, error) {
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Folder
	for rows.Next() {
		var f Folder
		if err := rows.Scan(&f.ID, &f.Account, &f.Name, &f.SpecialUse, &f.UIDValidity, &f.HighestModSeq, &f.UnreadCount, &f.Sort, &f.Sync); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SyncedFolders returns the folders the steady-state loop visits every cycle,
// in the same order ListFolders uses. The inbox is ORed in here rather than
// being defended in the UI: it is the one folder the whole app assumes is
// current (the unread badge, notifications, IDLE), so no settings screen — or
// hand-posted form — gets to switch it off.
func (s *Store) SyncedFolders(account string) ([]Folder, error) {
	return s.folderQuery(`SELECT id, account, name, special_use, uidvalidity, highestmodseq, unread_count, sort, sync
		FROM folders WHERE account = ? AND (sync = 1 OR special_use = 'inbox')
		ORDER BY sort, name COLLATE NOCASE`, account)
}

// SetSyncedFolders replaces an account's continuously-synced set with ids.
// One transaction: a half-applied save would silently stop syncing a folder.
func (s *Store) SetSyncedFolders(account string, ids []int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE folders SET sync = 0 WHERE account = ?`, account); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE folders SET sync = 1 WHERE account = ? AND id = ?`, account, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FirstInbox returns the first account's inbox folder, or the first folder of
// any kind — the default landing folder. Returns nil if no folders exist yet.
func (s *Store) FirstInbox() (*Folder, error) {
	f := &Folder{}
	err := s.DB.QueryRow(`SELECT id, account, name, special_use, uidvalidity, highestmodseq, unread_count, sort, sync
		FROM folders ORDER BY (special_use = 'inbox') DESC, sort, id LIMIT 1`).
		Scan(&f.ID, &f.Account, &f.Name, &f.SpecialUse, &f.UIDValidity, &f.HighestModSeq, &f.UnreadCount, &f.Sort, &f.Sync)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return f, err
}

func (s *Store) SetFolderUIDValidity(id int64, uidvalidity uint32) error {
	_, err := s.DB.Exec(`UPDATE folders SET uidvalidity = ? WHERE id = ?`, uidvalidity, id)
	return err
}

func (s *Store) SetFolderModSeq(id int64, modseq uint64) error {
	_, err := s.DB.Exec(`UPDATE folders SET highestmodseq = ? WHERE id = ?`, modseq, id)
	return err
}

const recountUnreadSQL = `UPDATE folders SET unread_count =
	(SELECT COUNT(*) FROM messages WHERE COALESCE(pending_folder_id, folder_id) = ? AND is_read = 0)
	WHERE id = ?`

// RecountUnread recomputes and stores unread_count from the messages table.
func (s *Store) RecountUnread(id int64) error {
	_, err := s.DB.Exec(recountUnreadSQL, id, id)
	return err
}

// TotalInboxUnread sums unread across every account's inbox folder — the badge
// count for "All inboxes".
func (s *Store) TotalInboxUnread() (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COALESCE(SUM(unread_count), 0) FROM folders WHERE special_use = 'inbox'`).Scan(&n)
	return n, err
}

// UnreadCounts reads the inbox total and per-folder unread counts from one snapshot.
func (s *Store) UnreadCounts() (int, map[int64]int, error) {
	rows, err := s.DB.Query(`SELECT id, special_use, unread_count FROM folders`)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = rows.Close() }()
	total := 0
	folders := make(map[int64]int)
	for rows.Next() {
		var id int64
		var use string
		var count int
		if err := rows.Scan(&id, &use, &count); err != nil {
			return 0, nil, err
		}
		folders[id] = count
		if use == "inbox" {
			total += count
		}
	}
	return total, folders, rows.Err()
}

// ClearFolderMessages drops all messages in a folder (UIDVALIDITY change reset).
func (s *Store) ClearFolderMessages(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM messages WHERE folder_id = ?`, id)
	return err
}
