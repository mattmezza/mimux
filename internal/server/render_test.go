// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

// serverWith builds a Server over a fresh store seeded by seed.
func serverWith(t *testing.T, accounts []config.Account, seed func(*store.Store)) *Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if seed != nil {
		seed(st)
	}
	cfg := &config.Config{Server: config.Server{BaseURL: "http://localhost"}, Accounts: accounts}
	srv, err := New(cfg, st, mail.NewManager(cfg, st), "test")
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestOpenGraphMetadataIsStaticPrivateAndCanonical(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		fid, _ := st.UpsertFolder("A", "INBOX", "inbox", 0)
		_ = st.UpsertMessage(&store.Message{
			Account: "A", FolderID: fid, UID: 73, MessageID: "private-thread-id",
			Subject: "Confidential acquisition", FromName: "Secret Sender",
			FromAddress: "private@example.test", Date: time.Now(),
		})
	})

	assertMeta := func(path string, render func(http.ResponseWriter, *http.Request)) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "https://mail.example.test"+path, nil)
		rec := httptest.NewRecorder()
		render(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", path, rec.Code)
		}
		body := rec.Body.String()
		for _, want := range []string{
			`property="og:title" content="mimux — Simple Mail"`,
			`property="og:url" content="https://mail.example.test"`,
			`property="og:image" content="https://mail.example.test/static/og-image.png"`,
			`name="twitter:card" content="summary_large_image"`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s missing %q", path, want)
			}
		}
		meta := strings.Join(regexp.MustCompile(`(?m)^\s*<meta (?:property="og:|name="twitter:)[^>]+>`).FindAllString(body, -1), "\n")
		for _, private := range []string{"Confidential acquisition", "Secret Sender", "private@example.test", "private-thread-id", "?t=", "?src="} {
			if strings.Contains(meta, private) {
				t.Errorf("%s metadata leaked %q:\n%s", path, private, meta)
			}
		}
	}

	assertMeta("/login?t=private-thread-id&src=73", s.serveShell)
	assertMeta("/?t=private-thread-id&src=73", s.serveShell)
}

func TestOpenGraphMetadataHonorsConfiguredBaseURL(t *testing.T) {
	s := serverWith(t, nil, nil)
	s.cfg.Server.BaseURL = "https://public.example.test/mail/?ignored=1#fragment"
	s.cfg.Server.BaseURLExplicit = true
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://internal:8080/login?t=secret", nil)
	s.serveShell(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, `property="og:url" content="https://public.example.test"`) {
		t.Fatalf("configured canonical origin missing; body:\n%s", body)
	}
	if strings.Contains(body, "internal:8080") || strings.Contains(body, "ignored=1") || strings.Contains(body, "fragment") {
		t.Fatalf("metadata did not reduce configured URL to its origin")
	}
}

func listRouter(s *Server) http.Handler {
	r := chi.NewRouter()
	r.Get("/u", s.handleUnified)
	r.Get("/f/{id}", s.handleFolder)
	r.Get("/t/{id}", s.handleThread)
	r.Get("/t/{id}/rows", s.handleThreadRows)
	return r
}

func TestInboxPagingAndOlderStarredThread(t *testing.T) {
	var inbox, sent int64
	latest := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s := serverWith(t, []config.Account{{Name: "A"}}, func(st *store.Store) {
		var err error
		inbox, err = st.UpsertFolder("A", "INBOX", "inbox", 0)
		if err != nil {
			t.Fatal(err)
		}
		sent, err = st.UpsertFolder("A", "Sent", "sent", 1)
		if err != nil {
			t.Fatal(err)
		}
		for uid := uint32(1); uid <= listLimit; uid++ {
			if err := st.UpsertMessage(&store.Message{Account: "A", FolderID: inbox, UID: uid,
				MessageID: fmt.Sprintf("new-%d@x", uid), Subject: "Newer message", IsRead: true,
				Date: latest.Add(-time.Duration(uid) * time.Minute)}); err != nil {
				t.Fatal(err)
			}
		}
		for _, msg := range []store.Message{
			{Account: "A", FolderID: inbox, UID: listLimit + 1, MessageID: "old@x",
				Subject: "Older inquiry", Date: latest.AddDate(0, 0, -1), IsRead: true},
			{Account: "A", FolderID: sent, UID: 1, MessageID: "reply@x", InReplyTo: "<old@x>",
				Subject: "Re: Older inquiry", Date: latest.AddDate(0, 0, -1).Add(time.Hour), IsRead: true, IsStarred: true},
		} {
			if err := st.UpsertMessage(&msg); err != nil {
				t.Fatal(err)
			}
		}
	})
	type mailPage struct {
		Threads    []threadListView
		NextCursor string
	}
	get := func(query url.Values) mailPage {
		t.Helper()
		rec := httptest.NewRecorder()
		query.Set("f", strconv.FormatInt(inbox, 10))
		s.handleInbox(rec, httptest.NewRequest(http.MethodGet, "/?"+query.Encode(), nil))
		var page mailPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("mail page status %d: %v", rec.Code, err)
		}
		return page
	}
	first := get(url.Values{})
	if len(first.Threads) != listLimit || first.NextCursor == "" {
		t.Fatalf("first page has %d threads and cursor %q", len(first.Threads), first.NextCursor)
	}
	for _, query := range []url.Values{{"before": {first.NextCursor}}, {"filter": {"starred"}}} {
		page := get(query)
		if len(page.Threads) != 1 || page.Threads[0].Subject != "Older inquiry" || !page.Threads[0].Starred || page.NextCursor != "" {
			t.Fatalf("query %v returned %+v", query, page)
		}
	}
}

func TestMailListJumpToDate(t *testing.T) {
	var inbox int64
	loc := time.Local
	day := time.Date(2026, 1, 10, 0, 0, 0, 0, loc)
	s := serverWith(t, []config.Account{{Name: "A"}, {Name: "B"}}, func(st *store.Store) {
		var err error
		inbox, err = st.UpsertFolder("A", "INBOX", "inbox", 0)
		if err != nil {
			t.Fatal(err)
		}
		for i, message := range []store.Message{
			{Date: day.AddDate(0, 0, 1), Subject: "After boundary", MessageID: "new@x", InReplyTo: "old@x"},
			{Date: day.AddDate(0, 0, 1).Add(-time.Minute), Subject: "On requested date", MessageID: "target@x"},
			{Date: day.Add(-time.Minute), Subject: "Earlier conversation", MessageID: "earlier@x"},
			{Date: day.Add(-time.Hour), Subject: "Old reply in newer thread", MessageID: "old@x"},
		} {
			message.Account, message.FolderID, message.UID = "A", inbox, uint32(i+1)
			if err := st.UpsertMessage(&message); err != nil {
				t.Fatal(err)
			}
		}
	})
	check := func(rec *httptest.ResponseRecorder) {
		t.Helper()
		body := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.Contains(body, "On requested date") || !strings.Contains(body, "Earlier conversation") ||
			strings.Contains(body, "After boundary") || strings.Contains(body, "Old reply in newer thread") {
			t.Fatalf("unexpected date window, status %d: %s", rec.Code, body)
		}
		if !strings.Contains(body, `"JumpDate":"2026-01-10"`) || !strings.Contains(body, `"ListPageURL":`) {
			t.Fatal("date window lacks navigation metadata")
		}
	}
	router := listRouter(s)
	folder := strconv.FormatInt(inbox, 10)
	for _, scope := range []struct{ fragment, page string }{{"/u", "u"}, {"/f/" + folder, folder}} {
		page := "/?f=" + scope.page + "&date=2026-01-10"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, scope.fragment+"?date=2026-01-10&jump=1", nil))
		check(rec)

		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, scope.fragment+"?date=2026-01-10", nil))
		check(rec)

		rec = httptest.NewRecorder()
		s.handleInbox(rec, httptest.NewRequest(http.MethodGet, page, nil))
		check(rec)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/u?date=2026-02-30&jump=1", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid date returned %d", rec.Code)
	}
}

// TestRenderThreadedUnifiedList seeds a 3-message conversation split across two
// accounts and verifies the unified list renders a thread row with a count
// badge, and the thread detail renders every message without a template error.
func TestRenderThreadedViews(t *testing.T) {
	accounts := []config.Account{{Name: "A"}, {Name: "B"}}
	s := serverWith(t, accounts, func(st *store.Store) {
		fa, _ := st.UpsertFolder("A", "INBOX", "inbox", 0)
		fb, _ := st.UpsertFolder("B", "INBOX", "inbox", 0)
		sent, _ := st.UpsertFolder("B", "Sent", "sent", 0)
		mk := func(acc string, folder int64, uid uint32, id, irt, refs, subj string, min int) {
			_ = st.UpsertMessage(&store.Message{
				Account: acc, FolderID: folder, UID: uid, MessageID: id,
				InReplyTo: irt, Refs: refs, Subject: subj, FromName: id,
				Date: time.Date(2026, 1, 1, 0, min, 0, 0, time.UTC),
			})
		}
		mk("A", fa, 1, "a@x", "", "", "Deploy", 10)
		mk("B", fb, 1, "b@x", "a@x", "<a@x>", "Re: Deploy", 20)
		mk("A", fa, 2, "c@x", "b@x", "<a@x> <b@x>", "Re: Deploy", 30)
		mk("B", sent, 1, "a@x", "", "", "Deploy", 10)
		mk("B", sent, 2, "c@x", "b@x", "<a@x> <b@x>", "Re: Deploy", 30)
	})
	// Latest message id is c@x (uid 2 in folder A).
	messageIDs := make(map[string]int64)
	msgs, _ := s.store.ListUnifiedInbox(100)
	for _, m := range msgs {
		messageIDs[m.MessageID] = m.ID
	}
	latestID := messageIDs["c@x"]

	// Unified list must contain one thread row with a "3" count badge.
	rec := httptest.NewRecorder()
	listRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/u", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/u status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"Count":3`) {
		t.Errorf("/u missing thread count badge; body:\n%s", body)
	}

	rec = httptest.NewRecorder()
	threadURL := "/t/" + strconv.FormatInt(latestID, 10)
	listRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, threadURL+"/rows", nil))
	var rows struct{ Msgs []messageView }
	if json.Unmarshal(rec.Body.Bytes(), &rows) != nil || rec.Code != http.StatusOK || len(rows.Msgs) != 3 {
		t.Fatalf("expected three expanded list rows, got %d:\n%s", rec.Code, rec.Body.String())
	}

	// Thread detail must render all three senders.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, threadURL+"?src=u", nil)
	req.Header.Set("X-Mimux-No-Auto-Read", "1")
	listRouter(s).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/t status = %d", rec.Code)
	}
	det := rec.Body.String()
	for _, want := range []string{"a@x", "b@x", "c@x", `"Count":3`} {
		if !strings.Contains(det, want) {
			t.Errorf("thread detail missing %q", want)
		}
	}
	var detail struct {
		Latest  messageView
		Ordered []messageView
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || len(detail.Ordered) != 3 || detail.Latest.ID != latestID {
		t.Fatalf("wrong thread order or latest id: %v %+v", err, detail)
	}
	for _, msg := range detail.Ordered {
		if msg.ID == 0 {
			t.Error("missing message ID for per-message invitation")
		}
	}
}

// TestRenderUnifiedEmpty exercises the nil-Folder empty state (regression: the
// empty branch must not dereference a nil folder).
func TestRenderUnifiedEmpty(t *testing.T) {
	s := serverWith(t, []config.Account{{Name: "A"}, {Name: "B"}}, nil)
	rec := httptest.NewRecorder()
	listRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/u", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"HasMessages":false`) {
		t.Errorf("empty unified list did not render the caught-up state")
	}
}

func TestHealthResource(t *testing.T) {
	s := serverWith(t, nil, nil)
	rec := httptest.NewRecorder()
	s.handleHealth(rec, httptest.NewRequest("GET", "/health", nil))
	var statuses []mail.AccountStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &statuses); err != nil {
		t.Fatal(err)
	}
}

func TestPreviewPreferencesBootstrap(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		p := st.GetPrefs()
		p.PreviewDesktop = true
		p.PreviewDesktopLines = 3
		p.PreviewMobile = false
		p.PreviewMobileLines = 2
		if err := st.SavePrefs(p); err != nil {
			t.Fatal(err)
		}
	})
	rec := httptest.NewRecorder()
	s.handleApp(rec, httptest.NewRequest(http.MethodGet, "/app", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/app status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`"PreviewDesktopLines":3`, `"PreviewMobileLines":2`, `"PreviewMobile":false`} {
		if !strings.Contains(body, want) {
			t.Errorf("bootstrap missing %q; body:\n%s", want, body)
		}
	}
	if !strings.Contains(body, `"PreviewDesktop":true`) {
		t.Errorf("bootstrap must enable the desktop preview")
	}
}

func TestEmptySidebar(t *testing.T) {
	s := serverWith(t, nil, nil)
	rec := httptest.NewRecorder()
	s.handleInbox(rec, httptest.NewRequest("GET", "/", nil))
	if !strings.Contains(rec.Body.String(), `"Sidebar":[]`) {
		t.Fatal("first run must offer account setup")
	}
}

// TestEventsOpensWithSyncState pins the SSE contract the spinner rides on: the
// stream states the aggregate sync flag the moment it opens, so a browser that
// just reconnected (holding a page rendered who-knows-when) is corrected
// without a second endpoint to ask.
func TestEventsOpensWithSyncState(t *testing.T) {
	s := serverWith(t, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // handler writes its preamble, then sees a dead client and returns
	w := httptest.NewRecorder()
	s.handleEvents(w, httptest.NewRequest(http.MethodGet, "/events", nil).WithContext(ctx))

	// No accounts running, so nothing is syncing.
	if got := w.Body.String(); !strings.Contains(got, "event: sync-status\ndata: 0\n\n") {
		t.Fatalf("stream preamble = %q, want a sync-status of 0 in it", got)
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
}

func TestFiltersResource(t *testing.T) {
	s := serverWith(t, nil, nil)
	if err := s.store.CreateUser("filters", "unused"); err != nil {
		t.Fatal(err)
	}
	user, err := s.store.UserByName("filters")
	if err != nil {
		t.Fatal(err)
	}
	const session = "filters-test-session"
	if err := s.store.CreateSession(session, user.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	for _, path := range []string{"/filters", "/filters?new=1"} {
		req := httptest.NewRequest("GET", path, nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !json.Valid(rec.Body.Bytes()) {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
}

func TestCleanOriginRejectsInvalidConfiguration(t *testing.T) {
	for _, raw := range []string{"/mail/?t=secret", "https://invalid%host/?t=secret", "javascript:secret", "ftp://mail.example.test"} {
		if got := cleanOrigin(raw); got != "" {
			t.Errorf("cleanOrigin(%q) = %q", raw, got)
		}
	}
	if got := cleanOrigin("https://user:secret@mail.example.test/mail/?t=secret#fragment"); got != "https://mail.example.test" {
		t.Errorf("origin = %q", got)
	}
}
