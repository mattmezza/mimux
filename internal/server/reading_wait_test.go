// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"errors"
	"strings"
	"testing"

	"github.com/mattmezza/mimux/internal/mail"
)

// TestBodyFetchNoticeNamesTheBusyAccount: "the account may be offline" is the
// wrong story for a fetch that ran out of submitTimeout queued behind a sync
// sweep, and it is the story a big account tells most often.
func TestBodyFetchNoticeNamesTheBusyAccount(t *testing.T) {
	busy := bodyFetchNotice(errors.Join(mail.ErrBusy, errors.New("context deadline exceeded")))
	if !strings.Contains(busy, "busy syncing") {
		t.Errorf("busy notice = %q, want it to name the sync", busy)
	}
	if !strings.Contains(busy, "Try again") {
		t.Errorf("busy notice = %q, want a way forward", busy)
	}

	other := bodyFetchNotice(errors.New("connection refused"))
	if strings.Contains(other, "busy syncing") {
		t.Errorf("generic notice = %q, want no sync talk for a real failure", other)
	}
	if !strings.Contains(other, "offline") {
		t.Errorf("generic notice = %q, want the offline wording", other)
	}
}

func TestReadingPaneSaysWhenItIsWaiting(t *testing.T) {
	skeleton := mailSource(t, "src/mail/Mail.svelte")
	for _, want := range []string{"data-reading-waiting", "Waiting for this account to finish syncing", "setTimeout(() => readWaiting = true"} {
		if !strings.Contains(skeleton, want) {
			t.Errorf("reading skeleton missing %q", want)
		}
	}
	detail := mailSource(t, "src/mail/MessageBody.svelte")
	for _, want := range []string{"info?.Busy", "This account is busy syncing", "onclick={loadInfo}", "Try again"} {
		if !strings.Contains(detail, want) {
			t.Errorf("reading retry missing %q", want)
		}
	}
}
