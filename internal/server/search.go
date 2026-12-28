// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/search"
	"github.com/mattmezza/mimux/internal/store"
)

const searchLimit = 100
const serverCacheTTL = 10 * time.Minute

// searchPill is one parsed operator rendered as a removable chip.
type searchPill struct {
	Label string // e.g. "from:alice"
	Query string // the full query with this term removed, for re-running
}

// searchGroup groups results under an account header (scope=all); Account is
// "" for the single ungrouped list.
type searchGroup struct {
	Account string
	Label   string
	Msgs    []messageView
}

// handleSearch renders the full local results view (Enter / results page).
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("q"))
	scope := search.ParseScope(r.URL.Query().Get("scope"))
	folderID, _ := strconv.ParseInt(r.URL.Query().Get("folder"), 10, 64)
	account := r.URL.Query().Get("account")

	account = s.searchAccount(scope, account, folderID)

	q := search.Parse(raw)
	var msgs []store.Message
	if !q.Empty() {
		msgs, _ = s.store.SearchLocal(q, scope, account, folderID, searchLimit)
		if r.URL.Query().Get("save") != "0" {
			_ = s.store.AddHistory(raw)
		}
	}
	csrf := auth.EnsureCSRF(w, r, s.secure)
	writeJSON(w, s.searchData(csrf, raw, q, scope, account, folderID, msgs))
}

func (s *Server) searchAccount(scope search.Scope, account string, folderID int64) string {
	if account == "" && scope == search.ScopeAccount && folderID != 0 {
		if f, _ := s.store.FolderByID(folderID); f != nil {
			return f.Account
		}
	}
	return account
}

// handleSearchSuggest renders the instant typeahead dropdown: top local hits, or
// recent history when the box is empty.
func (s *Server) handleSearchSuggest(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("q"))
	scope := search.ParseScope(r.URL.Query().Get("scope"))
	folderID, _ := strconv.ParseInt(r.URL.Query().Get("folder"), 10, 64)
	account := s.searchAccount(scope, r.URL.Query().Get("account"), folderID)

	data := map[string]any{"Q": raw, "Scope": string(scope), "Account": account, "Folder": folderID}
	if raw == "" {
		hist, _ := s.store.ListHistory(10)
		data["History"] = hist
	} else {
		q := search.Parse(raw)
		msgs, _ := s.store.SearchLocal(q, scope, account, folderID, 8)
		data["Msgs"] = viewMessages(msgs, false)
		data["Terms"] = q.TextTerms()
	}
	writeJSON(w, data)
}

// searchData assembles the local results and parsed query metadata.
func (s *Server) searchData(csrf, raw string, q *search.SearchQuery, scope search.Scope, account string, folderID int64, msgs []store.Message) map[string]any {
	groups := groupResults(msgs, scope)
	return map[string]any{
		"CSRF":       csrf,
		"Q":          raw,
		"Scope":      string(scope),
		"Account":    account,
		"Folder":     folderID,
		"Pills":      pills(q),
		"Terms":      q.TextTerms(),
		"Groups":     groups,
		"Count":      len(msgs),
		"HasResults": len(msgs) > 0,
		"Grouped":    scope == search.ScopeAll,
	}
}

func groupResults(msgs []store.Message, scope search.Scope) []searchGroup {
	if scope != search.ScopeAll {
		return []searchGroup{{Msgs: viewMessages(msgs, false)}}
	}
	order := []string{}
	byAcct := map[string]*searchGroup{}
	for _, m := range msgs {
		g := byAcct[m.Account]
		if g == nil {
			g = &searchGroup{Account: m.Account, Label: acctLabel(m.Account)}
			byAcct[m.Account] = g
			order = append(order, m.Account)
		}
		g.Msgs = append(g.Msgs, viewMessage(m, false))
	}
	out := make([]searchGroup, 0, len(order))
	for _, a := range order {
		out = append(out, *byAcct[a])
	}
	return out
}

// pills builds the removable operator chips (bare words are not shown as pills).
func pills(q *search.SearchQuery) []searchPill {
	var out []searchPill
	for i, t := range q.Terms {
		if t.Op == "text" {
			continue
		}
		out = append(out, searchPill{Label: t.String(), Query: q.Without(i)})
	}
	return out
}

// --- server (deep) search ---

// handleServerSearch kicks off IMAP SEARCH across the relevant accounts and
// folders. Results stream back over SSE (search-started/progress/results/done); this
// returns the per-account spinner scaffold immediately.
func (s *Server) handleServerSearch(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.FormValue("q"))
	scope := search.ParseScope(r.FormValue("scope"))
	folderID, _ := strconv.ParseInt(r.FormValue("folder"), 10, 64)
	account := s.searchAccount(scope, r.FormValue("account"), folderID)
	q := search.Parse(raw)
	if q.Empty() {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Cheap re-run: serve a recent identical query straight from the cache.
	if ids, ok := s.store.SearchCacheGet(store.QueryHash(raw, scope, account, folderID), serverCacheTTL); ok {
		msgs, _ := s.store.MessagesByIDs(ids)
		writeJSON(w, map[string]any{"Cached": true, "Rows": viewMessages(msgs, false), "Count": len(msgs)})
		return
	}

	// The client chooses a request id before posting so SSE frames can arrive
	// before the HTTP response, or be ignored when a different search is open.
	requestID := r.FormValue("request_id")
	if requestID == "" || len(requestID) > 80 {
		requestID = rand.Text()
	}
	accounts := s.searchAccounts(scope, account, folderID)
	go s.runServerSearch(requestID, raw, q, scope, account, folderID, accounts)
	writeJSON(w, map[string]any{"Accounts": accounts, "RequestID": requestID})
}

// searchAccounts moved down to internal/mail (Manager.SearchAccounts) so the
// pro API's async search jobs resolve scope identically.
func (s *Server) searchAccounts(scope search.Scope, account string, folderID int64) []string {
	return s.mail.SearchAccounts(scope, account, folderID)
}

// runServerSearch fans out one goroutine per account (each capped at 10s),
// emits SSE events, caches envelopes for uncached hits, and stores the id set.
func (s *Server) runServerSearch(requestID, raw string, q *search.SearchQuery, scope search.Scope, account string, folderID int64, accounts []string) {
	results := make(chan mail.ProviderResult, len(accounts))
	for _, acct := range accounts {
		go func() {
			var last time.Time
			incomplete := false
			result := s.mail.SearchProvider(acct, q, scope, folderID, func(processed, total int, hits []int64) {
				// Keep the lossy browser stream free for results and completion.
				if processed != 0 && len(hits) == 0 && (processed == total || time.Since(last) < 250*time.Millisecond) {
					return
				}
				event := "search-progress"
				data := map[string]any{"request_id": requestID, "account": acct, "processed": processed, "total": total}
				if processed == 0 {
					event = "search-started"
				} else if len(hits) > 0 {
					msgs, err := s.store.MessagesByIDs(hits)
					if err != nil || len(msgs) != len(hits) {
						incomplete = true
					}
					data["rows"] = viewMessages(msgs, false)
					event = "search-results"
				}
				s.mail.Broadcast(event, jsonData(data))
				last = time.Now()
			})
			result.Incomplete = result.Incomplete || incomplete
			s.mail.Broadcast("search-done", jsonData(map[string]any{"request_id": requestID, "account": acct, "count": len(result.IDs), "incomplete": result.Incomplete}))
			results <- result
		}()
	}
	complete := len(accounts) > 0
	var allIDs []int64
	for range accounts {
		result := <-results
		complete = complete && !result.Incomplete
		allIDs = append(allIDs, result.IDs...)
	}
	if complete {
		_ = s.store.SearchCachePut(store.QueryHash(raw, scope, account, folderID), allIDs)
	}
}

func jsonData(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// --- history + saved searches ---

func (s *Server) handleHistoryClear(w http.ResponseWriter, r *http.Request) {
	_ = s.store.ClearHistory()
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleSaveSearch(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("name"))
	query := strings.TrimSpace(r.FormValue("query"))
	if name != "" && query != "" {
		_ = s.store.SaveSearch(name, query)
	}
	writeJSON(w, map[string]any{"Saved": s.savedSearches()})
}

func (s *Server) handleDeleteSavedSearch(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	_ = s.store.DeleteSavedSearch(id)
	writeJSON(w, map[string]any{"Saved": s.savedSearches()})
}

func (s *Server) savedSearches() []store.SavedSearch {
	saved, _ := s.store.ListSavedSearches()
	return saved
}
