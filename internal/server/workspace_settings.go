// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/url"
)

type workspaceSettingsFeedback struct {
	URL, Notice, Error string
}

func workspaceSettingsResult(w http.ResponseWriter, r *http.Request, path string, state url.Values, result string, feedbackOnly bool, feedback workspaceSettingsFeedback) {
	page := url.URL{Path: path, RawQuery: state.Encode()}
	if acceptsJSON(r) {
		if !feedbackOnly {
			feedback.URL = page.String()
		}
		writeJSON(w, feedback)
		return
	}
	query := page.Query()
	if result != "" {
		query.Set("result", result)
	}
	page.RawQuery = query.Encode()
	http.Redirect(w, r, page.String(), http.StatusSeeOther)
}
