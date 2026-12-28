// SPDX-License-Identifier: AGPL-3.0-only
package server

import "net/http"

type calendarWorkspaceResponse struct {
	CSRF      string
	Workspace string
	Calendar  calendarPageView
	URL       string `json:",omitempty"`
}

func renderCalendarResponse(w http.ResponseWriter, r *http.Request, status int, view calendarPageView, csrf string) {
	w.Header().Add("Vary", "Accept, X-Mimux-Calendar-Viewport, X-Mimux-Calendar-Overlay, Cookie, Sec-CH-UA-Mobile, User-Agent")
	w.Header().Set("Cache-Control", "no-store")
	// Days can appear in both the flat list and the month matrix. Keep only the
	// projection used by the active layout, including only the cards it renders.
	switch {
	case view.YearGrid, view.MonthGrid:
		view.Days = nil
		for i := range view.Months {
			for j := range view.Months[i].Weeks {
				for k := range view.Months[i].Weeks[j] {
					day := &view.Months[i].Weeks[j][k]
					day.Agenda, day.AllDay, day.Timed = nil, nil, nil
					if view.YearGrid {
						day.Preview = nil
					}
				}
			}
		}
	case view.TimedGrid:
		for i := range view.Days {
			view.Days[i].Agenda, view.Days[i].Preview = nil, nil
		}
	default:
		for i := range view.Days {
			view.Days[i].AllDay, view.Days[i].Timed, view.Days[i].Preview = nil, nil, nil
		}
	}
	writeJSONStatus(w, status, calendarWorkspaceResponse{CSRF: csrf, Workspace: "calendar", Calendar: view, URL: view.Query.canonicalURL})
}

func (s *Server) finishCalendarPost(w http.ResponseWriter, r *http.Request, q calendarQuery, page, notice string) {
	path := q.path
	if q.Invitations {
		page = calendarInvitationsPath
		path = q.invitationPath
	}
	if !acceptsJSON(r) {
		http.Redirect(w, r, path(page, "notice", notice), http.StatusSeeOther) // #nosec G710 -- same-origin paths and encoded query values.
		return
	}
	if !q.Invitations {
		page = "/calendar"
	}
	writeJSON(w, map[string]string{"URL": path(page), "Notice": calendarNotice(notice)})
}
