//go:build pro

// SPDX-License-Identifier: LicenseRef-Elastic-2.0

package pro

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/mattmezza/mimux/internal/contacts"
)

func (a *api) workspaceBooks(ctx context.Context) (workspaceList[contacts.Book], error) {
	result := workspaceList[contacts.Book]{Data: []contacts.Book{}}
	if a.deps.Contacts == nil {
		return result, errWorkspaceUnavailable
	}
	books, err := a.deps.Contacts.Books(ctx)
	for _, book := range books {
		if book.Automation {
			result.Data = append(result.Data, book)
		}
	}
	return result, err
}

func (a *api) workspaceBook(ctx context.Context, id int64) error {
	books, err := a.workspaceBooks(ctx)
	if err != nil {
		return err
	}
	for _, book := range books.Data {
		if book.ID == id {
			return nil
		}
	}
	return contacts.ErrNotFound
}

type workspaceContactsQuery struct {
	Query  string `json:"query,omitempty" jsonschema:"name, address, company, email, or phone search"`
	BookID int64  `json:"book_id,omitempty" jsonschema:"restrict to one address book"`
	Limit  int    `json:"limit,omitempty" jsonschema:"maximum results from 1 to 200, default 100"`
	Cursor string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous page"`
}

func (a *api) workspaceContacts(ctx context.Context, in workspaceContactsQuery) (workspaceList[contacts.Contact], error) {
	result := workspaceList[contacts.Contact]{Data: []contacts.Contact{}}
	if a.deps.Contacts == nil {
		return result, errWorkspaceUnavailable
	}
	if in.BookID != 0 {
		if err := a.workspaceBook(ctx, in.BookID); err != nil {
			return result, err
		}
	}
	if in.Limit == 0 {
		in.Limit = 100
	}
	if in.Limit < 1 || in.Limit > 200 {
		return result, fmt.Errorf("%w: limit must be between 1 and 200", contacts.ErrInvalid)
	}
	var offset int
	if in.Cursor != "" {
		var err error
		offset, err = strconv.Atoi(in.Cursor)
		if err != nil || offset < 0 || offset > int(^uint(0)>>1)-in.Limit {
			return result, fmt.Errorf("%w: invalid contact cursor", contacts.ErrInvalid)
		}
	}
	items, err := a.deps.Contacts.ListAutomationPage(ctx, in.BookID, in.Query, in.Limit+1, offset)
	if len(items) > in.Limit {
		result.Next = strconv.Itoa(offset + in.Limit)
		items = items[:in.Limit]
	}
	result.Data = items
	return result, err
}

func (a *api) workspaceContact(ctx context.Context, id int64) (contacts.Contact, error) {
	if a.deps.Contacts == nil {
		return contacts.Contact{}, errWorkspaceUnavailable
	}
	contact, err := a.deps.Contacts.Get(ctx, id)
	if err == nil {
		err = a.workspaceBook(ctx, contact.BookID)
	}
	return contact, err
}

type workspaceContactInput struct {
	BookID       int64    `json:"book_id,omitempty"`
	Revision     int64    `json:"revision,omitempty"`
	Name         string   `json:"name"`
	GivenName    string   `json:"given_name,omitempty"`
	FamilyName   string   `json:"family_name,omitempty"`
	Organization string   `json:"organization,omitempty"`
	Title        string   `json:"title,omitempty"`
	Nickname     string   `json:"nickname,omitempty"`
	Website      string   `json:"website,omitempty"`
	Birthday     string   `json:"birthday,omitempty"`
	Address      string   `json:"address,omitempty"`
	Note         string   `json:"note,omitempty"`
	Emails       []string `json:"emails,omitempty"`
	Phones       []string `json:"phones,omitempty"`
}

func (a *api) workspaceSaveContact(ctx context.Context, id int64, in workspaceContactInput) (contacts.Contact, error) {
	var current contacts.Contact
	var err error
	if id != 0 {
		current, err = a.workspaceContact(ctx, id)
		if err != nil {
			return contacts.Contact{}, err
		}
		if in.BookID != 0 && in.BookID != current.BookID {
			return contacts.Contact{}, fmt.Errorf("%w: contacts stay in their current address book", contacts.ErrInvalid)
		}
		in.BookID = current.BookID
		if in.Revision == 0 {
			in.Revision = current.Revision
		}
	} else {
		if in.BookID == 0 {
			books, err := a.workspaceBooks(ctx)
			if err != nil {
				return current, err
			}
			for _, b := range books.Data {
				if b.CanAddContacts() {
					in.BookID = b.ID
					break
				}
			}
		}
		if err := a.workspaceBook(ctx, in.BookID); err != nil {
			return current, err
		}
	}
	return a.deps.Contacts.Save(ctx, contacts.Contact{
		ID: id, UID: current.UID, BookID: in.BookID, Revision: in.Revision, Name: in.Name,
		GivenName: in.GivenName, FamilyName: in.FamilyName, Organization: in.Organization,
		Title: in.Title, Nickname: in.Nickname, Website: in.Website, Birthday: in.Birthday,
		Address: in.Address, Note: in.Note, Emails: in.Emails, Phones: in.Phones,
	})
}

type workspaceDeleteInput struct {
	ID       int64 `json:"id"`
	Revision int64 `json:"revision,omitempty"`
}

func (a *api) workspaceDeleteContact(ctx context.Context, in workspaceDeleteInput) (workspaceDeleted, error) {
	contact, err := a.workspaceContact(ctx, in.ID)
	if err != nil {
		return workspaceDeleted{}, err
	}
	if in.Revision == 0 {
		in.Revision = contact.Revision
	}
	err = a.deps.Contacts.DeleteRevision(ctx, in.ID, in.Revision)
	return workspaceDeleted{ID: in.ID, Deleted: err == nil}, err
}

func (a *api) handleWorkspaceBooks(w http.ResponseWriter, r *http.Request) {
	result, err := a.workspaceBooks(r.Context())
	workspaceReply(w, http.StatusOK, result, err)
}

func (a *api) handleWorkspaceContacts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	bookID, err := queryWorkspaceInt(q, "book_id")
	if err != nil {
		workspaceReply(w, http.StatusOK, nil, err)
		return
	}
	limit, err := queryWorkspaceInt(q, "limit")
	if err != nil || limit > 200 {
		workspaceReply(w, http.StatusOK, nil, fmt.Errorf("%w: limit must be between 1 and 200", contacts.ErrInvalid))
		return
	}
	result, err := a.workspaceContacts(r.Context(), workspaceContactsQuery{Query: q.Get("q"), BookID: bookID, Limit: int(limit), Cursor: q.Get("cursor")})
	workspaceReply(w, http.StatusOK, result, err)
}

func (a *api) handleWorkspaceContact(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		result, err := a.workspaceContact(r.Context(), id)
		workspaceReply(w, http.StatusOK, result, err)
	}
}

func (a *api) handleWorkspaceContactSave(w http.ResponseWriter, r *http.Request) {
	var in workspaceContactInput
	if !decodeJSON(w, r, &in) {
		return
	}
	var id int64
	status := http.StatusCreated
	if r.Method == http.MethodPut {
		var ok bool
		if id, ok = pathID(w, r); !ok {
			return
		}
		if id <= 0 {
			workspaceReply(w, http.StatusOK, nil, contacts.ErrNotFound)
			return
		}
		status = http.StatusOK
	}
	result, err := a.workspaceSaveContact(r.Context(), id, in)
	workspaceReply(w, status, result, err)
}

func (a *api) handleWorkspaceContactDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	revision, err := queryWorkspaceInt(r.URL.Query(), "revision")
	if err != nil {
		workspaceReply(w, http.StatusOK, nil, err)
		return
	}
	result, err := a.workspaceDeleteContact(r.Context(), workspaceDeleteInput{ID: id, Revision: revision})
	workspaceReply(w, http.StatusOK, result, err)
}
