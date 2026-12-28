// SPDX-License-Identifier: AGPL-3.0-only
package mail

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

func TestXOAUTH2InitialResponse(t *testing.T) {
	// The XOAUTH2 initial client response is the exact byte string
	// "user=<email>\x01auth=Bearer <token>\x01\x01".
	want := "user=me@example.com\x01auth=Bearer tok123\x01\x01"
	if got := string(xoauth2InitialResponse("me@example.com", "tok123")); got != want {
		t.Fatalf("initial response = %q, want %q", got, want)
	}

	mech, ir, err := newXOAUTH2Client("me@example.com", "tok123").Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if mech != "XOAUTH2" {
		t.Errorf("mech = %q, want XOAUTH2", mech)
	}
	if string(ir) != want {
		t.Errorf("Start ir = %q, want %q", ir, want)
	}
}

type mailOAuthTransport func(*http.Request) (*http.Response, error)

func (f mailOAuthTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testMailOAuth(t *testing.T, reply func() (int, string)) *Manager {
	t.Helper()
	st := testStore(t)
	if err := st.SaveToken("acc", store.StoredToken{Access: "access", Refresh: "r1", Expiry: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	m := NewManager(&config.Config{}, st)
	m.accounts["acc"] = &account{m: m, cfg: config.Account{Name: "acc", Provider: "gmail", Auth: "oauth2"}}
	transport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = transport })
	http.DefaultTransport = mailOAuthTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://oauth2.googleapis.com/token" ||
			r.FormValue("grant_type") != "refresh_token" || r.FormValue("refresh_token") != "r1" {
			return nil, errors.New("unexpected OAuth refresh request")
		}
		status, body := reply()
		return &http.Response{
			StatusCode: status,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})
	return m
}

func TestMailOAuthConcurrentRefreshSavesRotation(t *testing.T) {
	var calls atomic.Int32
	m := testMailOAuth(t, func() (int, string) {
		calls.Add(1)
		return http.StatusOK, `{"access_token":"access","refresh_token":"r2","token_type":"Bearer","expires_in":3600}`
	})
	var requests sync.WaitGroup
	for range 8 {
		requests.Go(func() {
			token, err := m.accessToken(t.Context(), "acc")
			if err != nil || token != "access" {
				t.Errorf("accessToken returned %q, %v", token, err)
			}
		})
	}
	requests.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("provider received %d refresh requests, want 1", got)
	}
	stored, err := m.st.GetToken("acc")
	if err != nil || stored == nil || stored.Refresh != "r2" || stored.Expiry.Before(time.Now()) {
		t.Fatalf("rotated refresh token or new expiry was not saved: %v", err)
	}
}

func TestMailOAuthClearsOnlyRejectedRefreshToken(t *testing.T) {
	status := http.StatusServiceUnavailable
	m := testMailOAuth(t, func() (int, string) {
		return status, `{"error":"invalid_grant"}`
	})
	if _, err := m.accessToken(t.Context(), "acc"); err == nil || errors.Is(err, ErrNoToken) {
		t.Fatalf("temporary refresh error = %v", err)
	}
	stored, err := m.st.GetToken("acc")
	if err != nil || stored == nil || stored.Refresh != "r1" {
		t.Fatalf("temporary failure lost the refresh token: %v", err)
	}
	status = http.StatusBadRequest
	if _, err := m.accessToken(t.Context(), "acc"); !errors.Is(err, ErrNoToken) {
		t.Fatalf("revoked refresh error = %v, want ErrNoToken", err)
	}
	stored, err = m.st.GetToken("acc")
	if err != nil || stored == nil || stored.Access != "" || stored.Refresh != "" {
		t.Fatalf("rejected token was not cleared: %v", err)
	}
}

func TestMailOAuthRefreshDoesNotOverwriteReconnect(t *testing.T) {
	var m *Manager
	m = testMailOAuth(t, func() (int, string) {
		if err := m.st.SaveToken("acc", store.StoredToken{Access: "reconnected", Refresh: "new-grant", Expiry: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		return http.StatusBadRequest, `{"error":"invalid_grant"}`
	})
	if token, err := m.accessToken(t.Context(), "acc"); err != nil || token != "reconnected" {
		t.Fatalf("accessToken returned %q, %v after reconnect", token, err)
	}
}

func TestGetTokenRoundTrip(t *testing.T) {
	st := testStore(t)
	exp := time.Now().Add(time.Hour).Truncate(time.Second).UTC()
	if err := st.SaveToken("a", store.StoredToken{Access: "x", Refresh: "y", Expiry: exp}); err != nil {
		t.Fatal(err)
	}
	// A blank refresh token must not clobber the stored one.
	if err := st.SaveToken("a", store.StoredToken{Access: "x2", Refresh: "", Expiry: exp}); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetToken("a")
	if err != nil || got == nil {
		t.Fatalf("GetToken: %v", err)
	}
	if got.Access != "x2" || got.Refresh != "y" || !got.Expiry.Equal(exp) {
		t.Errorf("got %+v, want access x2 / refresh y / expiry %v", got, exp)
	}
}
