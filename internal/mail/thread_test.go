// SPDX-License-Identifier: AGPL-3.0-only
package mail

import (
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mattmezza/mimux/internal/config"
	"github.com/mattmezza/mimux/internal/store"
)

func TestConversationSizeMatchesReaderForCrossAccountCopies(t *testing.T) {
	st := testStore(t)
	var archiveID int64
	for _, folder := range []struct{ account, name, use string }{
		{"guest", "Inbox", "inbox"},
		{"host", "Archive", "archive"},
		{"host", "Sent", "sent"},
	} {
		fid, err := st.UpsertFolder(folder.account, folder.name, folder.use, 0)
		if err != nil {
			t.Fatal(err)
		}
		if folder.use == "archive" {
			archiveID = fid
		}
		if err := st.UpsertMessage(&store.Message{
			Account: folder.account, FolderID: fid, UID: 1, MessageID: "same@example.net",
			Subject: "Test", Date: time.Now(), IsRead: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	seed, err := st.MessageByFolderUID(archiveID, 1)
	if err != nil || seed == nil {
		t.Fatalf("lookup = %v, %v", seed, err)
	}
	mgr := NewManager(&config.Config{}, st)
	sizes, err := mgr.ConversationSizes([]int64{seed.ID})
	if err != nil {
		t.Fatal(err)
	}
	got := mgr.Conversation(seed.ID)
	if got == nil || got.Count != 1 || sizes[seed.ID] != got.Count || got.Messages[0].ID != seed.ID {
		t.Fatalf("badge = %d, reader = %+v", sizes[seed.ID], got)
	}
}

func TestInvitationRevisionsShareListAndReadingThread(t *testing.T) {
	st := testStore(t)
	inbox, err := st.UpsertFolder("guest", "INBOX", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	sent, err := st.UpsertFolder("host", "Sent", "sent", 0)
	if err != nil {
		t.Fatal(err)
	}
	put := func(account string, folder int64, uid uint32, messageID string, key store.CalendarThreadKey) *store.Message {
		t.Helper()
		m := store.Message{Account: account, FolderID: folder, UID: uid, MessageID: messageID,
			Subject: "Invitation: Planning", Date: time.Date(2026, 11, 28, 10, int(uid), 0, 0, time.UTC), IsRead: true}
		if err := st.UpsertMessage(&m); err != nil {
			t.Fatal(err)
		}
		got, err := st.MessageByFolderUID(folder, uid)
		if err != nil || got == nil {
			t.Fatalf("lookup = %v, %v", got, err)
		}
		if key.UID != "" {
			if _, err := st.DB.Exec(`INSERT INTO calendar_mail(message_id,state,method,account,organizer,uid,recurrence_id)
				VALUES(?, 'done','REQUEST',?,?,?,?)`, got.ID, key.Account, key.Organizer, key.UID, key.RecurrenceID); err != nil {
				t.Fatal(err)
			}
		}
		return got
	}
	key := store.CalendarThreadKey{Account: "guest", Organizer: "host@example.net", UID: "meeting-1"}
	otherKey := key
	otherKey.RecurrenceID = "20261128T120000Z"
	other := put("guest", inbox, 1, "separate@example.net", otherKey)
	first := put("guest", inbox, 2, "original@example.net", key)
	last := put("guest", inbox, 3, "update@example.net", key)
	originalSent := put("host", sent, 2, first.MessageID, store.CalendarThreadKey{})
	put("host", sent, 3, last.MessageID, store.CalendarThreadKey{})

	msgs, next, err := st.ListUnifiedInboxPage("", 1)
	threads := BuildThreads(msgs)
	if err != nil || next == "" || len(threads) != 1 || threads[0].RootID() != last.ID || threads[0].Count != 2 {
		t.Fatalf("first conversation page: %v, %q, %v", threads, next, err)
	}
	msgs, next, err = st.ListUnifiedInboxPage(next, 1)
	if err != nil || next != "" || len(msgs) != 1 || msgs[0].ID != other.ID {
		t.Fatalf("next page = %v, %q, %v", msgs, next, err)
	}
	mgr := NewManager(&config.Config{}, st)
	sizes, err := mgr.ConversationSizes([]int64{last.ID})
	if err != nil || sizes[last.ID] != 2 {
		t.Fatalf("got inbox thread count %d, %v", sizes[last.ID], err)
	}
	got := mgr.Conversation(last.ID)
	if got == nil || got.Count != 2 || got.Messages[0].ID != first.ID || got.Messages[1].ID != last.ID {
		t.Fatalf("opened thread = %+v", got)
	}

	// The organizer's reply joins the received revisions through References,
	// while the organizer's separate Sent copies stay outside the reader.
	hostInbox, err := st.UpsertFolder("host", "INBOX", "inbox", 0)
	if err != nil {
		t.Fatal(err)
	}
	replyMessage := store.Message{
		Account: "host", FolderID: hostInbox, UID: 1, MessageID: "reply@example.net",
		InReplyTo: last.MessageID, Refs: last.MessageID, Date: last.Date.Add(time.Minute),
	}
	if err := st.UpsertMessage(&replyMessage); err != nil {
		t.Fatal(err)
	}
	reply, err := st.MessageByFolderUID(hostInbox, 1)
	if err != nil || reply == nil {
		t.Fatalf("lookup = %v, %v", reply, err)
	}
	guestSent, err := st.UpsertFolder("guest", "Sent", "sent", 0)
	if err != nil {
		t.Fatal(err)
	}
	replyMessage.Account = "guest"
	replyMessage.FolderID = guestSent
	if err := st.UpsertMessage(&replyMessage); err != nil {
		t.Fatal(err)
	}
	sizes, err = mgr.ConversationSizes([]int64{reply.ID, last.ID, originalSent.ID})
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]int{reply.ID: 3, last.ID: 3, originalSent.ID: 1} {
		got := mgr.Conversation(id)
		if got == nil || got.Count != want || sizes[id] != want {
			t.Errorf("message %d: badge = %d, reader = %+v, want %d", id, sizes[id], got, want)
		}
	}
}

// msg is a terse message builder for threading tests. seq drives Date order.
func msg(id, msgID, inReplyTo, refs, subject string, seq int) store.Message {
	return store.Message{
		MessageID: msgID,
		InReplyTo: inReplyTo,
		Refs:      refs,
		Subject:   subject,
		Date:      time.Date(2026, 1, 1, 0, 0, seq, 0, time.UTC),
		FromName:  id,
	}
}

// threadKeys returns, for each built thread, the sorted set of member subjects'
// FromName markers (we stash a stable marker in FromName) joined — a compact
// way to assert grouping regardless of thread order.
func groupSets(threads []Thread) []string {
	var out []string
	for _, t := range threads {
		var names []string
		for _, m := range t.Messages {
			names = append(names, m.FromName)
		}
		sort.Strings(names)
		out = append(out, strings.Join(names, ","))
	}
	sort.Strings(out)
	return out
}

func TestBuildThreads(t *testing.T) {
	tests := []struct {
		name string
		msgs []store.Message
		want []string // sorted member-marker sets, one per thread
	}{
		{
			name: "linear chain",
			msgs: []store.Message{
				msg("A", "a@x", "", "", "Hello", 1),
				msg("B", "b@x", "a@x", "<a@x>", "Re: Hello", 2),
				msg("C", "c@x", "b@x", "<a@x> <b@x>", "Re: Hello", 3),
			},
			want: []string{"A,B,C"},
		},
		{
			name: "missing intermediate promotes child",
			msgs: []store.Message{
				msg("A", "a@x", "", "", "Hello", 1),
				// B (b@x) is absent from the folder; C references A and B.
				msg("C", "c@x", "b@x", "<a@x> <b@x>", "Re: Hello", 3),
			},
			want: []string{"A,C"},
		},
		{
			name: "references win over in-reply-to on conflict",
			msgs: []store.Message{
				msg("A", "a@x", "", "", "Root", 1),
				msg("X", "x@x", "", "", "Other", 1),
				// In-Reply-To points at X, but References points at A. A wins.
				msg("B", "b@x", "x@x", "<a@x>", "Re: Root", 2),
			},
			want: []string{"A,B", "X"},
		},
		{
			name: "header-less same-subject messages stay apart (gmail parity)",
			msgs: []store.Message{
				msg("A", "a@x", "", "", "Project update", 1),
				msg("B", "b@x", "", "", "Re: Project update", 2),
				msg("C", "c@x", "", "", "Fwd: [list] Project update", 3),
				msg("D", "d@x", "", "", "Unrelated", 4),
			},
			want: []string{"A", "B", "C", "D"},
		},
		{
			name: "header-less different subjects stay apart",
			msgs: []store.Message{
				msg("A", "a@x", "", "", "One", 1),
				msg("B", "b@x", "", "", "Two", 2),
			},
			want: []string{"A", "B"},
		},
		{
			name: "reference loop does not hang",
			msgs: []store.Message{
				// a references b, b references a — a cycle.
				msg("A", "a@x", "b@x", "<b@x>", "Loop", 1),
				msg("B", "b@x", "a@x", "<a@x>", "Loop", 2),
			},
			want: []string{"A,B"},
		},
		{
			name: "gm_thrid overrides headers",
			msgs: []store.Message{
				// No usable headers, different subjects, but same thread id.
				withThrid(msg("A", "a@x", "", "", "Alpha", 1), "T1"),
				withThrid(msg("B", "b@x", "", "", "Beta", 2), "T1"),
				withThrid(msg("C", "c@x", "", "", "Gamma", 3), "T2"),
			},
			want: []string{"A,B", "C"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			done := make(chan []Thread, 1)
			go func() { done <- BuildThreads(tc.msgs) }()
			var got []Thread
			select {
			case got = <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("BuildThreads hung (possible reference loop)")
			}
			if gs := groupSets(got); !equalStrings(gs, tc.want) {
				t.Errorf("grouping = %v, want %v", gs, tc.want)
			}
		})
	}
}

func TestThreadsSortedNewestFirst(t *testing.T) {
	threads := BuildThreads([]store.Message{
		msg("A", "a@x", "", "", "Old", 1),
		msg("B", "b@x", "", "", "New", 50),
	})
	if len(threads) != 2 {
		t.Fatalf("want 2 threads, got %d", len(threads))
	}
	if !threads[0].Latest.After(threads[1].Latest) {
		t.Errorf("threads not sorted newest-first")
	}
}

func TestThreadMessagesChronological(t *testing.T) {
	th := BuildThreads([]store.Message{
		msg("C", "c@x", "b@x", "<a@x> <b@x>", "Re: Hi", 3),
		msg("A", "a@x", "", "", "Hi", 1),
		msg("B", "b@x", "a@x", "<a@x>", "Re: Hi", 2),
	})
	if len(th) != 1 {
		t.Fatalf("want 1 thread, got %d", len(th))
	}
	got := th[0].Messages
	if got[0].FromName != "A" || got[len(got)-1].FromName != "C" {
		t.Errorf("messages not oldest-first: %s..%s", got[0].FromName, got[len(got)-1].FromName)
	}
	if !th[0].LatestMessage().Date.Equal(got[len(got)-1].Date) {
		t.Errorf("LatestMessage should be the last message")
	}
}

func withThrid(m store.Message, thrid string) store.Message {
	m.GmThrID = thrid
	return m
}

func withAccount(m store.Message, acct string) store.Message {
	m.Account = acct
	return m
}

// TestThreadingAccountScoping documents the unified-inbox threading policy:
// strong signals (a genuine References/Message-ID chain) MAY span accounts —
// that is the whole point of a unified conversation you're on via two mailboxes
// — but the weak signals must not. Per-mailbox Gmail thread ids are
// account-scoped, so colliding thread ids in two inboxes stay separate.
func TestThreadingAccountScoping(t *testing.T) {
	tests := []struct {
		name string
		msgs []store.Message
		want []string
	}{
		{
			// Duplicate Message-ID with no reference linkage (the same newsletter
			// delivered to two inboxes): the second copy gets its own container,
			// so the two stay apart.
			name: "duplicate newsletter across accounts stays separate",
			msgs: []store.Message{
				withAccount(msg("A", "news@x", "", "", "Weekly digest", 1), "acct1"),
				withAccount(msg("B", "news@x", "", "", "Weekly digest", 2), "acct2"),
			},
			want: []string{"A", "B"},
		},
		{
			// A real conversation where messages landed on different accounts
			// (distinct Message-IDs, proper reference chain): one thread.
			name: "genuine conversation spans accounts",
			msgs: []store.Message{
				withAccount(msg("A", "a@x", "", "", "Deploy", 1), "acct1"),
				withAccount(msg("B", "b@x", "a@x", "<a@x>", "Re: Deploy", 2), "acct2"),
				withAccount(msg("C", "c@x", "b@x", "<a@x> <b@x>", "Re: Deploy", 3), "acct1"),
			},
			want: []string{"A,B,C"},
		},
		{
			name: "same gm_thrid across accounts stays separate",
			msgs: []store.Message{
				withAccount(withThrid(msg("A", "a@x", "", "", "Alpha", 1), "T1"), "acct1"),
				withAccount(withThrid(msg("B", "b@x", "", "", "Beta", 2), "T1"), "acct2"),
			},
			want: []string{"A", "B"},
		},
		{
			name: "same account still threads normally",
			msgs: []store.Message{
				withAccount(msg("A", "a@x", "", "", "Hi", 1), "acct1"),
				withAccount(msg("B", "b@x", "a@x", "<a@x>", "Re: Hi", 2), "acct1"),
			},
			want: []string{"A,B"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if gs := groupSets(BuildThreads(tc.msgs)); !equalStrings(gs, tc.want) {
				t.Errorf("grouping = %v, want %v", gs, tc.want)
			}
		})
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
