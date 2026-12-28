// SPDX-License-Identifier: AGPL-3.0-only
package e2e

import (
	"bytes"
	"encoding/gob"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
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
	check(st.UpsertAccount(config.Account{Name: "Personal", Provider: "gmail", Email: "me@example.test", Auth: "oauth2", OAuth2ClientID: "example", OAuth2ClientSecret: "private-client-secret"}))
	fid, err := st.UpsertFolder("Personal", "INBOX", "inbox", 0)
	check(err)
	check(st.UpsertMessage(&store.Message{Account: "Personal", FolderID: fid, UID: 1, MessageID: "test@example.test", Subject: "Browser test", FromName: "Alice", FromAddress: "alice@example.test", ToAddresses: "me@example.test", Snippet: "Body preview", Date: time.Now()}))
	msgs, err := st.ListMessages(fid, 1)
	check(err)
	var body bytes.Buffer
	check(gob.NewEncoder(&body).Encode(struct{ Text string }{"Private message text"}))
	check(st.SaveMessageBody(msgs[0].ID, body.Bytes()))
	davtest.Calendar(t, st.DB, 2)
	davtest.AddressBook(t, st.DB, 2)
	cfg := &config.Config{Server: config.Server{BaseURL: "http://localhost"}}
	srv, err := server.New(cfg, st, mail.NewManager(cfg, st), "test")
	check(err)
	site := httptest.NewServer(srv.Handler())
	defer site.Close()
	// #nosec G204 -- site.URL is the local httptest listener, never external input.
	command := exec.CommandContext(t.Context(), "node", "browser.mjs", site.URL)
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("browser failed (%v)\n%s", err, out)
	}
}
