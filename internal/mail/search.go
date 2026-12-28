// SPDX-License-Identifier: AGPL-3.0-only
package mail

import (
	"context"
	"errors"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/mattmezza/mimux/internal/search"
	"github.com/mattmezza/mimux/internal/store"
)

// Criteria maps a parsed SearchQuery to IMAP SEARCH criteria. in:/label: are
// handled by folder selection, not criteria, and are ignored here.
//
// NOTE: go-imap/v2 beta.8 has no X-GM-RAW support, so Gmail accounts use
// the same standard criteria as everyone else; has:attachment / has:link have
// no portable IMAP key and are dropped from the server query (local search
// still applies them). Upgrade path: switch on account provider + raw command
// once the library exposes extended SEARCH keys.
func Criteria(q *search.SearchQuery) *imap.SearchCriteria {
	c := &imap.SearchCriteria{}
	for _, t := range q.Terms {
		sub := imap.SearchCriteria{}
		switch t.Op {
		case "from":
			sub.Header = []imap.SearchCriteriaHeaderField{{Key: "FROM", Value: t.Value}}
		case "to":
			sub.Header = []imap.SearchCriteriaHeaderField{{Key: "TO", Value: t.Value}}
		case "cc":
			sub.Header = []imap.SearchCriteriaHeaderField{{Key: "CC", Value: t.Value}}
		case "subject":
			sub.Header = []imap.SearchCriteriaHeaderField{{Key: "SUBJECT", Value: t.Value}}
		case "body":
			sub.Body = []string{t.Value}
		case "text":
			sub.Text = []string{t.Value}
		case "label":
			sub.Header = []imap.SearchCriteriaHeaderField{{Key: "X-GM-LABELS", Value: t.Value}}
		case "is":
			switch t.Value {
			case "unread":
				sub.NotFlag = []imap.Flag{imap.FlagSeen}
			case "read":
				sub.Flag = []imap.Flag{imap.FlagSeen}
			case "starred":
				sub.Flag = []imap.Flag{imap.FlagFlagged}
			}
		case "before":
			sub.Before = t.Date
		case "after":
			sub.Since = t.Date
		case "larger":
			sub.Larger = t.Num
		case "smaller":
			sub.Smaller = t.Num
		default:
			continue // has/in and anything else: no portable IMAP key
		}
		if t.Neg {
			c.Not = append(c.Not, sub)
		} else {
			c.And(&sub)
		}
	}
	return c
}

// SearchFolder runs an IMAP UID SEARCH in one folder and returns the matching
// UIDs. It goes through the account worker's command channel, so at most one
// SEARCH per account runs at a time.
func (m *Manager) SearchFolder(ctx context.Context, account string, folder *store.Folder, crit *imap.SearchCriteria) ([]uint32, error) {
	a := m.account(account)
	if a == nil {
		return nil, errors.New("account is unavailable")
	}
	var uids []uint32
	err := a.submitRO(ctx, func(c *imapclient.Client) error {
		if _, err := c.Select(folder.Name, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
			return err
		}
		data, err := c.UIDSearch(crit, nil).Wait()
		if err != nil {
			return err
		}
		for _, u := range data.AllUIDs() {
			uids = append(uids, uint32(u))
		}
		return nil
	})
	return uids, err
}

// CacheEnvelopes fetches envelopes for the given UIDs that aren't already
// cached locally and upserts them, so server-search hits are renderable. It
// returns the message ids (cached + newly fetched), preserving uids order.
func (m *Manager) CacheEnvelopes(ctx context.Context, account string, folder *store.Folder, uids []uint32) ([]int64, error) {
	var missing []uint32
	for _, u := range uids {
		msg, _ := m.st.MessageByFolderUID(folder.ID, u)
		if msg == nil {
			missing = append(missing, u)
		}
	}
	if len(missing) > 0 {
		a := m.account(account)
		if a != nil {
			err := a.submitRO(ctx, func(c *imapclient.Client) error {
				if _, err := c.Select(folder.Name, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
					return err
				}
				set := imap.UIDSet{}
				for _, u := range missing {
					set.AddNum(imap.UID(u))
				}
				opts := &imap.FetchOptions{
					UID: true, Flags: true, Envelope: true, InternalDate: true, RFC822Size: true,
					BodySection: []*imap.FetchItemBodySection{snippetSection, refsHeaderSection},
				}
				buffers, err := c.Fetch(set, opts).Collect()
				if err != nil {
					return err
				}
				for _, buf := range buffers {
					if buf.Envelope == nil {
						continue
					}
					// "" prevLabels: this loop only runs for UIDs MessageByFolderUID
					// already confirmed aren't stored yet, so there is nothing to merge.
					msg := messageFromBuffer(account, folder.ID, buf, "")
					msg.Snippet = ""
					msg.StructureUnknown = true
					if err := m.st.UpsertMessage(msg); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
	}
	var ids []int64
	for _, u := range uids {
		if msg, _ := m.st.MessageByFolderUID(folder.ID, u); msg != nil {
			ids = append(ids, msg.ID)
		}
	}
	return ids, nil
}

// Broadcast pushes an arbitrary event to SSE subscribers (used by the search
// orchestration in the server package).
func (m *Manager) Broadcast(eventType, data string) {
	m.hub.broadcast(Event{Type: eventType, Data: data})
}

// SearchTimeout bounds each account's server search.
const SearchTimeout = 10 * time.Second

// SearchFolders returns the folders to search for an account under a scope,
// skipping Trash/Spam unless the query names them via in:. For folder scope the
// caller passes the single current folder directly, so this covers account/all.
//
// NOTE: "all mail"/archive is included; only trash+spam are skipped by
// default, matching what people expect from a mail search.
func (m *Manager) SearchFolders(account string, q *search.SearchQuery) []store.Folder {
	folders, _ := m.st.ListFolders(account)
	named := map[string]bool{}
	for _, t := range q.Terms {
		if t.Op == "in" {
			named[t.Value] = true
		}
	}
	var out []store.Folder
	for _, f := range folders {
		if (f.SpecialUse == "trash" || f.SpecialUse == "spam") && !named[f.SpecialUse] {
			continue
		}
		out = append(out, f)
	}
	return out
}

// SearchAccounts resolves which account names participate in a server search
// under a scope. Moved down from internal/server so the SSE search UI and the
// pro API's async search jobs resolve scope identically.
func (m *Manager) SearchAccounts(scope search.Scope, account string, folderID int64) []string {
	switch scope {
	case search.ScopeFolder:
		if f, _ := m.st.FolderByID(folderID); f != nil {
			return []string{f.Account}
		}
		return nil
	case search.ScopeAccount:
		if account != "" {
			return []string{account}
		}
		if f, _ := m.st.FolderByID(folderID); f != nil {
			return []string{f.Account}
		}
	}
	out := make([]string, 0, len(m.cfg.Accounts))
	for _, a := range m.cfg.Accounts {
		out = append(out, a.Name)
	}
	return out
}

// ProviderResult distinguishes no matches from a partial response. Only complete
// results may be shared across searches via the server-side ID cache.
type ProviderResult struct {
	IDs        []int64
	Incomplete bool
}

// SearchProvider searches one account. Progress includes the folder count before
// the first IMAP command and the new hits after each attempt, including misses.
func (m *Manager) SearchProvider(account string, q *search.SearchQuery, scope search.Scope, folderID int64, progress func(processed, total int, hits []int64)) ProviderResult {
	ctx, cancel := context.WithTimeout(context.Background(), SearchTimeout)
	defer cancel()
	var folders []store.Folder
	if scope == search.ScopeFolder {
		if f, _ := m.st.FolderByID(folderID); f != nil && f.Account == account {
			folders = []store.Folder{*f}
		}
	} else {
		folders = m.SearchFolders(account, q)
	}
	if progress != nil {
		progress(0, len(folders), nil)
	}
	result := ProviderResult{Incomplete: len(folders) == 0}
	crit := Criteria(q)
	for i, folder := range folders {
		if ctx.Err() != nil {
			result.Incomplete = true
			break
		}
		uids, err := m.SearchFolder(ctx, account, &folder, crit)
		var hits []int64
		if err == nil && len(uids) > 0 {
			hits, err = m.CacheEnvelopes(ctx, account, &folder, uids)
		}
		if err != nil || len(hits) != len(uids) {
			result.Incomplete = true
		}
		result.IDs = append(result.IDs, hits...)
		if progress != nil {
			progress(i+1, len(folders), hits)
		}
	}
	return result
}
