// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/contacts"
	"github.com/mattmezza/mimux/internal/store"
)

const contactsPageSize = 50

func (s *Server) mountContactRoutes(r chi.Router) {
	r.Get("/contacts", s.handleContactsPage)
	r.Get("/contacts/new", func(w http.ResponseWriter, r *http.Request) {
		s.renderContactsPage(w, r, "new", nil, "", http.StatusOK)
	})
	r.Post("/contacts", s.handleContactSave)
	r.Get("/contacts/{contactID}", s.contactPage("detail"))
	r.Get("/contacts/{contactID}/edit", s.contactPage("edit"))
	r.Post("/contacts/{contactID}/edit", s.handleContactSave)
	r.Get("/contacts/{contactID}/delete", s.contactPage("delete"))
	r.Post("/contacts/{contactID}/delete", s.handleContactDelete)
	r.Post("/settings/contacts/books/{bookID}/automation", s.handleContactsAutomation)
}

type contactSettingsView struct {
	Books  []contacts.Book
	Notice string
	Error  string
}

func (s *Server) contactsSettings(r *http.Request) contactSettingsView {
	var v contactSettingsView
	var err error
	v.Books, err = s.contacts.Books(r.Context())
	if err != nil {
		slog.Error("contacts: list address books", "err", err)
		v.Error = "Couldn't load address books."
		return v
	}
	switch r.URL.Query().Get("result") {
	case "permissions":
		v.Notice = "Address book access updated."
	case "missing-book":
		v.Error = "That address book is no longer available."
	case "save-failed":
		v.Error = "Couldn't save address book settings."
	}
	return v
}

func (s *Server) handleContactsAutomation(w http.ResponseWriter, r *http.Request) {
	id := contactPathID(r, "bookID")
	result := "permissions"
	if id == 0 {
		result = "missing-book"
	} else if err := s.contacts.SetAutomation(r.Context(), id, r.PostFormValue("automation") == "1"); err != nil {
		result = "save-failed"
		if errors.Is(err, contacts.ErrNotFound) {
			result = "missing-book"
		} else {
			slog.Error("contacts: save address book access", "err", err)
		}
	}
	http.Redirect(w, r, "/settings/contacts?result="+result, http.StatusSeeOther)
}

type contactsPageView struct {
	CSRF, Mode, Query, Error, Notice    string
	ListURL, NewURL, EditURL, DeleteURL string
	SaveURL, PrevURL, NextURL           string
	BookID                              int64
	Books, WritableBooks                []contacts.Book
	BookNames                           map[int64]string
	Rows                                []contactRow
	Contact                             contacts.Contact
	ContactBook                         contacts.Book
	AllowCompose                        bool
	Page                                int
}

type contactRow struct {
	contacts.Contact
	URL string
}

type contactLocation struct {
	book  int64
	query string
	page  int
}

func contactsLocation(r *http.Request) contactLocation {
	q := r.URL.Query()
	book, _ := strconv.ParseInt(q.Get("book"), 10, 64)
	page, _ := strconv.Atoi(q.Get("page"))
	return contactLocation{book: max(0, book), query: strings.TrimSpace(q.Get("q")), page: min(max(1, page), 100000)}
}

func (l contactLocation) link(path string) string {
	q := url.Values{}
	if l.book > 0 {
		q.Set("book", strconv.FormatInt(l.book, 10))
	}
	if l.query != "" {
		q.Set("q", l.query)
	}
	if l.page > 1 {
		q.Set("page", strconv.Itoa(l.page))
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

func contactPathID(r *http.Request, name string) int64 {
	id, _ := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	return max(0, id)
}

func (s *Server) handleContactsPage(w http.ResponseWriter, r *http.Request) {
	s.renderContactsPage(w, r, "", nil, "", http.StatusOK)
}

func (s *Server) contactPage(mode string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := s.contacts.Get(r.Context(), contactPathID(r, "contactID"))
		if err != nil {
			s.handleContactsError(w, r, err)
			return
		}
		s.renderContactsPage(w, r, mode, &c, "", http.StatusOK)
	}
}

func (s *Server) renderContactsPage(w http.ResponseWriter, r *http.Request, mode string, selected *contacts.Contact, msg string, status int) {
	ctx := r.Context()
	loc := contactsLocation(r)
	books, err := s.contacts.Books(ctx)
	if err != nil {
		s.handleContactsError(w, r, err)
		return
	}
	list, err := s.contacts.ListPage(ctx, loc.book, loc.query, contactsPageSize+1, (loc.page-1)*contactsPageSize)
	if err != nil {
		s.handleContactsError(w, r, err)
		return
	}
	v := contactsPageView{
		CSRF: auth.EnsureCSRF(w, r, s.secure), Mode: mode, Query: loc.query, Error: msg,
		BookID: loc.book, Books: books, BookNames: make(map[int64]string, len(books)), Page: loc.page,
		ListURL: loc.link("/contacts"), NewURL: loc.link("/contacts/new"), SaveURL: loc.link("/contacts"),
		AllowCompose: len(s.accounts()) > 0,
	}
	for _, b := range books {
		v.BookNames[b.ID] = b.Name
		if b.Writable {
			v.WritableBooks = append(v.WritableBooks, b)
			if mode == "new" && b.ID == loc.book {
				v.Contact.BookID = b.ID
			}
		}
		if selected != nil && b.ID == selected.BookID {
			v.ContactBook = b
		}
	}
	if selected != nil {
		v.Contact = *selected
		if v.Contact.ID > 0 {
			path := "/contacts/" + strconv.FormatInt(v.Contact.ID, 10)
			if mode == "edit" || mode == "delete" {
				v.ListURL = loc.link(path)
			}
			v.EditURL, v.DeleteURL, v.SaveURL = loc.link(path+"/edit"), loc.link(path+"/delete"), loc.link(path+"/edit")
		}
	}
	switch r.URL.Query().Get("result") {
	case "saved":
		v.Notice = "Contact saved."
	case "deleted":
		v.Notice = "Contact deleted."
	}
	if len(list) > contactsPageSize {
		next := loc
		next.page++
		v.NextURL = next.link("/contacts")
		list = list[:contactsPageSize]
	}
	if loc.page > 1 {
		prev := loc
		prev.page--
		v.PrevURL = prev.link("/contacts")
	}
	for _, c := range list {
		v.Rows = append(v.Rows, contactRow{Contact: c, URL: loc.link("/contacts/" + strconv.FormatInt(c.ID, 10))})
	}
	if status != http.StatusOK {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
	}
	s.renderRequest(w, r, "contacts", map[string]any{"CSRF": v.CSRF, "Workspace": "contacts", "Contacts": v})
}

func (s *Server) handleContactsError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, contacts.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	slog.Error("contacts: request failed", "err", err)
	http.Error(w, "Couldn't load contacts.", http.StatusInternalServerError)
}

func contactForm(r *http.Request, id int64) contacts.Contact {
	bookID, _ := strconv.ParseInt(r.PostFormValue("book_id"), 10, 64)
	revision, _ := strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
	return contacts.Contact{
		ID: id, BookID: bookID, Revision: revision,
		Name: r.PostFormValue("name"), GivenName: r.PostFormValue("given_name"), FamilyName: r.PostFormValue("family_name"),
		Organization: r.PostFormValue("organization"), Title: r.PostFormValue("title"), Nickname: r.PostFormValue("nickname"),
		Website: r.PostFormValue("website"), Birthday: r.PostFormValue("birthday"), Address: r.PostFormValue("address"),
		Note: r.PostFormValue("note"), Emails: strings.Split(r.PostFormValue("emails"), "\n"),
		Phones: strings.Split(r.PostFormValue("phones"), "\n"),
	}
}

func (s *Server) handleContactSave(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Couldn't read the contact form.", http.StatusBadRequest)
		return
	}
	id := contactPathID(r, "contactID")
	if id == 0 && chi.URLParam(r, "contactID") != "" {
		http.NotFound(w, r)
		return
	}
	form := contactForm(r, id)
	saved, err := s.contacts.Save(r.Context(), form)
	if err != nil {
		mode := "new"
		if id > 0 {
			mode = "edit"
			if c, loadErr := s.contacts.Get(r.Context(), id); loadErr == nil {
				form.BookID = c.BookID
			}
		}
		message, status := contactMutationError(err)
		s.renderContactsPage(w, r, mode, &form, message, status)
		return
	}
	target := contactsLocation(r).link("/contacts/" + strconv.FormatInt(saved.ID, 10))
	contactRedirect(w, r, target, "saved")
}

func (s *Server) handleContactDelete(w http.ResponseWriter, r *http.Request) {
	id := contactPathID(r, "contactID")
	c, err := s.contacts.Get(r.Context(), id)
	if err != nil {
		s.handleContactsError(w, r, err)
		return
	}
	revision, _ := strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
	if err := s.contacts.DeleteRevision(r.Context(), id, revision); err != nil {
		message, status := contactMutationError(err)
		s.renderContactsPage(w, r, "delete", &c, message, status)
		return
	}
	contactRedirect(w, r, contactsLocation(r).link("/contacts"), "deleted")
}

func contactMutationError(err error) (string, int) {
	switch {
	case errors.Is(err, contacts.ErrInvalid):
		return strings.TrimPrefix(err.Error(), contacts.ErrInvalid.Error()+": "), http.StatusBadRequest
	case errors.Is(err, contacts.ErrReadOnly):
		return "This address book is read-only.", http.StatusForbidden
	case errors.Is(err, contacts.ErrConflict):
		return "This contact changed. Reopen it before trying again.", http.StatusConflict
	case errors.Is(err, contacts.ErrNotFound):
		return "This contact or address book is no longer available.", http.StatusNotFound
	default:
		slog.Error("contacts: could not save change", "err", err)
		return "Couldn't save the change. Try again or check the address book in Settings.", http.StatusBadGateway
	}
}

func contactRedirect(w http.ResponseWriter, r *http.Request, target, result string) {
	separator := "?"
	if strings.Contains(target, "?") {
		separator = "&"
	}
	http.Redirect(w, r, target+separator+"result="+result, http.StatusSeeOther)
}

func (s *Server) contactSuggestions(ctx context.Context, query string, own []string, recent []store.AddressSuggestion) []store.AddressSuggestion {
	if s.contacts == nil || len([]rune(query)) < 2 {
		return recent
	}
	found, err := s.contacts.List(ctx, 0, query, 2*addrSuggestLimit)
	if err != nil {
		slog.Error("contacts: address suggest", "err", err)
		return recent
	}
	seen := make(map[string]bool, len(own)+addrSuggestLimit)
	for _, address := range own {
		seen[strings.ToLower(strings.TrimSpace(address))] = true
	}
	var out []store.AddressSuggestion
	query = strings.ToLower(query)
	for _, c := range found {
		label := strings.ToLower(strings.Join([]string{c.Name, c.GivenName, c.FamilyName, c.Organization, c.Nickname}, " "))
		for _, address := range c.Emails {
			key := strings.ToLower(address)
			if seen[key] || (!strings.Contains(key, query) && !strings.Contains(label, query)) {
				continue
			}
			seen[key] = true
			out = append(out, store.AddressSuggestion{Address: address, Name: c.Name})
			if len(out) == addrSuggestLimit {
				return out
			}
		}
	}
	for _, suggestion := range recent {
		key := strings.ToLower(suggestion.Address)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, suggestion)
		if len(out) == addrSuggestLimit {
			break
		}
	}
	return out
}
