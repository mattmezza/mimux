// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"fmt"
	"net/http"
	stdmail "net/mail"
	"strconv"
	"strings"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

type calendarReplyOptions struct {
	Senders    []calendarIdentityView
	From       string
	Calendars  []calendarSourceView
	CalendarID int64
}

func (s *Server) calendarReplyFrom(msg *store.Message, attendee string) string {
	if msg != nil {
		account, ok := s.accountByName(msg.Account)
		if ok {
			// Prefer the first exact match in To, then Cc. A missing recipient
			// header (for example, Bcc) falls back to the invited identity.
			senders := identities([]config.Account{account})
			for _, header := range []string{msg.ToAddresses, msg.CcAddresses} {
				addresses, _ := stdmail.ParseAddressList(header)
				for _, address := range addresses {
					for _, sender := range senders {
						if strings.EqualFold(sender.Address, address.Address) {
							return sender.Address
						}
					}
				}
			}
		}
	}
	return attendee
}

func (s *Server) calendarReplyOptions(r *http.Request, msg *store.Message, attendee string, sources []calendarSourceView, dst int64, preserve bool) calendarReplyOptions {
	options := calendarReplyOptions{From: s.calendarReplyFrom(msg, attendee), CalendarID: dst}
	selected := options.From
	if preserve {
		if from := r.PostFormValue("reply_from"); from != "" {
			selected = from
		}
	}
	seen := make(map[string]bool)
	for _, id := range s.calendarIdentities() {
		key := strings.ToLower(id.Address)
		if seen[key] {
			continue
		}
		seen[key] = true
		options.Senders = append(options.Senders, id)
		if strings.EqualFold(selected, id.Address) {
			options.From = id.Address
		}
	}
	requested, _ := strconv.ParseInt(r.PostFormValue("reply_calendar"), 10, 64)
	for _, source := range sources {
		if !source.Writable {
			continue
		}
		if source.ConnectionAccount != "" {
			// A disconnected or changed mailbox can leave a cached source
			// marked writable even though its credentials are no longer usable.
			current, err := s.calendar.Calendar(r.Context(), source.ID)
			if err != nil || !current.Writable {
				continue
			}
		}
		options.Calendars = append(options.Calendars, source)
		if preserve && requested == source.ID {
			options.CalendarID = source.ID
		}
	}
	return options
}

func calendarResponseOptions(r *http.Request) (calendar.ResponseOptions, error) {
	options := calendar.ResponseOptions{From: r.PostFormValue("reply_from"), Note: r.PostFormValue("note")}
	if raw := r.PostFormValue("reply_calendar"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return options, fmt.Errorf("%w: choose an available calendar", calendar.ErrInvalid)
		}
		options.CalendarID = id
	}
	return options, nil
}
