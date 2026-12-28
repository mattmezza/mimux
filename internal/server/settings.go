// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/account"
	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/replyattribution"
	"github.com/mattmezza/mimux/internal/store"
	"github.com/mattmezza/mimux/internal/translate"
)

// Settings is one page per section, at /settings/<id>. The section lives in the
// URL rather than in a hash or localStorage, so a link to "the webhooks screen"
// is a link, the Back button works, and the browser doesn't paint the wrong
// panel for a frame on a cold load.
//
// Pro marks the sections that only do something in a pro build: they still
// render (the free build stores what you configure), with a banner saying so.
// Form marks the ones that carry fields the page's Save button writes — the
// rest are self-contained managers that post their own requests, and a
// Save button there would save nothing.
type settingsPage struct {
	ID, Label string
	Pro       bool
	Form      bool
}

var settingsSections = []settingsPage{
	{ID: "appearance", Label: "Appearance", Form: true},
	{ID: "reading", Label: "Reading", Form: true},
	{ID: "keybindings", Label: "Keybindings", Form: true},
	{ID: "composing", Label: "Composing", Form: true},
	{ID: "quick-actions", Label: "Quick actions", Form: true},
	{ID: "notifications", Label: "Notifications", Form: true},
	{ID: "syncing", Label: "Syncing", Form: true},
	{ID: "search", Label: "Search", Form: true},
	{ID: "accounts", Label: "Accounts", Form: true},
	{ID: "calendar", Label: "Calendar"},
	{ID: "people", Label: "People"},
	{ID: "signatures", Label: "Signatures"},
	{ID: "templates", Label: "Templates"},
	{ID: "api", Label: "API", Pro: true},
	{ID: "webhooks", Label: "Webhooks", Pro: true, Form: true},
	{ID: "integrations", Label: "Integrations", Form: true},
	{ID: "backup", Label: "Backup & restore"},
	// Last on purpose: it is the section you visit once, not the one you live in.
	{ID: "licence", Label: "Licence", Pro: true},
}

// defaultSettingsSection is where a bare /settings lands.
const defaultSettingsSection = "appearance"

// settingsSection returns the section with this id, or nil.
func settingsSection(id string) *settingsPage {
	for i := range settingsSections {
		if settingsSections[i].ID == id {
			return &settingsSections[i]
		}
	}
	return nil
}

// handleSettings keeps /settings working as a bookmark: it lands on the first
// section rather than rendering a fourteenth copy of the page.
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/settings/"+defaultSettingsSection, http.StatusSeeOther)
}

func (s *Server) handleSettingsSection(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "section")
	sec := settingsSection(id)
	if sec == nil {
		http.NotFound(w, r)
		return
	}
	data := s.settingsData(w, r, sec)
	writeJSON(w, data)
}

func (s *Server) settingsHeader(w http.ResponseWriter, r *http.Request, sec *settingsPage) map[string]any {
	return map[string]any{
		"CSRF": auth.EnsureCSRF(w, r, s.secure), "Section": sec.ID, "Page": *sec,
		"Sections": settingsSections, "Pro": s.proView(),
	}
}

func (s *Server) settingsData(w http.ResponseWriter, r *http.Request, sec *settingsPage) map[string]any {
	data := s.settingsHeader(w, r, sec)
	var prefs store.Prefs
	switch sec.ID {
	case "reading", "keybindings", "composing", "quick-actions", "notifications", "syncing", "search", "accounts", "webhooks":
		prefs = s.store.GetPrefs()
	}
	dataPrefs := prefs
	dataPrefs.NtfyURL = ""
	switch sec.ID {
	case "appearance":
		cfg := s.store.GetAppConfig()
		data["Appearance"] = map[string]string{
			"Accent": cfg.Accent, "IconBG": cfg.IconBG, "IconAccent": cfg.IconAccent,
			"IconLeaf": cfg.IconLeaf, "IconShape": cfg.IconShape, "IconMark": string(iconMark(cfg)),
		}
		data["Accents"], data["IconShapes"] = store.AllAccents, iconShapes
	case "reading":
		data["Prefs"], data["AvatarShapes"], data["RowActions"] = dataPrefs, avatarShapes, store.AllRowActions
	case "keybindings":
		data["Keybindings"], data["KeybindingActions"] = prefs.Keybindings, store.AllKeybindings
	case "composing":
		data["Prefs"], data["ReplyQuotes"] = dataPrefs, store.AllReplyQuotes
		data["ReplyLanguages"], data["ReplyDates"] = replyattribution.LanguageOptions(), replyattribution.DateOptions()
		data["ReplySender"], data["ReplyTemplateMax"] = replyattribution.ExampleSender, replyattribution.MaxTemplateSize
	case "quick-actions":
		data["QAEditor"] = qaEditorRows(prefs.QuickActions)
	case "notifications":
		data["NotifyScope"], data["NotifyScopes"] = prefs.NotifyScope, store.AllNotifyScopes
		data["HasNtfyURL"] = prefs.NtfyURL != ""
		data["PushDevices"], _ = s.pushDevices()
		data["VAPIDKey"] = s.mail.VAPIDPublicKey()
	case "syncing":
		data["Prefs"], data["Accounts"] = dataPrefs, s.accountChoices()
		data["WorkspaceSyncSettings"] = s.store.WorkspaceSyncSettings()
		data["DBSize"] = s.dbSizeHuman()
		data["MessageCount"], _ = s.store.MessageCount()
		folders := make(map[string][]store.Folder)
		for _, a := range s.accounts() {
			folders[a.Name], _ = s.store.ListFolders(a.Name)
		}
		data["AccountFolders"] = folders
	case "search":
		data["SearchScope"] = prefs.SearchScope
	case "accounts":
		data["AccountViews"], data["AccountColors"] = s.accountManagerItems(), prefs.AccountColors
		data["Presets"], data["PresetDetails"] = account.PresetNames(), account.Presets
	case "calendar":
		data["CalendarSettings"] = s.calendarSettings(r)
	case "people":
		data["ContactSettings"] = s.contactsSettings(r)
	case "signatures":
		data["Signatures"], _ = s.store.ListSignatures()
		data["Identities"], data["Accounts"] = s.identityLinks(), s.accountChoices()
	case "templates":
		data["Templates"], _ = s.store.ListTemplates()
	case "api":
		data["APITokens"], _ = s.apiTokenItems()
		data["APIScopes"] = store.APIScopes
	case "webhooks":
		data["Webhooks"], _ = s.webhookViews()
		data["WebhookEvents"], data["ExternalBurstLimit"] = store.WebhookEvents, prefs.ExternalBurstLimit
	case "integrations":
		cfg := s.store.GetAppConfig()
		data["HasAIKey"], data["HasTranslateKey"] = cfg.AIKey != "", cfg.TranslateAPIKey != ""
		cfg.AIKey, cfg.TranslateAPIKey = "", ""
		data["AppConfig"], data["Languages"] = struct {
			store.AppConfig
			AIKey, TranslateAPIKey string `json:"-"`
		}{AppConfig: cfg}, translate.Languages
		data["Efforts"], data["SummaryLevels"] = store.AllReasoningEfforts, store.AllSummaryLevels
	case "licence":
		data["Licence"] = s.licenceView()
	}
	return data
}

// dbSizeHuman totals the main SQLite file plus its -wal/-shm siblings (present
// under WAL journaling) and renders a humanized size for Settings → Syncing.
func (s *Server) dbSizeHuman() string {
	var total int64
	for _, suffix := range [...]string{"", "-wal", "-shm"} {
		if fi, err := os.Stat(s.cfg.DB.Path + suffix); err == nil {
			total += fi.Size()
		}
	}
	return humanBytes(total)
}

// avatarShapes are the sender-avatar corner choices, for the Settings select.
var avatarShapes = []struct{ ID, Label string }{
	{"circle", "Circle"},
	{"rounded", "Rounded square"},
	{"square", "Square"},
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// handleSettingsSave writes back the section the form came from.
//
// Each page posts a hidden `section`, and only that section's fields are read —
// the rest of Prefs and AppConfig is loaded from the database and written back
// untouched. Without that, saving the Reading page would post no ntfy URL, no
// AI key and no accent, and store the zero value of each.
//
// A post without a section applies every section, which is what the whole-page
// form used to do (and what the tests below still exercise).
func (s *Server) handleSettingsSave(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	section := r.PostFormValue("section")
	if section != "" && settingsSection(section) == nil {
		http.Error(w, "unknown settings section", http.StatusBadRequest)
		return
	}
	in := func(id string) bool { return section == "" || section == id }

	p := s.store.GetPrefs()
	cfg := s.store.GetAppConfig()
	var workspaceSync store.WorkspaceSyncSettings
	var workspaceSyncChanged bool
	if in("appearance") {
		applyAppearance(&cfg, r)
	}
	if in("reading") {
		s.applyReading(&p, r)
	}
	if in("composing") {
		if err := applyComposing(&p, r); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if in("quick-actions") {
		p.QuickActions = store.JoinQuickActions(store.SplitQuickActions(r.PostFormValue("quick_actions")))
	}
	if section == "keybindings" {
		bindings, err := parseKeybindings(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		p.Keybindings = bindings
	}
	if in("notifications") {
		applyNotifications(&p, r)
	}
	if in("syncing") {
		applySyncing(&p, r)
		var err error
		workspaceSync, workspaceSyncChanged, err = workspaceSyncForm(r.PostForm, s.accounts(), s.store.WorkspaceSyncSettings())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if in("search") {
		p.SearchScope = oneOf(r.PostFormValue("search_scope"), "all", "account", "folder")
	}
	if in("accounts") {
		for _, a := range s.accounts() {
			if c := r.PostFormValue("color:" + a.Name); c != "" {
				p.AccountColors[a.Name] = c
			}
		}
	}
	if in("webhooks") {
		// The endpoint list uses individual actions.
		p.ExternalBurstLimit = atoiDefault(r.PostFormValue("external_burst_limit"), 200)
		if p.ExternalBurstLimit < 0 {
			p.ExternalBurstLimit = 0 // 0 = no cap
		}
	}
	if in("integrations") {
		applyIntegrations(&cfg, r)
	}
	if err := s.store.SavePrefs(p); err != nil {
		http.Error(w, "Couldn't save settings — please try again.", http.StatusInternalServerError)
		return
	}
	// SaveAppConfig validates every colour; nothing unvalidated reaches the icon
	// SVG or the accent <style>.
	if err := s.store.SaveAppConfig(cfg); err != nil {
		http.Error(w, "Couldn't save settings — please try again.", http.StatusInternalServerError)
		return
	}
	// Per-account sync overrides (Settings → Syncing, per-account section):
	// blank inherits the global values just saved above.
	if in("syncing") {
		if workspaceSyncChanged {
			if err := s.store.SaveWorkspaceSyncSettings(workspaceSync); err != nil {
				http.Error(w, "Couldn't save sync settings. Please try again.", http.StatusInternalServerError)
				return
			}
		}
		for _, a := range s.accounts() {
			interval := parseOverride(r.PostFormValue("sync_interval_min:"+a.Name), 1)
			maxPerSync := parseOverride(r.PostFormValue("max_per_sync:"+a.Name), 1)
			syncMonths := parseOverride(r.PostFormValue("sync_months:"+a.Name), 0)
			bodyCache := parseOverride(r.PostFormValue("body_cache:"+a.Name), 0)
			if err := s.store.SetAccountSyncOverrides(a.Name, interval, maxPerSync, syncMonths, bodyCache); err != nil {
				http.Error(w, "Couldn't save settings — please try again.", http.StatusInternalServerError)
				return
			}
			// Which folders the steady loop keeps re-reading. A checkbox list, so
			// an absent field is a real "no" — same as every other checkbox on
			// this page. The inbox rides along as a hidden field (its box is
			// checked and disabled, and a disabled control is never submitted).
			if err := s.store.SetSyncedFolders(a.Name, postedInt64s(r, "sync_folder:"+a.Name)); err != nil {
				http.Error(w, "Couldn't save settings — please try again.", http.StatusInternalServerError)
				return
			}
		}
		s.calendar.ReloadRefreshSchedule()
		s.contacts.ReloadRefreshSchedule()
	}
	// Reload so running workers pick up any changed per-account override.
	s.mail.Reload()
	if acceptsJSON(r) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// Land back on the section the form came from, named by the registry rather
	// than by the post: the only strings that can reach the URL are the ids this
	// package declares.
	dest := defaultSettingsSection
	if p := settingsSection(section); p != nil {
		dest = p.ID
	}
	http.Redirect(w, r, "/settings/"+dest, http.StatusSeeOther)
}

// applyAppearance reads Settings → Appearance (the accent and the app icon).
func applyAppearance(c *store.AppConfig, r *http.Request) {
	c.Accent = r.PostFormValue("ui_accent")
	c.IconBG = r.PostFormValue("icon_bg")
	c.IconAccent = r.PostFormValue("icon_accent")
	c.IconLeaf = r.PostFormValue("icon_leaf")
	c.IconShape = r.PostFormValue("icon_shape")
}

// applyReading reads Settings → Reading.
func (s *Server) applyReading(p *store.Prefs, r *http.Request) {
	p.MarkReadDelay = atoiDefault(r.PostFormValue("mark_read_delay"), 0)
	if p.MarkReadDelay < 0 {
		p.MarkReadDelay = 0
	}
	p.CloseOnMarkRead = r.PostFormValue("close_on_mark_read") != ""
	p.PreviewDesktop = r.PostFormValue("preview_desktop") != ""
	p.PreviewDesktopLines = clampPreviewLines(atoiDefault(r.PostFormValue("preview_desktop_lines"), 1))
	p.PreviewMobile = r.PostFormValue("preview_mobile") != ""
	p.PreviewMobileLines = clampPreviewLines(atoiDefault(r.PostFormValue("preview_mobile_lines"), 1))
	p.ThreadOrder = oneOf(r.PostFormValue("thread_order"), "oldest", "newest")
	p.RowDoubleAction = store.ValidRowAction(r.PostFormValue("row_double_action"), "unread")
	p.SwipeLeftAction = store.ValidRowAction(r.PostFormValue("swipe_left_action"), "none")
	p.SwipeRightAction = store.ValidRowAction(r.PostFormValue("swipe_right_action"), "unread")
	p.ShowAccountBadge = r.PostFormValue("show_account_badge") != ""
	p.ShowAttachMarker = r.PostFormValue("show_attach_marker") != ""
	p.ShowListLabels = r.PostFormValue("show_list_labels") != ""
	p.DaySeparators = r.PostFormValue("day_separators") != ""
	p.DarkMessages = r.PostFormValue("dark_messages") != ""
	p.RememberMsgTheme = r.PostFormValue("remember_msg_theme") != ""
	// The avatar dependents (favicon/shape/hide-on-mobile) are disabled in the
	// UI when show_avatar is off, and a disabled control isn't submitted at
	// all — so an absent field here doesn't mean "off"/"circle", it means
	// "the browser didn't send it". Keep whatever was already stored instead
	// of overwriting it with the form's zero values, or turning avatars back
	// on later would come back to reset favicon/shape/mobile choices.
	if p.ShowAvatar = r.PostFormValue("show_avatar") != ""; p.ShowAvatar {
		p.ShowFavicon = r.PostFormValue("show_favicon") != ""
		p.HideAvatarMobile = r.PostFormValue("hide_avatar_mobile") != ""
		p.AvatarShape = oneOf(r.PostFormValue("avatar_shape"), "circle", "rounded", "square")
	}
}

// applyComposing reads Settings → Composing.
func applyComposing(p *store.Prefs, r *http.Request) error {
	p.ComposeMode = oneOf(r.PostFormValue("compose_mode"), "html", "plain", "markdown")
	p.ComposeLayout = oneOf(r.PostFormValue("compose_layout"), "fullscreen", "popup", "modal")
	p.ReplyLayout = oneOf(r.PostFormValue("reply_layout"), "popup", "fullscreen", "modal")
	p.ComposeAutosave = r.PostFormValue("compose_autosave") != ""
	p.ReplyQuote = store.ValidReplyQuote(r.PostFormValue("reply_quote"), "all")
	// The line count is only read for the "lines" choice, but it is stored
	// whatever is picked: switching back to "first few lines" should find the
	// number you last typed, not the default.
	p.ReplyQuoteLines = atoiDefault(r.PostFormValue("reply_quote_lines"), store.DefaultReplyQuoteLines)
	if p.ReplyQuoteLines < 1 {
		p.ReplyQuoteLines = 1
	} else if p.ReplyQuoteLines > 200 {
		p.ReplyQuoteLines = 200
	}
	if language := r.PostFormValue("reply_attribution_language"); language != "" {
		attribution := p.ReplyAttribution
		attribution.Language = language
		template := strings.TrimSpace(r.PostFormValue("reply_attribution_template"))
		if replyattribution.ValidTemplate(template) {
			attribution.Template = template
		} else if language == replyattribution.Custom {
			return fmt.Errorf("the custom reply attribution must contain {date} and {sender} once each on one line")
		}
		if date := r.PostFormValue("reply_attribution_date"); date != "" {
			attribution.DateFormat = date
		}
		p.ReplyAttribution = attribution.Normalized()
	}
	switch p.UndoSendDelay = atoiDefault(r.PostFormValue("undo_send_delay"), 5); p.UndoSendDelay {
	case 3, 5, 10:
	default:
		p.UndoSendDelay = 5
	}
	return nil
}

// applyNotifications reads Settings → Notifications. Neither control is ever
// disabled in the UI — the whole section stays submittable whatever the master
// switch says — so unlike the avatar dependents there is nothing to preserve:
// an absent field really does mean the user cleared it.
func applyNotifications(p *store.Prefs, r *http.Request) {
	p.NotifyScope = store.ValidNotifyScope(r.PostFormValue("notify_scope"), "off")
	u := strings.TrimSpace(r.PostFormValue("ntfy_url"))
	if u == "" && r.PostFormValue("keep_ntfy_url") == "1" && r.PostFormValue("clear_ntfy_url") != "1" {
		return
	}
	p.NtfyURL = u
	// A topic URL that isn't http(s) would be posted to on every new message and
	// fail every time; refuse it at the boundary instead.
	if u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		p.NtfyURL = ""
	}
}

// applySyncing reads Settings → Syncing (the global half; the per-account
// overrides are written separately, outside the Prefs row).
func applySyncing(p *store.Prefs, r *http.Request) {
	p.SyncIntervalMin = atoiDefault(r.PostFormValue("sync_interval_min"), 5)
	if p.SyncIntervalMin < 1 {
		p.SyncIntervalMin = 1
	}
	p.MaxPerSync = atoiDefault(r.PostFormValue("max_per_sync"), 500)
	if p.MaxPerSync < 1 {
		p.MaxPerSync = 500
	}
	p.SyncMonths = atoiDefault(r.PostFormValue("sync_months"), 0)
	if p.SyncMonths < 0 {
		p.SyncMonths = 0
	}
	p.BodyCache = atoiDefault(r.PostFormValue("body_cache"), config.DefaultBodyCache)
	if p.BodyCache < 0 {
		p.BodyCache = 0 // 0 = off: no prefetching, no bodies kept on disk
	}
}

// applyIntegrations reads Settings → Integrations (Translate and AI).
func applyIntegrations(c *store.AppConfig, r *http.Request) {
	if key := r.PostFormValue("translate_api_key"); key != "" || r.PostFormValue("clear_translate_api_key") == "1" || r.PostFormValue("section") == "" {
		c.TranslateAPIKey = key
	}
	// The form is a <select> of known languages; a posted code that isn't one
	// falls back to English rather than being stored and later sent to Google.
	if c.TranslateTarget = r.PostFormValue("translate_target"); !translate.Supported(c.TranslateTarget) {
		c.TranslateTarget = "en"
	}
	if key := r.PostFormValue("ai_openrouter_key"); key != "" || r.PostFormValue("clear_ai_openrouter_key") == "1" || r.PostFormValue("section") == "" {
		c.AIKey = key
	}
	c.AIModel = r.PostFormValue("ai_model")
	// Per-feature model overrides: blank inherits the default model above.
	c.AIComposeModel = strings.TrimSpace(r.PostFormValue("ai_compose_model"))
	c.AIOptionsModel = strings.TrimSpace(r.PostFormValue("ai_options_model"))
	c.AIRefineModel = strings.TrimSpace(r.PostFormValue("ai_refine_model"))
	c.AISummarizeModel = strings.TrimSpace(r.PostFormValue("ai_summarize_model"))
	c.AIThreadSummarizeModel = strings.TrimSpace(r.PostFormValue("ai_thread_summary_model"))
	// Reasoning effort: blank means "send no parameter" / "inherit the global".
	// Value validation lives in store.SaveAppConfig (ValidReasoningEffort) —
	// the contract is the fixed set, not the form.
	c.AIReasoningEffort = strings.TrimSpace(r.PostFormValue("ai_reasoning"))
	c.AIComposeReasoningEffort = strings.TrimSpace(r.PostFormValue("ai_compose_reasoning"))
	c.AIOptionsReasoningEffort = strings.TrimSpace(r.PostFormValue("ai_options_reasoning"))
	c.AIRefineReasoningEffort = strings.TrimSpace(r.PostFormValue("ai_refine_reasoning"))
	c.AISummarizeReasoningEffort = strings.TrimSpace(r.PostFormValue("ai_summarize_reasoning"))
	c.AIThreadSummarizeReasoningEffort = strings.TrimSpace(r.PostFormValue("ai_thread_summary_reasoning"))
	c.AIThreadSummaryEnabled = r.PostFormValue("ai_thread_summary_enabled") == "1"
	c.AITone = r.PostFormValue("ai_tone")
	c.AIBrevity = r.PostFormValue("ai_brevity")
	c.AIReplyOptions = atoiDefault(r.PostFormValue("ai_reply_options"), 3)
	c.AILanguage = r.PostFormValue("ai_language")
	c.AISummaryLevel = r.PostFormValue("ai_summary_level")
	c.AIThreadSummaryLevel = r.PostFormValue("ai_thread_summary_level")
}

// oneOf returns v when it is one of the allowed values, else the first one —
// which is the default by construction, so a hand-posted value cannot store
// something the UI would then fail to render.
func oneOf(v string, allowed ...string) string {
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	return allowed[0]
}

// qaEditorRows builds the ordered rows for the settings quick-action editor:
// bar actions, then menu actions, then the hidden remainder.
func qaEditorRows(pref string) []map[string]string {
	label := map[string]string{}
	for _, a := range store.AllQuickActions {
		label[a.ID] = a.Label
	}
	bar, menu := store.SplitQuickActions(pref)
	var rows []map[string]string
	placed := map[string]bool{}
	add := func(ids []string, place string) {
		for _, id := range ids {
			placed[id] = true
			rows = append(rows, map[string]string{"id": id, "label": label[id], "place": place})
		}
	}
	add(bar, "bar")
	add(menu, "menu")
	for _, a := range store.AllQuickActions {
		if !placed[a.ID] {
			rows = append(rows, map[string]string{"id": a.ID, "label": a.Label, "place": "hidden"})
		}
	}
	return rows
}

// postedInt64s reads a repeated form field as ids, dropping anything that isn't
// one. r.ParseForm has already run.
func postedInt64s(r *http.Request, field string) []int64 {
	var out []int64
	for _, v := range r.PostForm[field] {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// clampPreviewLines bounds a preview line-count field to 1..5 — same rule for
// desktop and mobile, so one helper instead of two copies of an if/else.
func clampPreviewLines(n int) int {
	if n < 1 {
		return 1
	}
	if n > 5 {
		return 5
	}
	return n
}

func parseKeybindings(r *http.Request) (map[string]string, error) {
	ids := store.KeybindingIDs()
	for name := range r.PostForm {
		if strings.HasPrefix(name, "binding:") && !ids[strings.TrimPrefix(name, "binding:")] {
			return nil, fmt.Errorf("unknown keyboard action %q", strings.TrimPrefix(name, "binding:"))
		}
	}
	out := make(map[string]string, len(store.AllKeybindings))
	for _, action := range store.AllKeybindings {
		out[action.ID] = r.PostFormValue("binding:" + action.ID)
	}
	if err := store.ValidateKeybindings(out); err != nil {
		return nil, err
	}
	return out, nil
}

func atoiDefault(s string, def int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return def
}

// parseOverride parses a per-account sync-override field: blank (or
// unparseable) means "inherit the global value" (nil); otherwise it's clamped
// like its global counterpart.
func parseOverride(s string, min int) *int {
	if s == "" {
		return nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil
	}
	if n < min {
		n = min
	}
	return &n
}
