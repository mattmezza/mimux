// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

func mailResponse[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var data T
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("mail response status=%d type=%q body=%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
		t.Fatalf("invalid JSON: %v: %s", err, rec.Body.String())
	}
	return data
}

type searchFixtureResult struct {
	Q, Scope, Account string
	Count             int
	HasResults        bool
	Pills             []searchPill
	Terms             []string
	Groups            []searchGroup
}

func TestSearchEmptyState(t *testing.T) {
	s := serverWith(t, nil, nil)
	rec := httptest.NewRecorder()
	s.handleSearch(rec, httptest.NewRequest(http.MethodGet, "/search?q=nothing", nil))
	result := mailResponse[searchFixtureResult](t, rec)
	if result.HasResults || result.Count != 0 {
		t.Fatalf("expected empty search results, got %+v", result)
	}
}

func TestSearchResultIncludesHighlightTermsAndTreatsSubjectAsText(t *testing.T) {
	s := serverWith(t, []config.Account{{Name: "A"}}, func(st *store.Store) {
		folder, _ := st.UpsertFolder("A", "INBOX", "inbox", 0)
		if err := st.UpsertMessage(&store.Message{
			Account: "A", FolderID: folder, UID: 1, FromAddress: "ada@example.com",
			Subject: "<script>Quarterly report</script>", Date: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	})
	rec := httptest.NewRecorder()
	s.handleSearch(rec, httptest.NewRequest(http.MethodGet, "/search?q=from:ada+quarterly&scope=all", nil))
	result := mailResponse[searchFixtureResult](t, rec)
	if !result.HasResults || result.Count != 1 || len(result.Pills) != 1 || result.Pills[0].Query != "quarterly" ||
		len(result.Terms) != 1 || result.Terms[0] != "quarterly" || len(result.Groups) != 1 || result.Groups[0].Account != "A" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if len(result.Groups[0].Msgs) != 1 || result.Groups[0].Msgs[0].Subject != "<script>Quarterly report</script>" || strings.Contains(rec.Body.String(), "<script>") {
		t.Fatalf("subject was not encoded as text: %s", rec.Body.String())
	}
}
