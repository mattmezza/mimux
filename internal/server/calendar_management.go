// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mattmezza/mimux/internal/calendar"
)

type calendarPaletteOption struct {
	Value, Index int
	Name         string
}

type calendarCreateTarget struct {
	ID    int64
	Label string
}

type calendarProviderPage struct {
	URL, Label string
}

type calendarManagementView struct {
	Colors      []calendarPaletteOption
	CreateKey   string
	Targets     []calendarCreateTarget
	CreateLinks []calendarProviderPage
	Selected    *calendar.Calendar
	Permissions calendar.CollectionPermissions
	Unavailable bool
	Provider    calendarProviderPage
}

func (s *Server) calendarManagement(r *http.Request, sources []calendar.Calendar, accounts map[string]string) calendarManagementView {
	var view calendarManagementView
	view.CreateKey = uuid.NewString()
	for index, name := range calendar.Palette {
		view.Colors = append(view.Colors, calendarPaletteOption{index + 1, index, name})
	}
	id, _ := strconv.ParseInt(r.URL.Query().Get("manage"), 10, 64)
	seen := make(map[string]bool)
	for _, src := range sources {
		link := providerCalendarPage(src)
		if src.ID == id {
			view.Selected = &src
			view.Provider = link
		}
		if src.Kind != "caldav" {
			continue
		}
		key := src.ConnectionHost + "|" + src.ConnectionLogin
		label := src.ConnectionHost
		if src.ConnectionAccount != "" {
			label = accounts[src.ConnectionAccount]
			if label == "" {
				continue
			}
		} else if src.ConnectionLogin != "" {
			label += " · " + src.ConnectionLogin
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if link.Label == "Zoho Calendar" || link.Label == "Purelymail" || src.GoogleCalendar {
			view.CreateLinks = append(view.CreateLinks, link)
			continue
		}
		view.Targets = append(view.Targets, calendarCreateTarget{src.ID, label})
	}
	if view.Selected != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		permissions, err := s.calendar.CollectionPermissions(ctx, id)
		view.Permissions, view.Unavailable = permissions, err != nil
	}
	return view
}

func providerCalendarPage(src calendar.Calendar) calendarProviderPage {
	switch src.ConnectionHost {
	case "apidata.googleusercontent.com":
		return calendarProviderPage{"https://calendar.google.com/calendar/", "Google Calendar"}
	case "purelymail.com":
		return calendarProviderPage{"https://purelymail.com/manage/createCaldavCalendar", "Purelymail"}
	case "caldav.fastmail.com":
		return calendarProviderPage{"https://app.fastmail.com/calendar/", "Fastmail"}
	case "calendar.zoho.com", "calendar.zoho.eu", "calendar.zoho.in", "calendar.zoho.com.au", "calendar.zoho.com.cn", "calendar.zoho.jp":
		return calendarProviderPage{"https://" + src.ConnectionHost + "/", "Zoho Calendar"}
	default:
		return calendarProviderPage{}
	}
}

func (s *Server) mountCalendarManagement(r chi.Router) {
	r.Post(calendarSettingsPath+"/create", s.handleCalendarCreate)
	r.Get(calendarSettingsPath+"/{id}/export", s.handleCalendarExport)
	for _, action := range []string{"rename", "color", "share"} {
		r.Post(calendarSettingsPath+"/{id}/"+action, s.handleCalendarManage(action))
	}
}

func (s *Server) handleCalendarExport(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	data, err := s.calendar.ExportLocalCalendar(r.Context(), id)
	if err != nil {
		status, message := calendarError(err, "Couldn’t export this calendar.")
		http.Error(w, message, status)
		return
	}
	downloadWorkspaceFile(w, "text/calendar", "calendar.ics", data)
}

func (s *Server) handleCalendarCreate(w http.ResponseWriter, r *http.Request) {
	target, targetErr := strconv.ParseInt(r.PostFormValue("target"), 10, 64)
	color, colorErr := strconv.Atoi(r.PostFormValue("color"))
	if targetErr != nil || colorErr != nil {
		s.finishCalendarSettings(w, r, url.Values{"create": {"1"}}, "manage-invalid", true)
		return
	}
	src, err := s.calendar.CreateCalendar(r.Context(), target, r.PostFormValue("name"), color, r.PostFormValue("key"))
	if err != nil {
		s.finishCalendarSettings(w, r, url.Values{"create": {"1"}}, calendarManagementResult("created", err), true)
		return
	}
	s.finishCalendarSettings(w, r, url.Values{"manage": {strconv.FormatInt(src.ID, 10)}}, "created", false)
}

func (s *Server) handleCalendarManage(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
		if err != nil || id < 1 {
			s.finishCalendarSettings(w, r, nil, "manage-invalid", true)
			return
		}
		var result string
		switch action {
		case "rename":
			result = "renamed"
			err = s.calendar.RenameCalendar(r.Context(), id, r.PostFormValue("name"))
		case "color":
			result = "recolored"
			var color int
			color, err = strconv.Atoi(r.PostFormValue("color"))
			if err == nil {
				err = s.calendar.SetCalendarColor(r.Context(), id, color)
			} else {
				err = calendar.ErrInvalid
			}
		case "share":
			result = "shared"
			err = s.calendar.ShareCalendar(r.Context(), id, r.PostFormValue("address"), r.PostFormValue("access"))
		}
		s.finishCalendarSettings(w, r, url.Values{"manage": {strconv.FormatInt(id, 10)}}, calendarManagementResult(result, err), err != nil)
	}
}

func calendarManagementResult(success string, err error) string {
	switch {
	case err == nil:
		return success
	case errors.Is(err, calendar.ErrInvalid):
		return "manage-invalid"
	case errors.Is(err, calendar.ErrReadOnly), errors.Is(err, calendar.ErrNoWritableCalendar):
		return "manage-read-only"
	case errors.Is(err, calendar.ErrUnsupported):
		return "manage-unsupported"
	default:
		return "manage-error"
	}
}
