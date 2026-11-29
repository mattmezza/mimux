// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/url"

	"github.com/mattmezza/mimux/internal/auth"
)

func isWorkspaceSettingsRequest(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "workspace-settings"
}

func varyWorkspaceSettings(w http.ResponseWriter) {
	w.Header().Add("Vary", "HX-Request, HX-Target")
	w.Header().Set("Cache-Control", "private, no-store")
}

func (s *Server) renderWorkspaceSettings(w http.ResponseWriter, r *http.Request, name string, view any) {
	varyWorkspaceSettings(w)
	s.renderPartial(w, name, map[string]any{
		"View": view, "CSRF": auth.EnsureCSRF(w, r, s.secure), "Pro": s.proView(),
	})
}

func (s *Server) renderWorkspaceSettingsFeedback(w http.ResponseWriter, notice, message string) {
	varyWorkspaceSettings(w)
	w.Header().Set("HX-Retarget", "#workspace-settings-feedback")
	w.Header().Set("HX-Push-Url", "false")
	s.renderPartial(w, "workspace_settings_feedback", map[string]string{"Notice": notice, "Error": message})
}

// The ordinary POST/redirect/GET flow also supports direct links and browsers
// without JavaScript. HTMX can render that same state in the POST response.
func workspaceSettingsResult(w http.ResponseWriter, r *http.Request, path string, state url.Values, result string, feedbackOnly bool) *http.Request {
	page := url.URL{Path: path, RawQuery: state.Encode()}
	target := page
	if result != "" {
		if target.RawQuery != "" {
			target.RawQuery += "&"
		}
		target.RawQuery += "result=" + url.QueryEscape(result)
	}
	if !isWorkspaceSettingsRequest(r) {
		http.Redirect(w, r, target.String(), http.StatusSeeOther)
		return nil
	}
	if !feedbackOnly {
		w.Header().Set("HX-Replace-Url", page.String())
	}
	next := r.WithContext(r.Context())
	next.URL = &target
	return next
}
