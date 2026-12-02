// SPDX-License-Identifier: AGPL-3.0-only
package contacts

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/mattmezza/mimux/internal/dav/davtest"
	"github.com/mattmezza/mimux/internal/store"
)

func openTestService(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "contacts.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return New(st)
}

func TestContactSearchAndRevision(t *testing.T) {
	ctx := t.Context()
	s := openTestService(t)
	davtest.AddressBook(t, s.db, LocalBookID)
	created, err := s.Save(ctx, Contact{
		GivenName: "Zoë", FamilyName: "Müller",
		Emails: []string{"Zoë Müller <Zoe@example.net>", "zoe@example.net"},
	})
	if err != nil || created.ID <= 0 || created.Name != "Zoë Müller" || len(created.Emails) != 1 || created.Revision != 1 {
		t.Fatalf("created=%+v, err=%v", created, err)
	}
	got, err := s.List(ctx, 0, "MÜLLER", 25)
	if err != nil || len(got) != 1 || got[0].ID != created.ID {
		t.Fatalf("searched contacts=%+v, err=%v", got, err)
	}
	automation, err := s.ListAutomation(ctx, 0, "", 25)
	if err != nil || len(automation) != 0 {
		t.Fatalf("opt-out contacts=%+v, err=%v", automation, err)
	}
	if err := s.SetAutomation(ctx, LocalBookID, true); err != nil {
		t.Fatal(err)
	}
	automation, err = s.ListAutomation(ctx, 0, "", 25)
	if err != nil || len(automation) != 1 {
		t.Fatalf("opt-in contacts=%+v, err=%v", automation, err)
	}
	update := created
	update.Organization = "Acme"
	saved, err := s.Save(ctx, update)
	if err != nil || saved.Organization != "Acme" || saved.Revision != 2 {
		t.Fatalf("saved=%+v, err=%v", saved, err)
	}
	if _, err := s.Save(ctx, created); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save: %v", err)
	}
	if err := s.DeleteRevision(ctx, created.ID, created.Revision); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale delete: %v", err)
	}
	if err := s.DeleteRevision(ctx, saved.ID, saved.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, saved.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete: %v", err)
	}
}

func TestDirectoryFormatsSortsAndMatchesContacts(t *testing.T) {
	s := openTestService(t)
	davtest.AddressBook(t, s.db, LocalBookID)
	for _, c := range []Contact{
		{Name: "Good friend", GivenName: "Zoë", FamilyName: "Álvarez", Organization: "Native Lab",
			Emails: []string{"zoe@work.example", "secondary@home.example"}, Phones: []string{"+41 (79) 123 45 67", "+41 43 555 01 02"}},
		{GivenName: "Maya", FamilyName: "Zimmer"},
		{Name: "山田 太郎"},
	} {
		if _, err := s.Save(t.Context(), c); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.Directory(t.Context(), nil, "", LastComma, 0, 1)
	if err != nil || len(first.Entries) != 1 || first.Entries[0].DisplayName != "Álvarez, Zoë" || !first.HasNext || first.LetterOffsets["Z"] != 1 {
		t.Fatalf("first directory page = %+v, err = %v", first, err)
	}
	last, err := s.Directory(t.Context(), []int64{LocalBookID}, "", FirstLast, 1, 10)
	if err != nil || len(last.Entries) != 2 || last.Entries[0].DisplayName != "Zoë Álvarez" || last.Entries[1].DisplayName != "山田 太郎" || last.HasNext {
		t.Fatalf("last directory page = %+v, err = %v", last, err)
	}
	for _, query := range []string{"alavrez zoe", "zoe alvrez", "alvarez native", "secondary@home", "791234567", "435550102"} {
		found, err := s.Directory(t.Context(), []int64{LocalBookID}, query, NameAsSaved, 0, 10)
		if err != nil || len(found.Entries) != 1 || found.Entries[0].DisplayName != "Good friend" {
			t.Errorf("directory search %q = %+v, err = %v", query, found, err)
		}
	}
	missing, err := s.Directory(t.Context(), nil, "unrelated", LastFirst, 0, 10)
	if err != nil || len(missing.Entries) != 0 {
		t.Errorf("unrelated search = %+v, err = %v", missing, err)
	}
}
