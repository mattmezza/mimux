// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"strings"
	"testing"
)

func TestCalendarEmailHTML(t *testing.T) {
	event := calendarEmailEvent{
		Title: "Lunch & learn", When: "Fri, 4 Dec 2026 at 16:00–16:30 CET",
		Calendar: "Work", Location: "Meeting room 3", Description: "Bring <notes>\nFrom last time",
	}
	for _, content := range []calendarEmailContent{
		{Kind: "Event reminder", Heading: event.Title, Subtitle: "1 day before", Events: []calendarEmailEvent{event}},
		{Kind: "Daily agenda", Heading: "Friday, 4 December 2026", Subtitle: "1 event · Europe/Zurich", Agenda: true, Events: []calendarEmailEvent{event}},
	} {
		t.Run(content.Kind, func(t *testing.T) {
			got := content.message(content.Heading)
			for _, want := range []string{
				"@media (prefers-color-scheme: dark)", ".mimux-calendar-mail-card {", "background-color:#362782",
				"Lunch &amp; learn", event.When, event.Calendar, event.Location, "Bring &lt;notes&gt;",
			} {
				if !strings.Contains(got.HTML, want) {
					t.Errorf("missing %q in rendered HTML:\n%s", want, got.HTML)
				}
			}
			if strings.Contains(got.HTML, "lang=") {
				t.Fatalf("outgoing HTML declares a language:\n%s", got.HTML)
			}
			if strings.Contains(got.HTML, "ZgotmplZ") || strings.Contains(got.HTML, "<notes>") {
				t.Fatalf("invalid or unescaped HTML:\n%s", got.HTML)
			}
			if !strings.Contains(got.Text, event.Description) || !strings.Contains(got.Text, event.When) {
				t.Fatalf("missing event details in plain text:\n%s", got.Text)
			}
		})
	}
}
