//go:build pro

// SPDX-License-Identifier: LicenseRef-Elastic-2.0

package pro

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/contacts"
	"github.com/mattmezza/mimux/internal/store"
)

type workspaceID struct {
	ID int64 `json:"id"`
}

type workspaceEventID struct {
	ID         int64  `json:"id"`
	Occurrence string `json:"occurrence,omitempty" jsonschema:"original occurrence key from the event list; omit to address the series"`
}

type workspaceMessageInvitationID struct {
	MessageID  int64  `json:"message_id" jsonschema:"mail message ID from the pending invitation list or webhook"`
	Occurrence string `json:"occurrence,omitempty" jsonschema:"original occurrence key; omit to read the invitation as sent"`
}

type workspaceEditEvent struct {
	ID    int64               `json:"id"`
	Event workspaceEventInput `json:"event" jsonschema:"replacement event fields"`
}

type workspaceEditContact struct {
	ID      int64                 `json:"id"`
	Contact workspaceContactInput `json:"contact" jsonschema:"replacement contact fields"`
}

type workspaceRSVPArgs struct {
	ID int64 `json:"id" jsonschema:"calendar event or message ID, as named by the tool"`
	workspaceRSVP
}

type workspaceCopyArgs struct {
	MessageID  int64 `json:"message_id"`
	CalendarID int64 `json:"calendar_id,omitempty" jsonschema:"destination ID; omit for the mailbox default"`
}

func workspaceTool[I, O any](s *mcp.Server, name, description string, run func(context.Context, I) (O, error), aliases ...string) {
	handler := func(ctx context.Context, _ *mcp.CallToolRequest, in I) (*mcp.CallToolResult, any, error) {
		out, err := run(ctx, in)
		if err != nil {
			_, _, message := workspaceFailure(err)
			return nil, nil, errors.New(message)
		}
		return structured(out)
	}
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: description}, handler)
	for _, alias := range aliases {
		mcp.AddTool(s, &mcp.Tool{Name: alias, Description: "Legacy alias. Use " + name + ". " + description}, handler)
	}
}

func (a *api) addWorkspaceTools(s *mcp.Server, token *store.APIToken) {
	if token.HasScope(calendarRead) {
		workspaceTool(s, "list_calendars", "List calendars opted into automation and whether they can be written.", func(ctx context.Context, _ emptyArgs) (workspaceList[calendar.Calendar], error) {
			return a.workspaceCalendars(ctx)
		})
		workspaceTool(s, "list_calendar_events", "List events on opted-in calendars in an RFC3339 date range. Repeating events can have multiple dated occurrences with the same series ID.", a.workspaceEvents)
		workspaceTool(s, "get_calendar_event", "Get an event by ID from a calendar opted into automation. Pass occurrence to get one instance of a series.", func(ctx context.Context, in workspaceEventID) (calendar.Event, error) {
			return a.workspaceOccurrence(ctx, in.ID, in.Occurrence)
		})
		if token.HasScope("mail:read") {
			workspaceTool(s, "list_pending_calendar_invitations", "List indexed mailbox invitations awaiting a response on opted-in calendars. The message_id can be used with respond_to_calendar_message when its scope is available.", func(ctx context.Context, _ emptyArgs) (workspaceList[workspacePendingInvitation], error) {
				return a.workspacePendingInvitations(ctx)
			})
			workspaceTool(s, "get_calendar_message_invitation", "Read an invitation email or cancellation for an opted-in calendar. Inspect current and event.can_respond before attempting an RSVP.", func(ctx context.Context, in workspaceMessageInvitationID) (calendar.MessageInvitation, error) {
				return a.workspaceMessageInvitation(ctx, in.MessageID, in.Occurrence)
			})
		}
	}
	if token.HasScope(calendarWrite) {
		workspaceTool(s, "create_calendar_event", "Create an event on an opted-in writable calendar. Set notify=true to send invitations if the token also has calendar:invite.", func(ctx context.Context, in workspaceEventInput) (calendar.Event, error) {
			return a.workspaceSaveEvent(ctx, token, 0, in)
		})
		workspaceTool(s, "update_calendar_event", "Replace the title, time and other editable event fields. For series IDs this edits the series. Use revision from get_calendar_event to detect concurrent edits. Send guest updates with notify=true and calendar:invite.", func(ctx context.Context, in workspaceEditEvent) (calendar.Event, error) {
			if in.ID <= 0 {
				return calendar.Event{}, calendar.ErrNotFound
			}
			return a.workspaceSaveEvent(ctx, token, in.ID, in.Event)
		})
		workspaceTool(s, "delete_calendar_event", "Delete an event or series from an opted-in calendar. Send guest cancellation with notify=true and calendar:invite.", func(ctx context.Context, in workspaceEventDelete) (workspaceDeleted, error) {
			return a.workspaceDeleteEvent(ctx, token, in)
		})
		if token.HasScope("mail:read") {
			workspaceTool(s, "copy_message_event", "Add a personal copy of an email invitation to an opted-in writable calendar without messaging the organizer.", func(ctx context.Context, in workspaceCopyArgs) (calendar.Event, error) {
				return a.workspaceCopyMessage(ctx, in.MessageID, workspaceCopy{CalendarID: in.CalendarID})
			})
		}
		if token.HasScope(calendarInvite) {
			workspaceTool(s, "send_calendar_invitations", "Send invitations or an update to the guests on a saved event or occurrence.", func(ctx context.Context, in workspaceEventID) (calendar.Event, error) {
				return a.workspaceInvite(ctx, in.ID, in.Occurrence)
			})
		}
	}
	if token.HasScope(calendarRSVP) {
		workspaceTool(s, "respond_to_calendar_event", "Accept, tentatively accept, or decline an event on an opted-in calendar and send the RSVP to its organizer.", func(ctx context.Context, in workspaceRSVPArgs) (calendar.Event, error) {
			return a.workspaceRespond(ctx, in.ID, in.workspaceRSVP)
		})
		if token.HasScope("mail:read") {
			workspaceTool(s, "respond_to_calendar_message", "Accept, tentatively accept, or decline an email invitation. Uses the matching opted-in calendar or the opted-in mailbox default.", func(ctx context.Context, in workspaceRSVPArgs) (calendar.Event, error) {
				return a.workspaceRespondToMessage(ctx, in.ID, in.workspaceRSVP)
			})
		}
	}
	if token.HasScope(peopleRead) {
		workspaceTool(s, "list_address_books", "List address books opted into automation and whether they are writable.", func(ctx context.Context, _ emptyArgs) (workspaceList[contacts.Book], error) {
			return a.workspaceBooks(ctx)
		})
		workspaceTool(s, "search_people", "List or search People in opted-in address books. Pass next_cursor back as cursor to keep paging.", a.workspaceContacts, "search_contacts")
		workspaceTool(s, "get_person", "Read a contact by ID from an address book opted into automation.", func(ctx context.Context, in workspaceID) (contacts.Contact, error) {
			return a.workspaceContact(ctx, in.ID)
		}, "get_contact")
	}
	if token.HasScope(peopleWrite) {
		workspaceTool(s, "create_person", "Create a contact in an opted-in writable address book.", func(ctx context.Context, in workspaceContactInput) (contacts.Contact, error) {
			return a.workspaceSaveContact(ctx, 0, in)
		}, "create_contact")
		workspaceTool(s, "update_person", "Replace the editable fields of a contact in an opted-in writable address book. Include revision to detect concurrent edits.", func(ctx context.Context, in workspaceEditContact) (contacts.Contact, error) {
			if in.ID <= 0 {
				return contacts.Contact{}, contacts.ErrNotFound
			}
			return a.workspaceSaveContact(ctx, in.ID, in.Contact)
		}, "update_contact")
		workspaceTool(s, "delete_person", "Delete a contact in an opted-in writable address book. Include revision to detect concurrent edits.", a.workspaceDeleteContact, "delete_contact")
	}
}
