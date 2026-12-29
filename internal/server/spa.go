// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"bytes"
	"encoding/json"
	"html"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/store"
	"github.com/mattmezza/mimux/web"
)

func acceptsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

func writeJSON(w http.ResponseWriter, data any) { writeJSONStatus(w, http.StatusOK, data) }

func writeJSONStatus(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("encode API response", "err", err)
	}
}

// Browser navigations and application fetches share resource URLs. Match only
// UI routes so downloads, provider callbacks and message frames stay native.
var pagePath = regexp.MustCompile(`^/(login|setup|u|f/[0-9]+|t/[0-9]+|messages/[0-9]+|cli/auth|compose|search|drafts|outgoing|filters/?|settings/([a-z-]+|webhooks/[0-9]+/deliveries)|calendar(/invitations|/events/(new|[0-9]+(/(edit|actions|remove))?))?|messages/[0-9]+/invite/activity|people(/(new|import|[0-9]+(/(edit|delete))?))?)?$`)

func (s *Server) browserPages(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-store")
		if r.Method == http.MethodGet && r.URL.Path != "/settings/export" && r.URL.Path != legacyContactsSettingsPath && pagePath.MatchString(r.URL.Path) {
			w.Header().Add("Vary", "Accept")
			if strings.Contains(r.Header.Get("Accept"), "text/html") && !acceptsJSON(r) {
				s.serveShell(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) serveShell(w http.ResponseWriter, r *http.Request) {
	// No per-session data, credentials or message information in the shell.
	data, err := web.FS.ReadFile("dist/index.html")
	if err != nil {
		http.Error(w, "Missing web bundle", 500)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'; base-uri 'none'; object-src 'none'")
	_, _ = w.Write(bytes.ReplaceAll(data, []byte("__ORIGIN__"), []byte(html.EscapeString(s.publicOrigin(r)))))
}

func (s *Server) mountAssets(r chi.Router) {
	static, _ := fs.Sub(web.FS, "static")
	r.Handle("/static/*", http.StripPrefix("/static/", http.FileServerFS(static)))
	r.Get("/app-shell", s.serveShell)
	r.Get("/sw.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		w.Header().Set("Cache-Control", "no-cache")
		b, _ := web.FS.ReadFile("dist/sw.js")
		_, _ = w.Write(b)
	})
	r.Get("/assets/{name}", serveAsset)
}

func serveAsset(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if !fs.ValidPath(name) || strings.Contains(name, "/") || strings.HasSuffix(name, ".gz") {
		http.NotFound(w, r)
		return
	}
	file := "dist/assets/" + name
	w.Header().Add("Vary", "Accept-Encoding")
	var data []byte
	for _, coding := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		if strings.TrimSpace(coding) == "gzip" {
			data, _ = web.FS.ReadFile(file + ".gz")
			if data != nil {
				w.Header().Set("Content-Encoding", "gzip")
			}
			break
		}
	}
	if data == nil {
		var err error
		data, err = web.FS.ReadFile(file)
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}
	switch ext := path.Ext(name); ext {
	case ".mjs", ".js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case ".woff2":
		w.Header().Set("Content-Type", "font/woff2")
	default:
		w.Header().Set("Content-Type", mime.TypeByExtension(ext))
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

func (s *Server) handleApp(w http.ResponseWriter, r *http.Request) {
	prefs := s.store.GetPrefs()
	prefs.NtfyURL = ""
	unread, _ := s.store.TotalInboxUnread()
	data := map[string]any{
		"Version": s.version, "ReleaseTag": strings.TrimSuffix(s.version, "-pro"), "Pro": s.proView(),
		"CSRF": auth.EnsureCSRF(w, r, s.secure), "Prefs": prefs, "Keybindings": prefs.Keybindings,
		"KeybindingActions": store.AllKeybindings, "Sidebar": s.sidebarData(), "Syncing": s.mail.AnySyncing(),
		"TotalUnread": unread, "Statuses": s.mail.Status(),
	}
	s.appearanceData(data)
	writeJSON(w, data)
}
