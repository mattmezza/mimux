// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/contacts"
	"github.com/mattmezza/mimux/internal/store"
)

const contactsPageSize = 250
const contactsNameFormatSetting = store.ContactsNameFormatSetting
const peoplePath = "/people"
const peopleSettingsPath = "/settings/people"
const legacyContactsPath = "/contacts"
const legacyContactsSettingsPath = "/settings/contacts"

func limitContactImport(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && (r.URL.Path == peoplePath+"/import" || r.URL.Path == legacyContactsPath+"/import") {
			const limit = contacts.MaxVCardImportBytes + (64 << 10)
			if r.ContentLength > limit {
				http.Error(w, "Choose a vCard file up to 4 MB.", http.StatusRequestEntityTooLarge)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		next.ServeHTTP(w, r)
	})
}

func mountPeopleRedirects(r chi.Router, legacy, canonical string) {
	redirect := func(w http.ResponseWriter, r *http.Request) {
		suffix := strings.TrimPrefix(r.URL.EscapedPath(), legacy)
		if suffix == "/" {
			suffix = ""
		}
		target := canonical + suffix
		if r.URL.ForceQuery || r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusPermanentRedirect) // #nosec G710 -- target starts with a constant same-origin People route
	}
	r.HandleFunc(legacy, redirect)
	r.HandleFunc(legacy+"/*", redirect)
}

func (s *Server) mountContactRoutes(r chi.Router) {
	mountPeopleRedirects(r, legacyContactsPath, peoplePath)
	mountPeopleRedirects(r, legacyContactsSettingsPath, peopleSettingsPath)
	r.Get(peoplePath, s.handleContactsPage)
	r.Get(peoplePath+"/new", func(w http.ResponseWriter, r *http.Request) {
		s.renderContactsPage(w, r, contactsScreen{mode: "new"})
	})
	r.Post(peoplePath, s.handleContactSave)
	r.Get(peoplePath+"/import", func(w http.ResponseWriter, r *http.Request) {
		s.renderContactsPage(w, r, contactsScreen{mode: "import"})
	})
	r.Post(peoplePath+"/import", s.handleContactsImport)
	r.Get(peoplePath+"/{contactID}/export", s.handleContactExport)
	r.Get(peoplePath+"/{contactID}", s.contactPage("detail"))
	r.Get(peoplePath+"/{contactID}/edit", s.contactPage("edit"))
	r.Post(peoplePath+"/{contactID}/edit", s.handleContactSave)
	r.Get(peoplePath+"/{contactID}/delete", s.contactPage("delete"))
	r.Post(peoplePath+"/{contactID}/delete", s.handleContactDelete)
	r.Post(peopleSettingsPath+"/books/{bookID}/automation", s.handleContactsAutomation)
	r.Get(peopleSettingsPath+"/books/{bookID}/export", s.handleLocalBookExport)
	r.Post(peopleSettingsPath+"/display", s.handleContactsDisplay)
	r.Post(peopleSettingsPath+"/connect", s.handleContactsConnect)
	r.Post(peopleSettingsPath+"/google/start", s.handleGoogleContactsStart)
	r.Get(googleContactsOAuthCallback, s.handleGoogleContactsCallback)
	r.Post(peopleSettingsPath+"/discover-mail", s.handleContactsMailDiscover)
	r.Post(peopleSettingsPath+"/connect-mail", s.handleContactsMailConnect)
	r.Post(peopleSettingsPath+"/connections/{connectionID}/sync", s.handleContactsSync)
	r.Post(peopleSettingsPath+"/connections/{connectionID}/disconnect", s.handleContactsDisconnect)
}

type contactSettingsView struct {
	Books             []contacts.Book
	Connections       []contactSettingsConnection
	ManageConnection  int64
	ManageBook        int64
	MailAccounts      []contactMailAccount
	Discovery         *contactDiscoveryView
	Connect           bool
	ConnectError      bool
	GoogleConnect     bool
	GoogleRedirectURL string
	Notice            string
	Error             string
	NameFormat        contacts.NameFormat
}

type contactSettingsConnection struct {
	workspaceSyncAccount
	Books       []contacts.Book
	GoogleSetup bool
	SavedClient bool
}

func (s *Server) contactsNameFormat() contacts.NameFormat {
	value, _ := s.store.Setting(contactsNameFormatSetting)
	if format := contacts.NameFormat(value); contacts.ValidNameFormat(format) {
		return format
	}
	return contacts.NameAsSaved
}

func (s *Server) contactsSettings(r *http.Request) contactSettingsView {
	query := r.URL.Query()
	v := contactSettingsView{NameFormat: s.contactsNameFormat(), Connect: query.Get("connect") == "1",
		GoogleConnect: query.Get("google") == "1", GoogleRedirectURL: s.googleContactsRedirectURL()}
	v.ManageConnection, _ = strconv.ParseInt(query.Get("connection"), 10, 64)
	v.ManageBook, _ = strconv.ParseInt(query.Get("book"), 10, 64)
	books, err := s.contacts.Books(r.Context())
	if err != nil {
		slog.Error("contacts: list address books", "err", err)
		v.Error = "Couldn't load address books."
		return v
	}
	status := s.workspaceSyncStatus(r.Context(), "people")
	if status.Error != "" {
		v.Error = "Couldn't load CardDAV connections."
	}
	byID := make(map[int64]contacts.Book, len(books))
	for _, book := range books {
		byID[book.ID] = book
		if book.Kind == "local" {
			v.Books = append(v.Books, book)
		}
	}
	for _, account := range status.Accounts {
		connection := contactSettingsConnection{workspaceSyncAccount: account}
		if account.Google && account.ID == v.ManageConnection && v.GoogleConnect {
			connection.GoogleSetup = true
			saved, _, err := s.contacts.GoogleAuthorization(r.Context(), account.ID)
			connection.SavedClient = err == nil && saved.ClientID != "" && saved.ClientSecret != ""
		}
		for _, item := range account.Collections {
			if book, ok := byID[item.ID]; ok {
				connection.Books = append(connection.Books, book)
			}
		}
		v.Connections = append(v.Connections, connection)
	}
	s.contactDiscoverySettings(r, &v)
	v.setResult(query.Get("result"))
	return v
}

func (v *contactSettingsView) setResult(result string) {
	switch result {
	case "display":
		v.Notice = "Name display updated."
	case "display-invalid":
		v.Error = "Choose a contact name format."
	case "display-failed":
		v.Error = "Couldn't save name display settings."
	case "connected":
		v.Notice = "Address book connected. Contacts will appear after the first sync."
	case "synced":
		v.Notice = "Address books refreshed."
	case "disconnected":
		v.Notice = "Address book disconnected."
	case "invalid-url":
		v.ConnectError = true
		v.Error = "Enter a name and an HTTPS CardDAV URL without embedded credentials."
	case "connection-failed":
		v.ConnectError = true
		v.Error = "Couldn't connect. Check the CardDAV URL and credentials."
	case "sync-failed":
		v.Error = "Couldn't refresh every address book. Previously synced contacts are still available."
	case "mail-credentials":
		v.Error = contacts.MailCredentialsHelp
	case "missing-connection":
		v.Error = "That CardDAV connection is no longer available."
	case "disconnect-failed":
		v.Error = "Couldn't disconnect the address book."
	case "permissions":
		v.Notice = "Address book access updated."
	case "missing-book":
		v.Error = "That address book is no longer available."
	case "save-failed":
		v.Error = "Couldn't save address book settings."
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
	case "google-credentials":
		v.Error = "Enter the Google OAuth client ID and secret to continue."
	case "google-denied":
		v.Error = "Google Contacts access was not granted."
	case "google-expired":
		v.Error = "The Google authorization request expired. Try connecting again."
	case "google-authorization":
		v.Error = "Couldn't authorize Google Contacts. Check the OAuth client and grant offline contacts access."
	case "google-connection":
		v.Error = "Couldn't find Google address books. Check that the CardDAV API is enabled and the app has contacts access."
	case "google-account":
		v.Error = "Choose the same Google Account to reconnect these address books."
	case "google-reconnect":
		v.Error = contacts.GoogleCredentialsHelp
	case "google-reconnected":
		v.Notice = "Google Contacts reconnected. Sync will resume shortly."
	}
}

func (s *Server) handleContactsDisplay(w http.ResponseWriter, r *http.Request) {
	format := contacts.NameFormat(r.PostFormValue("name_format"))
	result := "display"
	if !contacts.ValidNameFormat(format) {
		result = "display-invalid"
	} else if err := s.store.SetSetting(contactsNameFormatSetting, string(format)); err != nil {
		slog.Error("contacts: save name format", "err", err)
		result = "display-failed"
	}
	s.finishPeopleSettings(w, r, nil, result, true)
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
	state := url.Values{"book": {strconv.FormatInt(id, 10)}}
	if connection, err := strconv.ParseInt(r.PostFormValue("connection"), 10, 64); err == nil && connection > 0 {
		state = url.Values{"connection": {strconv.FormatInt(connection, 10)}}
	}
	s.finishPeopleSettings(w, r, state, result, false)
}

func (s *Server) handleContactsConnect(w http.ResponseWriter, r *http.Request) {
	cfg := contacts.ConnectionConfig{
		Name: r.PostFormValue("connection_name"), URL: r.PostFormValue("url"),
		Username: r.PostFormValue("username"), Password: r.PostFormValue("password"),
		ReadOnly: r.PostFormValue("read_only") == "1",
	}
	result := "connected"
	if _, err := s.contacts.Connect(r.Context(), cfg); err != nil {
		result = "connection-failed"
		if errors.Is(err, contacts.ErrInvalid) {
			result = "invalid-url"
		}
	}
	var state url.Values
	if result != "connected" {
		state = url.Values{"connect": {"1"}}
	}
	s.finishPeopleSettings(w, r, state, result, result != "connected")
}

func (s *Server) handleContactsSync(w http.ResponseWriter, r *http.Request) {
	result := "synced"
	id := contactPathID(r, "connectionID")
	if err := s.contacts.Sync(r.Context(), id); err != nil {
		result = "sync-failed"
		switch {
		case errors.Is(err, contacts.ErrNotFound):
			result = "missing-connection"
		case errors.Is(err, contacts.ErrMailCredentials):
			result = "mail-credentials"
		case errors.Is(err, contacts.ErrGoogleReauthorize):
			result = "google-reconnect"
		}
	}
	s.finishPeopleSettings(w, r, url.Values{"connection": {strconv.FormatInt(id, 10)}}, result, false)
}

func (s *Server) handleContactsDisconnect(w http.ResponseWriter, r *http.Request) {
	result := "disconnected"
	id := contactPathID(r, "connectionID")
	var state url.Values
	if err := s.contacts.Disconnect(r.Context(), id); err != nil {
		result = "disconnect-failed"
		state = url.Values{"connection": {strconv.FormatInt(id, 10)}}
		if errors.Is(err, contacts.ErrNotFound) {
			result = "missing-connection"
			state = nil
		}
	}
	s.finishPeopleSettings(w, r, state, result, false)
}

func (s *Server) finishPeopleSettings(w http.ResponseWriter, r *http.Request, state url.Values, result string, feedbackOnly bool) {
	if next := workspaceSettingsResult(w, r, peopleSettingsPath, state, result, feedbackOnly); next != nil {
		if feedbackOnly {
			var view contactSettingsView
			view.setResult(result)
			s.renderWorkspaceSettingsFeedback(w, view.Notice, view.Error)
			return
		}
		s.renderWorkspaceSettings(w, next, "contacts_settings_manager", s.contactsSettings(next))
	}
}

type contactDetailsView struct {
	Contact                                contacts.Contact
	ContactBook                            contacts.Book
	BookLabel                              contactBookLabel
	ListURL, EditURL, DeleteURL, ExportURL string
	AvatarURL                              string
	DisplayName                            string
	AllowCompose                           bool
}

type contactsPageView struct {
	contactDetailsView
	CSRF, Mode, Query, Error, Notice  string
	NewURL, SaveURL, PrevURL, NextURL string
	ImportURL, ClearURL               string
	BookID, SelectedID                int64
	BookIDs                           []int64
	BookScope                         string
	BooksFiltered                     bool
	SelectedBook                      contacts.Book
	WritableBooks                     []contacts.Book
	BookLabels                        map[int64]contactBookLabel
	BookGroups                        []contactBookGroup
	WorkspaceSync                     workspaceSyncView
	Sections                          []contactSection
	Letters                           []contactLetter
	JumpLetter                        string
	DirectoryVersion                  string
	Backdrop                          *contactDetailsView
	Page                              int
}

type contactBookGroup struct {
	Name   string
	Origin workspaceMailOrigin
	Books  []contactBookFilter
}

type contactBookLabel struct {
	Name   string
	Origin workspaceMailOrigin
}

type contactBookFilter struct {
	contacts.Book
	Checked bool
}

func contactBookGroups(books []contacts.Book, connections []workspaceSyncAccount, accounts []config.Account, loc contactLocation) []contactBookGroup {
	byBook := make(map[int64]workspaceSyncAccount, len(books))
	for _, connection := range connections {
		for _, book := range connection.Collections {
			byBook[book.ID] = connection
		}
	}
	groups := []contactBookGroup{{Name: "Local"}}
	linked := make(map[string]int, len(accounts))
	for _, account := range accounts {
		linked[account.Name] = len(groups)
		groups = append(groups, contactBookGroup{Name: account.DisplayLabel()})
	}
	standalone := make(map[int64]int)
	for _, book := range books {
		connection := byBook[book.ID]
		var index int
		switch {
		case book.Kind == "local":
			index = 0
		case connection.Origin.Account != "":
			index = linked[connection.Origin.Account]
			groups[index].Origin = connection.Origin
		case connection.MailAccount != "":
			var exists bool
			index, exists = linked[connection.MailAccount]
			if !exists {
				index = len(groups)
				linked[connection.MailAccount] = index
				groups = append(groups, contactBookGroup{Name: connection.Name})
			}
		default:
			var exists bool
			index, exists = standalone[connection.ID]
			if !exists {
				name := connection.Name
				if name == "" {
					name = "CardDAV"
				}
				index = len(groups)
				standalone[connection.ID] = index
				groups = append(groups, contactBookGroup{Name: name})
			}
		}
		filter := contactBookFilter{Book: book, Checked: loc.books == nil || slices.Contains(loc.books, book.ID)}
		if connection.ConnectionName != "" {
			if name := strings.TrimPrefix(book.Name, connection.ConnectionName+" · "); name != "" {
				filter.Name = name
			}
		}
		groups[index].Books = append(groups[index].Books, filter)
	}
	return slices.DeleteFunc(groups, func(group contactBookGroup) bool { return len(group.Books) == 0 })
}

type contactRow struct {
	contacts.DirectoryEntry
	URL, AvatarURL                string
	EditURL, DeleteURL, ExportURL string
}

type contactLetter struct {
	ID, Label, URL string
	OnPage         bool
}

type contactSection struct {
	Letter contactLetter
	Rows   []contactRow
	Start  bool
}

func contactLetterFor(letter string) contactLetter {
	if letter == "#" {
		return contactLetter{ID: "other", Label: "#"}
	}
	return contactLetter{ID: letter, Label: letter}
}

func contactAvatarURL(c contacts.Contact) string {
	if len(c.Emails) == 0 {
		return ""
	}
	email := strings.ToLower(strings.TrimSpace(c.Emails[0]))
	if email == "" {
		return ""
	}
	// A transparent fallback lets the initials underneath show through.
	return fmt.Sprintf("https://gravatar.com/avatar/%x?s=96&d=blank", sha256.Sum256([]byte(email)))
}

type contactsScreen struct {
	mode, message, notice string
	selected              *contacts.Contact
	status                int
}

type contactLocation struct {
	books  []int64 // nil includes all address books, an empty slice includes none
	query  string
	page   int
	letter string
}

func contactsLocation(r *http.Request) contactLocation {
	q := r.URL.Query()
	var books []int64
	if q.Get("filter") == "1" {
		books = []int64{}
	}
	for _, raw := range q["book"] {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			books = append(books, id)
		}
	}
	slices.Sort(books)
	books = slices.Compact(books)
	page, _ := strconv.Atoi(q.Get("page"))
	query := []rune(strings.TrimSpace(q.Get("q")))
	return contactLocation{
		books: books, query: string(query[:min(200, len(query))]), page: min(max(1, page), 100000),
	}
}

func (l contactLocation) link(path string) string {
	q := url.Values{}
	if l.books != nil && len(l.books) == 0 {
		q.Set("filter", "1")
	}
	for _, id := range l.books {
		q.Add("book", strconv.FormatInt(id, 10))
	}
	if l.query != "" {
		q.Set("q", l.query)
	}
	if l.page > 1 {
		q.Set("page", strconv.Itoa(l.page))
	}
	if l.letter != "" {
		q.Set("letter", l.letter)
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

func contactEditorOrigin(href string, id int64) string {
	separator := "?"
	if strings.Contains(href, "?") {
		separator = "&"
	}
	return href + separator + "from=" + strconv.FormatInt(id, 10)
}

func contactPathID(r *http.Request, name string) int64 {
	id, _ := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	return max(0, id)
}

func (s *Server) handleContactsPage(w http.ResponseWriter, r *http.Request) {
	loc := contactsLocation(r)
	if isContactsFragment(r) {
		switch r.Header.Get("X-Mimux-Contacts-Search") {
		case "replace":
			w.Header().Set("HX-Replace-Url", loc.link(peoplePath))
		case "book":
			w.Header().Set("HX-Push-Url", loc.link(peoplePath))
		}
	}
	s.renderContactsView(w, r, loc, contactsScreen{})
}

func (s *Server) contactPage(mode string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := s.contacts.Get(r.Context(), contactPathID(r, "contactID"))
		if errors.Is(err, contacts.ErrNotFound) {
			s.renderContactsPage(w, r, contactsScreen{message: "This contact is no longer available.", status: http.StatusNotFound})
			return
		}
		if err != nil {
			s.handleContactsError(w, r, err)
			return
		}
		s.renderContactsPage(w, r, contactsScreen{mode: mode, selected: &c})
	}
}

func (s *Server) renderContactsPage(w http.ResponseWriter, r *http.Request, screen contactsScreen) {
	s.renderContactsView(w, r, contactsLocation(r), screen)
}

func (s *Server) renderContactsView(w http.ResponseWriter, r *http.Request, loc contactLocation, screen contactsScreen) {
	ctx := r.Context()
	mode, selected := screen.mode, screen.selected
	w.Header().Add("Vary", "HX-Request, HX-Target, HX-History-Restore-Request, X-Mimux-Contacts-Search, X-Mimux-Contacts-Chunk")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	pane := r.Method == http.MethodGet && (mode == "detail" || mode == "") &&
		r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "contacts-reading-pane" &&
		r.Header.Get("HX-History-Restore-Request") != "true"
	accounts := s.accounts()
	v := contactsPageView{
		Mode: mode, Error: screen.message, Notice: screen.notice,
		contactDetailsView: contactDetailsView{ListURL: loc.link(peoplePath), AllowCompose: len(accounts) > 0},
		NewURL:             loc.link(peoplePath + "/new"),
		ImportURL:          loc.link(peoplePath + "/import"),
	}
	if pane && selected == nil {
		if screen.status != 0 {
			http.Error(w, screen.message, screen.status)
			return
		}
		w.Header().Set("X-Mimux-Contacts-Fragment", "true")
		s.renderPartial(w, "contacts_reading_pane", v)
		return
	}
	var previous contacts.Contact
	if mode == "new" || mode == "import" {
		id, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
		if id > 0 {
			var err error
			previous, err = s.contacts.Get(ctx, id)
			if err != nil && !errors.Is(err, contacts.ErrNotFound) {
				s.handleContactsError(w, r, err)
				return
			}
		}
	}
	books, err := s.contacts.Books(ctx)
	if err != nil {
		s.handleContactsError(w, r, err)
		return
	}
	nameFormat := s.contactsNameFormat()
	var singleBookID int64
	if len(loc.books) == 1 {
		singleBookID = loc.books[0]
	}
	bookScope := contactLocation{books: loc.books}
	v.BookID, v.BookIDs, v.BookScope, v.BooksFiltered = singleBookID, loc.books, bookScope.link(""), loc.books != nil
	v.BookLabels = make(map[int64]contactBookLabel, len(books))
	v.SaveURL, v.ClearURL = v.ListURL, bookScope.link(peoplePath)
	v.WorkspaceSync = s.workspaceSyncStatus(ctx, "people")
	v.BookGroups = contactBookGroups(books, v.WorkspaceSync.Accounts, accounts, loc)
	writable := make(map[int64]bool, len(books))
	for _, group := range v.BookGroups {
		for _, book := range group.Books {
			v.BookLabels[book.ID] = contactBookLabel{book.Name, group.Origin}
		}
	}
	if previous.ID > 0 {
		path := peoplePath + "/" + strconv.FormatInt(previous.ID, 10)
		v.Backdrop = &contactDetailsView{
			Contact: previous, AllowCompose: v.AllowCompose, ListURL: v.ListURL,
			EditURL: loc.link(path + "/edit"), DeleteURL: loc.link(path + "/delete"), ExportURL: path + "/export",
			AvatarURL:   contactAvatarURL(previous),
			DisplayName: previous.DisplayName(nameFormat),
		}
		v.SelectedID = previous.ID
		v.ListURL = loc.link(path)
		v.SaveURL = contactEditorOrigin(v.SaveURL, previous.ID)
		v.ImportURL = contactEditorOrigin(v.ImportURL, previous.ID)
	}
	for _, b := range books {
		if b.ID == singleBookID {
			v.SelectedBook = b
		}
		writable[b.ID] = b.Writable
		if b.CanAddContacts() {
			v.WritableBooks = append(v.WritableBooks, b)
		}
		if selected != nil && b.ID == selected.BookID {
			v.ContactBook = b
			v.BookLabel = v.BookLabels[b.ID]
		}
		if v.Backdrop != nil && b.ID == previous.BookID {
			v.Backdrop.ContactBook = b
			v.Backdrop.BookLabel = v.BookLabels[b.ID]
		}
	}
	if selected != nil {
		v.Contact = *selected
		v.DisplayName = selected.DisplayName(nameFormat)
		if v.Contact.ID > 0 {
			if screen.message == "" {
				v.AvatarURL = contactAvatarURL(v.Contact)
			}
			v.SelectedID = v.Contact.ID
			path := peoplePath + "/" + strconv.FormatInt(v.Contact.ID, 10)
			if mode == "edit" || mode == "delete" {
				v.ListURL = loc.link(path)
			}
			v.EditURL, v.DeleteURL, v.SaveURL = loc.link(path+"/edit"), loc.link(path+"/delete"), loc.link(path+"/edit")
			v.ExportURL = path + "/export"
			if mode == "detail" {
				v.NewURL = contactEditorOrigin(v.NewURL, v.Contact.ID)
				v.ImportURL = contactEditorOrigin(v.ImportURL, v.Contact.ID)
			}
		}
	}
	if (mode == "new" || mode == "import") && v.Contact.BookID == 0 && loc.books != nil && v.SelectedBook.CanAddContacts() {
		v.Contact.BookID = singleBookID
	}
	if pane {
		w.Header().Set("X-Mimux-Contacts-Fragment", "true")
		s.renderPartial(w, "contacts_reading_pane", v)
		return
	}
	offset := (loc.page - 1) * contactsPageSize
	directory, err := s.contacts.Directory(ctx, loc.books, loc.query, nameFormat, offset, contactsPageSize)
	if err != nil {
		s.handleContactsError(w, r, err)
		return
	}
	v.CSRF, v.Query, v.Page = auth.EnsureCSRF(w, r, s.secure), loc.query, loc.page
	v.DirectoryVersion = directory.Version
	if v.Notice == "" {
		switch r.URL.Query().Get("result") {
		case "saved":
			v.Notice = "Contact saved."
		case "deleted":
			v.Notice = "Contact deleted."
		case "imported":
			count, _ := strconv.Atoi(r.URL.Query().Get("count"))
			skipped, _ := strconv.Atoi(r.URL.Query().Get("skipped"))
			v.Notice = contactsImportNotice(max(0, count), skipped)
		}
	}
	if directory.HasNext {
		next := loc
		next.page++
		v.NextURL = next.link(peoplePath)
	}
	if loc.page > 1 {
		prev := loc
		prev.page--
		v.PrevURL = prev.link(peoplePath)
	}
	for i, c := range directory.Entries {
		letter := contactLetterFor(c.Letter)
		if len(v.Sections) == 0 || v.Sections[len(v.Sections)-1].Letter.ID != letter.ID {
			v.Sections = append(v.Sections, contactSection{Letter: letter, Start: directory.LetterOffsets[c.Letter] == offset+i})
			if r.URL.Query().Get("letter") == letter.ID {
				v.JumpLetter = letter.ID
			}
		}
		section := &v.Sections[len(v.Sections)-1]
		path := peoplePath + "/" + strconv.FormatInt(c.ID, 10)
		row := contactRow{DirectoryEntry: c, URL: loc.link(path), AvatarURL: contactAvatarURL(c.Contact), ExportURL: path + "/export"}
		if writable[c.BookID] {
			row.EditURL, row.DeleteURL = loc.link(path+"/edit"), loc.link(path+"/delete")
		}
		section.Rows = append(section.Rows, row)
	}
	if r.Method == http.MethodGet && r.URL.Path == peoplePath && r.Header.Get("X-Mimux-Contacts-Chunk") == "true" {
		w.Header().Set("X-Mimux-Contacts-Chunk", "true")
		s.renderPartial(w, "contacts_list_chunk", v)
		return
	}
	for _, key := range contacts.DirectoryLetters {
		letter := contactLetterFor(string(key))
		if index, ok := directory.LetterOffsets[string(key)]; ok {
			page := index/contactsPageSize + 1
			letter.OnPage = page == loc.page
			letter.URL = "#contact-letter-" + letter.ID
			if !letter.OnPage {
				target := contactLocation{books: loc.books, query: loc.query, page: page, letter: letter.ID}
				letter.URL = target.link(peoplePath) + letter.URL
			}
		}
		v.Letters = append(v.Letters, letter)
	}
	fragment := isContactsFragment(r)
	if fragment {
		w.Header().Set("X-Mimux-Contacts-Fragment", "true")
	}
	if screen.status != 0 && screen.status != http.StatusOK {
		w.WriteHeader(screen.status)
	}
	if fragment {
		s.renderPartial(w, "contacts_workspace", v)
		return
	}
	s.renderRequest(w, r, "people", map[string]any{
		"CSRF": v.CSRF, "Workspace": "people", "Contacts": v,
		"WorkspaceSync": v.WorkspaceSync,
	})
}

func isContactsFragment(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "contacts-workspace" &&
		r.Header.Get("HX-History-Restore-Request") != "true"
}

func contactsImportNotice(count, skipped int) string {
	notice := fmt.Sprintf("Imported %d contacts.", count)
	if skipped > 0 {
		notice += fmt.Sprintf(" Skipped %d already in the address book.", skipped)
	}
	return notice
}

func (s *Server) handleContactsImport(w http.ResponseWriter, r *http.Request) {
	file, _, err := r.FormFile("vcard")
	if err != nil {
		s.renderContactsPage(w, r, contactsScreen{
			mode: "import", message: "Choose a vCard file to import.", status: http.StatusBadRequest,
		})
		return
	}
	defer func() { _ = file.Close() }()
	bookID, _ := strconv.ParseInt(r.PostFormValue("book_id"), 10, 64)
	if bookID <= 0 {
		s.renderContactsPage(w, r, contactsScreen{mode: "import", message: "Choose a writable CardDAV address book.", status: http.StatusBadRequest})
		return
	}
	count, skipped, err := s.contacts.Import(r.Context(), bookID, file)
	if err != nil {
		message, status := contactMutationError(err)
		if count > 0 || skipped > 0 {
			message = contactsImportNotice(count, skipped) + " " + message
		}
		destination := contacts.Contact{BookID: bookID}
		s.renderContactsPage(w, r, contactsScreen{mode: "import", selected: &destination, message: message, status: status})
		return
	}
	if isContactsFragment(r) {
		loc := contactLocation{books: []int64{bookID}, page: 1}
		w.Header().Set("HX-Replace-Url", loc.link(peoplePath))
		s.renderContactsView(w, r, loc, contactsScreen{notice: contactsImportNotice(count, skipped)})
		return
	}
	params := url.Values{
		"book": {strconv.FormatInt(bookID, 10)}, "result": {"imported"},
		"count": {strconv.Itoa(count)}, "skipped": {strconv.Itoa(skipped)},
	}
	http.Redirect(w, r, peoplePath+"?"+params.Encode(), http.StatusSeeOther)
}

func (s *Server) handleContactExport(w http.ResponseWriter, r *http.Request) {
	raw, err := s.contacts.ExportContact(r.Context(), contactPathID(r, "contactID"))
	if err != nil {
		s.handleContactsError(w, r, err)
		return
	}
	downloadWorkspaceFile(w, "text/vcard", "contact.vcf", raw)
}

func (s *Server) handleLocalBookExport(w http.ResponseWriter, r *http.Request) {
	raw, err := s.contacts.ExportLocalBook(r.Context(), contactPathID(r, "bookID"))
	if err != nil {
		s.handleContactsError(w, r, err)
		return
	}
	downloadWorkspaceFile(w, "text/vcard", "contacts.vcf", raw)
}

func downloadWorkspaceFile(w http.ResponseWriter, mediaType, filename, raw string) {
	w.Header().Set("Content-Type", mediaType+"; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, raw)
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
		s.renderContactsPage(w, r, contactsScreen{mode: mode, selected: &form, message: message, status: status})
		return
	}
	target := contactsLocation(r).link(peoplePath + "/" + strconv.FormatInt(saved.ID, 10))
	if isContactsFragment(r) {
		w.Header().Set("HX-Replace-Url", target)
		s.renderContactsPage(w, r, contactsScreen{mode: "detail", selected: &saved, notice: "Contact saved."})
		return
	}
	contactRedirect(w, r, target, "saved")
}

func (s *Server) handleContactDelete(w http.ResponseWriter, r *http.Request) {
	id := contactPathID(r, "contactID")
	c, err := s.contacts.Get(r.Context(), id)
	if errors.Is(err, contacts.ErrNotFound) {
		s.renderContactsPage(w, r, contactsScreen{message: "This contact is no longer available.", status: http.StatusNotFound})
		return
	}
	if err != nil {
		s.handleContactsError(w, r, err)
		return
	}
	revision, _ := strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
	if err := s.contacts.DeleteRevision(r.Context(), id, revision); err != nil {
		if errors.Is(err, contacts.ErrConflict) {
			c.Revision = revision
		}
		message, status := contactMutationError(err)
		s.renderContactsPage(w, r, contactsScreen{mode: "delete", selected: &c, message: message, status: status})
		return
	}
	target := contactsLocation(r).link(peoplePath)
	if isContactsFragment(r) {
		w.Header().Set("HX-Replace-Url", target)
		s.renderContactsPage(w, r, contactsScreen{notice: "Contact deleted."})
		return
	}
	contactRedirect(w, r, target, "deleted")
}

func contactMutationError(err error) (string, int) {
	switch {
	case errors.Is(err, contacts.ErrInvalid):
		return strings.TrimPrefix(err.Error(), contacts.ErrInvalid.Error()+": "), http.StatusBadRequest
	case errors.Is(err, contacts.ErrNoWritableBook):
		return "Connect a writable CardDAV address book to add contacts.", http.StatusForbidden
	case errors.Is(err, contacts.ErrReadOnly):
		return "This address book is read-only.", http.StatusForbidden
	case errors.Is(err, contacts.ErrConflict):
		return "This contact changed. Reopen it before trying again.", http.StatusConflict
	case errors.Is(err, contacts.ErrVersionUnavailable):
		return "The CardDAV provider didn’t supply a version for this contact. Sync the address book and try again.", http.StatusBadGateway
	case errors.Is(err, contacts.ErrNotFound):
		return "This contact or address book is no longer available.", http.StatusNotFound
	case errors.Is(err, contacts.ErrMailCredentials):
		return contacts.MailCredentialsHelp, http.StatusBadGateway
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
