// SPDX-License-Identifier: AGPL-3.0-only

// Package replyattribution formats the line that introduces a quoted email.
package replyattribution

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	Custom          = "custom"
	MaxTemplateSize = 240
	defaultTemplate = "On {date}, {sender} wrote:"
	dayFirst        = "02/01/2006 15:04"
	eastAsian       = "2006年1月2日 15:04"
)

type Settings struct {
	Language   string `json:"language"`
	Template   string `json:"template"`
	DateFormat string `json:"date_format"`
}

type preset struct {
	id, label, template, layout string
}

var presets = []preset{
	{"en", "English", defaultTemplate, "Mon, 2 Jan 2006 15:04"},
	{"ar", "Arabic", "في {date}، كتب {sender}:", dayFirst},
	{"bn", "Bengali", "{date}-এ {sender} লিখেছেন:", dayFirst},
	{"zh", "Chinese", "{sender} 于 {date} 写道：", eastAsian},
	{"nl", "Dutch", "Op {date} schreef {sender}:", "02-01-2006 15:04"},
	{"fr", "French", "Le {date}, {sender} a écrit :", "02/01/2006 à 15:04"},
	{"de", "German", "Am {date} schrieb {sender}:", "02.01.2006 um 15:04"},
	{"hi", "Hindi", "{date} को {sender} ने लिखा:", dayFirst},
	{"id", "Indonesian", "Pada {date}, {sender} menulis:", dayFirst},
	{"it", "Italian", "Il {date}, {sender} ha scritto:", dayFirst},
	{"ja", "Japanese", "{date}、{sender}さんは書きました：", eastAsian},
	{"ko", "Korean", "{date}에 {sender}님이 작성:", "2006년 1월 2일 15:04"},
	{"pl", "Polish", "Dnia {date} {sender} napisał(a):", "02.01.2006 15:04"},
	{"pt", "Portuguese", "Em {date}, {sender} escreveu:", "02/01/2006 às 15:04"},
	{"ru", "Russian", "{date} {sender} написал(а):", "02.01.2006 15:04"},
	{"es", "Spanish", "El {date}, {sender} escribió:", "02/01/2006 a las 15:04"},
	{"tr", "Turkish", "{date} tarihinde {sender} yazdı:", "02.01.2006 15:04"},
	{"uk", "Ukrainian", "{date} {sender} написав(-ла):", "02.01.2006 15:04"},
	{"vi", "Vietnamese", "Vào {date}, {sender} đã viết:", dayFirst},
}

var dateFormats = []struct{ id, layout string }{
	{"day-first", dayFirst},
	{"month-first", "01/02/2006 3:04 PM"},
	{"year-first", "2006-01-02 15:04"},
	{"day-first-dotted", "02.01.2006 15:04"},
}

var exampleDate = time.Date(2026, time.July, 20, 14, 30, 0, 0, time.UTC)

const ExampleSender = "Alice Dupont <alice@example.com>"

type Option struct{ ID, Label, Example string }

func LanguageOptions() []Option {
	options := make([]Option, 0, len(presets))
	for _, p := range presets {
		options = append(options, Option{p.id, p.label, format(p.template, exampleDate.Format(p.layout), ExampleSender)})
	}
	return options
}

func DateOptions() []Option {
	options := make([]Option, 0, len(dateFormats))
	for _, d := range dateFormats {
		example := exampleDate.Format(d.layout)
		options = append(options, Option{d.id, example, example})
	}
	return options
}

func (s Settings) Example() string { return s.Format(exampleDate, ExampleSender) }

func ValidTemplate(value string) bool {
	return utf8.RuneCountInString(value) <= MaxTemplateSize &&
		strings.Count(value, "{date}") == 1 && strings.Count(value, "{sender}") == 1 &&
		strings.IndexFunc(value, unicode.IsControl) == -1
}

func (s Settings) Normalized() Settings {
	if s.Language != Custom {
		s.Language = languagePreset(s.Language).id
	}
	s.Template = strings.TrimSpace(s.Template)
	if !ValidTemplate(s.Template) {
		s.Template = defaultTemplate
	}
	s.DateFormat, _ = dateLayout(s.DateFormat)
	return s
}

func (s Settings) Format(date time.Time, sender string) string {
	if s.Language == Custom {
		s = s.Normalized()
		_, layout := dateLayout(s.DateFormat)
		return format(s.Template, date.Format(layout), sender)
	}
	p := languagePreset(s.Language)
	return format(p.template, date.Format(p.layout), sender)
}

func languagePreset(id string) preset {
	for _, p := range presets {
		if p.id == id {
			return p
		}
	}
	return presets[0]
}

func dateLayout(id string) (string, string) {
	for _, d := range dateFormats {
		if d.id == id {
			return d.id, d.layout
		}
	}
	return dateFormats[0].id, dateFormats[0].layout
}

func format(template, date, sender string) string {
	return strings.NewReplacer("{date}", date, "{sender}", sender).Replace(template)
}

// QuotePattern recognizes generated attributions in plain-text quotes. English
// and the legacy forward header are recognized by the caller's existing rules.
func (s Settings) QuotePattern() string {
	patterns := make([]string, 0, len(presets))
	for _, p := range presets[1:] {
		patterns = append(patterns, linePattern(p.template, p.layout))
	}
	// Keep recognizing the saved custom template while a preset is selected.
	s = s.Normalized()
	if s.Template != defaultTemplate {
		_, layout := dateLayout(s.DateFormat)
		patterns = append(patterns, linePattern(s.Template, layout))
	}
	return `^(?:` + strings.Join(patterns, "|") + `)$`
}

func linePattern(template, layout string) string {
	// Derive the pattern from the same date layout used to render the quote.
	// Single-digit days, months and 12-hour hours can grow to two digits.
	date := regexp.QuoteMeta(layout)
	date = strings.NewReplacer(
		"2006", `[0-9]{4}`, "01", `[0-9]{2}`, "02", `[0-9]{2}`,
		"15", `[0-9]{2}`, "04", `[0-9]{2}`, "PM", `[AP]M`,
		"1", `[0-9]{1,2}`, "2", `[0-9]{1,2}`, "3", `[0-9]{1,2}`,
	).Replace(date)
	return strings.NewReplacer(
		regexp.QuoteMeta("{date}"), date,
		regexp.QuoteMeta("{sender}"), `.+?`,
	).Replace(regexp.QuoteMeta(template))
}
