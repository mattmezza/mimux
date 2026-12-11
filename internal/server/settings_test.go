// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

func settingsRouter(s *Server) http.Handler {
	r := chi.NewRouter()
	r.Get("/settings", s.handleSettings)
	r.Post("/settings", s.handleSettingsSave)
	r.Get("/settings/{section}", s.handleSettingsSection)
	return r
}

// renderSection renders one settings section page the way the router does.
// Settings is a page per section now, so a test that wants the markup has to
// say which screen it means.
func renderSection(t *testing.T, s *Server, section string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	settingsRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/settings/"+section, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /settings/%s = %d", section, rec.Code)
	}
	return rec.Body.String()
}

func postSettings(t *testing.T, r http.Handler, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/settings", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func keybindingForm() url.Values {
	form := url.Values{"section": {"keybindings"}}
	for _, action := range store.AllKeybindings {
		form.Set("binding:"+action.ID, action.Binding)
	}
	return form
}

func TestKeybindingsSaveAndValidation(t *testing.T) {
	s := serverWith(t, nil, nil)
	r := settingsRouter(s)
	form := keybindingForm()
	form.Set("binding:archive", "x")
	form.Set("binding:toggle_selection", "")
	form.Set("binding:goto_contacts", "g a")
	form.Set("binding:new_calendar_event", "n j")
	form.Set("binding:new_contact", "")
	if rec := postSettings(t, r, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("save = %d: %s", rec.Code, rec.Body.String())
	}
	bindings := s.store.GetPrefs().Keybindings
	for id, want := range map[string]string{"archive": "x", "goto_contacts": "g a", "new_calendar_event": "n j", "new_contact": ""} {
		if bindings[id] != want {
			t.Errorf("%s = %q, want %q", id, bindings[id], want)
		}
	}

	for name, mutate := range map[string]func(url.Values){
		"reserved":         func(v url.Values) { v.Set("binding:archive", "Enter") },
		"duplicate":        func(v url.Values) { v.Set("binding:archive", "j") },
		"prefix collision": func(v url.Values) { v.Set("binding:archive", "g") },
		"unknown action":   func(v url.Values) { v.Set("binding:not-real", "z") },
	} {
		t.Run(name, func(t *testing.T) {
			v := keybindingForm()
			mutate(v)
			rec := postSettings(t, r, v)
			if rec.Code != http.StatusBadRequest || strings.TrimSpace(rec.Body.String()) == "" {
				t.Fatalf("status = %d, body=%q", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestKeybindingsSettingsAndHelpAreLive(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		p := st.GetPrefs()
		p.Keybindings["help"] = "x"
		p.Keybindings["toggle_selection"] = ""
		if err := st.SavePrefs(p); err != nil {
			t.Fatal(err)
		}
	})
	body := renderSection(t, s, "keybindings")
	for _, want := range []string{`name="binding:help"`, `value="x"`, `beginKeyRecording(this)`, `Reset all to defaults`} {
		if !strings.Contains(body, want) {
			t.Errorf("settings missing %q", want)
		}
	}
	data := map[string]any{"Prefs": s.store.GetPrefs()}
	s.pageData(data)
	var out strings.Builder
	if err := s.tmpl["inbox"].ExecuteTemplate(&out, "help-overlay", data); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), ">x</kbd>") || !strings.Contains(out.String(), `/settings/keybindings`) {
		t.Fatalf("help does not reflect configured binding: %s", out.String())
	}
}

// TestAvatarDependentsSurviveAvatarsOff pins the fix for the disabled-input
// trap: show_favicon, hide_avatar_mobile and avatar_shape are disabled in the
// UI (and so never submitted by the browser) whenever show_avatar is off.
// handleSettingsSave must preserve their stored values in that case rather
// than reading the absent form fields as "off"/"circle" and overwriting them
// — otherwise turning avatars off and back on would silently reset a user's
// favicon/shape/mobile choice.
func TestAvatarDependentsSurviveAvatarsOff(t *testing.T) {
	s := serverWith(t, nil, nil)
	r := settingsRouter(s)

	// 1. Avatars on, favicon on, shape square — the baseline a user picked.
	on := url.Values{
		"show_avatar":  {"1"},
		"show_favicon": {"1"},
		"avatar_shape": {"square"},
	}
	if rec := postSettings(t, r, on); rec.Code != http.StatusSeeOther {
		t.Fatalf("save (avatars on) status = %d, body: %s", rec.Code, rec.Body.String())
	}
	p := s.store.GetPrefs()
	if !p.ShowFavicon || p.AvatarShape != "square" {
		t.Fatalf("baseline not saved: %+v", p)
	}

	// 2. Save again with avatars off. The browser wouldn't submit
	// show_favicon/avatar_shape at all (disabled inputs), so this form omits
	// them exactly like a real disabled submit would.
	off := url.Values{} // show_avatar, show_favicon, avatar_shape all absent
	if rec := postSettings(t, r, off); rec.Code != http.StatusSeeOther {
		t.Fatalf("save (avatars off) status = %d, body: %s", rec.Code, rec.Body.String())
	}
	p = s.store.GetPrefs()
	if p.ShowAvatar {
		t.Fatalf("show_avatar should be off: %+v", p)
	}
	if !p.ShowFavicon || p.AvatarShape != "square" {
		t.Fatalf("dependents must survive avatars-off save, got %+v", p)
	}

	// 3. Re-enable avatars. A real browser re-submits show_favicon/avatar_shape
	// here too: those inputs were only *disabled* (not reset), and the page
	// that rendered them read the just-preserved values back from GetPrefs, so
	// their checked/selected state — and thus what gets posted once re-enabled
	// — is still favicon=on, shape=square.
	backOn := url.Values{"show_avatar": {"1"}, "show_favicon": {"1"}, "avatar_shape": {"square"}}
	if rec := postSettings(t, r, backOn); rec.Code != http.StatusSeeOther {
		t.Fatalf("save (avatars back on) status = %d, body: %s", rec.Code, rec.Body.String())
	}
	p = s.store.GetPrefs()
	if !p.ShowAvatar || !p.ShowFavicon || p.AvatarShape != "square" {
		t.Fatalf("favicon/shape did not survive the round trip: %+v", p)
	}
}

// TestSectionSaveLeavesOtherSectionsAlone is the trap the page-per-section
// split introduced: the Reading form carries no ntfy URL, no compose mode and
// no AI key, so a save that rebuilt Prefs from the form alone would store the
// zero value of every field the posted page doesn't have.
func TestSectionSaveLeavesOtherSectionsAlone(t *testing.T) {
	s := serverWith(t, nil, nil)
	r := settingsRouter(s)

	// Set up two other sections first.
	if rec := postSettings(t, r, url.Values{
		"section":  {"notifications"},
		"ntfy_url": {"https://ntfy.sh/mimux-test"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("notifications save = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := postSettings(t, r, url.Values{
		"section":      {"composing"},
		"compose_mode": {"markdown"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("composing save = %d: %s", rec.Code, rec.Body.String())
	}

	// Now save Reading, which posts neither of those fields.
	if rec := postSettings(t, r, url.Values{
		"section":            {"reading"},
		"mark_read_delay":    {"7"},
		"close_on_mark_read": {"1"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("reading save = %d: %s", rec.Code, rec.Body.String())
	}
	p := s.store.GetPrefs()
	if p.MarkReadDelay != 7 {
		t.Errorf("MarkReadDelay = %d, want the value just saved", p.MarkReadDelay)
	}
	if !p.CloseOnMarkRead {
		t.Error("CloseOnMarkRead was not saved")
	}
	if p.NtfyURL != "https://ntfy.sh/mimux-test" {
		t.Errorf("NtfyURL = %q, wiped by a save from another section", p.NtfyURL)
	}
	if p.ComposeMode != "markdown" {
		t.Errorf("ComposeMode = %q, wiped by a save from another section", p.ComposeMode)
	}
}

// TestComposeAutosaveRoundTrip: opt-in default is off, the composing section
// save turns it on, and an absent checkbox (an unchecked box submits nothing)
// turns it back off — the same on/off-by-absence contract every other
// checkbox on this page follows.
func TestComposeAutosaveRoundTrip(t *testing.T) {
	s := serverWith(t, nil, nil)
	r := settingsRouter(s)

	if s.store.GetPrefs().ComposeAutosave {
		t.Fatalf("ComposeAutosave default = true, want false")
	}

	if rec := postSettings(t, r, url.Values{
		"section":          {"composing"},
		"compose_autosave": {"1"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("composing save (on) = %d: %s", rec.Code, rec.Body.String())
	}
	if !s.store.GetPrefs().ComposeAutosave {
		t.Fatalf("ComposeAutosave did not round-trip on")
	}

	if rec := postSettings(t, r, url.Values{
		"section": {"composing"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("composing save (off) = %d: %s", rec.Code, rec.Body.String())
	}
	if s.store.GetPrefs().ComposeAutosave {
		t.Fatalf("ComposeAutosave did not round-trip off")
	}
}

// TestReplyQuoteSectionSave: the quoting choice and its line count come off the
// Composing form, and neither a hand-posted choice nor a nonsense line count
// reaches the compose path.
func TestReplyQuoteSectionSave(t *testing.T) {
	s := serverWith(t, nil, nil)
	r := settingsRouter(s)

	if rec := postSettings(t, r, url.Values{
		"section":           {"composing"},
		"reply_quote":       {"lines"},
		"reply_quote_lines": {"25"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("composing save = %d: %s", rec.Code, rec.Body.String())
	}
	if p := s.store.GetPrefs(); p.ReplyQuote != "lines" || p.ReplyQuoteLines != 25 {
		t.Fatalf("did not round-trip: %q / %d", p.ReplyQuote, p.ReplyQuoteLines)
	}

	if rec := postSettings(t, r, url.Values{
		"section":           {"composing"},
		"reply_quote":       {"everything"},
		"reply_quote_lines": {"0"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("composing save = %d: %s", rec.Code, rec.Body.String())
	}
	if p := s.store.GetPrefs(); p.ReplyQuote != "all" || p.ReplyQuoteLines != 1 {
		t.Fatalf("junk not clamped: %q / %d", p.ReplyQuote, p.ReplyQuoteLines)
	}

	if body := renderSection(t, s, "composing"); !strings.Contains(body, `name="reply_quote"`) {
		t.Error("the Composing page does not offer the quoting choice")
	}
}

// TestPreviewSectionSave checks the desktop/mobile preview toggles and their
// line counts round-trip independently, and that the line count is clamped
// 1..5 same as the reply-quote line count above (0 -> 1, 9 -> 5).
func TestPreviewSectionSave(t *testing.T) {
	s := serverWith(t, nil, nil)
	r := settingsRouter(s)

	if rec := postSettings(t, r, url.Values{
		"section":               {"reading"},
		"preview_desktop":       {"1"},
		"preview_desktop_lines": {"9"},
		// preview_mobile omitted: an unchecked checkbox isn't posted at all.
		"preview_mobile_lines": {"0"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("reading save = %d: %s", rec.Code, rec.Body.String())
	}
	p := s.store.GetPrefs()
	if !p.PreviewDesktop || p.PreviewDesktopLines != 5 {
		t.Fatalf("desktop preview not clamped: on=%v lines=%d", p.PreviewDesktop, p.PreviewDesktopLines)
	}
	if p.PreviewMobile || p.PreviewMobileLines != 1 {
		t.Fatalf("mobile preview not clamped: on=%v lines=%d", p.PreviewMobile, p.PreviewMobileLines)
	}

	if body := renderSection(t, s, "reading"); !strings.Contains(body, `name="preview_desktop"`) || !strings.Contains(body, `name="preview_mobile"`) {
		t.Error("the Reading page does not offer both preview toggles")
	}
}

func TestDaySeparatorsSetting(t *testing.T) {
	s := serverWith(t, nil, nil)
	r := settingsRouter(s)
	if body := renderSection(t, s, "reading"); !strings.Contains(body, `name="day_separators"`) || !strings.Contains(body, `name="day_separators" value="1" checked`) {
		t.Fatalf("reading settings missing checked day separator toggle: %s", body)
	}
	if rec := postSettings(t, r, url.Values{"section": {"reading"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("save = %d: %s", rec.Code, rec.Body.String())
	}
	if s.store.GetPrefs().DaySeparators {
		t.Fatal("unchecked day separator setting was not saved")
	}
}

// TestUnknownSettingsSection: a made-up section is a 404, not a page that
// renders nothing, and a made-up section on the save path is refused rather
// than silently applying every section.
func TestUnknownSettingsSection(t *testing.T) {
	s := serverWith(t, nil, nil)
	r := settingsRouter(s)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/settings/nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /settings/nope = %d, want 404", rec.Code)
	}
	if rec := postSettings(t, r, url.Values{"section": {"nope"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("save with an unknown section = %d, want 400", rec.Code)
	}
}

// TestAvatarShapeValidated checks an out-of-allowlist shape falls back to the
// default instead of being stored verbatim.
func TestAvatarShapeValidated(t *testing.T) {
	s := serverWith(t, nil, nil)
	r := settingsRouter(s)
	form := url.Values{"show_avatar": {"1"}, "avatar_shape": {"</style><script>evil"}}
	if rec := postSettings(t, r, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("save status = %d, body: %s", rec.Code, rec.Body.String())
	}
	if got := s.store.GetPrefs().AvatarShape; got != "circle" {
		t.Errorf("AvatarShape = %q, want the circle fallback", got)
	}
}

// TestSettingsPageGroupsAvatarControls checks the avatar controls render
// together (master toggle + nested favicon/mobile/shape) with the Alpine
// disable wiring, so the shape picker and its siblings actually exist and are
// reachable through the master toggle.
func TestSettingsPageGroupsAvatarControls(t *testing.T) {
	s := serverWith(t, nil, nil)
	body := renderSection(t, s, "reading")
	for _, want := range []string{
		`name="show_avatar"`, `name="show_favicon"`, `name="hide_avatar_mobile"`,
		`name="avatar_shape"`, `:disabled="!avatarsOn"`, `value="circle"`, `value="rounded"`, `value="square"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("settings page missing %q", want)
		}
	}
}

// TestSyncedFoldersSaveRoundTrip: the Syncing page's per-account folder list
// renders the discovered folders with the current choices ticked, and posting
// it back stores exactly what was ticked. The inbox is checked and disabled, so
// the browser never submits its checkbox — a hidden field carries it instead,
// and the store ORs it back in regardless.
func TestSyncedFoldersSaveRoundTrip(t *testing.T) {
	var inbox, sent, archive int64
	s := serverWith(t, nil, func(st *store.Store) {
		if err := st.UpsertAccount(config.Account{Name: "work", Provider: "gmail", Email: "me@gmail.com", Auth: "password", Password: "x"}); err != nil {
			t.Fatal(err)
		}
		inbox, _ = st.UpsertFolder("work", "INBOX", "inbox", 0)
		sent, _ = st.UpsertFolder("work", "Sent", "sent", 1)
		archive, _ = st.UpsertFolder("work", "Archive", "archive", 3)
	})
	r := settingsRouter(s)

	body := renderSection(t, s, "syncing")
	if !strings.Contains(body, "Folders synced continuously") {
		t.Fatal("the syncing page does not offer the folder list")
	}
	for _, want := range []string{
		`name="sync_folder:work" value="` + itoa(archive) + `"`,
		`name="sync_folder:work" value="` + itoa(sent) + `" checked`,
		`type="hidden" name="sync_folder:work" value="` + itoa(inbox) + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rendered page is missing %q", want)
		}
	}

	// The user unticks Sent and ticks Archive. The inbox rides the hidden field.
	if rec := postSettings(t, r, url.Values{
		"section":           {"syncing"},
		"sync_folder:work":  {itoa(inbox), itoa(archive)},
		"sync_interval_min": {"5"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("syncing save = %d: %s", rec.Code, rec.Body.String())
	}
	got, err := s.store.SyncedFolders("work")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range got {
		names = append(names, f.Name)
	}
	if len(names) != 2 || names[0] != "INBOX" || names[1] != "Archive" {
		t.Errorf("synced set = %v, want [INBOX Archive]", names)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestWorkspaceSyncSettingsRoundTrip(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		if err := st.UpsertAccount(config.Account{Name: "work", Label: "Work Mail", Provider: "purelymail", Email: "team@example.test", Password: "fixture"}); err != nil {
			t.Fatal(err)
		}
	})
	r := settingsRouter(s)
	form := url.Values{
		"section": {"syncing"}, "sync_interval_min": {"7"},
		"calendar_sync_interval_min": {""}, "people_sync_interval_min": {"10"},
		"calendar_sync_interval_min:work": {"4"}, "people_sync_interval_min:work": {"12"},
	}
	if rec := postSettings(t, r, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("workspace settings save = %d: %s", rec.Code, rec.Body.String())
	}
	prefs := s.store.WorkspaceSyncSettings()
	if prefs.Default.Calendar != 0 || prefs.Default.People != 10 || prefs.Accounts["work"] != (store.WorkspaceSyncFrequency{Calendar: 4, People: 12}) {
		t.Fatalf("workspace settings = %+v", prefs)
	}
	body := renderSection(t, s, "syncing")
	for _, text := range []string{"Work Mail", `name="calendar_sync_interval_min"`, `name="people_sync_interval_min:work"`, `value="12"`} {
		if !strings.Contains(body, text) {
			t.Errorf("Syncing page missing %q", text)
		}
	}
	form.Set("people_sync_interval_min", "0")
	if rec := postSettings(t, r, form); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid workspace settings save = %d", rec.Code)
	}
	if got := s.store.WorkspaceSyncSettings().Default.People; got != 10 {
		t.Fatalf("invalid form changed the saved setting to %d", got)
	}
}
