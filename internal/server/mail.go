// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/ai"
	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
	"github.com/mattmezza/mimux/internal/translate"
)

const listLimit = 200

// shortURL renders scheme+host + a truncated tail of the path/query for
// display, so long tokenized unsubscribe links don't blow up a modal's width.
func shortURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	prefix := u.Scheme + "://" + u.Host
	rest := strings.TrimPrefix(raw, prefix)
	const tailLen = 8
	if len(rest) > tailLen+2 {
		rest = "/…" + rest[len(rest)-tailLen:]
	}
	return prefix + rest
}

// quickActionLists resolves the QuickActions preference into the ordered
// bar/menu id lists for the templates, dropping ids not in `supported` (nil =
// all) and the translate action when no translate API key is configured.
func (s *Server) quickActionLists(pref string, supported map[string]bool) (bar, menu []string) {
	keep := func(ids []string) []string {
		out := ids[:0]
		for _, id := range ids {
			if id == "translate" && s.store.GetAppConfig().TranslateAPIKey == "" {
				continue
			}
			if id == "summarize" && !s.aiClient(store.AISummarize).Enabled() {
				continue
			}
			if supported != nil && !supported[id] {
				continue
			}
			out = append(out, id)
		}
		return out
	}
	bar, menu = store.SplitQuickActions(pref)
	return keep(bar), keep(menu)
}

// accountAliases maps account name -> its configured alias addresses, set once
// at server construction (setAccountAliases). Lets the pure receivedAlias
// template func flag "received via <alias>" without per-request plumbing.
// NOTE: process-global because config is static and the app is single-user;
// rebuild it if config ever reloads at runtime.
var accountAliases = map[string][]string{}

func setAccountAliases(accts []config.Account) {
	m := map[string][]string{}
	for _, a := range accts {
		var emails []string
		for _, al := range a.Aliases {
			if al.Email != "" {
				emails = append(emails, al.Email)
			}
		}
		if len(emails) > 0 {
			m[a.Name] = emails
		}
	}
	accountAliases = m
}

// accountLabels maps account name -> its display label, rebuilt alongside
// accountAliases. Only names with a label set are present, so acctLabel's
// fallback is a plain map miss.
var accountLabels = map[string]string{}

func setAccountLabels(accts []config.Account) {
	m := map[string]string{}
	for _, a := range accts {
		if a.Label != "" {
			m[a.Name] = a.Label
		}
	}
	accountLabels = m
}

// acctLabel renders an account name the way the user wants to read it. Every
// user-visible mention of an account goes through this; the raw name stays in
// form values and routes, since it's still the key.
func acctLabel(name string) string {
	if l := accountLabels[name]; l != "" {
		return l
	}
	return name
}

// receivedAlias returns the account alias a message was delivered to (present
// in its To/Cc), or "" when it arrived at the account's primary address.
// NOTE: case-insensitive substring match of each bare alias against the
// joined To/Cc — enough to flag an alias in the UI; switch to per-address
// parsing if a substring false-positive ever surfaces.
func receivedAlias(account, to, cc string) string {
	aliases := accountAliases[account]
	if len(aliases) == 0 {
		return ""
	}
	hay := strings.ToLower(to + ", " + cc)
	for _, al := range aliases {
		if a := strings.ToLower(bareEmail(al)); a != "" && strings.Contains(hay, a) {
			return al
		}
	}
	return ""
}

// sidebarAccount groups an account's folders for the sidebar tree.
type sidebarAccount struct {
	Name                 string
	Label                string
	Folders              []mailFolderView
	Tree                 []mailFolderNode
	NeedsAuth            bool
	PreviouslyAuthorized bool
}

func (s *Server) sidebarData() []sidebarAccount {
	out := make([]sidebarAccount, 0, len(s.accounts()))
	for _, ac := range s.accounts() {
		folders, _ := s.store.ListFolders(ac.Name)
		view := sidebarAccount{Name: ac.Name, Label: acctLabel(ac.Name), Folders: viewFolders(folders), Tree: viewFolderNodes(store.FolderTree(folders))}
		if ac.Auth == "oauth2" {
			tok, _ := s.store.GetToken(ac.Name)
			view.NeedsAuth = tok == nil || tok.Refresh == ""
			view.PreviouslyAuthorized = tok != nil
		}
		out = append(out, view)
	}
	return out
}

// fillList populates a template data map with one page of the threaded message
// list. folder is nil for the unified view. before is the previous page's
// cursor, and day optionally caps the window at the end of that local date.
func (s *Server) fillList(data map[string]any, folder *store.Folder, unified bool, before string, day time.Time) error {
	var msgs []store.Message
	var next string
	var err error
	var end time.Time
	if !day.IsZero() {
		end = day.AddDate(0, 0, 1)
		data["JumpDate"] = day.Format(time.DateOnly)
		data["JumpLabel"] = day.Format("2 Jan 2006")
	}
	if unified {
		msgs, next, err = s.store.ListUnifiedInboxPageUntil(before, listLimit, end)
	} else if folder != nil {
		msgs, next, err = s.store.ListMessagesPageUntil(folder.ID, before, listLimit, end)
	}
	if err != nil {
		return err
	}
	if date, _, ok := strings.Cut(next, "_"); ok {
		if t, parseErr := time.Parse(time.RFC3339, date); parseErr == nil {
			data["PageThrough"] = dayKey(t)
		}
	}
	// "" once the scope is exhausted, which is what drops the load-more sentinel.
	data["NextCursor"] = next
	if folder != nil {
		data["Folder"] = viewFolder(*folder)
	}
	data["Unified"] = unified
	threads := mail.BuildThreads(msgs)
	ids := make([]int64, len(threads))
	for i := range threads {
		ids[i] = threads[i].RootID()
	}
	// Use the reader's count and star state, including members outside the list window.
	if summaries, err := s.mail.ConversationSummaries(ids); err == nil {
		for i := range threads {
			summary := summaries[threads[i].RootID()]
			threads[i].Total = summary.Size
			threads[i].MemberLocations = summary.MemberLocations
			if summary.Size > 1 {
				threads[i].Starred, threads[i].AllStarred = summary.Starred, summary.AllStarred
			}
		}
	}
	rows := make([]threadListView, 0, len(threads))
	latest := make([]store.Message, 0, len(threads))
	for _, t := range threads {
		rows = append(rows, viewThreadRow(t))
		latest = append(latest, t.LatestMessage())
	}
	data["Threads"] = rows
	data["HasMessages"] = len(msgs) > 0
	links := s.draftLinks(latest)
	for i := range rows {
		rows[i].DraftLink = links[rows[i].RootID]
	}
	data["DraftLinks"] = links
	if unified {
		data["ListURL"] = "/u"
		data["ListPageURL"] = "/?f=u"
		data["Src"] = "u"
	} else if folder != nil {
		data["CurrentFolder"] = strconv.FormatInt(folder.ID, 10)
		data["ListURL"] = "/f/" + strconv.FormatInt(folder.ID, 10)
		data["ListPageURL"] = "/?f=" + strconv.FormatInt(folder.ID, 10)
		data["Src"] = strconv.FormatInt(folder.ID, 10)
	}
	return nil
}

// --- handlers ---

func (s *Server) handleStatusbar(w http.ResponseWriter, r *http.Request) {
	// Version too: the poll swaps the whole footer, so leaving it out made the
	// release link point at an empty tag 60s after load.
	writeJSON(w, map[string]any{"Statuses": s.mail.Status(), "Version": s.version, "ReleaseTag": strings.TrimSuffix(s.version, "-pro"), "Keybindings": s.store.GetPrefs().Keybindings})
}

// accountInfo is one row of the accounts dialog: the account + its live status
// (accountView) plus its stored-mail counters.
type accountInfo struct {
	Name, Label, Email, Provider, State, Message string
	LastSync                                     time.Time
	store.AccountStat
}

// handleAccountsInfo renders the accounts dialog body — fetched fresh each time
// the dialog opens, so the counters are never stale page state.
func (s *Server) handleAccountsInfo(w http.ResponseWriter, r *http.Request) {
	stats, err := s.store.AccountStats()
	if err != nil {
		slog.Error("account stats", "err", err)
	}
	infos := []accountInfo{}
	var total store.AccountStat
	for _, v := range s.accountViews() {
		st := stats[v.Name]
		infos = append(infos, accountInfo{Name: v.Name, Label: v.DisplayLabel(), Email: v.Email, Provider: v.Provider, State: v.State, Message: v.Message, LastSync: v.LastSync, AccountStat: st})
		total.Messages += st.Messages
		total.Unread += st.Unread
		total.Folders += st.Folders
		total.Bytes += st.Bytes
	}
	writeJSON(w, map[string]any{"Accounts": infos, "Total": total, "DBSize": s.store.DBSize()})
}

// handleHealth re-renders the sidebar accounts-health rows (live-updated over
// SSE when sync status changes).
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.mail.Status())
}

// handleRefresh triggers an immediate sync across every account. Only the user
// asks for this (Refresh button, pull-to-refresh); background freshness is the
// mail workers' own IDLE + poll loop, which needs no browser.
func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	s.mail.RefreshAll()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleFolder(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	f, err := s.store.FolderByID(id)
	if err != nil || f == nil {
		http.NotFound(w, r)
		return
	}
	s.renderMessageList(w, r, f, false)
}

// handleUnified renders the "All inboxes" threaded list partial.
func (s *Server) handleUnified(w http.ResponseWriter, r *http.Request) {
	s.renderMessageList(w, r, nil, true)
}

func (s *Server) renderMessageList(w http.ResponseWriter, r *http.Request, folder *store.Folder, unified bool) {
	query := r.URL.Query()
	before := query.Get("before")
	day, err := time.ParseInLocation(time.DateOnly, query.Get("date"), time.Local)
	if query.Get("date") != "" && (err != nil || day.Year() < 1) {
		http.Error(w, "Choose a valid date.", http.StatusBadRequest)
		return
	}
	data := map[string]any{"CSRF": auth.EnsureCSRF(w, r, s.secure)}
	if err := s.fillList(data, folder, unified, before, day); err != nil {
		http.Error(w, "Couldn't load messages.", http.StatusInternalServerError)
		return
	}
	writeJSON(w, data)
}

// handleThread renders a whole conversation in the reading pane. The {id} is
// the thread's latest-message id; src selects the scope to re-thread ("u" for
// unified, else a folder id) so the same message groups the same way as the
// list it was opened from.
func (s *Server) handleThread(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	src := r.URL.Query().Get("src")
	unified := src == "u"
	var scopeFolder int64
	if !unified {
		if fid, err := strconv.ParseInt(src, 10, 64); err == nil {
			scopeFolder = fid
		}
	}
	// A stale list row (message moved/deleted out of the scope it was opened
	// from) renders the empty pane rather than a message whose body no longer
	// fetches — same rule as before, just checked before the thread is built.
	if !s.messageInScope(id, unified, scopeFolder) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	thread := s.conversationOf(id)
	// Single-message threads (or a message the closure couldn't place) render
	// exactly like a plain message; {id} already names that message, and
	// handleMessage 404s it if the row is gone.
	if thread == nil || thread.Count == 1 {
		s.handleMessage(w, r)
		return
	}
	// Mark the latest message read on open (matches single-message behavior),
	// honoring the mark-read delay the same way as handleMessage.
	prefs := s.store.GetPrefs()
	latest := thread.LatestMessage()
	// Under the Unread quick filter the client asks us not to auto-read on open
	// (X-Mimux-No-Auto-Read); marking becomes fully manual there.
	noAutoRead := r.Header.Get("X-Mimux-No-Auto-Read") == "1"
	wasUnread := !latest.IsRead && !noAutoRead
	if wasUnread && prefs.MarkReadDelay == 0 && s.store.MarkReadOnOpen(&latest) == nil {
		thread.Messages[len(thread.Messages)-1] = latest
		_ = s.store.RecountUnread(latest.FolderID)
		s.pushReadChanges(latest.Account, []int64{latest.ID})
	}
	qaBar, qaMenu := s.quickActionLists(prefs.QuickActions, nil)
	appCfg := s.store.GetAppConfig()
	translateOn := appCfg.TranslateAPIKey != ""
	msgQABar, msgQAMenu := qaBar, qaMenu
	if !appCfg.AIThreadSummaryEnabled {
		qaBar, qaMenu = withoutAction(qaBar, "summarize"), withoutAction(qaMenu, "summarize")
	}
	foldersByAccount := map[string][]mailFolderNode{}
	for _, m := range thread.Messages {
		if _, ok := foldersByAccount[m.Account]; !ok {
			folders, _ := s.store.ListFolders(m.Account)
			foldersByAccount[m.Account] = viewFolderNodes(store.FolderTree(folders))
		}
	}
	// Display order only: Thread.Messages must stay oldest-first — LatestMessage,
	// RootID and the reply target all read its
	// last element. So reverse a copy here and send that to the workspace.
	ordered := thread.Messages
	if prefs.ThreadOrder == "newest" {
		ordered = make([]store.Message, len(thread.Messages))
		for i, m := range thread.Messages {
			ordered[len(ordered)-1-i] = m
		}
	}
	writeJSON(w, map[string]any{
		"CSRF":             auth.EnsureCSRF(w, r, s.secure),
		"Thread":           viewThreadRow(*thread),
		"ThreadSeedID":     id,
		"Ordered":          viewMessages(ordered, true),
		"Latest":           viewMessage(latest, true),
		"DraftLinks":       s.draftLinks(thread.Messages),
		"Folders":          foldersByAccount[latest.Account],
		"FoldersByAccount": foldersByAccount,
		"CurrentFolder":    strconv.FormatInt(latest.FolderID, 10),
		"MarkReadDelay":    prefs.MarkReadDelay,
		"MarkReadPending":  wasUnread && prefs.MarkReadDelay > 0,
		"TranslateEnabled": translateOn,
		"Languages":        translationLanguages(translateOn),
		"TranslateTarget":  appCfg.TranslateTarget,
		"DarkDefault":      prefs.DarkMessages,
		"RememberTheme":    prefs.RememberMsgTheme,
		"QABar":            qaBar,
		"QAMenu":           qaMenu,
		"MsgQABar":         msgQABar,
		"MsgQAMenu":        msgQAMenu,
		"Known":            s.knownLabels(),
	})
}

func withoutAction(actions []string, remove string) []string {
	out := make([]string, 0, len(actions))
	for _, action := range actions {
		if action != remove {
			out = append(out, action)
		}
	}
	return out
}

// conversationOf moved down to internal/mail (Manager.Conversation) so the pro
// API can serve the same whole-conversation view.
func (s *Server) conversationOf(id int64) *mail.Thread { return s.mail.Conversation(id) }

// handleThreadRows renders a thread's messages as indented list sub-rows (the
// inline disclosure under a thread row) — same conversation the pane shows.
func (s *Server) handleThreadRows(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	t := s.conversationOf(id)
	if t == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	msgs := t.Messages // oldest-first, like the pane's default order
	if s.store.GetPrefs().ThreadOrder == "newest" {
		msgs = make([]store.Message, len(t.Messages))
		for i, m := range t.Messages {
			msgs[len(msgs)-1-i] = m
		}
	}
	writeJSON(w, map[string]any{"Msgs": viewMessages(msgs, false), "DraftLinks": s.draftLinks(msgs), "MemberLocations": t.MemberLocations})
}

// rowMenuActions are the actions a list row's right-click menu can offer: the
// pane-only ones (dark/translate/refetch drive the open message's iframe) mean
// nothing when there's no body on screen.
var rowMenuActions = map[string]bool{
	"reply": true, "replyall": true, "forward": true, "archive": true,
	"star": true, "unread": true, "spam": true, "delete": true,
}

// handleRowMenu lists the available actions and destinations for a list row.
func (s *Server) handleRowMenu(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	bar, menu := s.quickActionLists(s.store.GetPrefs().QuickActions, rowMenuActions)
	data := map[string]any{"QAMenu": append(append([]string{}, bar...), menu...), "Known": s.knownLabels()}
	latest := *msg
	if r.URL.Query().Get("t") != "" {
		if t := s.conversationOf(msg.ID); t != nil && t.Count > 1 {
			latest = t.LatestMessage()
			data["Thread"] = viewThreadRow(*t)
			data["ThreadSeedID"] = msg.ID
		}
	}
	folders, _ := s.store.ListFolders(latest.Account)
	data["Msg"] = viewMessage(latest, true)
	data["Folders"] = viewFolderNodes(store.FolderTree(folders))
	writeJSON(w, data)
}

func (s *Server) handleMessage(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	// Opening marks the message read. With a mark-read delay configured, the
	// client schedules the read after N seconds instead (see app.js); at delay 0
	// we mark it now (locally + on the server in the background). Under the Unread
	// quick filter the client sends X-Mimux-No-Auto-Read so opening never marks read
	// (neither now nor via MarkReadPending) — marking is fully manual there.
	prefs := s.store.GetPrefs()
	wasUnread := !msg.IsRead && r.Header.Get("X-Mimux-No-Auto-Read") != "1"
	if wasUnread && prefs.MarkReadDelay == 0 && s.store.MarkReadOnOpen(msg) == nil {
		_ = s.store.RecountUnread(msg.FolderID)
		s.pushReadChanges(msg.Account, []int64{msg.ID})
	}
	allow := false
	if msg.FromAddress != "" {
		allow, _ = s.store.SenderAllowsExternal(msg.FromAddress)
	}
	_, blocked, err := s.mail.Body(r.Context(), msg, allow, false)
	unsub, _ := s.mail.UnsubscribeInfo(r.Context(), msg)
	qaBar, qaMenu := s.quickActionLists(prefs.QuickActions, nil)
	folders, _ := s.store.ListFolders(msg.Account)
	// Busy is the err worth naming on screen: the fetch gave up queued behind a
	// sync sweep (mail.ErrBusy), which the pane renders as a message and a retry
	// instead of an iframe that would hit the same queue. Any other error is left
	// to the iframe's own fetch to report.
	writeJSON(w, map[string]any{
		"CSRF":             auth.EnsureCSRF(w, r, s.secure),
		"Msg":              viewMessage(*msg, true),
		"Blocked":          blocked && !allow,
		"BodyErr":          err != nil,
		"Busy":             errors.Is(err, mail.ErrBusy),
		"Folders":          viewFolderNodes(store.FolderTree(folders)),
		"CurrentFolder":    strconv.FormatInt(msg.FolderID, 10),
		"MarkReadDelay":    prefs.MarkReadDelay,
		"MarkReadPending":  wasUnread && prefs.MarkReadDelay > 0,
		"TranslateEnabled": s.store.GetAppConfig().TranslateAPIKey != "",
		"Languages":        translationLanguages(s.store.GetAppConfig().TranslateAPIKey != ""),
		"TranslateTarget":  s.store.GetAppConfig().TranslateTarget,
		"DarkDefault":      prefs.DarkMessages,
		"RememberTheme":    prefs.RememberMsgTheme,
		"QABar":            qaBar,
		"QAMenu":           qaMenu,
		"Unsub":            unsubscribeView(unsub),
		"Known":            s.knownLabels(),
	})
}

func translationLanguages(enabled bool) []translate.Language {
	if enabled {
		return translate.Languages
	}
	return nil
}

func (s *Server) handleMessageBody(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	allow := r.URL.Query().Get("ext") == "1"
	if !allow && msg.FromAddress != "" {
		allow, _ = s.store.SenderAllowsExternal(msg.FromAddress)
	}
	// Locked-down rendering surface for untrusted email HTML. External image
	// hosts are only permitted once the user opts in for this render.
	imgSrc := "data:"
	if allow {
		imgSrc = "data: https: http:"
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src "+imgSrc+"; style-src 'unsafe-inline'; font-src data:")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	force := r.URL.Query().Get("refresh") == "1"
	body, _, err := s.mail.Body(r.Context(), msg, allow, force)
	if err != nil {
		// #nosec G705 -- the notice is one of mail.FetchNotice's two constant
		// sentences. No message content, and nothing a caller supplied, reaches
		// this body; the taint analysis just cannot see through the call.
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><body style="font:14px system-ui;color:#a1a1aa;padding:12px">` + bodyFetchNotice(err) + `</body>`))
		return
	}
	if r.URL.Query().Get("tr") == "1" {
		// sl/tl are the bar's two pickers; blank sl means auto-detect.
		body = s.translatedBody(r.Context(), body, r.URL.Query().Get("sl"), r.URL.Query().Get("tl"))
	}
	// #nosec G705 -- body is sanitized by the two-pass sanitizer and served under a strict CSP inside a sandboxed iframe.
	_, _ = w.Write([]byte(body))
}

// bodyFetchNotice is what the reading pane's iframe says when a body fetch
// failed. The wording is mail.FetchNotice's, so the pane, the HTTP API and the
// MCP tools all tell the same story about the same failure — see mail.ErrBusy.
func bodyFetchNotice(err error) string {
	return mail.FetchNotice("message", err)
}

// translatedBody returns the same sanitized document with its human-readable
// text nodes translated — same markup, images and styling, so the reading pane
// keeps the real HTML email instead of a plain-text dump. source ("" =
// auto-detect) and target come from the bar's pickers; results are cached by
// (document, language pair) in the existing translations table. Any failure
// falls back to the original, marked so the pane can show why.
func (s *Server) translatedBody(ctx context.Context, body, source, target string) string {
	cfg := s.store.GetAppConfig()
	if cfg.TranslateAPIKey == "" {
		return markBody(body, "data-mimux-error")
	}
	// Both codes go out in an API request, so anything that isn't a language we
	// know falls back rather than being forwarded. The configured target gets
	// the same check — it predates the picker and may be hand-typed junk.
	if !translate.Supported(source) {
		source = ""
	}
	if !translate.Supported(target) {
		target = cfg.TranslateTarget
	}
	if !translate.Supported(target) {
		target = "en"
	}
	key := store.TranslationCacheKey(body, source, target)
	if out, _, ok, err := s.store.TranslationCached(key); err == nil && ok {
		return out
	}
	cl := translate.NewClient(cfg.TranslateAPIKey, target)
	cl.Source = source
	out, lang, err := cl.TranslateHTML(ctx, body)
	if err != nil {
		slog.Error("translate body", "err", err)
		return markBody(body, "data-mimux-error")
	}
	if err := s.store.SaveTranslation(key, out, lang); err != nil {
		slog.Error("translate: cache save", "err", err)
	}
	return out
}

// handleMessageSummary renders the AI summary strip above the body iframe.
// ?level= (oneline|brief|detailed) overrides the configured default, so the
// strip's segmented control can re-request another level. Summaries are cached
// per message+level, so re-opening a message — or coming back to a level
// already generated — never bills the user twice. Failures render into the
// strip instead of failing the swap.
func (s *Server) handleMessageSummary(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	cfg := s.store.GetAppConfig()
	level := store.ValidSummaryLevel(r.URL.Query().Get("level"), cfg.AISummaryLevel)
	view := map[string]any{"ID": msg.ID, "Level": level, "Thread": false}
	key := store.SummaryCacheKey(msg.ID, level)
	if sum, truncated, ok, err := s.store.SummaryCached(key); err == nil && ok {
		view["Summary"], view["Truncated"] = sum, truncated
		writeJSON(w, view)
		return
	}
	body, err := s.mail.ArticleText(r.Context(), msg)
	if err != nil || strings.TrimSpace(body) == "" {
		slog.Error("summarize: body", "id", msg.ID, "err", err)
		view["Err"] = "Couldn't read this message's text."
		writeJSON(w, view)
		return
	}
	sum, truncated, err := s.aiClient(store.AISummarize).Summarize(r.Context(), level, body)
	if err != nil {
		slog.Error("ai summarize", "err", err)
		view["Err"] = ai.ErrMessage(err)
		writeJSON(w, view)
		return
	}
	if err := s.store.SaveSummary(key, sum, truncated); err != nil {
		slog.Error("summarize: cache save", "err", err)
	}
	view["Summary"], view["Truncated"] = sum, truncated
	writeJSON(w, view)
}

// threadSummaryRecentBodies is how many of the newest messages in a thread get
// their real plain-text body fetched for the whole-thread summary; older
// members ride their stored snippet — same bodies-vs-snippet trade-off
// aiThreadContext makes for reply suggestions, just spread over a few messages
// instead of one, since a summary has no single "message being replied to" to
// spend the budget on and older turns matter less to what a reader needs to
// know now.
const threadSummaryRecentBodies = 3

// threadSummaryContext assembles the whole conversation for the thread-level
// summarize action: real body text for the most recent threadSummaryRecentBodies
// messages, snippets for the rest, budgeted and ordered by ai.BuildThreadContext
// the same way aiThreadContext budgets a reply's context. msgs must be
// oldest-first (mail.Conversation's order).
func (s *Server) threadSummaryContext(ctx context.Context, msgs []store.Message) string {
	cut := len(msgs) - threadSummaryRecentBodies
	if cut < 0 {
		cut = 0
	}
	var recent, earlier []ai.Msg
	for i := range msgs {
		if i < cut {
			earlier = append(earlier, aiMsg(&msgs[i], msgs[i].Snippet))
			continue
		}
		text, err := s.mail.ArticleText(ctx, &msgs[i])
		if err != nil || strings.TrimSpace(text) == "" {
			text = msgs[i].Snippet
		}
		recent = append(recent, aiMsg(&msgs[i], text))
	}
	return ai.BuildThreadContext(recent, earlier)
}

// handleThreadSummary renders the AI summary strip for a whole thread — same
// strip, cache mechanics and level control as handleMessageSummary, but built
// from every message in the conversation instead of one. id is any member of
// the thread, same convention as handleThreadRows.
func (s *Server) handleThreadSummary(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	t := s.conversationOf(id)
	if t == nil {
		http.NotFound(w, r)
		return
	}
	latest := t.LatestMessage()
	cfg := s.store.GetAppConfig()
	if !cfg.AIThreadSummaryEnabled {
		http.Error(w, "Thread summarization is disabled.", http.StatusForbidden)
		return
	}
	level := store.ValidSummaryLevel(r.URL.Query().Get("level"), cfg.AIThreadSummaryLevel)
	view := map[string]any{"ID": latest.ID, "Level": level, "Thread": true}
	key := store.ThreadSummaryCacheKey(latest.ID, level)
	if sum, truncated, ok, err := s.store.SummaryCached(key); err == nil && ok {
		view["Summary"], view["Truncated"] = sum, truncated
		writeJSON(w, view)
		return
	}
	text := s.threadSummaryContext(r.Context(), t.Messages)
	if strings.TrimSpace(text) == "" {
		slog.Error("summarize thread: no text", "id", latest.ID)
		view["Err"] = "Couldn't read this conversation's text."
		writeJSON(w, view)
		return
	}
	sum, truncated, err := s.aiClient(store.AIThreadSummarize).SummarizeThread(r.Context(), level, text, s.ownerEmails(t.Messages))
	if err != nil {
		slog.Error("ai summarize thread", "err", err)
		view["Err"] = ai.ErrMessage(err)
		writeJSON(w, view)
		return
	}
	if strings.TrimSpace(sum) == "" {
		view["Err"] = "The AI service returned an empty summary. Please try again."
		writeJSON(w, view)
		return
	}
	if err := s.store.SaveSummary(key, sum, truncated); err != nil {
		slog.Error("summarize thread: cache save", "err", err)
	}
	view["Summary"], view["Truncated"] = sum, truncated
	writeJSON(w, view)
}

func (s *Server) ownerEmails(messages []store.Message) []string {
	present := map[string]bool{}
	for _, msg := range messages {
		for _, value := range append([]string{msg.FromAddress}, append(mail.SplitAddrList(msg.ToAddresses), mail.SplitAddrList(msg.CcAddresses)...)...) {
			value = strings.TrimSpace(value)
			if i := strings.LastIndex(value, "<"); i >= 0 {
				value = strings.TrimSuffix(value[i+1:], ">")
			}
			present[strings.ToLower(strings.TrimSpace(value))] = true
		}
	}
	seen := map[string]bool{}
	var emails []string
	add := func(email string) {
		email = strings.ToLower(strings.TrimSpace(email))
		if email != "" && present[email] && !seen[email] {
			seen[email] = true
			emails = append(emails, email)
		}
	}
	for _, account := range s.accounts() {
		add(account.Email)
		for _, alias := range account.Aliases {
			add(alias.Email)
		}
	}
	return emails
}

// aiClient builds an OpenRouter client for one AI feature from the stored
// settings — the feature's own model where it has one, else the default model.
// Built per call so a key/model/prefs change in Settings takes effect without a
// restart.
func (s *Server) aiClient(f store.AIFeature) *ai.Client {
	c := s.store.GetAppConfig()
	cl := ai.NewClient(c.AIKey, c.ModelFor(f))
	// The per-task reasoning level travels the same path as the per-task model:
	// every AI call site already goes through aiClient(feature), so none of them
	// needs to know this setting exists.
	cl.ReasoningEffort = c.ReasoningFor(f)
	cl.Prefs = ai.Prefs{
		Tone:         c.AITone,
		Brevity:      c.AIBrevity,
		ReplyOptions: c.AIReplyOptions,
		Language:     c.AILanguage,
	}
	return cl
}

// markBody adds a bare attribute to the document's <html> tag, which the
// reading pane reads off contentDocument.documentElement.
// NOTE: string replace, not a reparse — the document is always our own
// renderBodyDocument output, whose first tag is a literal "<html>".
func markBody(body, attr string) string {
	return strings.Replace(body, "<html>", "<html "+attr+">", 1)
}

func (s *Server) handleMarkRead(read bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		msg := s.messageFromReq(w, r)
		if msg == nil {
			return
		}
		// Thread-level ops (double-click on a thread row, the r/u keys, "mark
		// thread read/unread") signal X-Mimux-Thread and must persist to EVERY
		// message in the thread, not just the row's latest — otherwise a refresh
		// shows the thread partially unread. The per-message toggle inside a
		// thread omits the header and marks only that one message.
		msgs := []store.Message{*msg}
		switch r.Header.Get("X-Mimux-Thread") {
		case "all":
			if thread := s.conversationOf(msg.ID); thread != nil {
				msgs = thread.Messages
			}
		case "1":
			if thread := s.threadFor(msg); len(thread) != 0 {
				msgs = thread
			}
		}
		locations := make([]store.MessageLocation, 0, len(msgs))
		for _, m := range msgs {
			locations = append(locations, store.MessageLocation{ID: m.ID, FolderID: m.FolderID, InstanceKey: m.InstanceKey})
		}
		if r.FormValue("undo") == "1" {
			s.markBulkRead(w, locations, read)
			return
		}
		changes, err := s.store.MarkMessagesRead(locations, read)
		if err != nil {
			if errors.Is(err, store.ErrMessageLocationChanged) {
				http.Error(w, err.Error(), http.StatusConflict)
			} else {
				http.Error(w, "Could not change read status.", http.StatusInternalServerError)
			}
			return
		}
		s.finishBulkRead(w, changes, read, "")
	}
}

// threadFor returns every message grouped with msg by the list's threading
// (mail.BuildThreads), or nil when msg is a single-message thread. Scope mirrors
// the list the row came from: the unified inbox when msg sits in an inbox folder
// (unified threads can span accounts), otherwise msg's own folder.
func (s *Server) threadFor(msg *store.Message) []store.Message {
	var msgs []store.Message
	if f, _ := s.store.FolderByID(msg.FolderID); f != nil && f.SpecialUse == "inbox" {
		msgs, _ = s.store.ListUnifiedInbox(listLimit)
	} else {
		msgs, _ = s.store.ListMessages(msg.FolderID, listLimit)
	}
	for _, t := range mail.BuildThreads(msgs) {
		for _, m := range t.Messages {
			if m.ID == msg.ID {
				return t.Messages
			}
		}
	}
	return nil
}

func (s *Server) handleStar(star bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		msg := s.messageFromReq(w, r)
		if msg == nil {
			return
		}
		s.changeMailStars(w, msg, star, false)
	}
}

func (s *Server) handleThreadStar(star bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if msg := s.messageFromReq(w, r); msg != nil {
			s.changeMailStars(w, msg, star, true)
		}
	}
}

type mailStarState struct {
	Messages   map[string]bool `json:"messages"`
	Starred    bool            `json:"starred"`
	AllStarred bool            `json:"all_starred"`
}

// changeMailStars returns enough authoritative local state to update the list,
// expanded rows and reader in place. The IMAP workers then push the same flags.
func (s *Server) changeMailStars(w http.ResponseWriter, msg *store.Message, star, wholeThread bool) {
	members, err := s.mail.ConversationMembers(msg.ID)
	if err != nil {
		http.Error(w, "Could not load message stars.", http.StatusInternalServerError)
		return
	}
	if len(members) == 0 {
		members = []store.Message{*msg}
	}
	ids := make([]int64, 0, len(members))
	accounts := make(map[string]bool)
	state := mailStarState{Messages: make(map[string]bool, len(members)), AllStarred: true}
	for _, member := range members {
		starred := member.IsStarred
		if wholeThread || member.ID == msg.ID {
			ids = append(ids, member.ID)
			accounts[member.Account] = true
			starred = star
		}
		state.Messages[strconv.FormatInt(member.ID, 10)] = starred
		state.Starred = state.Starred || starred
		state.AllStarred = state.AllStarred && starred
	}
	if err := s.store.SetThreadStarred(ids, star); err != nil {
		http.Error(w, "Could not change message stars.", http.StatusInternalServerError)
		return
	}
	for name := range accounts {
		s.pushMailStars(name)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(state)
}

func (s *Server) pushMailStars(account string) {
	s.background(func(ctx context.Context) error { return s.mail.PushStarred(ctx, account) })
}

// handleLabel adds ("label" form value) or removes (+ "remove=1") a user label
// on a message and swaps the header's label row back. The write is local and
// immediate — mail.SetLabel has no server round-trip to defer (see its
// note), so there is nothing to background and nothing to undo beyond
// the pill's own ×.
func (s *Server) handleLabel(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	if err := s.mail.SetLabel(msg, r.FormValue("label"), r.FormValue("remove") == ""); err != nil {
		slog.Error("label", "err", err)
		http.Error(w, "Couldn't save the label.", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"M": viewMessage(*msg, true), "Known": s.knownLabels()})
}

// knownLabels is every label already in use, for the add-label autocomplete.
func (s *Server) knownLabels() []string {
	raws, err := s.store.DistinctLabels()
	if err != nil {
		slog.Error("label: distinct", "err", err)
		return nil
	}
	return mail.AllLabels(raws)
}

// handleAllowSender persists the "always load external content" preference; the
// client reloads the iframe afterwards.
func (s *Server) handleAllowSender(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	if msg.FromAddress != "" {
		_ = s.store.SetSenderAllowsExternal(msg.FromAddress, true)
	}
	w.WriteHeader(http.StatusNoContent)
}

func unsubscribeView(info mail.UnsubInfo) map[string]any {
	return map[string]any{"Kind": info.Kind, "URL": info.URL, "DisplayURL": shortURL(info.URL), "Mailto": info.Mailto}
}

// handleUnsubscribe performs the server-side half of a one-click/mailto
// unsubscribe (link-only unsubscribes are opened client-side and never post
// here) and reports the result as a toast over the existing SSE channel.
func (s *Server) handleUnsubscribe(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	info, err := s.mail.UnsubscribeInfo(r.Context(), msg)
	if err != nil || info.Kind == mail.UnsubNone || info.Kind == mail.UnsubLink {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.mail.Unsubscribe(r.Context(), msg, info); err != nil {
		s.mail.Toast("Unsubscribe failed: " + err.Error())
	} else {
		s.mail.Toast("Unsubscribed")
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- helpers ---

// messageInScope reports whether the message with id still belongs to the list
// scope a thread row was opened from: the unified inbox, or one named folder.
// A message moved/deleted out of that scope (e.g. deleted to trash) fails it,
// so a stale thread row never renders a message whose body can no longer be
// fetched. An unknown scope (absent/legacy src) reports true, preserving the
// legacy plain-message fallback for direct hits.
func (s *Server) messageInScope(id int64, unified bool, scopeFolder int64) bool {
	m, err := s.store.MessageByID(id)
	if err != nil || m == nil {
		return true // message gone entirely: let handleMessage 404 it
	}
	if unified {
		f, err := s.store.FolderByID(m.FolderID)
		return err == nil && f != nil && f.SpecialUse == "inbox"
	}
	if scopeFolder != 0 {
		return m.FolderID == scopeFolder
	}
	return true
}

// messageFromReq loads the message named by the {id} path param, writing a 404
// when absent.
func (s *Server) messageFromReq(w http.ResponseWriter, r *http.Request) *store.Message {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	msg, err := s.store.MessageByID(id)
	if err != nil || msg == nil {
		http.NotFound(w, r)
		return nil
	}
	return msg
}

// background runs an IMAP side effect off the request path so the optimistic UI
// stays snappy; failures surface as a toast over SSE.
func (s *Server) background(fn func(context.Context) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := fn(ctx); err != nil {
			s.mail.Toast(err.Error())
		}
	}()
}

func sseData(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " ")
}

// The folder tree/label helpers moved down to internal/store (FolderTree,
// FolderLabel) so the pro API can shape the same tree — see store.FolderLabel.

// absTime is relTime's exact twin: the full timestamp behind a "4h" label, for
// a native title tooltip. Local() because dates are stored (and read back) as
// UTC — the container's TZ is the user's zone.
func absTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("Mon, 2 Jan 2006, 15:04")
}

func dayKey(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02")
}

func dayLabel(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	t = t.Local()
	now := time.Now().Local()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	switch day {
	case today:
		return "Today"
	case today.AddDate(0, 0, -1):
		return "Yesterday"
	default:
		return t.Format("2 Jan")
	}
}

func relTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	t = t.Local()
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h"
	case d < 7*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/24)) + "d"
	case t.Year() == time.Now().Year():
		return t.Format("Jan 2")
	default:
		return t.Format("Jan 2006")
	}
}

// untilTime is relTime's future-facing twin: a coarse "in N …" label for a
// scheduled send. The live per-second countdown for imminent sends is done
// client-side (app.js); this is the human label for anything further out.
func untilTime(t time.Time) string {
	d := time.Until(t)
	switch {
	case d < 30*time.Second:
		return "now"
	case d < time.Hour:
		return "in " + strconv.Itoa(int(d.Minutes())+1) + " min"
	case d < 24*time.Hour:
		return "in " + strconv.Itoa(int(d.Hours())) + "h"
	case d < 48*time.Hour:
		return "tomorrow"
	default:
		return "in " + strconv.Itoa(int(d.Hours()/24)) + " days"
	}
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

// outSnippet renders a short plain-text preview of an outbox body (which may be
// HTML, markdown or plain). NOTE: a crude tag-strip + whitespace-collapse,
// not a real HTML parse — good enough for a one-line queue preview.
func outSnippet(body string) string {
	s := html.UnescapeString(tagRe.ReplaceAllString(body, " "))
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 100 {
		s = strings.TrimSpace(s[:100]) + "…"
	}
	return s
}
