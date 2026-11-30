// SPDX-License-Identifier: AGPL-3.0-only
package store

import (
	"fmt"
	"sort"
	"time"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/filter"
)

// ExportVersion is the envelope version for portable config dumps. Bump when the
// shape changes so future imports can migrate older files. v2 added filters,
// signatures, templates, saved searches, trusted senders and message labels;
// v3 added the API tokens and the webhook endpoints; v4 added the per-folder
// "sync continuously" choices; v5 added local workspaces and DAV connections;
// v6 restores workspace preferences and defaults using portable calendar keys.
// Older files can still be imported with the settings they contain.
const ExportVersion = 6

// TokenExport is an OAuth2 token in the portable dump (RFC3339 expiry string).
type TokenExport struct {
	Account string `json:"account"`
	Access  string `json:"access"`
	Refresh string `json:"refresh"`
	Expiry  string `json:"expiry,omitempty"`
}

// SignatureExport is a signature plus the identity addresses linked to it. The
// links travel by address instead of by signature id, which means nothing on
// the instance the dump is restored into.
type SignatureExport struct {
	Signature
	Identities []string `json:"identities,omitempty"`
}

// LabelExport carries the user labels on one message. Labels are the only part
// of the messages table that a re-sync cannot bring back: go-imap can't push
// X-GM-LABELS, so a locally added label exists nowhere but this DB (see
// mail.SetLabel). Keyed on (account, Message-ID) because uids don't survive a
// uidvalidity bump, and because Gmail's INBOX/All Mail copies share the header.
type LabelExport struct {
	Account   string `json:"account"`
	MessageID string `json:"message_id"`
	Labels    string `json:"labels"`
}

// APITokenExport is one personal access token, hash and all. The plaintext was
// never stored, so this is the only form that survives a restore — and it is
// the useful one: a restored install keeps honouring the tokens the scripts and
// agents out there already hold.
type APITokenExport struct {
	Label      string `json:"label"`
	Hash       string `json:"hash"`
	Scopes     string `json:"scopes"`
	CreatedAt  string `json:"created_at,omitempty"`
	LastUsedAt string `json:"last_used_at,omitempty"`
	ExpiresAt  string `json:"expires_at,omitempty"`
	RevokedAt  string `json:"revoked_at,omitempty"`
}

// WebhookExport is one endpoint: where it posts, what it subscribed to, its
// signing secret and whether it is paused. The delivery log is deliberately not
// here — it is a debugging trail of what this machine did, it is pruned as it
// goes anyway, and restoring it onto another install would describe deliveries
// that install never made.
type WebhookExport struct {
	URL    string `json:"url"`
	Secret string `json:"secret"`
	Events string `json:"events"`
	Active bool   `json:"active"`
}

// FolderSyncExport is one folder's "sync continuously" choice (Settings →
// Syncing), keyed by account + IMAP mailbox name. Folder ids are not portable —
// folder rows are rediscovered by the first LIST on the restored install — and
// the name is the only handle that survives.
//
// Only the folders whose flag differs from the default a fresh discovery would
// give them travel: an unticked Sent and a ticked Archive, not the forty
// mailboxes nobody touched.
type FolderSyncExport struct {
	Account string `json:"account"`
	Name    string `json:"name"`
	Sync    bool   `json:"sync"`
}

// ConfigExport is the full portable config: accounts (incl credentials, aliases
// and per-account sync overrides), app settings (prefs + translate/AI keys +
// colors), OAuth tokens, filter rules, signatures with
// their identity links, templates, saved searches, trusted senders, the API
// tokens, the webhook endpoints, local-only message labels, local calendar
// objects and contacts, and configured calendar and address book connections.
//
// It excludes sessions and the login user, all mail data (folders, messages,
// bodies, drafts, outbox), provider caches, scheduling and webhook deliveries, and
// derived caches (translations, summaries, search index/cache/history) —
// everything there either re-syncs from IMAP or is recomputed on demand.
//
// SECURITY: this contains account and DAV passwords, OAuth tokens, API keys, API-token
// hashes and webhook signing secrets in cleartext.
type ConfigExport struct {
	Version        int                `json:"version"`
	Accounts       []config.Account   `json:"accounts"`
	Settings       map[string]string  `json:"settings"`
	Tokens         []TokenExport      `json:"tokens,omitempty"`
	Filters        []filter.Rule      `json:"filters,omitempty"`
	Signatures     []SignatureExport  `json:"signatures,omitempty"`
	Templates      []Template         `json:"templates,omitempty"`
	SavedSearches  []SavedSearch      `json:"saved_searches,omitempty"`
	TrustedSenders []string           `json:"trusted_senders,omitempty"`
	APITokens      []APITokenExport   `json:"api_tokens,omitempty"`
	Webhooks       []WebhookExport    `json:"webhooks,omitempty"`
	FolderSync     []FolderSyncExport `json:"folder_sync,omitempty"`
	Labels         []LabelExport      `json:"labels,omitempty"`
	Workspace      *WorkspaceExport   `json:"workspace,omitempty"`
}

// Export builds a ConfigExport snapshot of the current instance.
func (s *Store) Export() (ConfigExport, error) {
	accts, err := s.ListAccounts()
	if err != nil {
		return ConfigExport{}, err
	}
	settings := map[string]string{}
	rows, err := s.DB.Query(`SELECT key, value FROM app_settings`)
	if err != nil {
		return ConfigExport{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return ConfigExport{}, err
		}
		// The workspace section carries the event defaults by stable calendar key.
		if k != CalendarEventDefaultsSetting {
			settings[k] = v
		}
	}
	if err := rows.Err(); err != nil {
		return ConfigExport{}, err
	}
	trows, err := s.DB.Query(`SELECT account, access_token, refresh_token, expiry FROM oauth_tokens`)
	if err != nil {
		return ConfigExport{}, err
	}
	defer func() { _ = trows.Close() }()
	var tokens []TokenExport
	for trows.Next() {
		var t TokenExport
		if err := trows.Scan(&t.Account, &t.Access, &t.Refresh, &t.Expiry); err != nil {
			return ConfigExport{}, err
		}
		tokens = append(tokens, t)
	}
	if err := trows.Err(); err != nil {
		return ConfigExport{}, err
	}
	rules, err := s.ListRules()
	if err != nil {
		return ConfigExport{}, err
	}
	sigs, err := s.exportSignatures()
	if err != nil {
		return ConfigExport{}, err
	}
	tpls, err := s.ListTemplates()
	if err != nil {
		return ConfigExport{}, err
	}
	saved, err := s.ListSavedSearches()
	if err != nil {
		return ConfigExport{}, err
	}
	senders, err := s.exportTrustedSenders()
	if err != nil {
		return ConfigExport{}, err
	}
	labels, err := s.exportLabels()
	if err != nil {
		return ConfigExport{}, err
	}
	apiToks, err := s.exportAPITokens()
	if err != nil {
		return ConfigExport{}, err
	}
	hooks, err := s.exportWebhooks()
	if err != nil {
		return ConfigExport{}, err
	}
	fsync, err := s.exportFolderSync()
	if err != nil {
		return ConfigExport{}, err
	}
	workspace, err := s.exportWorkspace()
	if err != nil {
		return ConfigExport{}, err
	}
	return ConfigExport{
		Version: ExportVersion, Accounts: accts, Settings: settings, Tokens: tokens,
		Filters: rules, Signatures: sigs, Templates: tpls, SavedSearches: saved,
		TrustedSenders: senders, APITokens: apiToks, Webhooks: hooks,
		FolderSync: fsync, Labels: labels, Workspace: workspace,
	}, nil
}

// The sync flag a folder gets on discovery, as SQL over whatever expression
// carries the special-use value — a bound parameter in UpsertFolder, the column
// itself in the export's "did the user change this" filter. One definition of
// the folder set, so the two cannot drift apart and start disagreeing about
// which folders are worth exporting. Constants, so both queries stay literals.
const (
	syncedSpecialUseSQL       = ` IN ('inbox', 'sent', 'drafts') THEN 1 ELSE 0 END)`
	defaultFolderSyncParamSQL = `(CASE WHEN ?` + syncedSpecialUseSQL
	defaultFolderSyncColSQL   = `(CASE WHEN special_use` + syncedSpecialUseSQL
)

// exportFolderSync dumps only the folders the user actually re-decided: a
// ticked Archive, an unticked Sent. Everything at its discovery default is
// re-derived on the restored install and would just be noise here.
func (s *Store) exportFolderSync() ([]FolderSyncExport, error) {
	rows, err := s.DB.Query(`SELECT account, name, sync FROM folders
		WHERE sync != ` + defaultFolderSyncColSQL + ` ORDER BY account, name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []FolderSyncExport
	for rows.Next() {
		var f FolderSyncExport
		if err := rows.Scan(&f.Account, &f.Name, &f.Sync); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// exportAPITokens dumps the token rows as they are stored: the hash is the
// credential as far as this database is concerned, and it is what a restored
// install needs in order to keep honouring tokens that are already out there.
func (s *Store) exportAPITokens() ([]APITokenExport, error) {
	toks, err := s.ListAPITokens()
	if err != nil {
		return nil, err
	}
	var out []APITokenExport
	for _, t := range toks {
		out = append(out, APITokenExport{
			Label: t.Label, Hash: t.Hash, Scopes: t.Scopes,
			CreatedAt:  rfc3339OrBlank(t.CreatedAt),
			LastUsedAt: rfc3339OrBlank(t.LastUsedAt),
			ExpiresAt:  rfc3339OrBlank(t.ExpiresAt),
			RevokedAt:  rfc3339OrBlank(t.RevokedAt),
		})
	}
	return out, nil
}

// exportWebhooks dumps the endpoints, secrets included: a signing secret that
// did not survive the restore would mean every receiver has to be reconfigured
// by hand, which is the opposite of what this file is for. The auto-disabled
// stamp is left behind — it describes deliveries this dump does not carry — but
// a paused endpoint stays paused, because that was a decision.
func (s *Store) exportWebhooks() ([]WebhookExport, error) {
	eps, err := s.ListWebhookEndpoints()
	if err != nil {
		return nil, err
	}
	var out []WebhookExport
	for _, ep := range eps {
		out = append(out, WebhookExport{URL: ep.URL, Secret: ep.Secret, Events: ep.Events, Active: ep.Active})
	}
	return out, nil
}

// rfc3339OrBlank renders a timestamp for the dump, "" for the zero time.
func rfc3339OrBlank(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// exportSignatures pairs every signature with the identity addresses pointing
// at it (the link table keyed by id, flipped around for the dump).
func (s *Store) exportSignatures() ([]SignatureExport, error) {
	sigs, err := s.ListSignatures()
	if err != nil {
		return nil, err
	}
	links, err := s.IdentitySignatureMap()
	if err != nil {
		return nil, err
	}
	byID := map[int64][]string{}
	for addr, id := range links {
		byID[id] = append(byID[id], addr)
	}
	var out []SignatureExport
	for _, sig := range sigs {
		sort.Strings(byID[sig.ID]) // map order isn't stable; keep dumps diffable
		out = append(out, SignatureExport{Signature: sig, Identities: byID[sig.ID]})
	}
	return out, nil
}

// exportTrustedSenders lists the addresses the user allowed to load external
// content. Only the allowed ones: a "not trusted" row is the default anyway.
func (s *Store) exportTrustedSenders() ([]string, error) {
	rows, err := s.DB.Query(`SELECT address FROM sender_prefs WHERE allow_external = 1 ORDER BY address`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var addr string
		if err := rows.Scan(&addr); err != nil {
			return nil, err
		}
		out = append(out, addr)
	}
	return out, rows.Err()
}

// exportLabels dumps just the label column of labelled messages — no bodies,
// snippets or headers beyond the Message-ID needed to find the row again.
// DISTINCT because Gmail stores the same message once per folder copy.
func (s *Store) exportLabels() ([]LabelExport, error) {
	rows, err := s.DB.Query(`SELECT DISTINCT account, message_id, labels FROM messages
		WHERE labels != '' AND message_id != '' ORDER BY account, message_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []LabelExport
	for rows.Next() {
		var l LabelExport
		if err := rows.Scan(&l.Account, &l.MessageID, &l.Labels); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ImportSummary reports what an Import touched.
type ImportSummary struct {
	Accounts           int
	Settings           int
	Tokens             int
	Filters            int
	Signatures         int
	Templates          int
	Searches           int
	Senders            int
	APITokens          int
	Webhooks           int
	FolderSync         int
	Labels             int
	CalendarSources    int
	CalendarObjects    int
	CardDAVConnections int
	Contacts           int
}

// Import upserts everything in a ConfigExport. Idempotent: importing a dump taken
// from this same instance changes nothing. Rows that carry an id in the dump
// (filters, signatures, templates) are merged by name, not by id — ids are
// meaningless on another instance, so matching on them would duplicate or
// collide. Older dumps import fine; their missing sections are simply no-ops.
//
// Labels only re-attach to messages that are already synced, so on a rebuilt
// instance import once now for the config and again after the first full sync
// to pick the labels back up.
func (s *Store) Import(e ConfigExport) (ImportSummary, error) {
	var sum ImportSummary
	if e.Version < 1 || e.Version > ExportVersion {
		return sum, fmt.Errorf("import: unsupported version %d (expected 1..%d)", e.Version, ExportVersion)
	}
	for _, a := range e.Accounts {
		if err := config.NormalizeAccount(&a); err != nil {
			return sum, fmt.Errorf("import: %w", err)
		}
		if err := s.UpsertAccount(a); err != nil {
			return sum, err
		}
		// UpsertAccount deliberately never writes the sync overrides, so a
		// restore onto an existing account has to set them itself (nil included:
		// the dump records "inherit global" too).
		if err := s.SetAccountSyncOverrides(a.Name, a.SyncIntervalMin, a.MaxPerSync, a.SyncMonths, a.BodyCache); err != nil {
			return sum, err
		}
		sum.Accounts++
	}
	hasWorkspace := e.Version >= 5 && e.Workspace != nil
	for k, v := range e.Settings {
		if hasWorkspace && (k == CalendarEventDefaultsSetting || e.Version >= 6 && isWorkspacePreference(k)) {
			continue
		}
		if err := s.setSetting(k, v); err != nil {
			return sum, err
		}
		sum.Settings++
	}
	for _, t := range e.Tokens {
		var expiry time.Time
		if t.Expiry != "" {
			expiry, _ = time.Parse(time.RFC3339, t.Expiry)
		}
		if err := s.SaveToken(t.Account, StoredToken{Access: t.Access, Refresh: t.Refresh, Expiry: expiry}); err != nil {
			return sum, err
		}
		sum.Tokens++
	}
	ruleIDs, err := s.ruleIDsByName()
	if err != nil {
		return sum, err
	}
	for _, r := range e.Filters {
		if id, ok := ruleIDs[r.Account+"\x00"+r.Name]; ok {
			r.ID = id
			err = s.UpdateRule(r)
		} else {
			err = s.CreateRule(&r) // appended to the end of the position order
		}
		if err != nil {
			return sum, err
		}
		sum.Filters++
	}
	sigIDs, err := s.signatureIDsByName()
	if err != nil {
		return sum, err
	}
	for _, se := range e.Signatures {
		sig := se.Signature
		sig.ID = sigIDs[sig.Account+"\x00"+sig.Name] // 0 = insert
		if err := s.UpsertSignature(&sig); err != nil {
			return sum, err
		}
		for _, addr := range se.Identities {
			if err := s.SetIdentitySignature(addr, sig.ID); err != nil {
				return sum, err
			}
		}
		sum.Signatures++
	}
	tpls, err := s.ListTemplates()
	if err != nil {
		return sum, err
	}
	tplIDs := map[string]int64{}
	for _, t := range tpls {
		tplIDs[t.Name] = t.ID
	}
	for _, t := range e.Templates {
		t.ID = tplIDs[t.Name] // 0 = insert
		if err := s.UpsertTemplate(&t); err != nil {
			return sum, err
		}
		sum.Templates++
	}
	saved, err := s.ListSavedSearches()
	if err != nil {
		return sum, err
	}
	have := map[string]bool{}
	for _, ss := range saved {
		have[ss.Name+"\x00"+ss.Query] = true
	}
	for _, ss := range e.SavedSearches {
		if have[ss.Name+"\x00"+ss.Query] { // saved_searches has no unique key
			continue
		}
		if err := s.SaveSearch(ss.Name, ss.Query); err != nil {
			return sum, err
		}
		sum.Searches++
	}
	for _, addr := range e.TrustedSenders {
		if err := s.SetSenderAllowsExternal(addr, true); err != nil {
			return sum, err
		}
		sum.Senders++
	}
	for _, t := range e.APITokens {
		// Merged on the hash: two tokens can share a label and still be two
		// different credentials, and the hash is the only thing that identifies
		// one. A token already here is left exactly as it is — importing a dump
		// must never un-revoke something.
		added, err := s.ImportAPIToken(t.Label, t.Hash, t.Scopes,
			parseRFC3339(t.CreatedAt), parseRFC3339(t.LastUsedAt),
			parseRFC3339(t.ExpiresAt), parseRFC3339(t.RevokedAt))
		if err != nil {
			return sum, err
		}
		if added {
			sum.APITokens++
		}
	}
	if err := s.importWebhooks(e.Webhooks, &sum); err != nil {
		return sum, err
	}
	if err := s.importFolderSync(e.FolderSync, &sum); err != nil {
		return sum, err
	}
	for _, l := range e.Labels {
		// NOTE: last write wins over whatever a re-sync put there. Fine for a
		// restore; make it a union if server-side label edits ever need to survive
		// importing an older dump.
		res, err := s.DB.Exec(`UPDATE messages SET labels = ? WHERE account = ? AND message_id = ?`,
			l.Labels, l.Account, l.MessageID)
		if err != nil {
			return sum, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			sum.Labels++
		}
	}
	if hasWorkspace {
		if err := s.importWorkspace(e, &sum); err != nil {
			return sum, err
		}
	}
	return sum, nil
}

// importWebhooks upserts the endpoints, merged on the URL — an endpoint *is*
// its URL, and two rows posting to the same place would double every delivery.
func (s *Store) importWebhooks(hooks []WebhookExport, sum *ImportSummary) error {
	if len(hooks) == 0 {
		return nil
	}
	existing, err := s.ListWebhookEndpoints()
	if err != nil {
		return err
	}
	byURL := map[string]WebhookEndpoint{}
	for _, ep := range existing {
		byURL[ep.URL] = ep
	}
	for _, h := range hooks {
		if h.Secret == "" {
			continue // an endpoint with no signing key could never be verified
		}
		if have, ok := byURL[h.URL]; ok {
			have.Events, have.Active = h.Events, h.Active
			if err := s.UpdateWebhookEndpoint(&have); err != nil {
				return err
			}
			if err := s.SetWebhookSecret(have.ID, h.Secret); err != nil {
				return err
			}
		} else {
			ep := WebhookEndpoint{URL: h.URL, Secret: h.Secret, Events: h.Events, Active: h.Active}
			if err := s.CreateWebhookEndpoint(&ep); err != nil {
				return err
			}
		}
		sum.Webhooks++
	}
	return nil
}

// importFolderSync restores the per-folder "sync continuously" choices, keyed
// by account + mailbox name.
//
// The folder row usually does not exist yet: a rebuilt install has no mail data
// until the first IMAP LIST, which is exactly when the choice has to be in
// place — discovery would otherwise hand a restored, deliberately unticked Sent
// the default tick. So the choice is written now, folder row or not, and
// UpsertFolder does the rest for free: it writes sync on INSERT only, so
// discovery fills in special_use and the sort order and leaves this alone.
//
// A pre-created row for a mailbox the new server does not have is the cost, and
// it is the same empty row a folder deleted on the server already leaves behind.
func (s *Store) importFolderSync(folders []FolderSyncExport, sum *ImportSummary) error {
	for _, f := range folders {
		// sort 10 is what mail.sortForSpecial gives a non-special folder — the
		// value discovery would write anyway, so a placeholder row sorts sanely
		// in the sidebar until the LIST arrives.
		if _, err := s.DB.Exec(`
			INSERT INTO folders (account, name, special_use, sort, sync) VALUES (?, ?, '', 10, ?)
			ON CONFLICT(account, name) DO UPDATE SET sync = excluded.sync`,
			f.Account, f.Name, f.Sync); err != nil {
			return err
		}
		sum.FolderSync++
	}
	return nil
}

// parseRFC3339 is the inverse of rfc3339OrBlank: "" (or junk) is the zero time.
func parseRFC3339(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// ruleIDsByName maps "account\x00name" to rule id, the merge key for filters.
func (s *Store) ruleIDsByName() (map[string]int64, error) {
	rules, err := s.ListRules()
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, r := range rules {
		out[r.Account+"\x00"+r.Name] = r.ID
	}
	return out, nil
}

// signatureIDsByName maps "account\x00name" to signature id, the merge key for
// signatures.
func (s *Store) signatureIDsByName() (map[string]int64, error) {
	sigs, err := s.ListSignatures()
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, sig := range sigs {
		out[sig.Account+"\x00"+sig.Name] = sig.ID
	}
	return out, nil
}
