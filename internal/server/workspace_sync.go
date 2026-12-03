// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/dav"
)

type workspaceSyncAccount struct {
	dav.SyncAccount
	ConnectionName string
	Origin         workspaceMailOrigin
	URL            string
	State          string
	LastSynced     time.Time
}

type workspaceSyncView struct {
	Path     string
	Accounts []workspaceSyncAccount
	Error    string
}

func (s *Server) mountWorkspaceSync(r chi.Router) {
	for _, area := range []string{"calendar", "people"} {
		base := "/" + area + "/sync"
		r.Get(base+"/status", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			s.renderPartial(w, "workspace_sync_update", s.workspaceSyncStatus(r.Context(), area))
		})
		r.Get(base+"/account/{accountID}", s.workspaceSyncDetail(area))
		r.Post(base+"/account/{accountID}", s.workspaceSyncDetail(area))
	}
}

func (s *Server) workspaceSyncStatus(ctx context.Context, area string) workspaceSyncView {
	view := workspaceSyncView{Path: "/" + area + "/sync"}
	load := s.calendar.SyncAccounts
	if area == "people" {
		load = s.contacts.SyncAccounts
	}
	accounts, err := load(ctx)
	if err != nil {
		slog.Error("load workspace sync status", "workspace", area, "err", err)
		view.Error = "Sync status unavailable"
		return view
	}
	origins := s.workspaceOrigins(area)
	for _, account := range accounts {
		connectionName := account.Name
		origin := origins.find(account.MailAccount, account.Server, account.Login)
		if area == "calendar" && account.Google {
			account.Server = "Google Calendar"
			if mailAccount, ok := s.accountForAddress(account.Login); ok {
				origin = origins.accounts[mailAccount.Name]
			}
			if account.Login != "" {
				account.Name = account.Login
			}
		}
		if origin.Account != "" {
			account.Name = origin.Label
		} else if account.MailAccount != "" {
			account.Name = account.MailAccount
		} else if area == "calendar" && !account.Google && len(account.Collections) > 1 && account.Server != "" {
			account.Name = account.Server + " · " + account.Name
		}
		state := "ok"
		var oldest time.Time
		waiting, failed, syncing := len(account.Collections) == 0, false, false
		for _, item := range account.Collections {
			if !item.LastSynced.IsZero() && (oldest.IsZero() || item.LastSynced.Before(oldest)) {
				oldest = item.LastSynced
			}
			waiting = waiting || item.LastSynced.IsZero()
			failed = failed || item.Error != ""
			syncing = syncing || item.Syncing
		}
		switch {
		case syncing:
			state = "syncing"
		case failed:
			state = "error"
		case waiting:
			state = "waiting"
		}
		if waiting {
			oldest = time.Time{}
		}
		view.Accounts = append(view.Accounts, workspaceSyncAccount{SyncAccount: account, ConnectionName: connectionName, Origin: origin, State: state, LastSynced: oldest,
			URL: view.Path + "/account/" + strconv.FormatInt(account.ID, 10)})
	}
	return view
}

func (s *Server) workspaceSyncDetail(area string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		id, _ := strconv.ParseInt(chi.URLParam(r, "accountID"), 10, 64)
		view := s.workspaceSyncStatus(r.Context(), area)
		if view.Error != "" {
			http.Error(w, view.Error, http.StatusInternalServerError)
			return
		}
		index := slices.IndexFunc(view.Accounts, func(account workspaceSyncAccount) bool { return account.ID == id })
		if index < 0 {
			http.NotFound(w, r)
			return
		}
		account := view.Accounts[index]
		feedback, notice := "", ""
		if r.Method == http.MethodPost {
			if account.State == "syncing" {
				feedback = "A sync is already running."
			} else {
				if err := s.syncWorkspaceAccount(r.Context(), area, account); err != nil {
					feedback = "Some data couldn’t be refreshed. Previously synced data is still available."
				} else {
					notice = "Sync complete."
				}
				for _, updated := range s.workspaceSyncStatus(r.Context(), area).Accounts {
					if updated.ID == id {
						account = updated
						break
					}
				}
			}
		}
		s.renderPartial(w, "workspace_sync_account", map[string]any{
			"Account": account, "CSRF": auth.EnsureCSRF(w, r, s.secure), "Feedback": feedback, "Notice": notice,
		})
	}
}

func (s *Server) syncWorkspaceAccount(ctx context.Context, area string, account workspaceSyncAccount) error {
	// The user can dismiss the details while the requested sync finishes.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	if area == "people" {
		return s.contacts.Sync(ctx, account.ID)
	}
	var err error
	for _, item := range account.Collections {
		if ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		err = errors.Join(err, s.calendar.Sync(ctx, item.ID))
	}
	return err
}
