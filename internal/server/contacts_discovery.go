// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"errors"
	"net/http"
	"time"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/contacts"
)

type contactMailAccount struct {
	Name, Label, Address string
}

type contactDiscoveryView struct {
	Token, Name string
	Books       []contacts.DiscoveredBook
}

type contactSetupTicket struct {
	config  contacts.ConnectionConfig
	books   []contacts.DiscoveredBook
	session string
	expires time.Time
}

func (s *Server) contactDiscoverySettings(r *http.Request, v *contactSettingsView) {
	v.MailAccountLabels = make(map[string]string)
	for _, account := range s.accounts() {
		label := account.DisplayLabel()
		v.MailAccountLabels[account.Name] = label
		if account.CardDAVEndpoint() != "" {
			v.MailAccounts = append(v.MailAccounts, contactMailAccount{account.Name, label, account.Email})
		}
	}
	token := r.URL.Query().Get("setup")
	if token != "" {
		if setup, ok := s.contactSetup(r, token, false); ok {
			v.Discovery = &contactDiscoveryView{token, setup.config.Name, setup.books}
		} else {
			v.Error = "This setup expired. Find your address books again."
		}
	}
	switch r.URL.Query().Get("result") {
	case "mail-discovery-invalid":
		v.Error = "Choose a compatible Mail account or connect an address book manually."
	case "mail-discovery-failed":
		v.Error = "Couldn't find address books for this Mail account. Check that the account's app password allows contacts access, or connect manually."
	case "mail-setup-busy":
		v.Error = "Too many address book setups are open. Close a setup or try again in five minutes."
	case "mail-setup-expired":
		v.Error = "This setup expired. Find your address books again."
	case "mail-selection-invalid":
		v.Error = "Select at least one of the address books below."
	case "mail-connect-failed":
		v.Error = "Couldn't connect the selected address books. Check the connection and try again."
	}
}

func (s *Server) contactSetup(r *http.Request, token string, consume bool) (contactSetupTicket, bool) {
	session, err := r.Cookie(auth.SessionCookie)
	if err != nil {
		return contactSetupTicket{}, false
	}
	s.contactSetupMu.Lock()
	defer s.contactSetupMu.Unlock()
	ticket, ok := s.contactSetups[token]
	if !ok || ticket.session != session.Value || !time.Now().Before(ticket.expires) {
		return contactSetupTicket{}, false
	}
	if consume {
		delete(s.contactSetups, token)
	}
	return ticket, true
}

func (s *Server) handleContactsMailDiscover(w http.ResponseWriter, r *http.Request) {
	session, err := r.Cookie(auth.SessionCookie)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	cfg, err := s.contacts.SetupFromMailAccount(r.PostFormValue("mail_account"))
	if err != nil {
		contactRedirect(w, r, peopleSettingsPath, "mail-discovery-invalid")
		return
	}
	books, err := s.contacts.Preview(r.Context(), cfg)
	if err != nil {
		contactRedirect(w, r, peopleSettingsPath, "mail-discovery-failed")
		return
	}
	token := auth.NewToken()
	now := time.Now()
	s.contactSetupMu.Lock()
	for id, setup := range s.contactSetups {
		if !now.Before(setup.expires) {
			delete(s.contactSetups, id)
		}
	}
	if len(s.contactSetups) >= 16 {
		s.contactSetupMu.Unlock()
		contactRedirect(w, r, peopleSettingsPath, "mail-setup-busy")
		return
	}
	s.contactSetups[token] = contactSetupTicket{cfg, books, session.Value, now.Add(5 * time.Minute)}
	s.contactSetupMu.Unlock()
	http.Redirect(w, r, peopleSetupURL(token), http.StatusSeeOther)
}

func (s *Server) handleContactsMailConnect(w http.ResponseWriter, r *http.Request) {
	token := r.PostFormValue("setup")
	if r.PostFormValue("cancel") == "1" {
		s.contactSetup(r, token, true)
		http.Redirect(w, r, peopleSettingsPath, http.StatusSeeOther)
		return
	}
	ticket, ok := s.contactSetup(r, token, false)
	if !ok {
		contactRedirect(w, r, peopleSettingsPath, "mail-setup-expired")
		return
	}
	selected := r.PostForm["book"]
	if !validContactSelection(selected, ticket.books) {
		contactRedirect(w, r, peopleSetupURL(token), "mail-selection-invalid")
		return
	}
	ticket.config.ReadOnly = r.PostFormValue("read_only") == "1"
	if _, err := s.contacts.ConnectSelected(r.Context(), ticket.config, selected); err != nil {
		if errors.Is(err, contacts.ErrMailCredentials) {
			s.contactSetup(r, token, true)
			contactRedirect(w, r, peopleSettingsPath, "mail-credentials")
			return
		}
		contactRedirect(w, r, peopleSetupURL(token), "mail-connect-failed")
		return
	}
	s.contactSetup(r, token, true)
	contactRedirect(w, r, peopleSettingsPath, "connected")
}

func validContactSelection(selected []string, books []contacts.DiscoveredBook) bool {
	if len(selected) == 0 || len(selected) > len(books) {
		return false
	}
	available := make(map[string]bool, len(books))
	for _, book := range books {
		available[book.Path] = true
	}
	for _, path := range selected {
		if !available[path] {
			return false
		}
		delete(available, path)
	}
	return true
}

func peopleSetupURL(token string) string { return peopleSettingsPath + "?setup=" + token }
