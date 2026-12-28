// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

// TestComposeEmbedsSignature verifies the compose resource carries the linked
// signature for the From identity (automatic insertion enabled) and, for a first-message-only
// signature, that the apply mode rides along so the client can skip it on
// replies.
func TestComposeEmbedsSignature(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		if err := st.UpsertAccount(config.Account{Name: "Work", Email: "me@work.com", SenderName: "Me", Provider: "gmail", Password: "p"}); err != nil {
			t.Fatal(err)
		}
		sig := &store.Signature{Name: "Sig", TextPlain: "PLAINSIG", HTML: "<p>H</p>", Markdown: "MD", ApplyMode: "first"}
		if err := st.UpsertSignature(sig); err != nil {
			t.Fatal(err)
		}
		if err := st.SetIdentitySignature("me@work.com", sig.ID); err != nil {
			t.Fatal(err)
		}
	})

	r := chi.NewRouter()
	r.Get("/compose", s.handleComposeNew)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/compose", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/compose status = %d", rec.Code)
	}
	data := decodeResponse[composeView](t, rec)
	if variant := data.Signatures["me@work.com"]; variant.Plain != "PLAINSIG" || variant.Apply != "first" || !data.AutoSignature {
		t.Fatalf("compose signature does not match the linked identity: %+v", variant)
	}
}

// TestSignaturesManagerRenders exercises the settings signatures resource: the
// CRUD list and the per-identity picker with the linked option selected.
func TestSignaturesManagerRenders(t *testing.T) {
	s := serverWith(t, nil, func(st *store.Store) {
		if err := st.UpsertAccount(config.Account{Name: "Work", Email: "me@work.com", SenderName: "Me", Provider: "gmail", Password: "p"}); err != nil {
			t.Fatal(err)
		}
		sig := &store.Signature{Name: "MySig", TextPlain: "x"}
		_ = st.UpsertSignature(sig)
		_ = st.SetIdentitySignature("me@work.com", sig.ID)
	})
	r := chi.NewRouter()
	r.Get("/settings/signatures", s.renderSignaturesManager)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/settings/signatures", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	data := decodeResponse[struct {
		Signatures []store.Signature
		Identities []identityLink
	}](t, rec)
	if len(data.Signatures) != 1 || len(data.Identities) != 1 ||
		data.Signatures[0].Name != "MySig" || data.Identities[0].Address != "me@work.com" ||
		data.Identities[0].SignatureID != data.Signatures[0].ID {
		t.Fatalf("signature and identity link must both be available: %+v", data)
	}
}
