// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"log/slog"
	"net/http"
)

const (
	calendarBodyTemplate    = "calendar_body"
	calendarOverlayTemplate = "calendar_overlay"
	calendarRemovalTemplate = "calendar_removal"
)

func calendarFragment(r *http.Request) string {
	if r.Header.Get("HX-Request") != "true" || r.Header.Get("HX-History-Restore-Request") == "true" {
		return ""
	}
	switch r.Header.Get("HX-Target") {
	case "calendar-body":
		return calendarBodyTemplate
	case "calendar-overlay":
		return calendarOverlayTemplate
	case "calendar-removal":
		return calendarRemovalTemplate
	default:
		return ""
	}
}

func (s *Server) renderCalendarResponse(w http.ResponseWriter, r *http.Request, status int, view calendarPageView, csrf string) {
	headers := w.Header()
	headers.Add("Vary", "HX-Request, HX-Target, HX-History-Restore-Request, X-Mimux-Calendar-Viewport, Cookie, Sec-CH-UA-Mobile, User-Agent")
	headers.Set("Content-Type", "text/html; charset=utf-8")
	fragment := calendarFragment(r)
	if fragment != "" && status >= http.StatusBadRequest {
		// The client shows validation and conflict feedback in the same pane.
		headers.Set("X-Workspace-Swap", "true")
	}
	if status != http.StatusOK {
		w.WriteHeader(status)
	}
	payload := map[string]any{"CSRF": csrf, "Workspace": "calendar", "Calendar": view}
	if fragment == "" || fragment == calendarBodyTemplate {
		payload["WorkspaceSync"] = s.workspaceSyncStatus(r.Context(), "calendar")
	}
	if fragment == "" {
		s.renderRequest(w, r, "calendar", payload)
		return
	}
	if err := s.tmpl["calendar"].ExecuteTemplate(w, fragment, payload); err != nil {
		slog.Error("render calendar fragment", "name", fragment, "err", err)
	}
}

func (s *Server) finishCalendarPost(w http.ResponseWriter, r *http.Request, q calendarQuery, page, notice string) {
	path := q.path
	if q.Invitations {
		page = calendarInvitationsPath
		path = q.invitationPath
	}
	if calendarFragment(r) == "" {
		http.Redirect(w, r, path(page, "notice", notice), http.StatusSeeOther)
		return
	}
	// The updated schedule closes the overlay in the same response. The
	// Action feedback is included without putting it in browser history.
	w.Header().Set("HX-Retarget", "#calendar-body")
	w.Header().Set("HX-Reswap", "outerHTML")
	if !q.Invitations {
		page = "/calendar"
	}
	w.Header().Set("HX-Replace-Url", path(page))
	bodyRequest := r.Clone(r.Context())
	bodyRequest.Header.Set("HX-Target", "calendar-body")
	query := bodyRequest.URL.Query()
	query.Set("notice", notice)
	bodyRequest.URL.RawQuery = query.Encode()
	s.renderCalendarPage(w, bodyRequest, q, nil, nil, false, http.StatusOK, "")
}
