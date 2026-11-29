// SPDX-License-Identifier: AGPL-3.0-only
package mail

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/mattmezza/mimux/internal/store"
)

// The warmer is a second IMAP connection per account whose only job is to fetch
// and cache inbox bodies before the user opens them — a cold BODY[] fetch on
// click is what made opening a message slow. It never uses a.submit, so it can
// never queue behind (or ahead of) an interactive command: those keep the
// worker connection to themselves.
//
// It also never touches a.setStatus: account health in the status bar is the
// interactive worker's story, and a warmer hiccup must not read as "error".

// NOTE: 200 rows per query, one message per FETCH. Collect()
// buffers whole raw messages, so a chunk of N holds N × up to 25MB at once —
// nothing is waiting on this loop, so it trades that spike for round trips.
// Raise warmChunk only with a streaming fetch (FetchCommand.Next) behind it.
// The total is bounded by the body-cache size (Settings → Syncing), not by the
// synced history: the warmer fills the newest N inbox messages and the same
// pass prunes everything below them. Other folders cache only what the user
// opened, and nothing prunes those — human click rate is the bound there.
const (
	warmBatch    = 200
	warmChunk    = 1
	warmChunkGap = 100 * time.Millisecond
)

// warmFolders are the special-use folders worth warming, in order. The inbox is
// where reading happens; the Drafts folder is where opening a draft written on
// another device otherwise pays a cold BODY[] fetch — for adopting one, twice
// over. Both answer to the same body-cache size, and a Drafts folder holds a
// handful of messages against an inbox's thousands, so the second pass costs an
// extra SELECT and next to nothing else.
var warmFolders = []string{"inbox", "drafts"}

func (a *account) signalWarm() {
	select {
	case a.warm <- struct{}{}:
	default:
	}
}

// runWarmer is the warmer's connect/backoff supervisor, mirroring run but
// logging instead of reporting status.
func (a *account) runWarmer(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		c, err := a.connect()
		if err != nil {
			if errors.Is(err, ErrNoToken) {
				// Park until the OAuth callback (Manager.Wake) or a sync signals us.
				select {
				case <-ctx.Done():
					return
				case <-a.warm:
				}
				continue
			}
			slog.Debug("warmer connect failed", "account", a.cfg.Name, "err", err)
			if sleep(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff)
			continue
		}
		backoff = time.Second
		err = a.warmSession(ctx, c)
		_ = c.Logout()
		_ = c.Close()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Warn("warmer session ended", "account", a.cfg.Name, "err", err)
		}
		if sleep(ctx, backoff) {
			return
		}
		backoff = nextBackoff(backoff)
	}
}

// warmSession warms once on connect, then on every signal until ctx ends.
func (a *account) warmSession(ctx context.Context, c *imapclient.Client) error {
	for {
		if err := a.warmPass(ctx, c); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-a.warm:
		}
	}
}

// warmPass warms each of warmFolders in turn.
func (a *account) warmPass(ctx context.Context, c *imapclient.Client) error {
	_, _, _, cacheSize := a.syncSettings()
	for _, special := range warmFolders {
		f, err := a.m.st.FolderBySpecial(a.cfg.Name, special)
		if err != nil || f == nil {
			continue // not synced yet: the first sync will signal us
		}
		if err := a.warmFolder(ctx, c, f, cacheSize); err != nil {
			return err
		}
	}
	return nil
}

// warmFolder trims one folder's body cache to its configured size, then caches
// every uncached body inside it, a batch at a time. It stops when a batch caches
// nothing new, so messages that never resolve (expunged UIDs, unparseable
// bodies) can't spin the loop. A cache size of 0 means "off": prune everything
// and fetch bodies only when the user opens them.
func (a *account) warmFolder(ctx context.Context, c *imapclient.Client, folder *store.Folder, cacheSize int) error {
	if n, err := a.m.st.PruneMessageBodies(folder.ID, cacheSize); err != nil {
		slog.Debug("body cache prune failed", "account", a.cfg.Name, "err", err)
	} else if n > 0 {
		slog.Debug("body cache pruned", "account", a.cfg.Name, "folder", folder.Name, "dropped", n, "keep", cacheSize)
	}
	if cacheSize <= 0 {
		return nil
	}
	selected := false
	for ctx.Err() == nil {
		msgs, err := a.m.st.MessagesWithoutBody(folder.ID, cacheSize, warmBatch)
		if err != nil || len(msgs) == 0 {
			return nil
		}
		if !selected {
			if _, err := c.Select(folder.Name, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
				return err
			}
			selected = true
		}
		saved := 0
		for i := 0; i < len(msgs); i += warmChunk {
			if ctx.Err() != nil {
				return nil
			}
			end := min(i+warmChunk, len(msgs))
			n, err := a.warmFetch(c, msgs[i:end])
			if err != nil {
				return err
			}
			saved += n
			if sleep(ctx, warmChunkGap) { // stay polite between commands
				return nil
			}
		}
		if saved == 0 {
			return nil
		}
	}
	return nil
}

// warmFetch fetches and caches one chunk of bodies, returning how many it
// stored. UIDs the server no longer has are simply absent from the response.
func (a *account) warmFetch(c *imapclient.Client, msgs []store.Message) (int, error) {
	set := imap.UIDSet{}
	byUID := make(map[imap.UID]*store.Message, len(msgs))
	for i := range msgs {
		uid := imap.UID(msgs[i].UID)
		set.AddNum(uid)
		byUID[uid] = &msgs[i]
	}
	data, err := c.Fetch(set, &imap.FetchOptions{
		UID:         true,
		BodySection: []*imap.FetchItemBodySection{{Peek: true}},
	}).Collect()
	if err != nil {
		return 0, err
	}
	saved := 0
	for _, buf := range data {
		msg := byUID[buf.UID]
		if msg == nil || len(buf.BodySection) == 0 {
			continue
		}
		body := parseBody(buf.BodySection[0].Bytes)
		blob, err := encodeBody(body)
		if err != nil {
			continue
		}
		if err := a.m.st.SaveMessageBody(msg.ID, blob); err != nil {
			continue
		}
		if msg.Snippet == "" {
			a.m.saveMissingPreview(msg.ID, body)
		}
		saved++
		// Deliberately NOT m.bodies.put: the LRU holds 32 entries and is shared
		// with the reading pane, so warming it would evict what the user is
		// actually reading. The SQLite cache is what makes the open fast.
	}
	return saved, nil
}
