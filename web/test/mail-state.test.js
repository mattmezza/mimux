// SPDX-License-Identifier: AGPL-3.0-only
import test from 'node:test'
import assert from 'node:assert/strict'
import {highlight, mailGesture, mailPageRows, mailRange, mailReaderPath, mailSwipe, messageRow, readTracker, retainOlderRows, scrollReveal, searchURL, selectedState, updateRead, updateRowRead} from '../src/mail/state.js'

const message = (ID, IsRead = false, InstanceKey = `key-${ID}`, ReadRevision = 0) => ({
  ID, IsRead, InstanceKey, ReadRevision, Account: 'mail', FolderID: '4', Subject: 'Planning',
})
const read = (msg, value, revision) => ({id: msg.ID, key: msg.InstanceKey, read: value, revision})

function conversation() {
  const first = message('10')
  const last = message('11')
  const row = {...messageRow(last), Count: 2, Members: [...messageRow(first).Members, ...messageRow(last).Members]}
  return {first, last, row}
}

test('reading the latest message preserves an older unread member', () => {
  const {first, last, row} = conversation()
  const changed = updateRowRead(row, read(last, true, 1))
  assert.equal(changed.Unread, true)
  assert.equal(changed.LatestMessage.IsRead, true)
  assert.equal(changed.Members[0].Read, false)
  const complete = updateRowRead(changed, read(first, true, 1))
  assert.equal(complete.Unread, false)
})

test('a stale response cannot override a newer per-message revision', () => {
  const msg = message('10', false, 'current', 4)
  const fresh = updateRead(msg, read(msg, true, 5))
  assert.equal(updateRead(fresh, read(msg, false, 4)), fresh)
  const row = messageRow(fresh)
  assert.equal(updateRowRead(row, read(msg, false, 4)), row)
})

test('read and selection state do not survive reuse of a message id', () => {
  const original = message('10', true, 'prior', 10)
  const replacement = message('10', false, 'replacement', 0)
  const stale = read(original, true, 11)
  assert.equal(updateRead(replacement, stale), replacement)
  assert.equal(updateRead(replacement, read(message('10', false, ''), true, 1)), replacement)
  const tracker = readTracker()
  tracker.record(stale)
  assert.equal(tracker.current(replacement.ID, replacement.InstanceKey), undefined)
  const previous = messageRow(original)
  const next = messageRow(replacement)
  assert.deepEqual(selectedState([next], new Map([[original.ID, previous.Members[0]]])), {checked: false, mixed: false})
})

test('optimistic edits preserve newer intent while earlier reads finish', () => {
  const tracker = readTracker()
  const msg = message('10')
  const original = read(msg, false, 0)
  const markRead = tracker.begin([original], true)
  assert.deepEqual(tracker.current(msg.ID, msg.InstanceKey), read(msg, true, 0))
  const markUnread = tracker.begin([original], false)
  tracker.record(read(msg, true, 1))
  assert.deepEqual(tracker.finish([original], markRead), [])
  assert.deepEqual(tracker.current(msg.ID, msg.InstanceKey), read(msg, false, 1))
  tracker.record(read(msg, false, 2))
  tracker.record(read(msg, true, 1))
  assert.deepEqual(tracker.finish([original], markUnread), [read(msg, false, 2)])
})

test('rolling back a failed edit restores the latest committed server state', () => {
  const tracker = readTracker()
  const msg = message('10')
  const baseline = read(msg, false, 0)
  const pending = tracker.begin([baseline], false)
  tracker.record(read(msg, true, 1))
  assert.equal(tracker.current(msg.ID, msg.InstanceKey).read, false)
  assert.deepEqual(tracker.finish([baseline], pending), [read(msg, true, 1)])
})

test('bulk selection reflects each represented message and folder', () => {
  const {first, last, row} = conversation()
  const selected = new Map([[first.ID, row.Members[0]]])
  assert.deepEqual(selectedState([row], selected), {checked: false, mixed: true})
  selected.set(last.ID, row.Members[1])
  assert.deepEqual(selectedState([row], selected), {checked: true, mixed: false})
  const moved = messageRow({...last, FolderID: '5'})
  assert.deepEqual(selectedState([moved], selected), {checked: false, mixed: false})
})

const mailRow = (RootID, day) => ({RootID, Latest: `2026-07-${day}T08:00:00Z`})

test('older pages fill the gap before unread conversations from the first page', () => {
  const first = [mailRow('13', '05'), mailRow('9', '02')]
  const older = [mailRow('11', '04'), mailRow('10', '02')]
  assert.deepEqual(mailPageRows(first, older).map(row => row.RootID), ['13', '11', '10', '9'])
})

test('refresh retains loaded conversations displaced below the first-page cursor', () => {
  const first = [mailRow('13', '05'), mailRow('12', '04'), mailRow('11', '03'), mailRow('9', '01')]
  const older = [mailRow('10', '02'), mailRow('9', '01')]
  const updated = [mailRow('14', '06'), first[0], first[2], first[3]]
  const retained = retainOlderRows(first, older, updated, '2026-07-03T08:00:00Z_11')
  assert.deepEqual(retained.map(row => row.RootID), ['10'])
  assert.deepEqual(retainOlderRows(first, older, [updated[0], first[0], first[1], first[3]], '2026-07-04T08:00:00Z_12')
    .map(row => row.RootID), ['10', '11'])
})

test('scroll headers hide down and reveal promptly on a real reversal', () => {
  const scroller = {scrollHeight: 600, clientHeight: 300, scrollTop: 0}
  const header = scrollReveal()
  assert.equal(header.read(scroller), false)
  scroller.scrollTop = 90
  assert.equal(header.read(scroller), true)
  scroller.scrollTop = 89
  assert.equal(header.read(scroller), true)
  scroller.scrollTop = 83
  assert.equal(header.read(scroller), false)
  scroller.scrollTop = 120
  assert.equal(header.read(scroller, {hold: true}), false)
})

test('growing the reader viewport at the bottom cannot reveal the header by itself', () => {
  const bottom = {scrollHeight: 600, clientHeight: 300, scrollTop: 300}
  const header = scrollReveal()
  assert.equal(header.read(bottom, {reserve: 120}), true)
  bottom.clientHeight = 420
  bottom.scrollTop = 180
  assert.equal(header.read(bottom, {reserve: 120}), true)
  bottom.scrollTop = 170
  assert.equal(header.read(bottom, {reserve: 120}), false)
})

test('shift selection includes both endpoints in either direction and follows expanded rows', () => {
  const targets = ['10', 'sub:11', 'sub:12', '13', '14'].map(key => ({key}))
  assert.deepEqual(mailRange(targets, 'sub:11', '13'), targets.slice(1, 4))
  assert.deepEqual(mailRange(targets, '13', 'sub:11'), targets.slice(1, 4))
})

test('shift selection starts at the clicked row when the anchor is unavailable', () => {
  const targets = [{key: '10'}, {key: '12'}]
  assert.deepEqual(mailRange(targets, '', '12'), [targets[1]])
  assert.deepEqual(mailRange(targets, '11', '10'), [targets[0]])
})

test('row swipes distinguish reveal, full commit, and reversal', () => {
  assert.deepEqual(mailSwipe(-65, 390), {offset: -65, reveal: true, commit: false})
  assert.deepEqual(mailSwipe(260, 390), {offset: 260, reveal: true, commit: true})
  assert.deepEqual(mailSwipe(470, 390), {offset: 390, reveal: true, commit: true})
  assert.deepEqual(mailSwipe(18, 390), {offset: 18, reveal: false, commit: false})
})

test('gestures on expanded messages use a single-message action', () => {
  const {last, row} = conversation()
  assert.deepEqual(mailGesture('unread', row), {kind: 'read', whole: true})
  assert.deepEqual(mailGesture('unread', messageRow(last), row.RootID), {kind: 'read', whole: false})
  assert.deepEqual(mailGesture('unread', messageRow({...last, IsRead: true}), row.RootID), {kind: 'unread', whole: false})
})

test('reader and search URLs preserve their scopes and selected message', () => {
  assert.equal(mailReaderPath({threadID: '42', scope: 'u'}), '/t/42?src=u')
  assert.equal(mailReaderPath({messageID: '43', scope: '5'}), '/messages/43')
  assert.equal(mailReaderPath({}), '')
  const url = new URL(searchURL('from:ada topic + test', 'account', '4', 'Work & Personal'), 'https://mail.example.test')
  assert.equal(url.pathname, '/search')
  assert.deepEqual(Object.fromEntries(url.searchParams), {q: 'from:ada topic + test', scope: 'account', folder: '4', account: 'Work & Personal'})
})

test('search highlighting returns plain text and matches literal case-insensitive terms', () => {
  const input = '<script>Deploy deployments [ready]</script>'
  const parts = highlight(input, ['deploy', '[READY]'])
  assert.equal(parts.map(part => part.text).join(''), input)
  assert.deepEqual(parts.filter(part => part.match).map(part => part.text), ['Deploy', 'deploy', '[ready]'])
  assert.deepEqual(highlight('a & b < c', []), [{text: 'a & b < c', match: false}])
})
