// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"

	"github.com/mattmezza/mimux/internal/calendar"
)

func calendarOccurrence(r *http.Request) string {
	values := r.URL.Query()
	if r.Method == http.MethodPost && !values.Has("occurrence") {
		return r.PostFormValue("occurrence")
	}
	return values.Get("occurrence")
}

type calendarEventScope struct {
	OccurrenceURL, SeriesURL string
	Single                   bool
}

func (q calendarQuery) eventURL(id int64, action, occurrence string) string {
	path := calendarEventPath(id) + action
	if q.Invitations {
		return q.invitationPath(path, "occurrence", occurrence, "occurrence_from", q.OccurrenceFrom, "from", calendarInvitationSource)
	}
	return q.path(path, "occurrence", occurrence, "occurrence_from", q.OccurrenceFrom)
}

func (q calendarQuery) eventScope(ev calendar.Event, action string) calendarEventScope {
	scope := calendarEventScope{Single: q.Occurrence != "" || ev.RecurrenceID != ""}
	occurrence := ev.Occurrence
	if occurrence == "" {
		occurrence = q.OccurrenceFrom
	}
	if ev.SeriesID == 0 || occurrence == "" {
		return scope
	}
	occurrenceQuery := q
	occurrenceQuery.OccurrenceFrom = ""
	scope.OccurrenceURL = occurrenceQuery.eventURL(ev.SeriesID, action, occurrence)
	seriesQuery := q
	seriesQuery.OccurrenceFrom = occurrence
	scope.SeriesURL = seriesQuery.eventURL(ev.SeriesID, action, "")
	return scope
}
