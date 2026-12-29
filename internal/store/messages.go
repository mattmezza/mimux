// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Message struct {
	ID       int64
	Account  string
	FolderID int64
	// InstanceKey distinguishes a message from a later reuse of its SQLite id.
	InstanceKey  string `json:"-"`
	ReadRevision int64  `json:"-"`
	// SourceFolderID is set during an optimistic move. UID still belongs to
	// this folder until IMAP confirms the move to FolderID.
	SourceFolderID   int64
	UID              uint32
	MessageID        string
	InReplyTo        string
	Refs             string
	FromName         string
	FromAddress      string
	ToAddresses      string
	CcAddresses      string
	Subject          string
	Date             time.Time
	Size             int64
	IsRead           bool
	IsStarred        bool
	HasAttachment    bool
	StructureUnknown bool
	Snippet          string
	// GmThrID is Gmail's X-GM-THRID. NOTE: always "" today — nothing can
	// populate it. go-imap/v2 has no Gmail-extension support in any released
	// version (beta.8 is the newest tag; upstream master has none either), its
	// FETCH response parser hard-errors on unknown msg-att names
	// (imapclient/fetch.go: `unsupported msg-att name`), and it exports no raw
	// command escape hatch. thread.go already prefers this column, so threading
	// becomes Gmail-exact the moment the library ships X-GM-THRID.
	GmThrID string
	// Labels is the space-joined label set: Gmail's X-GM-LABELS when sync can
	// ever fetch them, plus the labels the user applies here (mail.AddLabel /
	// mail.RemoveLabel, which keep the "_ means space" token convention
	// mail.MessageLabels reverses on display). One column, one code path.
	Labels string
	// CalendarThread is populated only when reading conversation lists or
	// expanding a conversation. The calendar mail index supplies the identity.
	CalendarThread CalendarThreadKey `json:"-"`
}

// CalendarThreadKey links scheduling messages that share a meeting or a
// particular occurrence, even when the mail carries no reply headers.
type CalendarThreadKey struct {
	Account, Organizer, UID, RecurrenceID string
}

const calendarThreadJoin = ` LEFT JOIN calendar_mail cm ON cm.message_id=m.id
	AND cm.uid<>'' AND cm.organizer<>'' AND cm.method IN ('REQUEST','CANCEL') `

const calendarThreadColumns = `coalesce(cm.account,'') AS cal_account,
	coalesce(cm.organizer,'') AS cal_organizer, coalesce(cm.uid,'') AS cal_uid,
	coalesce(cm.recurrence_id,'') AS cal_recurrence`

func (m *Message) IMAPFolderID() int64 {
	if m.SourceFolderID != 0 {
		return m.SourceFolderID
	}
	return m.FolderID
}

// UpsertMessage inserts a message or, on UID conflict, updates the mutable
// flag/metadata fields. date is re-asserted from the (deterministic) envelope
// so a re-fetch heals rows written before the INTERNALDATE fallback landed,
// where a missing Date: header had been now()-stamped and floated old mail to
// the top; for correct rows excluded.date equals the stored value (a no-op).
// labels only overwrites when the incoming value is non-empty: user-applied
// labels live in that same column and sync hands us "" for every message it
// can't read X-GM-LABELS for (today: all of them), which would wipe them.
func (s *Store) UpsertMessage(m *Message) error {
	_, err := s.DB.Exec(`
		INSERT INTO messages
			(account, folder_id, uid, message_id, in_reply_to, refs, from_name, from_address,
			 to_addresses, cc_addresses, subject, date, size, is_read, is_starred, has_attachment, snippet, gm_thrid, labels, structure_known, instance_key)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, lower(hex(randomblob(16))))
		ON CONFLICT(folder_id, uid) DO UPDATE SET
			date = excluded.date,
			-- A local \Seen flip that hasn't reached the server yet outranks the
			-- server's flags: otherwise a re-fetch of this row (UIDVALIDITY reset,
			-- backfill) reverts a message the user already marked read.
			read_revision = read_revision + (seen_dirty = 0 AND is_read != excluded.is_read),
			is_read = CASE WHEN seen_dirty = 1 THEN is_read ELSE excluded.is_read END,
			is_starred = CASE WHEN star_dirty = 1 THEN is_starred ELSE excluded.is_starred END,
			has_attachment = CASE WHEN excluded.structure_known = 1 THEN excluded.has_attachment ELSE has_attachment END,
			snippet = CASE WHEN excluded.structure_known = 1 AND excluded.snippet <> '' THEN excluded.snippet ELSE snippet END,
			structure_known = CASE WHEN excluded.structure_known = 1 THEN 1 ELSE structure_known END,
			labels = CASE WHEN excluded.labels = '' THEN labels ELSE excluded.labels END`,
		m.Account, m.FolderID, m.UID, m.MessageID, m.InReplyTo, m.Refs, m.FromName, m.FromAddress,
		m.ToAddresses, m.CcAddresses, m.Subject, m.Date.UTC().Format(time.RFC3339), m.Size,
		b2i(m.IsRead), b2i(m.IsStarred), b2i(m.HasAttachment), m.Snippet, m.GmThrID, m.Labels, b2i(!m.StructureUnknown))
	return err
}

func scanMessage(sc interface{ Scan(...any) error }) (*Message, error) {
	m := &Message{}
	var date string
	var structureKnown bool
	err := sc.Scan(&m.ID, &m.Account, &m.FolderID, &m.UID, &m.MessageID, &m.InReplyTo, &m.Refs,
		&m.FromName, &m.FromAddress, &m.ToAddresses, &m.CcAddresses, &m.Subject, &date, &m.Size,
		&m.IsRead, &m.IsStarred, &m.HasAttachment, &m.Snippet, &m.GmThrID, &m.Labels, &structureKnown, &m.SourceFolderID, &m.InstanceKey, &m.ReadRevision)
	if err != nil {
		return nil, err
	}
	m.Date, _ = time.Parse(time.RFC3339, date)
	m.StructureUnknown = !structureKnown
	return m, nil
}

const messageCols = `id, account, COALESCE(pending_folder_id, folder_id), uid, message_id, in_reply_to, refs, from_name,
	from_address, to_addresses, cc_addresses, subject, date, size, is_read, is_starred, has_attachment, snippet, gm_thrid, labels, structure_known,
	CASE WHEN pending_folder_id IS NULL THEN 0 ELSE folder_id END, instance_key, read_revision`

// StructureRetryDue limits malformed messages to one structure request per day.
func (s *Store) StructureRetryDue(folderID int64, uid uint32, now time.Time) bool {
	var needed bool
	var retry string
	if err := s.DB.QueryRow(`SELECT `+needsMessageStructure+`, structure_retry FROM messages WHERE folder_id=? AND uid=?`, folderID, uid).Scan(&needed, &retry); err != nil {
		return false
	}
	return needed && (retry == "" || retry <= now.UTC().Format(time.RFC3339))
}

const needsMessageStructure = `(structure_known=0 OR (snippet='' AND preview_checked=0))`

func (s *Store) DueStructures(folderID int64, now time.Time, limit int) ([]uint32, error) {
	rows, err := s.DB.Query(`SELECT uid FROM messages WHERE folder_id=? AND `+needsMessageStructure+` AND structure_retry <= ? ORDER BY structure_known, id DESC LIMIT ?`, folderID, now.UTC().Format(time.RFC3339), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var uids []uint32
	for rows.Next() {
		var uid uint32
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		uids = append(uids, uid)
	}
	return uids, rows.Err()
}

func (s *Store) SetStructureRetry(folderID int64, uid uint32, next time.Time) error {
	_, err := s.DB.Exec(`UPDATE messages SET structure_retry=?, preview_checked=0 WHERE folder_id=? AND uid=?`, next.UTC().Format(time.RFC3339), folderID, uid)
	return err
}

func (s *Store) SetMessageStructure(folderID int64, uid uint32, attachment bool, snippet string, calendarCandidate bool) error {
	const update = `UPDATE messages SET structure_known=1, structure_retry='', preview_checked=1, has_attachment=?, snippet=CASE WHEN ?='' THEN snippet ELSE ? END WHERE folder_id=? AND uid=?`
	if !calendarCandidate {
		_, err := s.DB.Exec(update, b2i(attachment), snippet, snippet, folderID, uid)
		return err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(update, b2i(attachment), snippet, snippet, folderID, uid); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO calendar_mail(message_id)
		SELECT id FROM messages WHERE folder_id=? AND uid=? AND size <= 8388608 AND unixepoch(date) >= unixepoch()-45*86400
		ON CONFLICT(message_id) DO NOTHING`, folderID, uid); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) MessageByID(id int64) (*Message, error) {
	m, err := scanMessage(s.DB.QueryRow(`SELECT `+messageCols+` FROM messages WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return m, err
}

// ListMessages returns a folder's first page of messages, newest first: the
// newest limit conversations (whole), plus every conversation holding an unread
// message however old. Without the unread arm an unread message older than the
// limit-th newest is invisible to the list AND to BuildThreads, so it silently
// vanishes from the Unread filter and its thread renders short.
func (s *Store) ListMessages(folderID int64, limit int) ([]Message, error) {
	msgs, _, err := s.ListMessagesPage(folderID, "", limit)
	return msgs, err
}

// ListMessagesPage is ListMessages one page at a time — see listPage.
func (s *Store) ListMessagesPage(folderID int64, before string, limit int) ([]Message, string, error) {
	return s.ListMessagesPageUntil(folderID, before, limit, time.Time{})
}

// ListMessagesPageUntil limits a folder window by the newest message of each conversation.
// A zero end leaves the window unbounded. Otherwise end is exclusive.
func (s *Store) ListMessagesPageUntil(folderID int64, before string, limit int, end time.Time) ([]Message, string, error) {
	return s.listPage(`COALESCE(m.pending_folder_id, m.folder_id) = ?`, []any{folderID}, before, limit, end, nil)
}

// ListUnifiedInbox returns the first page of every account's inbox folder,
// newest first — the unified "All inboxes" view. Same rule as ListMessages, so
// the list can never show fewer unread threads than the tab badge counts.
func (s *Store) ListUnifiedInbox(limit int) ([]Message, error) {
	msgs, _, err := s.ListUnifiedInboxPage("", limit)
	return msgs, err
}

// ListUnifiedInboxPage is ListUnifiedInbox one page at a time — see listPage.
func (s *Store) ListUnifiedInboxPage(before string, limit int) ([]Message, string, error) {
	return s.ListUnifiedInboxPageUntil(before, limit, time.Time{})
}

// ListUnifiedInboxPageUntil applies the same exclusive upper bound to all inboxes.
func (s *Store) ListUnifiedInboxPageUntil(before string, limit int, end time.Time) ([]Message, string, error) {
	return s.listPage(`f.special_use = 'inbox'`, nil, before, limit, end, nil)
}

// ListStarredPageUntil pages conversation bands that have a starred message
// in the requested scope or a starred conversation member in another folder.
// A zero folder ID uses the unified inbox. The mail layer resolves final
// threads inside each band and filters their exact star state.
func (s *Store) ListStarredPageUntil(folderID int64, before string, limit int, end time.Time, starred map[int64]struct{}) ([]Message, string, error) {
	if folderID == 0 {
		return s.listPage(`f.special_use = 'inbox'`, nil, before, limit, end, starred)
	}
	return s.listPage(`COALESCE(m.pending_folder_id, m.folder_id) = ?`, []any{folderID}, before, limit, end, starred)
}

// ListMessagesPageByMessage is ListMessagesPage paged by message — see messagePage.
func (s *Store) ListMessagesPageByMessage(folderID int64, before string, limit int) ([]Message, string, error) {
	return s.messagePage(`COALESCE(pending_folder_id, folder_id) = ?`, []any{folderID}, before, limit)
}

// ListUnifiedInboxPageByMessage is ListUnifiedInboxPage paged by message — see messagePage.
func (s *Store) ListUnifiedInboxPageByMessage(before string, limit int) ([]Message, string, error) {
	return s.messagePage(`COALESCE(pending_folder_id, folder_id) IN (SELECT id FROM folders WHERE special_use = 'inbox')`, nil, before, limit)
}

// messagePage returns one page of a list scope, newest first, paged by MESSAGE:
// at most limit rows, whatever conversations they happen to belong to. The
// machine API pages with this, where limit is a promise about how big the
// response is; the web UI keeps listPage, whose conversation-shaped pages are
// what stop a thread rendering as two half-rows across a boundary.
//
// The cursor is listPage's, format and rationale both (read it there): a (date,
// id) position rather than an offset, because the scope churns under the pager
// — a sync inserts at the top, an archive removes from the middle — and an
// offset skips and duplicates rows across exactly that. Rows newer than the
// cursor are simply not on later pages, which is the same promise listPage
// makes. The folders subquery does what listPage's join does: a row orphaned by
// a deleted folder is invisible to the reading pane, so it stays invisible here.
func (s *Store) messagePage(where string, args []any, before string, limit int) ([]Message, string, error) {
	if date, id, ok := splitCursor(before); ok {
		where += ` AND (date < ? OR (date = ? AND id < ?))`
		args = append(args, date, date, id)
	}
	// One row past the page: that is what makes "is there more" exact instead of
	// one empty page late.
	// #nosec G202 -- where is a fixed fragment from this package; every value is bound.
	rows, err := s.DB.Query(`SELECT `+messageCols+` FROM messages WHERE `+where+
		` ORDER BY date DESC, id DESC LIMIT ?`, append(args, limit+1)...)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = rows.Close() }()
	var out []Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if len(out) <= limit { // nothing left below: the sentinel must go away
		return out, "", nil
	}
	out = out[:limit]
	last := out[limit-1]
	return out, cursorKey(last.Date.UTC().Format(time.RFC3339), last.ID), nil
}

// cursorKey builds the opaque list cursor both pagers hand out: the stored UTC
// RFC3339 date (fixed width, so it compares as a plain string, in Go and in a
// URL alike) with the row id merely breaking ties.
func cursorKey(date string, id int64) string { return date + "_" + strconv.FormatInt(id, 10) }

// splitCursor reverses cursorKey. !ok means "start at the top": an empty cursor
// is page one, and a malformed one can only come from a caller that invented it.
func splitCursor(c string) (date string, id int64, ok bool) {
	i := strings.LastIndex(c, "_") // dates hold no underscore
	if i < 0 {
		return "", 0, false
	}
	id, err := strconv.ParseInt(c[i+1:], 10, 64)
	if err != nil {
		return "", 0, false
	}
	return c[:i], id, true
}

// listPage returns one page of a list scope, newest first, paged by
// CONVERSATION rather than by row: a page holds every message of the
// conversations whose newest message falls in its band, so a page boundary can
// never cut a thread in half — LIMIT/OFFSET on date would hand BuildThreads the
// younger half of a conversation on one page and the older half on the next,
// rendering it as two half-rows.
//
// before is the opaque cursor the previous page returned ("" starts at the top);
// next is "" once the scope is exhausted, which is what makes the list's
// load-more sentinel disappear. It is a (date, id) pair rather than an offset
// because the list mutates under the user constantly — a sync inserts at the
// top, archive/delete removes in the middle — and an offset skips and
// duplicates rows across exactly that churn.
//
// NOTE: one union-find pass over the scope's threading columns per page
// fetch — the same scan ConversationCandidates runs across folders. Persist a
// thread id column if the store ever outgrows that. A page is limit
// CONVERSATIONS, so it is only as bounded as they are: one pathological
// conversation (a mailing list where every message References the same root)
// pulls all of its members into one page. Cap the members per conversation to
// the newest few if that ever shows up.
func (s *Store) listPage(where string, args []any, before string, limit int, end time.Time, starred map[int64]struct{}) ([]Message, string, error) {
	rows, err := s.conversationRows(where, args...)
	if err != nil {
		return nil, "", err
	}
	// Fold the rows into conversations: member ids, the newest member (what the
	// list sorts and pages on) and whether anything in there is unread.
	type conv struct {
		date    string // date and id of the newest member
		id      int64
		unread  bool
		starred bool
		ids     []int64
	}
	byConv := map[string]*conv{}
	order := make([]*conv, 0, len(rows))
	keys := make(map[int64]CalendarThreadKey)
	for _, r := range rows {
		c := byConv[r.Conv]
		if c == nil {
			c = &conv{}
			byConv[r.Conv] = c
			order = append(order, c)
		}
		c.ids = append(c.ids, r.ID)
		if r.CalendarThread.UID != "" {
			keys[r.ID] = r.CalendarThread
		}
		c.unread = c.unread || !r.IsRead
		if starred != nil {
			_, wholeStarred := starred[r.ID]
			c.starred = c.starred || r.IsStarred || wholeStarred
		}
		if r.sortDate > c.date || r.sortDate == c.date && r.ID > c.id {
			c.date, c.id = r.sortDate, r.ID
		}
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if a.date == b.date {
			return a.id > b.id
		}
		return a.date > b.date
	})

	var ids []int64
	endKey := ""
	if !end.IsZero() && end.UTC().Year() <= 9999 {
		endKey = end.UTC().Format(time.RFC3339)
	}
	beforeDate, beforeID, paged := splitCursor(before)
	next, n, more := "", 0, false
	for _, c := range order {
		if endKey != "" && c.date >= endKey || starred != nil && !c.starred {
			continue
		}
		unreadTail := starred == nil && c.unread
		if paged && (c.date > beforeDate || c.date == beforeDate && c.id >= beforeID || unreadTail) {
			continue // already delivered: newer than the cursor, or unread on page one
		}
		if n < limit {
			ids = append(ids, c.ids...)
			next = cursorKey(c.date, c.id)
			n++
			continue
		}
		if !paged && unreadTail {
			// Page one keeps every unread conversation, however old — the window
			// rule ListMessages has always promised. Keep sweeping for more of
			// them rather than breaking out here.
			ids = append(ids, c.ids...)
			continue
		}
		more = true
		if paged {
			break // later pages have no unread tail to sweep up
		}
	}
	if !more { // nothing left below this page: the sentinel must go away
		next = ""
	}
	if len(ids) == 0 {
		return nil, "", nil
	}
	in := make([]string, len(ids))
	for i, id := range ids {
		in[i] = strconv.FormatInt(id, 10)
	}
	// #nosec G202 -- the interpolated ids are int64 primary keys just read out of
	// this same table, never user input.
	msgRows, err := s.DB.Query(`SELECT ` + messageCols + ` FROM messages
		WHERE id IN (` + strings.Join(in, ",") + `) ORDER BY date DESC, id DESC`)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = msgRows.Close() }()
	var out []Message
	for msgRows.Next() {
		m, err := scanMessage(msgRows)
		if err != nil {
			return nil, "", err
		}
		m.CalendarThread = keys[m.ID]
		out = append(out, *m)
	}
	return out, next, msgRows.Err()
}

// convRow is one message row's threading facts — enough to group a scope into
// conversations without loading whole messages.
type convRow struct {
	ID, FolderID                        int64
	Account, MessageID, Refs, InReplyTo string
	sortDate                            string // stored UTC RFC3339, so it sorts as a plain string
	GmThrID, InstanceKey                string
	CalendarThread                      CalendarThreadKey
	IsRead, IsStarred                   bool
	priority                            int
	Conv                                string // the conversation band's union-find root
}

// conversationRows groups the messages matching where (a fragment over
// `messages m JOIN folders f`) into conversations with a union-find over
// Message-ID/References, invitation keys, and provider thread IDs. These bands
// can include separate JWZ threads, but a page cut between bands preserves every
// thread the finer grouping would keep together.
//
// The join is what drops rows orphaned by a deleted folder (e.g. an account
// renamed in config.toml): they are invisible to the reading pane, so they must
// stay invisible to the list and to the size count too.
func (s *Store) conversationRows(where string, args ...any) ([]convRow, error) {
	// #nosec G202 -- where is a fixed fragment from this package; every value is bound.
	rows, err := s.DB.Query(`SELECT m.id, f.id, m.account, m.date, m.is_read, m.is_starred, m.message_id, m.refs, m.in_reply_to,
		m.gm_thrid, m.instance_key, CASE f.special_use WHEN 'inbox' THEN 0 WHEN 'sent' THEN 1 ELSE 2 END, `+calendarThreadColumns+`
		FROM messages m JOIN folders f ON f.id = COALESCE(m.pending_folder_id, m.folder_id) `+calendarThreadJoin+` WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	parent := map[string]string{}
	var find func(string) string
	find = func(k string) string {
		p, ok := parent[k]
		if !ok {
			parent[k] = k
			return k
		}
		if p == k {
			return k
		}
		r := find(p)
		parent[k] = r
		return r
	}
	union := func(a, b string) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[ra] = rb
		}
	}

	var out []convRow
	calendarAnchor := map[CalendarThreadKey]string{}
	providerAnchor := map[string]string{}
	for rows.Next() {
		var r convRow
		ct := &r.CalendarThread
		if err := rows.Scan(&r.ID, &r.FolderID, &r.Account, &r.sortDate, &r.IsRead, &r.IsStarred, &r.MessageID, &r.Refs, &r.InReplyTo, &r.GmThrID, &r.InstanceKey, &r.priority,
			&ct.Account, &ct.Organizer, &ct.UID, &ct.RecurrenceID); err != nil {
			return nil, err
		}
		// Real references may span accounts. The JWZ pass handles separate
		// copies across accounts and provider thread IDs stay account-scoped.
		r.Conv = strings.Trim(strings.TrimSpace(r.MessageID), "<> ")
		if r.Conv == "" {
			r.Conv = "\x00row\x00" + strconv.FormatInt(r.ID, 10)
		}
		find(r.Conv)
		refIDs := splitIDs(r.Refs)
		if len(refIDs) == 0 {
			refIDs = splitIDs(r.InReplyTo)
		}
		for _, rid := range refIDs {
			union(r.Conv, rid)
		}
		if r.GmThrID != "" {
			key := r.Account + "\x00" + r.GmThrID
			if first, ok := providerAnchor[key]; ok {
				union(r.Conv, first)
			} else {
				providerAnchor[key] = r.Conv
			}
		}
		if ct.UID != "" {
			if first, ok := calendarAnchor[*ct]; ok {
				union(r.Conv, first)
			} else {
				calendarAnchor[*ct] = r.Conv
			}
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Roots only settle once every union is in.
	for i := range out {
		out[i].Conv = find(out[i].Conv)
	}
	return out, nil
}

// ConversationBand holds the threading metadata for candidate messages, and
// maps each requested ID to the copy kept for that account and Message-ID.
// The mail layer applies the same final grouping for badges and the reader.
type ConversationBand struct {
	Messages []Message
	Members  map[int64]int64
	Copies   map[int64][]Message // additional message rows keyed by representative ID
}

// ConversationCandidates finds the complete bands containing ids in one scan
// across folders, including Sent and older messages outside the list window.
func (s *Store) ConversationCandidates(ids []int64) ([]ConversationBand, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.conversationRows("1 = 1")
	if err != nil {
		return nil, err
	}
	requested := make(map[int64]bool, len(ids))
	for _, id := range ids {
		requested[id] = true
	}
	return conversationBands(rows, requested), nil
}

// StarredConversationCandidates resolves complete conversations only for the
// bands with a starred message. An inbox row can inherit a star from Sent or
// another folder, so the scan covers all folders before selecting the bands.
func (s *Store) StarredConversationCandidates() ([]ConversationBand, error) {
	rows, err := s.conversationRows("1 = 1")
	if err != nil {
		return nil, err
	}
	starred := make(map[string]bool)
	for _, row := range rows {
		if row.IsStarred {
			starred[row.Conv] = true
		}
	}
	requested := make(map[int64]bool)
	for _, row := range rows {
		if starred[row.Conv] {
			requested[row.ID] = true
		}
	}
	return conversationBands(rows, requested), nil
}

func conversationBands(rows []convRow, requested map[int64]bool) []ConversationBand {
	bands := make(map[string][]convRow)
	for _, r := range rows {
		if requested[r.ID] {
			bands[r.Conv] = nil
		}
	}
	for _, r := range rows {
		if _, ok := bands[r.Conv]; ok {
			bands[r.Conv] = append(bands[r.Conv], r)
		}
	}

	out := make([]ConversationBand, 0, len(bands))
	for _, rows := range bands {
		// Indexed copies take precedence, so a reply referencing an invitation
		// joins the invitation thread even when a Sent copy shares its ID.
		// Prefer Inbox, then Sent, as targets for message actions.
		sort.Slice(rows, func(i, j int) bool {
			a, b := rows[i], rows[j]
			if (a.CalendarThread.UID != "") != (b.CalendarThread.UID != "") {
				return a.CalendarThread.UID != ""
			}
			if a.priority != b.priority {
				return a.priority < b.priority
			}
			return a.ID < b.ID
		})
		band := ConversationBand{Members: make(map[int64]int64), Copies: make(map[int64][]Message)}
		copies := make(map[string]int64, len(rows))
		for _, r := range rows {
			key := r.Account + "\x00" + r.MessageID
			representative := copies[key]
			if r.MessageID == "" || representative == 0 {
				representative = r.ID
				copies[key] = r.ID
				date, _ := time.Parse(time.RFC3339, r.sortDate)
				band.Messages = append(band.Messages, Message{
					ID: r.ID, FolderID: r.FolderID, Account: r.Account, Date: date, IsRead: r.IsRead, IsStarred: r.IsStarred,
					MessageID: r.MessageID, Refs: r.Refs, InReplyTo: r.InReplyTo, GmThrID: r.GmThrID,
					CalendarThread: r.CalendarThread, InstanceKey: r.InstanceKey,
				})
			} else {
				band.Copies[representative] = append(band.Copies[representative], Message{
					ID: r.ID, FolderID: r.FolderID, Account: r.Account, IsStarred: r.IsStarred, MessageID: r.MessageID, InstanceKey: r.InstanceKey,
				})
			}
			if requested[r.ID] {
				band.Members[r.ID] = representative
			}
		}
		out = append(out, band)
	}
	return out
}

// LoadConversationMessages loads the full message rows after grouping the
// candidates, preserving their calendar keys and order.
func (s *Store) LoadConversationMessages(candidates []Message) ([]Message, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	ids := make([]string, len(candidates))
	for i, m := range candidates {
		ids[i] = strconv.FormatInt(m.ID, 10)
	}

	// #nosec G202 -- the ids are int64 primary keys read out of this table.
	rows, err := s.DB.Query(`SELECT ` + messageCols + ` FROM messages
		WHERE id IN (` + strings.Join(ids, ",") + ")")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	messages := make(map[int64]Message, len(candidates))
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		messages[m.ID] = *m
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Message, 0, len(messages))
	for _, candidate := range candidates {
		if m, ok := messages[candidate.ID]; ok {
			m.CalendarThread = candidate.CalendarThread
			out = append(out, m)
		}
	}
	return out, nil
}

// splitIDs splits a Message-ID / References / In-Reply-To value into bare ids.
func splitIDs(s string) []string {
	fields := strings.Fields(s)
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if id := strings.Trim(f, "<> \t"); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// SetLabels stores the space-joined label set for a message, reporting whether
// the row actually moved. See changed().
func (s *Store) SetLabels(id int64, labels string) (bool, error) {
	return changed(s.DB.Exec(`UPDATE messages SET labels = ? WHERE id = ? AND labels != ?`, labels, id, labels))
}

// changed turns an UPDATE result into "did this write anything". The sync path
// uses it to tell a real change on the server from an echo of one mimux made
// itself: the setters below only touch a row whose value differs, so a write
// that affected nothing is a no-op the caller must stay quiet about.
func changed(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DistinctLabels returns every distinct non-empty labels column value — the
// raw space-joined rows, since splitting them into individual labels is
// mail.AllLabels' job (store can't import mail). Feeds the add-label
// autocomplete. NOTE: one DISTINCT over a short column, no index; add one
// if the message table ever gets big enough for it to show.
func (s *Store) DistinctLabels() ([]string, error) {
	rows, err := s.DB.Query(`SELECT DISTINCT labels FROM messages WHERE labels != ''`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// FolderUIDs returns the set of UIDs currently stored for a folder, for
// reconciling against the server (detecting expunged messages) and for the
// backfill's "do we already have this one". New pending moves still hold their
// real folder and UID. Legacy pending rows carry an unverified UID and are
// excluded until the server confirms their location.
func (s *Store) FolderUIDs(folderID int64) (map[uint32]bool, error) {
	rows, err := s.DB.Query(`SELECT uid FROM messages WHERE folder_id = ? AND pending_move = 0`, folderID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[uint32]bool{}
	for rows.Next() {
		var u uint32
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out[u] = true
	}
	return out, rows.Err()
}

// LegacyPendingMessages finds rows staged by older versions that put the
// source UID in the destination folder.
func (s *Store) LegacyPendingMessages(folderID int64) ([]Message, error) {
	rows, err := s.DB.Query(`SELECT id, uid, message_id FROM messages WHERE folder_id = ? AND pending_move = 1`, folderID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var pending []Message
	for rows.Next() {
		var msg Message
		if err := rows.Scan(&msg.ID, &msg.UID, &msg.MessageID); err != nil {
			return nil, err
		}
		pending = append(pending, msg)
	}
	return pending, rows.Err()
}

func (s *Store) ResolveLegacyPendingMessage(id int64, keep bool) error {
	query := `UPDATE messages SET pending_move = 0 WHERE id = ? AND pending_move = 1`
	if !keep {
		query = `DELETE FROM messages WHERE id = ? AND pending_move = 1`
	}
	_, err := s.DB.Exec(query, id)
	return err
}

// FolderLabels returns every stored message's label value in a folder, keyed
// by UID — sync's cheap way (one query for the whole folder, like FolderUIDs)
// to look up what to merge newly-fetched flags into without a query per
// message. A UID absent from the result is a message not yet stored.
func (s *Store) FolderLabels(folderID int64) (map[uint32]string, error) {
	rows, err := s.DB.Query(`SELECT uid, labels FROM messages WHERE folder_id = ?`, folderID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[uint32]string{}
	for rows.Next() {
		var u uint32
		var l string
		if err := rows.Scan(&u, &l); err != nil {
			return nil, err
		}
		out[u] = l
	}
	return out, rows.Err()
}

// MaxUID returns the highest stored UID in a folder, 0 if empty.
func (s *Store) MaxUID(folderID int64) (uint32, error) {
	var u sql.NullInt64
	if err := s.DB.QueryRow(`SELECT MAX(uid) FROM messages WHERE folder_id = ?`, folderID).Scan(&u); err != nil {
		return 0, err
	}
	return uint32(u.Int64), nil // #nosec G115 -- UID fits uint32 by protocol
}

// MessageUIDByMessageID resolves a folder's UID for a Message-ID (highest wins
// if a server kept more than one copy), 0 when the folder holds none. It is how
// a draft revision APPENDed to a server that reported no APPENDUID gets located
// after the folder syncs.
func (s *Store) MessageUIDByMessageID(folderID int64, messageID string) (uint32, error) {
	var u sql.NullInt64
	if err := s.DB.QueryRow(`SELECT MAX(uid) FROM messages WHERE folder_id = ? AND message_id = ?`,
		folderID, messageID).Scan(&u); err != nil {
		return 0, err
	}
	return uint32(u.Int64), nil // #nosec G115 -- UID fits uint32 by protocol
}

// MessageUIDsByMessageID returns every UID in a folder carrying one Message-ID,
// lowest first. Normally exactly one; more than one only when a draft push left
// a revision behind, which is what mail.sweepDraftSiblings cleans up.
func (s *Store) MessageUIDsByMessageID(folderID int64, messageID string) ([]uint32, error) {
	if messageID == "" {
		return nil, nil
	}
	rows, err := s.DB.Query(`SELECT uid FROM messages WHERE folder_id = ? AND message_id = ? ORDER BY uid`,
		folderID, messageID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []uint32
	for rows.Next() {
		var u int64
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, uint32(u)) // #nosec G115 -- UID fits uint32 by protocol
	}
	return out, rows.Err()
}

const setReadSQL = `UPDATE messages SET is_read = ?, seen_dirty = 1, read_revision = read_revision + 1 WHERE id = ?`

// SetRead records a LOCAL read/unread decision: it flips is_read and marks the
// \Seen push as still owed (seen_dirty). Every local entry point goes through
// here — the read handler, mark-read-at-open, filter rules — so the intent
// survives a failed/timed-out IMAP push and a restart, and sync can't overwrite
// it in the meantime. the mail worker clears the marker once the flag is
// on the server; the account worker retries it every cycle until then.
func (s *Store) SetRead(id int64, read bool) error {
	_, err := s.DB.Exec(setReadSQL, b2i(read), id)
	return err
}

// MarkReadOnOpen records the new state and its revision in the reader snapshot.
func (s *Store) MarkReadOnOpen(msg *Message) error {
	var revision int64
	if err := s.DB.QueryRow(setReadSQL+` AND instance_key = ? RETURNING read_revision`, 1, msg.ID, msg.InstanceKey).Scan(&revision); err != nil {
		return err
	}
	msg.IsRead, msg.ReadRevision = true, revision
	return nil
}

// SetReadFromServer applies the server's \Seen truth during sync, reporting
// whether the row actually moved (see changed()). It skips rows whose own \Seen
// push is still owed — those are ahead of the server, not behind it, and
// overwriting them is exactly how a mark-read "came back unread".
func (s *Store) SetReadFromServer(id int64, read bool) (bool, error) {
	return changed(s.DB.Exec(`UPDATE messages SET is_read = ?, read_revision = read_revision + 1 WHERE id = ? AND seen_dirty = 0 AND is_read != ?`,
		b2i(read), id, b2i(read)))
}

// ClearSeenDirty marks a message's \Seen state as confirmed on the server. The
// is_read guard makes it a no-op when the user has since toggled again — that
// newer state is still owed a push of its own.
func (s *Store) ClearSeenDirty(id int64, read bool) error {
	_, err := s.DB.Exec(`UPDATE messages SET seen_dirty = 0 WHERE id = ? AND is_read = ?`, id, b2i(read))
	return err
}

// DirtySeen returns an account's messages whose \Seen push is still owed,
// oldest first, for the worker to retry.
func (s *Store) DirtySeen(account string, limit int) ([]Message, error) {
	rows, err := s.DB.Query(`SELECT `+messageCols+` FROM messages
		WHERE account = ? AND seen_dirty = 1 ORDER BY id LIMIT ?`, account, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

// SetStarred records a local \Flagged change and leaves it queued for IMAP.
func (s *Store) SetStarred(id int64, starred bool) (bool, error) {
	return changed(s.DB.Exec(`UPDATE messages SET is_starred = ?, star_dirty = 1 WHERE id = ? AND is_starred != ?`,
		b2i(starred), id, b2i(starred)))
}

// SetThreadStarred writes the whole local \Flagged change in one statement.
func (s *Store) SetThreadStarred(ids []int64, starred bool) error {
	values, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`UPDATE messages SET is_starred = ?, star_dirty = 1
		WHERE id IN (SELECT value FROM json_each(?)) AND is_starred != ?`, b2i(starred), string(values), b2i(starred))
	return err
}

// SetStarredFromServer ignores stale remote flags while a local write is owed.
func (s *Store) SetStarredFromServer(id int64, starred bool) (bool, error) {
	return changed(s.DB.Exec(`UPDATE messages SET is_starred = ? WHERE id = ? AND star_dirty = 0 AND is_starred != ?`,
		b2i(starred), id, b2i(starred)))
}

// ClearStarDirty confirms the applied flag unless a newer local choice superseded it.
func (s *Store) ClearStarDirty(id int64, starred bool) error {
	_, err := s.DB.Exec(`UPDATE messages SET star_dirty = 0 WHERE id = ? AND is_starred = ?`, id, b2i(starred))
	return err
}

// DirtyStarred returns pending flag changes in source mailbox order. Legacy
// moves must be reconciled before their UIDs can be used.
func (s *Store) DirtyStarred(account string, limit int) ([]Message, error) {
	rows, err := s.DB.Query(`SELECT `+messageCols+` FROM messages
		WHERE account = ? AND star_dirty = 1 AND pending_move = 0 AND folder_id IN (SELECT id FROM folders WHERE account = ?)
		ORDER BY folder_id, is_starred, id LIMIT ?`, account, account, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

// DeleteMessageByUID removes a single message row (used when the server
// reports it moved/expunged).
func (s *Store) DeleteMessageByUID(folderID int64, uid uint32) error {
	_, err := s.DB.Exec(`DELETE FROM messages WHERE folder_id = ? AND uid = ?`, folderID, uid)
	return err
}

func (s *Store) DeleteMessage(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM messages WHERE id = ?`, id)
	return err
}

type MessageMove struct {
	ID       int64
	SourceID int64
	TargetID int64
	Account  string
	// InstanceKey is set by callers that checked the message before staging.
	InstanceKey *string
}

var ErrMessageMoveChanged = errors.New("message location changed or another move is pending")

// StageMessageMoves changes the visible folder of every message in one write.
// The source IMAP location stays valid during the undo window.
func (s *Store) StageMessageMoves(moves []MessageMove) error {
	return s.updateMessageMoves(moves, `UPDATE messages SET pending_folder_id = ?
		WHERE pending_folder_id IS NULL AND pending_move = 0 AND id = ? AND folder_id = ? AND instance_key = COALESCE(?, instance_key)`)
}

// CancelMessageMoves returns staged messages to their source folders. The
// destination guard keeps an old undo from clearing a different placement.
func (s *Store) CancelMessageMoves(moves []MessageMove) error {
	return s.updateMessageMoves(moves, `UPDATE messages SET pending_folder_id = NULL
		WHERE pending_folder_id = ? AND id = ? AND folder_id = ? AND instance_key = COALESCE(?, instance_key)`)
}

func (s *Store) updateMessageMoves(moves []MessageMove, query string) error {
	if len(moves) == 0 {
		return nil
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, move := range moves {
		ok, err := changed(tx.Exec(query, move.TargetID, move.ID, move.SourceID, move.InstanceKey))
		if err != nil {
			return err
		}
		if !ok {
			return ErrMessageMoveChanged
		}
	}
	return tx.Commit()
}

// ResetMessageMoves reverts optimistic placements left by a stopped process.
// Sync reconciles any IMAP work that completed before the process stopped.
func (s *Store) ResetMessageMoves() error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE folders SET unread_count =
		(SELECT COUNT(*) FROM messages WHERE folder_id = folders.id AND is_read = 0)
		WHERE id IN (
			SELECT folder_id FROM messages WHERE pending_folder_id IS NOT NULL
			UNION SELECT pending_folder_id FROM messages WHERE pending_folder_id IS NOT NULL
		)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE messages SET pending_folder_id = NULL WHERE pending_folder_id IS NOT NULL`); err != nil {
		return err
	}
	return tx.Commit()
}

// CompleteMessageMove binds the returned UID only within the generation the
// destination cache describes. An empty, never-synced cache can adopt the
// reported generation. Otherwise an unverified mapping leaves the destination
// cache for sync to reconcile and drops the row whose source UID is now gone.
func (s *Store) CompleteMessageMove(id int64, target *Folder, uid, uidValidity uint32) (bool, error) {
	if uid == 0 || uidValidity == 0 {
		return false, s.DeleteMessage(id)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	valid, err := changed(tx.Exec(`UPDATE folders SET uidvalidity = ? WHERE id = ? AND account = ? AND name = ?
		AND (uidvalidity = ? OR (uidvalidity = 0 AND NOT EXISTS (
			SELECT 1 FROM messages WHERE folder_id = folders.id)))`,
		uidValidity, target.ID, target.Account, target.Name, uidValidity))
	if err != nil {
		return false, err
	}
	if !valid {
		if _, err := tx.Exec(`DELETE FROM messages WHERE id = ?`, id); err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	// A row already holding this UID in the same generation represents the
	// same message. Keep the original row and its local metadata.
	if _, err := tx.Exec(`DELETE FROM messages WHERE folder_id = ? AND uid = ? AND id != ?
		AND EXISTS (SELECT 1 FROM messages WHERE id = ?)`, target.ID, uid, id, id); err != nil {
		return false, err
	}
	stored, err := changed(tx.Exec(`UPDATE messages SET folder_id = ?, uid = ?, pending_move = 0, pending_folder_id = NULL WHERE id = ?`,
		target.ID, uid, id))
	if err != nil {
		return false, err
	}
	return stored, tx.Commit()
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
