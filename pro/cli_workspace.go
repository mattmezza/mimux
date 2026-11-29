//go:build pro

// SPDX-License-Identifier: LicenseRef-Elastic-2.0

package pro

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mattmezza/mimux/internal/calendar"
	"github.com/mattmezza/mimux/internal/contacts"
)

const calendarEventPath = "/api/v1/calendar/events"
const calendarInvitationsPath = "/api/v1/calendar/invitations"
const calendarMailPath = "/api/v1/messages"
const peoplePath = "/api/v1/people"

func calendarSubverbs() []string {
	return []string{"calendars", "list", "pending", "show", "show-invitation", "create", "edit", "remove", "invite", "rsvp", "message-rsvp", "copy"}
}

func peopleSubverbs() []string {
	return []string{"books", "list", "search", "show", "create", "edit", "remove"}
}

func cliWorkspaceHelp(c *cliClient, group string, args, verbs []string) (bool, error) {
	if len(args) == 0 {
		return false, usageError{"choose a subcommand: " + strings.Join(verbs, ", ")}
	}
	switch args[0] {
	case "help", "-h", "-help", "--help":
		c.printf("usage: mimux mail %s <%s> [flags]\n", group, strings.Join(verbs, "|"))
		c.printf("Use `mimux mail %s <subcommand> -help` for command flags. Create and edit read a JSON object from stdin or -file.\n", group)
		return true, nil
	}
	return false, nil
}

func cliCalendar(c *cliClient, args []string) error {
	if help, err := cliWorkspaceHelp(c, "calendar", args, calendarSubverbs()); help || err != nil {
		return err
	}
	verb, args := args[0], args[1:]
	fs := c.flags("calendar " + verb)
	var from, to, file, note, occurrence string
	var calendarID, revision int64
	var notify bool
	switch verb {
	case "list":
		fs.StringVar(&from, "from", "", "start timestamp (RFC3339, default now)")
		fs.StringVar(&to, "to", "", "end timestamp (RFC3339, default 30 days after start)")
		fs.Int64Var(&calendarID, "calendar", 0, "restrict to this calendar ID")
	case "create", "edit":
		fs.StringVar(&file, "file", "-", "JSON event object from a file or - for stdin")
	case "remove":
		fs.Int64Var(&revision, "revision", 0, "require this event revision")
		fs.BoolVar(&notify, "notify", false, "send cancellation to the guests")
	case "copy":
		fs.Int64Var(&calendarID, "calendar", 0, "destination ID (default mailbox calendar)")
	case "rsvp", "message-rsvp":
		fs.StringVar(&note, "note", "", "optional message to the organizer for email-delivered replies")
	case "calendars", "pending", "show", "show-invitation", "invite":
	default:
		return usageError{"unknown calendar subcommand " + verb}
	}
	switch verb {
	case "show", "show-invitation", "invite", "remove", "rsvp", "message-rsvp":
		fs.StringVar(&occurrence, "occurrence", "", "original occurrence key, omitted for the series")
	}
	rest, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	switch verb {
	case "calendars":
		return cliWorkspaceList[calendar.Calendar](c, rest, "/api/v1/calendars", "ID\tNAME\tKIND\tWRITABLE", func(x calendar.Calendar) string {
			return fmt.Sprintf("%d\t%s\t%s\t%t", x.ID, oneLine(x.Name), x.Kind, x.Writable)
		})
	case "pending":
		return cliWorkspaceList[workspacePendingInvitation](c, rest, calendarInvitationsPath, "MESSAGE ID\tSTART\tTITLE\tORGANIZER\tCALENDAR", func(x workspacePendingInvitation) string {
			return fmt.Sprintf("%d\t%s\t%s\t%s\t%d", x.MessageID, calendarCLIStart(x.Start, x.AllDay), oneLine(x.Title), oneLine(x.Organizer), x.CalendarID)
		})
	case "list":
		q := url.Values{}
		setWorkspaceQuery(q, "from", from)
		setWorkspaceQuery(q, "to", to)
		setWorkspaceID(q, "calendar_id", calendarID)
		return cliWorkspaceList[calendar.Event](c, rest, calendarEventPath+"?"+q.Encode(), "ID\tSTART\tTITLE\tCALENDAR\tOCCURRENCE", func(x calendar.Event) string {
			return fmt.Sprintf("%d\t%s\t%s\t%d\t%s", x.ID, calendarCLIStart(x.Start, x.AllDay), oneLine(x.Title), x.CalendarID, x.Occurrence)
		})
	case "create", "edit":
		return cliWorkspaceSave[workspaceEventInput](c, rest, calendarEventPath, file, verb == "edit")
	case "remove":
		id, err := workspaceOneID(rest)
		if err != nil {
			return err
		}
		q := url.Values{}
		setWorkspaceID(q, "revision", revision)
		setWorkspaceQuery(q, "occurrence", occurrence)
		if notify {
			q.Set("notify", "true")
		}
		return cliWorkspaceObject(c, http.MethodDelete, workspaceCLIPath(calendarEventPath, id)+"?"+q.Encode(), nil)
	case "rsvp", "message-rsvp":
		if len(rest) != 2 {
			return usageError{"expected <id> <accepted|tentative|declined>"}
		}
		id, err := workspaceOneID(rest[:1])
		if err != nil {
			return err
		}
		path := workspaceCLIPath(calendarEventPath, id) + "/rsvp"
		if verb == "message-rsvp" {
			path = workspaceCLIPath(calendarMailPath, id) + "/calendar-rsvp"
		}
		return cliWorkspaceObject(c, http.MethodPost, path, workspaceRSVP{Response: rest[1], Note: note, Occurrence: occurrence})
	default:
		id, err := workspaceOneID(rest)
		if err != nil {
			return err
		}
		path := workspaceCLIPath(calendarEventPath, id)
		query := ""
		if occurrence != "" {
			query = "?" + url.Values{"occurrence": {occurrence}}.Encode()
		}
		switch verb {
		case "copy":
			return cliWorkspaceObject(c, http.MethodPost, workspaceCLIPath(calendarMailPath, id)+"/calendar-copy", workspaceCopy{CalendarID: calendarID})
		case "show-invitation":
			return cliWorkspaceObject(c, http.MethodGet, workspaceCLIPath(calendarMailPath, id)+"/calendar-invitation"+query, nil)
		case "invite":
			return cliWorkspaceObject(c, http.MethodPost, path+"/invitations"+query, nil)
		default:
			return cliWorkspaceObject(c, http.MethodGet, path+query, nil)
		}
	}
}

func calendarCLIStart(start time.Time, allDay bool) string {
	if allDay {
		return start.Format(time.DateOnly)
	}
	return start.Format(time.RFC3339)
}

func cliPeople(c *cliClient, args []string) error {
	return cliPeopleCommand(c, args, "people", peoplePath)
}

func cliContactsAlias(c *cliClient, args []string) error {
	return cliPeopleCommand(c, args, "contacts", "/api/v1/contacts")
}

func cliPeopleCommand(c *cliClient, args []string, command, basePath string) error {
	if help, err := cliWorkspaceHelp(c, command, args, peopleSubverbs()); help || err != nil {
		return err
	}
	verb, args := args[0], args[1:]
	fs := c.flags(command + " " + verb)
	var cursor, file string
	var bookID, revision int64
	var limit int
	switch verb {
	case "list", "search":
		fs.StringVar(&cursor, "cursor", "", "next_cursor of the previous page")
		fs.Int64Var(&bookID, "book", 0, "restrict to this address book ID")
		fs.IntVar(&limit, "limit", 100, "page size, up to 200")
	case "create", "edit":
		fs.StringVar(&file, "file", "-", "JSON contact object from a file or - for stdin")
	case "remove":
		fs.Int64Var(&revision, "revision", 0, "require this contact revision")
	case "books", "show":
	default:
		return usageError{"unknown " + command + " subcommand " + verb}
	}
	rest, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	switch verb {
	case "books":
		return cliWorkspaceList[contacts.Book](c, rest, "/api/v1/address-books", "ID\tNAME\tKIND\tWRITABLE", func(x contacts.Book) string {
			return fmt.Sprintf("%d\t%s\t%s\t%t", x.ID, oneLine(x.Name), x.Kind, x.Writable)
		})
	case "list", "search":
		query := ""
		if verb == "search" {
			query = strings.TrimSpace(strings.Join(rest, " "))
			if query == "" {
				return usageError{"enter a search query"}
			}
			rest = nil
		}
		q := url.Values{}
		setWorkspaceQuery(q, "q", query)
		setWorkspaceQuery(q, "cursor", cursor)
		setWorkspaceID(q, "book_id", bookID)
		setWorkspaceID(q, "limit", int64(limit))
		return cliWorkspaceList[contacts.Contact](c, rest, basePath+"?"+q.Encode(), "ID\tNAME\tEMAILS\tBOOK", func(x contacts.Contact) string {
			return fmt.Sprintf("%d\t%s\t%s\t%d", x.ID, oneLine(x.Name), oneLine(strings.Join(x.Emails, ", ")), x.BookID)
		})
	case "create", "edit":
		return cliWorkspaceSave[workspaceContactInput](c, rest, basePath, file, verb == "edit")
	default:
		id, err := workspaceOneID(rest)
		if err != nil {
			return err
		}
		path := workspaceCLIPath(basePath, id)
		if verb == "remove" {
			q := url.Values{}
			setWorkspaceID(q, "revision", revision)
			return cliWorkspaceObject(c, http.MethodDelete, path+"?"+q.Encode(), nil)
		}
		return cliWorkspaceObject(c, http.MethodGet, path, nil)
	}
}

func workspaceOneID(args []string) (int64, error) {
	if len(args) != 1 {
		return 0, usageError{"expected one resource ID"}
	}
	id, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || id <= 0 {
		return 0, usageError{"resource ID must be a positive integer"}
	}
	return id, nil
}

func workspaceCLIPath(base string, id int64) string {
	return base + "/" + strconv.FormatInt(id, 10)
}

func setWorkspaceQuery(q url.Values, key, value string) {
	if value != "" {
		q.Set(key, value)
	}
}

func setWorkspaceID(q url.Values, key string, value int64) {
	if value != 0 {
		q.Set(key, strconv.FormatInt(value, 10))
	}
}

func cliWorkspaceList[T any](c *cliClient, rest []string, path, heading string, row func(T) string) error {
	if len(rest) != 0 {
		return usageError{"unexpected arguments"}
	}
	raw, err := c.get(path)
	if err != nil {
		return err
	}
	var result workspaceList[T]
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	c.emit(raw, func() {
		table := c.tab()
		_, _ = fmt.Fprintln(table, heading)
		for _, item := range result.Data {
			_, _ = fmt.Fprintln(table, row(item))
		}
		_ = table.Flush()
		if result.Next != "" {
			c.printf("Next cursor %s\n", result.Next)
		}
	})
	return nil
}

func cliWorkspaceObject(c *cliClient, method, path string, body any) error {
	raw, err := c.do(method, path, body)
	if err != nil {
		return err
	}
	c.emit(raw, func() {
		var pretty strings.Builder
		payload := raw
		enc := json.NewEncoder(&pretty)
		enc.SetIndent("", "  ")
		if err := enc.Encode(payload); err == nil {
			c.printf("%s", pretty.String())
		}
	})
	return nil
}

func cliWorkspaceSave[T any](c *cliClient, rest []string, path, file string, editing bool) error {
	method := http.MethodPost
	if editing {
		id, err := workspaceOneID(rest)
		if err != nil {
			return err
		}
		path, method = workspaceCLIPath(path, id), http.MethodPut
	} else if len(rest) != 0 {
		return usageError{"unexpected arguments"}
	}
	input := c.in
	if file != "-" {
		f, err := os.Open(file) // #nosec G304 -- file chosen explicitly by the CLI user
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		input = f
	}
	dec := json.NewDecoder(io.LimitReader(input, 32<<20))
	dec.DisallowUnknownFields()
	var payload T
	if err := dec.Decode(&payload); err != nil {
		return fmt.Errorf("read JSON object: %w", err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return usageError{"expected one JSON object"}
	}
	return cliWorkspaceObject(c, method, path, payload)
}
