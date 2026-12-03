// SPDX-License-Identifier: AGPL-3.0-only
package mail

import "strings"

const calendarEmailReaderDarkStyles = `
  html.mimux-dark .mimux-calendar-mail-card { background-color: #20202a !important; border-color: #3d3d4c !important; color: #f1f0f7 !important; }
  html.mimux-dark .mimux-calendar-mail-muted { color: #c0bece !important; }
  html.mimux-dark .mimux-calendar-mail-accent { background-color: #2b2645 !important; color: #ddd4ff !important; }
  html.mimux-dark .mimux-calendar-mail-rule { border-color: #3d3d4c !important; }
`

// CalendarEmailDarkStyles shares the reading pane's palette with mail clients
// that honor the email's prefers-color-scheme stylesheet.
func CalendarEmailDarkStyles() string {
	return strings.ReplaceAll(calendarEmailReaderDarkStyles, "html.mimux-dark ", "")
}
