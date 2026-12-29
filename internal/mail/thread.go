// SPDX-License-Identifier: AGPL-3.0-only
package mail

import (
	"fmt"
	"hash/fnv"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mattmezza/mimux/internal/store"
)

// Thread is a group of messages that form one conversation, ordered oldest
// first (newest last, per the reading-view spec).
type Thread struct {
	Messages     []store.Message
	Subject      string
	Participants []string
	Count        int
	Latest       time.Time
	Unread       bool
	Starred      bool
	AllStarred   bool
	// Total is the conversation's size across all folders,
	// set by the list handler only; 0 means "not known here".
	Total int
	// MemberLocations changes when members move or their cached rows change.
	MemberLocations string
}

// Size is what the UI shows as the conversation's message count: the whole
// conversation when the caller filled Total in, else just this Thread's members
// (Count keeps meaning "messages in this Thread struct").
func (t Thread) Size() int {
	if t.Total > 0 {
		return t.Total
	}
	return t.Count
}

// Latest message in the thread (the one a reply targets).
func (t Thread) LatestMessage() store.Message { return t.Messages[len(t.Messages)-1] }

// RootID is the thread's stable list key: the id of its latest message.
func (t Thread) RootID() int64 { return t.Messages[len(t.Messages)-1].ID }

// BuildThreads groups a folder's messages into conversations using JWZ
// threading over References/In-Reply-To. Messages that carry no threading
// headers stand alone — same as gmail.com. Messages carrying a Gmail thread id
// (X-GM-THRID) are grouped strictly by it. Pure and in-memory: no I/O, no
// schema dependency beyond the message rows passed in.
func BuildThreads(msgs []store.Message) []Thread {
	var jwzMsgs []store.Message
	byThrid := map[string][]store.Message{}
	var thridOrder []string
	for _, m := range msgs {
		if m.GmThrID != "" {
			// X-GM-THRID is only unique within one mailbox: scope it by account
			// so two accounts' thread ids can never collide in the unified view.
			key := m.Account + "\x00" + m.GmThrID
			if _, ok := byThrid[key]; !ok {
				thridOrder = append(thridOrder, key)
			}
			byThrid[key] = append(byThrid[key], m)
		} else {
			jwzMsgs = append(jwzMsgs, m)
		}
	}

	var threads []Thread
	for _, id := range thridOrder {
		threads = append(threads, makeThread(byThrid[id]))
	}
	threads = append(threads, jwzThreads(jwzMsgs)...)
	threads = mergeInvitationThreads(threads)

	sort.SliceStable(threads, func(i, j int) bool {
		if threads[i].Latest.Equal(threads[j].Latest) {
			return threads[i].RootID() > threads[j].RootID()
		}
		return threads[i].Latest.After(threads[j].Latest)
	})
	return threads
}

// iTIP updates often arrive without References. Merge their existing mail
// threads by the calendar index's scoped meeting key.
func mergeInvitationThreads(threads []Thread) []Thread {
	parent := make([]int, len(threads))
	for i := range parent {
		parent[i] = i
	}
	var root func(int) int
	root = func(i int) int {
		if parent[i] != i {
			parent[i] = root(parent[i])
		}
		return parent[i]
	}
	first := map[store.CalendarThreadKey]int{}
	merged := false
	for i, group := range threads {
		for _, m := range group.Messages {
			key := m.CalendarThread
			if key.UID == "" {
				continue
			}
			if j, present := first[key]; present {
				if a, b := root(i), root(j); a != b {
					parent[a] = b
					merged = true
				}
			} else {
				first[key] = i
			}
		}
	}
	if !merged {
		return threads
	}
	groups := make([][]store.Message, len(threads))
	for i, group := range threads {
		j := root(i)
		groups[j] = append(groups[j], group.Messages...)
	}
	out := threads[:0]
	for _, group := range groups {
		if len(group) != 0 {
			out = append(out, makeThread(group))
		}
	}
	return out
}

// --- JWZ container algorithm ---

type container struct {
	id       string
	msg      *store.Message
	parent   *container
	children []*container
}

func (c *container) addChild(child *container) {
	if child.parent != nil {
		child.parent.removeChild(child)
	}
	child.parent = c
	c.children = append(c.children, child)
}

func (c *container) removeChild(child *container) {
	for i, ch := range c.children {
		if ch == child {
			c.children = append(c.children[:i], c.children[i+1:]...)
			return
		}
	}
}

// hasDescendant reports whether other is c or lies in c's subtree. Used as the
// loop guard: never link two containers if it would form a cycle.
func (c *container) hasDescendant(other *container) bool {
	if c == other {
		return true
	}
	for _, ch := range c.children {
		if ch.hasDescendant(other) {
			return true
		}
	}
	return false
}

func jwzThreads(msgs []store.Message) []Thread {
	if len(msgs) == 0 {
		return nil
	}
	idTable := map[string]*container{}
	var all []*container
	synthetic := 0

	getContainer := func(rawID string) *container {
		id := strings.Trim(strings.TrimSpace(rawID), "<> ")
		if id == "" {
			return nil
		}
		c := idTable[id]
		if c == nil {
			c = &container{id: id}
			idTable[id] = c
			all = append(all, c)
		}
		return c
	}

	for i := range msgs {
		m := &msgs[i]
		mc := getContainer(m.MessageID)
		if mc == nil || mc.msg != nil {
			// Missing or duplicate Message-ID: give it its own container so two
			// unrelated messages never collapse into one.
			synthetic++
			mc = &container{id: fmt.Sprintf("\x00syn-%d", synthetic)}
			all = append(all, mc)
		}
		mc.msg = m

		// Reference chain: References is preferred; In-Reply-To only when
		// References is absent (References wins on conflict).
		refIDs := splitMsgIDs(m.Refs)
		if len(refIDs) == 0 {
			refIDs = splitMsgIDs(m.InReplyTo)
		}
		var prev *container
		for _, rid := range refIDs {
			cur := getContainer(rid)
			if cur == nil {
				continue
			}
			if prev != nil && cur.parent == nil && cur != prev && !cur.hasDescendant(prev) {
				prev.addChild(cur)
			}
			prev = cur
		}
		if prev != nil && prev != mc && !mc.hasDescendant(prev) {
			prev.addChild(mc)
		}
	}

	// Collect the root set under a virtual root, then prune empty containers.
	root := &container{id: "\x00root"}
	for _, c := range all {
		if c.parent == nil {
			root.addChild(c)
		}
	}
	pruneEmpty(root)

	// Flatten each pruned root to a flat message group.
	var groups [][]store.Message
	for _, c := range root.children {
		var g []store.Message
		flatten(c, &g)
		if len(g) > 0 {
			groups = append(groups, g)
		}
	}

	// No subject fallback: Message-ID/References linkage is the only signal.
	// Gmail doesn't thread header-less mail that merely shares a subject, and
	// merging on subject alone collapsed unrelated notification mail (a month of
	// "New reasons prevent pages from being indexed on site X") into one row,
	// making the list disagree with gmail.com. NOTE: exact-subject grouping
	// is what X-GM-THRID would replace anyway — see store.Message.GmThrID.
	out := make([]Thread, 0, len(groups))
	for _, g := range groups {
		out = append(out, makeThread(g))
	}
	return out
}

// pruneEmpty removes empty containers and promotes lone children, JWZ-style.
// An empty container with multiple children is kept as a grouping node.
func pruneEmpty(parent *container) {
	for _, c := range append([]*container(nil), parent.children...) {
		pruneEmpty(c)
		switch {
		case c.msg == nil && len(c.children) == 0:
			parent.removeChild(c)
		case c.msg == nil && len(c.children) == 1:
			child := c.children[0]
			c.removeChild(child)
			parent.removeChild(c)
			parent.addChild(child)
		}
	}
}

func flatten(c *container, out *[]store.Message) {
	if c.msg != nil {
		*out = append(*out, *c.msg)
	}
	for _, ch := range c.children {
		flatten(ch, out)
	}
}

// threadSubject returns the subject of the earliest message in a group.
func threadSubject(g []store.Message) string {
	earliest := g[0]
	for _, m := range g[1:] {
		if m.Date.Before(earliest.Date) {
			earliest = m
		}
	}
	return earliest.Subject
}

func makeThread(msgs []store.Message) Thread {
	sort.SliceStable(msgs, func(i, j int) bool {
		if msgs[i].Date.Equal(msgs[j].Date) {
			return msgs[i].ID < msgs[j].ID
		}
		return msgs[i].Date.Before(msgs[j].Date)
	})
	t := Thread{Messages: msgs, Count: len(msgs), Subject: threadSubject(msgs), AllStarred: true}
	seen := map[string]bool{}
	for _, m := range msgs {
		if m.Date.After(t.Latest) {
			t.Latest = m.Date
		}
		if !m.IsRead {
			t.Unread = true
		}
		if m.IsStarred {
			t.Starred = true
		} else {
			t.AllStarred = false
		}
		name := m.FromName
		if name == "" {
			name = m.FromAddress
		}
		if name != "" && !seen[name] {
			seen[name] = true
			t.Participants = append(t.Participants, name)
		}
	}
	return t
}

// ConversationSizes counts the conversations the reader will open for ids.
func (m *Manager) ConversationSizes(ids []int64) (map[int64]int, error) {
	summaries, err := m.ConversationSummaries(ids)
	if err != nil {
		return nil, err
	}
	sizes := make(map[int64]int, len(summaries))
	for id, summary := range summaries {
		sizes[id] = summary.Size
	}
	return sizes, nil
}

type ConversationSummary struct {
	Size                int
	Starred, AllStarred bool
	MemberLocations     string
}

// ConversationSummaries reports counts and star state across the whole conversation.
func (m *Manager) ConversationSummaries(ids []int64) (map[int64]ConversationSummary, error) {
	bands, err := m.st.ConversationCandidates(ids)
	if err != nil {
		return nil, err
	}
	return conversationSummaries(bands), nil
}

func (m *Manager) StarredConversationSummaries() (map[int64]ConversationSummary, error) {
	bands, err := m.st.StarredConversationCandidates()
	if err != nil {
		return nil, err
	}
	return conversationSummaries(bands), nil
}

func conversationSummaries(bands []store.ConversationBand) map[int64]ConversationSummary {
	summaries := make(map[int64]ConversationSummary)
	for _, band := range bands {
		threads, members := resolveConversationBand(band)
		groupSummaries := make([]ConversationSummary, len(threads))
		for i, thread := range threads {
			groupSummaries[i] = thread.summary()
		}
		for id, index := range members {
			summaries[id] = groupSummaries[index]
		}
	}
	return summaries
}

// Conversation returns the whole conversation containing message id, including
// Sent replies and older read members outside the list window. It returns nil
// when the message can't be placed.
func (m *Manager) Conversation(id int64) *Thread {
	group, err := m.conversationGroup(id)
	if err != nil || group == nil {
		return nil
	}
	// Use the copy that opened the conversation, including when an inbox
	// or sent copy would otherwise represent it. Row actions must target
	// the copy in the folder the user selected.
	for _, seed := range group.members {
		if seed.ID != id || seed.MessageID == "" {
			continue
		}
		for i, msg := range group.visible {
			if msg.MessageID == seed.MessageID {
				group.visible[i].ID = seed.ID
				break
			}
		}
		break
	}
	msgs, err := m.st.LoadConversationMessages(group.visible)
	if err != nil || len(msgs) == 0 {
		return nil
	}
	t := makeThread(msgs)
	summary := group.summary()
	t.Starred, t.AllStarred = summary.Starred, summary.AllStarred
	t.MemberLocations = summary.MemberLocations
	return &t
}

// ConversationMembers returns every physical copy belonging to the same
// conversation as the reader, including copies collapsed in the reading pane.
func (m *Manager) ConversationMembers(id int64) ([]store.Message, error) {
	group, err := m.conversationGroup(id)
	if err != nil || group == nil {
		return nil, err
	}
	return group.members, nil
}

func (m *Manager) conversationGroup(id int64) (*conversationGroup, error) {
	bands, err := m.st.ConversationCandidates([]int64{id})
	if err != nil || len(bands) == 0 {
		return nil, err
	}
	threads, members := resolveConversationBand(bands[0])
	index, ok := members[id]
	if !ok {
		return nil, nil
	}
	return &threads[index], nil
}

type conversationGroup struct {
	visible, members []store.Message
}

func (g conversationGroup) summary() ConversationSummary {
	summary := ConversationSummary{Size: len(g.visible), AllStarred: len(g.members) > 0}
	locations := fnv.New64a()
	for _, msg := range g.members {
		_, _ = fmt.Fprintf(locations, "%d:%d:%s;", msg.ID, msg.FolderID, msg.InstanceKey)
		summary.Starred = summary.Starred || msg.IsStarred
		summary.AllStarred = summary.AllStarred && msg.IsStarred
	}
	summary.MemberLocations = strconv.FormatUint(locations.Sum64(), 16)
	return summary
}

// resolveConversationBand applies final threading once for both the badge and
// reader. Keep separate mailbox deliveries in separate threads. If copies
// belong to the same thread (e.g. a reply stored in Sent and received by another
// connected account), show the preferred copy once.
func resolveConversationBand(band store.ConversationBand) ([]conversationGroup, map[int64]int) {
	threads := BuildThreads(band.Messages)
	indexes := make(map[int64]int, len(band.Messages))
	for i, t := range threads {
		for _, msg := range t.Messages {
			indexes[msg.ID] = i
		}
	}
	type copyKey struct {
		thread    int
		messageID string
	}
	seen := make(map[copyKey]bool)
	groups := make([]conversationGroup, len(threads))
	for _, msg := range band.Messages {
		i := indexes[msg.ID]
		group := &groups[i]
		group.members = append(group.members, msg)
		group.members = append(group.members, band.Copies[msg.ID]...)
		key := copyKey{i, msg.MessageID}
		if msg.MessageID != "" && seen[key] {
			continue
		}
		seen[key] = true
		group.visible = append(group.visible, msg)
	}
	members := make(map[int64]int, len(band.Members))
	for id, representative := range band.Members {
		members[id] = indexes[representative]
	}
	return groups, members
}
