// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"net/http"
	"net/http/httptest"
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

	assertMeta("/login?t=private-thread-id&src=73", s.handleLogin)
	assertMeta("/?t=private-thread-id&src=73", s.handleInbox)
}

func TestOpenGraphMetadataHonorsConfiguredBaseURL(t *testing.T) {
	s := serverWith(t, nil, nil)
	s.cfg.Server.BaseURL = "https://public.example.test/mail/?ignored=1#fragment"
	s.cfg.Server.BaseURLExplicit = true
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://internal:8080/login?t=secret", nil)
	s.handleLogin(rec, req)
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
		if !strings.Contains(body, `data-list-day="2026-01-10"`) || !strings.Contains(body, `data-jump-date="2026-01-10"`) {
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
		if rec.Header().Get("HX-Push-Url") != page {
			t.Fatalf("unexpected jump URL: %s", rec.Header().Get("HX-Push-Url"))
		}

		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, scope.fragment+"?date=2026-01-10", nil))
		check(rec)
		if rec.Header().Get("HX-Push-Url") != "" {
			t.Fatal("refresh changed history")
		}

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
	if !strings.Contains(body, `title="3 messages"`) {
		t.Errorf("/u missing thread count badge; body:\n%s", body)
	}

	rec = httptest.NewRecorder()
	threadURL := "/t/" + strconv.FormatInt(latestID, 10)
	listRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, threadURL+"/rows", nil))
	if rec.Code != http.StatusOK || strings.Count(rec.Body.String(), "data-mid=") != 3 {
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
	for _, want := range []string{"a@x", "b@x", "c@x", "3 messages"} {
		if !strings.Contains(det, want) {
			t.Errorf("thread detail missing %q", want)
		}
	}
	if strings.Count(det, `aria-expanded="true"`) != 1 || strings.Count(det, `aria-expanded="false"`) != 2 ||
		!strings.Contains(det, `data-msg-id="`+strconv.FormatInt(latestID, 10)+`" data-thread-latest class="expanded"`) {
		t.Fatal("the thread must only expand and anchor to its newest message, even when all three are unread")
	}
	for _, id := range messageIDs {
		trigger := "mimux:thread-expanded"
		if id == latestID {
			trigger = "load, " + trigger
		}
		invite := `hx-get="/messages/` + strconv.FormatInt(id, 10) + `/invite" hx-trigger="` + trigger
		if !strings.Contains(det, invite) {
			t.Errorf("message %d must load its own invitation on expansion", id)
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
	if !strings.Contains(rec.Body.String(), "caught up") {
		t.Errorf("empty unified list did not render the caught-up state")
	}
}

// TestRenderHealthRows checks the drawer/sidebar health rows show a relative
// last-sync time per account, falling back to "OK" before the first sync.
func TestRenderHealthRows(t *testing.T) {
	s := serverWith(t, []config.Account{{Name: "A"}}, nil)
	statuses := []mail.AccountStatus{
		{Account: "synced", State: "ok", LastSync: time.Now().Add(-5 * time.Minute)},
		{Account: "fresh", State: "ok", LastSync: time.Now()},
		{Account: "never", State: "ok"},
		{Account: "broken", State: "error", Message: "boom"},
	}
	rec := httptest.NewRecorder()
	s.renderPartial(rec, "health_rows", statuses)
	body := rec.Body.String()
	for _, want := range []string{"5m ago", ">now<", ">OK<", ">error<"} {
		if !strings.Contains(body, want) {
			t.Errorf("health rows missing %q; body:\n%s", want, body)
		}
	}
	if strings.Contains(body, "now ago") {
		t.Errorf("a just-synced account must not read \"now ago\"; body:\n%s", body)
	}
}

// TestPreviewPrefsRenderVars pins the CSS mechanism the desktop/mobile
// message-preview setting rides on: the server doesn't know which breakpoint
// the browser is at, so the line counts and the disabled-variant flag both
// have to reach the page as CSS custom properties / classes on the stable
// inbox root (app.css switches which var -webkit-line-clamp reads per
// breakpoint), not as a value baked into one rendered variant.
func TestPreviewPrefsRenderVars(t *testing.T) {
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
	s.handleInbox(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/ status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"--preview-lines-desktop:3", "--preview-lines-mobile:2", "preview-hide-mobile"} {
		if !strings.Contains(body, want) {
			t.Errorf("inbox root missing %q; body:\n%s", want, body)
		}
	}
	if strings.Contains(body, "preview-hide-desktop") {
		t.Errorf("desktop preview is enabled, must not carry preview-hide-desktop")
	}
}

// TestSidebarFirstAccountCTALinksAccountsSection: with no accounts
// configured, the sidebar "Add your first account" CTA must deep-link to the
// path-based /settings/accounts section. Regression: the old /settings#accounts
// fragment is dropped when the bare /settings route 303s to the default
// section (appearance), so the user landed on the wrong tab.
func TestSidebarFirstAccountCTALinksAccountsSection(t *testing.T) {
	s := serverWith(t, nil, nil)
	rec := httptest.NewRecorder()
	s.handleInbox(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `href="/settings/accounts"`) {
		t.Errorf("no-accounts sidebar CTA does not point at /settings/accounts; body:\n%s", body)
	}
	if strings.Contains(body, `href="/settings#accounts"`) {
		t.Errorf("stale /settings#accounts fragment deep link still present")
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

func TestOpenGraphFiltersUseRequestOrigin(t *testing.T) {
	s := serverWith(t, nil, nil)
	data := map[string]any{}
	s.filtersPageData(httptest.NewRequest(http.MethodGet, "https://mail.example.test/filters?edit=73", nil), data)
	if data["OGOrigin"] != "https://mail.example.test" {
		t.Fatalf("origin = %v", data["OGOrigin"])
	}
}

func TestFiltersRendersSharedIconsThroughMountedRoute(t *testing.T) {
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
	for _, tc := range []struct{ path, icon string }{
		{"/filters", "funnel"},
		{"/filters?new=1", "x-mark"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		body := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.Contains(body, "</html>") ||
			!strings.Contains(body, "/static/icons/heroicons.svg#"+tc.icon) {
			t.Errorf("%s status = %d, want a complete Filters page with the %s icon", tc.path, rec.Code, tc.icon)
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
