// SPDX-License-Identifier: AGPL-3.0-only
package e2e

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/server"
	"github.com/mattmezza/mimux/internal/store"
)

// TestBrowser exercises the same embedded bundle that ships in the binary.
// All accounts and DAV providers are local fixtures. Never start mail workers.
func TestBrowser(t *testing.T) {
	if os.Getenv("MIMUX_BROWSER_TEST") != "1" {
		t.Skip("run npm run test:browser after npm run build")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "mimux.db"))
	check(err)
	defer func() { check(st.Close()) }()
	check(st.UpsertAccount(config.Account{
		Name: "Personal", Provider: "gmail", Email: "me@example.test", Auth: "oauth2",
		OAuth2ClientID: "example", OAuth2ClientSecret: "private-client-secret",
	}))
	fid, err := st.UpsertFolder("Personal", "INBOX", "inbox", 0)
	check(err)
	check(st.UpsertMessage(&store.Message{
		Account: "Personal", FolderID: fid, UID: 1, MessageID: "test@example.test", Subject: "Browser test",
		FromName: "Alice", FromAddress: "alice@example.test", ToAddresses: "me@example.test",
		Snippet: "Body preview", Date: time.Now(),
	}))
	check(st.RecountUnread(fid))
	msgs, err := st.ListMessages(fid, 1)
	check(err)
	var body bytes.Buffer
	check(gob.NewEncoder(&body).Encode(struct{ Text string }{"Private message text"}))
	check(st.SaveMessageBody(msgs[0].ID, body.Bytes()))
	// Keep the invitation outside the inbox so filter counts are deterministic.
	archive, err := st.UpsertFolder("Personal", "Archive", "archive", 1)
	check(err)
	check(st.UpsertMessage(&store.Message{
		Account: "Personal", FolderID: archive, UID: 1, MessageID: "planning@example.test",
		Subject: "Planning invitation", FromAddress: "host@example.test", ToAddresses: "me@example.test", Date: time.Now(),
	}))
	invitation, err := st.MessageByFolderUID(archive, 1)
	check(err)
	ics := strings.Join([]string{
		"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Fixture//EN", "METHOD:REQUEST",
		"BEGIN:VEVENT", "UID:mail-invite-browser", "DTSTAMP:20261126T123000Z",
		"DTSTART:20301127T123000Z", "DTEND:20301127T133000Z", "SUMMARY:Planning session",
		"ORGANIZER;CN=Alex:mailto:host@example.test", "ATTENDEE:mailto:me@example.test",
		"END:VEVENT", "END:VCALENDAR", "",
	}, "\r\n")
	body.Reset()
	check(gob.NewEncoder(&body).Encode(struct {
		Text     string
		Calendar []byte
	}{"Team invitation", []byte(ics)}))
	check(st.SaveMessageBody(invitation.ID, body.Bytes()))
	layoutFolder, err := st.UpsertFolder("Personal", "Layout fixtures", "", 2)
	check(err)
	latest := time.Now()
	for i := uint32(1); i <= 215; i++ {
		date := latest.Add(-time.Duration(i) * time.Minute)
		if i >= 210 {
			date = date.AddDate(0, 0, -5)
		}
		check(st.UpsertMessage(&store.Message{
			Account: "Personal", FolderID: layoutFolder, UID: i,
			MessageID: fmt.Sprintf("layout-%d@example.test", i), Subject: fmt.Sprintf("Layout message %02d", i),
			FromName: "Test Newsletter", FromAddress: "newsletter@example.test", ToAddresses: "me@example.test",
			Snippet: "Layout fixture preview", Date: date, IsRead: i != 212, IsStarred: i == 3 || i == 214,
		}))
	}
	layoutMessage, err := st.MessageByFolderUID(layoutFolder, 1)
	check(err)
	body.Reset()
	check(gob.NewEncoder(&body).Encode(struct {
		Text                string
		ListUnsubscribe     string
		ListUnsubscribePost string
	}{
		Text:                strings.Repeat("Newsletter content\n", 200),
		ListUnsubscribe:     "<https://newsletter.example.test/unsubscribe>",
		ListUnsubscribePost: "List-Unsubscribe=One-Click",
	}))
	check(st.SaveMessageBody(layoutMessage.ID, body.Bytes()))
	davtest.Calendar(t, st.DB, 2)
	davtest.AddressBook(t, st.DB, 2)
	cfg := &config.Config{Server: config.Server{BaseURL: "http://localhost"}}
	srv, err := server.New(cfg, st, mail.NewManager(cfg, st), "test")
	check(err)
	site := httptest.NewServer(srv.Handler())
	defer site.Close()
	// #nosec G204 -- site.URL is the local httptest listener, never external input.
	command := exec.CommandContext(t.Context(), "node", "browser.mjs", site.URL, strconv.FormatInt(invitation.ID, 10))
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("browser failed (%v)\n%s", err, out)
	}
}
