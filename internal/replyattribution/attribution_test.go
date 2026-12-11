// SPDX-License-Identifier: AGPL-3.0-only
package replyattribution

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestQuotePatternRecognizesRenderedAttributions(t *testing.T) {
	date := time.Date(2026, time.July, 9, 3, 30, 0, 0, time.UTC)
	presets := regexp.MustCompile((Settings{}).QuotePattern())
	for _, option := range LanguageOptions() {
		if option.ID == "en" {
			continue // The attachment reminder already matches the legacy English header.
		}
		line := (Settings{Language: option.ID}).Format(date, ExampleSender)
		if !presets.MatchString(line) {
			t.Errorf("%s pattern missed %q", option.Label, line)
		}
	}

	for _, option := range DateOptions() {
		settings := Settings{Language: Custom, DateFormat: option.ID, Template: `{sender} [wrote on {date}]`}
		line := settings.Format(date, ExampleSender)
		pattern := regexp.MustCompile(settings.QuotePattern())
		if !pattern.MatchString(line) {
			t.Errorf("%s pattern missed %q", option.ID, line)
		}
		if pattern.MatchString(ExampleSender + " [wrote on Monday]") {
			t.Errorf("%s pattern matched a line without the formatted date", option.ID)
		}
	}
}

func TestCustomAttributionSubstitutesTokensOnce(t *testing.T) {
	settings := Settings{Language: Custom, DateFormat: "year-first", Template: "{sender} wrote on {date}:"}
	got := settings.Format(exampleDate, "Alice {date}")
	if want := "Alice {date} wrote on 2026-07-20 14:30:"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, invalid := range []string{"{sender} wrote:", "{date} {sender} {sender}", "{date}\n{sender}", strings.Repeat("a", MaxTemplateSize) + "{date}{sender}"} {
		if ValidTemplate(invalid) {
			t.Errorf("accepted invalid template %q", invalid)
		}
	}
}
