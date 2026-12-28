// SPDX-License-Identifier: AGPL-3.0-only
package server

import (
	"time"

	"github.com/mattmezza/mimux/internal/mail"
	"github.com/mattmezza/mimux/internal/store"
)

// Only the fields used by the mail workspace are sent to the browser. The
// instance key and revision let it reject stale read events and bulk selections.
type messageView struct {
	ID               int64 `json:",string"`
	FolderID         int64 `json:",string"`
	Account          string
	AccountLabel     string
	InstanceKey      string
	ReadRevision     int64
	FromName         string
	FromAddress      string
	To               []string `json:",omitempty"`
	Cc               []string `json:",omitempty"`
	ReceivedAlias    string   `json:",omitempty"`
	Subject          string
	Date             time.Time
	IsRead           bool
	IsStarred        bool
	HasAttachment    bool
	StructureUnknown bool
	Snippet          string
	Labels           []string
	AvatarColor      string
	Initials         string
	Favicon          string `json:",omitempty"`
}

func viewMessage(m store.Message, detail bool) messageView {
	v := messageView{
		ID: m.ID, FolderID: m.FolderID, Account: m.Account, AccountLabel: acctLabel(m.Account),
		InstanceKey: m.InstanceKey, ReadRevision: m.ReadRevision,
		FromName: m.FromName, FromAddress: m.FromAddress, Subject: m.Subject, Date: m.Date,
		IsRead: m.IsRead, IsStarred: m.IsStarred, HasAttachment: m.HasAttachment, StructureUnknown: m.StructureUnknown,
		Snippet: m.Snippet, Labels: mail.MessageLabels(m.Labels), AvatarColor: mail.AvatarColor(m.FromAddress),
		Initials: mail.AvatarInitials(m.FromName, m.FromAddress), Favicon: mail.FaviconURL(m.FromAddress),
	}
	if detail {
		v.To = mail.SplitAddrList(m.ToAddresses)
		v.Cc = mail.SplitAddrList(m.CcAddresses)
		v.ReceivedAlias = receivedAlias(m.Account, m.ToAddresses, m.CcAddresses)
	}
	return v
}

func viewMessages(msgs []store.Message, detail bool) []messageView {
	out := make([]messageView, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, viewMessage(m, detail))
	}
	return out
}

type threadMemberView struct {
	bulkTarget
	Read     bool
	Revision int64
}

type threadListView struct {
	RootID          int64 `json:",string"`
	Subject         string
	Participants    []string
	Count           int
	Latest          time.Time
	LatestMessage   messageView
	Members         []threadMemberView
	Unread          bool
	Starred         bool
	AllStarred      bool
	MemberLocations string
	DraftLink       string `json:",omitempty"`
	Day             string
	DayLabel        string
}

func viewThreadRow(t mail.Thread) threadListView {
	members := make([]threadMemberView, 0, len(t.Messages))
	for _, m := range t.Messages {
		members = append(members, threadMemberView{
			bulkTarget: bulkTarget{ID: m.ID, FolderID: m.FolderID, Account: m.Account, Key: m.InstanceKey},
			Read:       m.IsRead, Revision: m.ReadRevision,
		})
	}
	return threadListView{
		RootID: t.RootID(), Subject: t.Subject, Participants: t.Participants, Count: t.Size(), Latest: t.Latest,
		LatestMessage: viewMessage(t.LatestMessage(), false), Members: members,
		Unread: t.Unread, Starred: t.Starred, AllStarred: t.AllStarred, MemberLocations: t.MemberLocations,
		Day: dayKey(t.Latest), DayLabel: dayLabel(t.Latest),
	}
}

type mailFolderView struct {
	ID          int64 `json:",string"`
	Account     string
	Name        string
	Label       string
	SpecialUse  string
	UnreadCount int
}

func viewFolder(f store.Folder) mailFolderView {
	return mailFolderView{ID: f.ID, Account: f.Account, Name: f.Name, Label: store.FolderLabel(f), SpecialUse: f.SpecialUse, UnreadCount: f.UnreadCount}
}

func viewFolders(folders []store.Folder) []mailFolderView {
	out := make([]mailFolderView, 0, len(folders))
	for _, f := range folders {
		out = append(out, viewFolder(f))
	}
	return out
}

type mailFolderNode struct {
	Label    string
	Folder   *mailFolderView
	Children []mailFolderNode
}

func viewFolderNodes(nodes []*store.FolderNode) []mailFolderNode {
	out := make([]mailFolderNode, 0, len(nodes))
	for _, n := range nodes {
		v := mailFolderNode{Label: n.Label, Children: viewFolderNodes(n.Children)}
		if n.Folder != nil {
			f := viewFolder(*n.Folder)
			v.Folder = &f
		}
		out = append(out, v)
	}
	return out
}
