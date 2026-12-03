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

func (options calendarReplyOptions) DisplayFrom() string {
	for _, sender := range options.Senders {
		if sender.Address == options.From {
			return sender.Address
		}
	}
	if len(options.Senders) != 0 {
		return options.Senders[0].Address
	}
	return ""
}

func (s *Server) calendarReplyFrom(msg *store.Message, attendee string) string {
	if msg == nil {
		return attendee
	}
	account, ok := s.accountByName(msg.Account)
	if !ok {
		return attendee
	}
	senders := identities([]config.Account{account})
	headers := append(s.mail.CachedDeliveryRecipients(msg.ID), msg.ToAddresses, msg.CcAddresses)
	for _, header := range headers {
		addresses, _ := stdmail.ParseAddressList(header)
		for _, address := range addresses {
			for _, sender := range senders {
				if strings.EqualFold(sender.Address, address.Address) {
					return sender.Address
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
	colors := s.store.AccountColors()
	positions := make(map[string]int)
	for _, id := range s.calendarIdentities() {
		key := strings.ToLower(id.Address)
		id.Color = store.ValidHexColor(colors[id.Account], "#6366f1")
		if index, exists := positions[key]; exists {
			// Scheduling sends from the receiving mailbox when it owns the address.
			if msg == nil || id.Account != msg.Account {
				continue
			}
			options.Senders[index] = id
		} else {
			positions[key] = len(options.Senders)
			options.Senders = append(options.Senders, id)
		}
		if strings.EqualFold(selected, id.Address) {
			options.From = id.Address
		}
	}
	requested, _ := strconv.ParseInt(r.PostFormValue("reply_calendar"), 10, 64)
	for _, source := range sources {
		if !source.CanAddEvents() {
			continue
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
	if r.PostFormValue("note_toggle") == "1" && r.PostFormValue("note_enabled") != "1" {
		options.Note = ""
	}
	if raw := r.PostFormValue("reply_calendar"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return options, fmt.Errorf("%w: choose an available calendar", calendar.ErrInvalid)
		}
		options.CalendarID = id
	}
	return options, nil
}
