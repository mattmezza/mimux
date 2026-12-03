// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	_ "embed"
	"fmt"
	"html/template"
	"strings"

	"github.com/mattmezza/mimux/internal/mail"
)

//go:embed email_content.html
var calendarEmailHTML string

var calendarEmailTemplate = template.Must(template.New("calendar email").Parse(calendarEmailHTML +
	`{{define "calendarEmailDarkStyles"}}` + mail.CalendarEmailDarkStyles() + `{{end}}`))

type calendarEmailEvent struct {
	Title, When, Calendar, Location, Description string
}

type calendarEmailContent struct {
	Kind, Heading, Subtitle string
	Agenda                  bool
	Events                  []calendarEmailEvent
}

func (content calendarEmailContent) message(subject string) mail.CalendarEmail {
	var text, html strings.Builder
	fmt.Fprintln(&text, content.Heading)
	if content.Subtitle != "" {
		fmt.Fprintln(&text, content.Subtitle)
	}
	if len(content.Events) == 0 {
		fmt.Fprintln(&text, "\nNo events scheduled.")
	}
	for _, event := range content.Events {
		if content.Agenda {
			fmt.Fprintf(&text, "\n%s  %s\n", event.When, event.Title)
		} else {
			fmt.Fprintf(&text, "\nWhen: %s\n", event.When)
		}
		if event.Calendar != "" {
			fmt.Fprintln(&text, "Calendar: "+event.Calendar)
		}
		if event.Location != "" {
			fmt.Fprintln(&text, "Where: "+event.Location)
		}
		if event.Description != "" {
			fmt.Fprintln(&text, event.Description)
		}
	}
	message := mail.CalendarEmail{Subject: subject, Text: text.String()}
	if err := calendarEmailTemplate.Execute(&html, content); err == nil {
		message.HTML = html.String()
	}
	return message
}

func calendarEmailTitle(title string) string {
	if title := agendaLine(title); title != "" {
		return title
	}
	return "Untitled event"
}

func agendaDescription(value string) string {
	text := []rune(agendaLine(value))
	if len(text) > 140 {
		return strings.TrimSpace(string(text[:139])) + "…"
	}
	return string(text)
}
