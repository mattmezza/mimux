// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"log/slog"
	"net/http"
	stdmail "net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mattmezza/mimux/internal/auth"
	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

func (s *Server) handleInviteForward(w http.ResponseWriter, r *http.Request) {
	msg := s.messageFromReq(w, r)
	if msg == nil {
		return
	}
	inv, err := s.mail.CalendarInvite(r.Context(), msg)
	if err != nil || inv == nil || len(inv.Events) == 0 {
		http.NotFound(w, r)
		return
	}

	hx := r.Header.Get("HX-Request") == "true"
	w.Header().Add("Vary", "HX-Request")
	view := s.buildInviteView(r, msg, auth.EnsureCSRF(w, r, s.secure), inv, false)
	view.ForwardRecipients = r.PostFormValue("recipients")
	view.ForwardNote = r.PostFormValue("note")
	if problem := s.queueInviteForward(r, msg, view); problem != "" {
		view.ForwardError = problem
		if hx {
			s.renderPartial(w, "calendar_invite_forward_fields", view)
		} else {
			if view.ForwardFrom == "" {
				view.Error = problem
			}
			s.renderRequest(w, r, "invitation", map[string]any{"CSRF": view.CSRF, "Invitation": view})
		}
		return
	}

	if hx {
		w.WriteHeader(http.StatusNoContent)
	} else {
		http.Redirect(w, r, view.ActivityURL, http.StatusSeeOther)
	}
}

func (s *Server) queueInviteForward(r *http.Request, msg *store.Message, view inviteView) string {
	if view.ForwardFrom == "" {
		return "This invitation is no longer available to forward."
	}
	if strings.TrimSpace(view.ForwardRecipients) == "" {
		return "Enter at least one email address."
	}
	if len(view.ForwardRecipients) > 4096 {
		return "The recipient list is too long."
	}
	addresses, err := stdmail.ParseAddressList(view.ForwardRecipients)
	if err != nil || len(addresses) == 0 {
		return "Enter email addresses separated by commas."
	}
	recipients := make([]string, 0, len(addresses))
	seen := make(map[string]bool, len(addresses))
	for _, address := range addresses {
		// Outgoing Mail stores and reads a comma-separated list of addresses.
		if strings.ContainsAny(address.Address, ",\r\n") {
			return "Enter email addresses separated by commas."
		}
		key := strings.ToLower(address.Address)
		if !seen[key] {
			recipients = append(recipients, address.Address)
			seen[key] = true
		}
	}
	if utf8.RuneCountInString(view.ForwardNote) > 2000 {
		return "Keep your message to 2,000 characters."
	}
	data, err := s.mail.CalendarData(r.Context(), msg)
	if view.Occurrence != "" {
		data, err = s.calendar.InvitationOccurrenceData(r.Context(), msg, view.Occurrence)
	}
	if err != nil || len(data) == 0 || len(data) > mail.MaxAttachTotal {
		return "Couldn’t attach the calendar event."
	}
	body := "Forwarded invitation: " + view.Title
	if view.When != "" {
		body += "\n" + view.When
	}
	if note := strings.TrimSpace(view.ForwardNote); note != "" {
		body = note + "\n\n" + body
	}
	subject := msg.Subject
	if strings.TrimSpace(subject) == "" {
		subject = view.Title
	}
	queued := &store.Outbox{
		Account: msg.Account, From: view.ForwardFrom, To: strings.Join(recipients, ", "),
		Subject: mail.PrefixSubject("forward", subject), Body: body, Mode: "plain",
		// Send the source as an importable calendar attachment. Preserve its
		// organizer and attendees without issuing a new scheduling request.
		Attachments: []store.OutAttachment{{Filename: "invitation.ics", ContentType: "text/calendar", Data: data}},
		SendAt:      time.Now().Add(time.Duration(s.store.GetPrefs().UndoSendDelay) * time.Second).UTC(),
	}
	if err := s.store.EnqueueOutbox(queued); err != nil {
		slog.Error("queue invitation forward", "message", msg.ID, "err", err)
		return "Couldn’t queue your forward. Try again."
	}
	return ""
}
