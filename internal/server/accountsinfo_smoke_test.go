// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

func TestAccountsInfoSmoke(t *testing.T) {
	s := serverWith(t, []config.Account{{Name: "a", Email: "a@x.com", Auth: "password"}}, func(st *store.Store) {
		if err := st.UpsertAccount(config.Account{
			Name: "a", Email: "a@x.com", Provider: "gmail", Auth: "password", Password: "fixture-password",
		}); err != nil {
			t.Fatal(err)
		}
		f, _ := st.UpsertFolder("a", "INBOX", "inbox", 0)
		_ = st.UpsertMessage(&store.Message{Account: "a", FolderID: f, UID: 1, Size: 2048})
		_ = st.RecountUnread(f)
	})
	w := httptest.NewRecorder()
	s.handleAccountsInfo(w, httptest.NewRequest("GET", "/accounts/info", nil))
	got := mailResponse[struct {
		Accounts []accountInfo
		Total    store.AccountStat
		DBSize   int64
	}](t, w)
	if len(got.Accounts) != 1 || got.Accounts[0].Email != "a@x.com" || got.Total.Bytes != 2048 || got.Total.Unread != 1 || got.DBSize == 0 {
		t.Fatalf("accounts info = %+v", got)
	}
	if strings.Contains(w.Body.String(), "fixture-password") {
		t.Fatal("accounts info contains the account password")
	}
}
