// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"net/http"
	stdmail "net/mail"
	"net/url"
	"strings"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

type calendarInviteeActions struct {
	InviteeEmails     string
	InviteeReplyURL   string
	OrganizerReplyURL string
}

func uniqueCalendarEmails(addresses []string, seen map[string]bool) []string {
	var emails []string
	for _, address := range addresses {
		mailbox, err := stdmail.ParseAddress(address)
		if err != nil {
			continue
		}
		key := strings.ToLower(mailbox.Address)
		if !seen[key] {
			seen[key] = true
			emails = append(emails, mailbox.Address)
		}
	}
	return emails
}

func inviteeReplyRecipients(senders []calendarIdentityView, organizer string, invitees []string) []string {
	seen := make(map[string]bool, len(senders))
	for _, sender := range senders {
		seen[strings.ToLower(sender.Address)] = true
	}
	return uniqueCalendarEmails(append([]string{organizer}, invitees...), seen)
}

func (s *Server) inviteeActions(organizer string, invitees []string, path string) calendarInviteeActions {
	actions := calendarInviteeActions{InviteeEmails: strings.Join(uniqueCalendarEmails(invitees, make(map[string]bool)), ", ")}
	senders := s.calendarIdentities()
	if len(senders) > 0 && len(invitees) > 0 && len(inviteeReplyRecipients(senders, organizer, invitees)) > 0 {
		actions.InviteeReplyURL = path
	}
	if len(senders) > 0 && len(inviteeReplyRecipients(senders, organizer, nil)) > 0 {
		target, err := url.Parse(path)
		if err == nil {
			query := target.Query()
			query.Set("recipient", "organizer")
			target.RawQuery = query.Encode()
			actions.OrganizerReplyURL = target.String()
		}
	}
	return actions
}

func (s *Server) handleCalendarEmailInvitees(w http.ResponseWriter, r *http.Request) {
	event, err := s.calendarEventFor(r)
	if err != nil {
		status, problem := calendarError(err, "Couldn’t load the invitees.")
		http.Error(w, problem, status)
		return
	}
	var original *store.Message
	if event.MessageID != 0 {
		original, _ = s.store.MessageByID(event.MessageID)
	}
	s.composeInviteeReply(w, r, event, original)
}

func (s *Server) handleMailEmailInvitees(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	event, err := s.calendar.InvitationOccurrence(r.Context(), msg, calendarOccurrence(r))
	if err != nil {
		status, problem := calendarError(err, "Couldn’t load the invitees.")
		http.Error(w, problem, status)
		return
	}
	s.composeInviteeReply(w, r, event, msg)
}

func (s *Server) composeInviteeReply(w http.ResponseWriter, r *http.Request, event calendar.Event, original *store.Message) {
	senders := s.calendarIdentities()
	to := inviteeReplyRecipients(senders, event.Organizer, event.Attendees)
	mode, kind := "all", "reply_all"
	organizerOnly := r.URL.Query().Get("recipient") == "organizer"
	if organizerOnly {
		to = inviteeReplyRecipients(senders, event.Organizer, nil)
		mode, kind = "reply", "reply"
	}
	if len(senders) == 0 || (!organizerOnly && len(event.Attendees) == 0) || len(to) == 0 {
		http.NotFound(w, r)
		return
	}
	prefs := s.store.GetPrefs()
	view := composeView{
		CSRF: auth.EnsureCSRF(w, r, s.secure), Accounts: s.cfg.Accounts, Kind: kind,
		Mode: prefs.ComposeMode, UndoSendDelay: prefs.UndoSendDelay, Autosave: prefs.ComposeAutosave,
		Layout: layoutForKind(prefs, kind), AutoSignature: true,
	}
	title := strings.TrimSpace(event.Title)
	if title == "" {
		title = "Untitled event"
	}
	context := "Invitation: " + title + "\nWhen: " + calendarEventTime(event, s.calendarQueryFor(r).displayLocation(), true)
	if event.Location != "" {
		context += "\nLocation: " + event.Location
	}
	if event.Description != "" && prefs.ReplyQuote != "none" {
		context += "\n\n" + event.Description
	}
	if original != nil {
		s.prefillReply(r.Context(), &view, original, mode, prefs, context)
	} else if account, ok := s.accountForAddress(event.Organizer); ok {
		view.Account, view.From = account.Name, event.Organizer
	}
	if from := s.calendarReplyFrom(original, event.InvitationAttendee); from != "" {
		if account, ok := s.accountForAddress(from); ok {
			view.Account, view.From = account.Name, from
		}
	}
	if view.From == "" {
		view.From = senders[0].Address
		if account, ok := s.accountForAddress(view.From); ok {
			view.Account = account.Name
		}
	}
	if original == nil || strings.TrimSpace(original.Subject) == "" {
		view.Subject = mail.PrefixSubject(view.Kind, title)
	}
	if view.Body == "" {
		view.Body = "\n\n" + context
		if view.Mode == "html" {
			view.Body = "<p><br></p>" + strings.ReplaceAll(htmlEsc(context), "\n", "<br>")
		}
	}
	// Reply recipients come from the event, not envelope headers that may
	// contain only a notification service or just the receiving mailbox.
	view.To, view.Cc = strings.Join(to, ", "), ""
	s.renderCompose(w, view)
}
