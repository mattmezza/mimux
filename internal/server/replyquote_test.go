// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

// replyServer seeds a two-message conversation and returns the server plus the
// id of the message to reply to. No IMAP is reachable in a test, so the quote
// falls back to the stored snippet — which is the same fallback a real reply
// takes when the account is offline, and it exercises the whole prefill path.
func replyServer(t *testing.T, prefs store.Prefs) (*Server, int64) {
	t.Helper()
	var replyTo int64
	s := serverWith(t, []config.Account{{Name: "Work", Email: "me@work.com"}}, func(st *store.Store) {
		f, err := st.UpsertFolder("Work", "INBOX", "inbox", 0)
		if err != nil {
			t.Fatal(err)
		}
		mk := func(uid uint32, msgID, irt, snippet string, min int) {
			if err := st.UpsertMessage(&store.Message{
				Account: "Work", FolderID: f, UID: uid, MessageID: msgID, InReplyTo: irt,
				Subject: "Lunch", FromName: "Alice", FromAddress: "alice@example.com",
				ToAddresses: "me@work.com", Snippet: snippet, IsRead: true,
				Date: time.Date(2026, 7, 20, 10, min, 0, 0, time.UTC),
			}); err != nil {
				t.Fatal(err)
			}
		}
		mk(1, "first@example.com", "", "EARLIER-IN-THREAD", 10)
		mk(2, "second@example.com", "first@example.com", "one\ntwo\nthree\nfour", 30)
		// UpsertMessage doesn't hand back the row id; read it off the folder.
		msgs, err := st.ListMessages(f, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range msgs {
			if m.MessageID == "second@example.com" {
				replyTo = m.ID
			}
		}
	})
	if err := s.store.SavePrefs(prefs); err != nil {
		t.Fatal(err)
	}
	return s, replyTo
}

func openReply(t *testing.T, s *Server, id int64) string {
	t.Helper()
	r := chi.NewRouter()
	r.Get("/compose", s.handleComposeNew)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/compose?reply="+strconv.FormatInt(id, 10), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/compose?reply status = %d", rec.Code)
	}
	var result composeView
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result.Body + " " + result.ThreadContext
}

// TestReplyPrefillQuotesPerSetting: the reply window opens with the original
// quoted the way Settings → Composing says, in the compose mode it opens in.
func TestReplyPrefillQuotesPerSetting(t *testing.T) {
	cases := []struct {
		name           string
		mode, quote    string
		lines          int
		want, wantNone []string
	}{
		{
			name: "plain quotes the whole message", mode: "plain", quote: "all", lines: 10,
			want: []string{"wrote:", "> one", "> four"},
		},
		{
			name: "markdown blockquotes it", mode: "markdown", quote: "all", lines: 10,
			want: []string{"wrote:", "> one", "> four"},
		},
		{
			name: "html blockquotes it", mode: "html", quote: "all", lines: 10,
			want: []string{"<blockquote>", "wrote:"},
		},
		{
			name: "first N lines stops at N", mode: "plain", quote: "lines", lines: 2,
			want: []string{"> one", "> two", "[…]"}, wantNone: []string{"> four"},
		},
		{
			name: "none quotes nothing", mode: "plain", quote: "none", lines: 10,
			wantNone: []string{"wrote:", "> one"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, id := replyServer(t, store.Prefs{ComposeMode: c.mode, ReplyQuote: c.quote, ReplyQuoteLines: c.lines})
			body := openReply(t, s, id)
			for _, w := range c.want {
				if !strings.Contains(body, w) {
					t.Errorf("compose body is missing %q", w)
				}
			}
			for _, w := range c.wantNone {
				if strings.Contains(body, w) {
					t.Errorf("compose body should not contain %q", w)
				}
			}
		})
	}
}

// TestReplyAlwaysGivesTheAssistantTheConversation: "quote nothing" is about
// what the recipient reads back, not about what the assistant is shown — and
// the earlier messages of the thread ride along either way.
func TestReplyAlwaysGivesTheAssistantTheConversation(t *testing.T) {
	for _, quote := range []string{"all", "none"} {
		s, id := replyServer(t, store.Prefs{ComposeMode: "plain", ReplyQuote: quote, ReplyQuoteLines: 10})
		body := openReply(t, s, id)
		if !strings.Contains(body, "The message I am replying to") {
			t.Errorf("quote=%s: assistant context is missing the original", quote)
		}
		if !strings.Contains(body, "EARLIER-IN-THREAD") {
			t.Errorf("quote=%s: assistant context is missing the thread", quote)
		}
	}
}

// A forward carries the whole original whatever the reply-quote setting says.
func TestForwardIgnoresTheReplyQuoteSetting(t *testing.T) {
	s, id := replyServer(t, store.Prefs{ComposeMode: "plain", ReplyQuote: "none", ReplyQuoteLines: 10})
	r := chi.NewRouter()
	r.Get("/compose", s.handleComposeNew)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/compose?mode=forward&reply="+strconv.FormatInt(id, 10), nil))
	body := rec.Body.String()
	if !strings.Contains(body, "Forwarded message") || !strings.Contains(body, "four") {
		t.Errorf("forward dropped the original:\n%s", body)
	}
}

func TestForwardBodyKeepsOriginalQuoteBoundaries(t *testing.T) {
	orig := &store.Message{Subject: "attached original", Date: time.Now()}
	for _, mode := range []string{"plain", "markdown", "html"} {
		t.Run(mode, func(t *testing.T) {
			body := forwardBody(mode, orig, "Alice", "Original attachment", "<p>Original attachment</p>")
			if mail.MentionsAttachment(body) {
				t.Fatalf("original triggered reminder: %q", body)
			}
			if !mail.MentionsAttachment(body + "\nI attached my response.") {
				t.Fatalf("bottom reply was stripped: %q", body)
			}
		})
	}
}

func TestReplyAttributionFromSettings(t *testing.T) {
	s, id := replyServer(t, store.Prefs{ComposeMode: "plain", ReplyQuote: "all"})
	settings := settingsRouter(s)
	save := func(mode, language, template, date string, wantStatus int) {
		t.Helper()
		response := postSettings(t, settings, url.Values{
			"section":                    {"composing"},
			"compose_mode":               {mode},
			"reply_attribution_language": {language},
			"reply_attribution_template": {template},
			"reply_attribution_date":     {date},
		})
		if response.Code != wantStatus {
			t.Fatalf("save status = %d, want %d: %s", response.Code, wantStatus, response.Body.String())
		}
	}

	save("plain", "fr", "", "", http.StatusSeeOther)
	if body := openReply(t, s, id); !strings.Contains(body, "Le 20/07/2026 à 10:30, Alice &lt;alice@example.com> a écrit :") {
		t.Fatal("plain reply is missing French attribution")
	}
	rec := httptest.NewRecorder()
	settingsRouter(s).ServeHTTP(rec, httptest.NewRequest("GET", "/settings/composing", nil))
	if !strings.Contains(rec.Body.String(), "ReplyLanguages") || !strings.Contains(rec.Body.String(), `"Language":"fr"`) {
		t.Fatal("composing settings missing reply attribution language")
	}

	const custom = "{sender} — {date} <quoted>"
	for _, mode := range []string{"markdown", "html"} {
		save(mode, "custom", custom, "year-first", http.StatusSeeOther)
		router := chi.NewRouter()
		router.Get("/compose", s.handleComposeNew)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/compose?mode=all&reply="+strconv.FormatInt(id, 10), nil))
		var result composeView
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if response.Code != http.StatusOK || !strings.Contains(html.UnescapeString(result.Body), "2026-07-20 10:30") || !strings.Contains(html.UnescapeString(result.Body), "<quoted>") {
			t.Fatalf("%s reply-all is missing the custom attribution", mode)
		}
	}

	save("html", "de", "", "", http.StatusSeeOther)
	if got := s.store.GetPrefs().ReplyAttribution; got.Template != custom || got.DateFormat != "year-first" {
		t.Fatalf("switching languages discarded the custom settings: %+v", got)
	}
	save("html", "custom", "{sender}", "year-first", http.StatusBadRequest)
	if got := s.store.GetPrefs().ReplyAttribution.Language; got != "de" {
		t.Fatalf("invalid custom attribution replaced the saved language: %q", got)
	}
}
