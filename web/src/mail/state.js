// SPDX-License-Identifier: AGPL-3.0-only
export const actionLabels = {
  reply: 'Reply', replyall: 'Reply all', forward: 'Forward', archive: 'Archive', star: 'Star',
  unread: 'Mark unread', read: 'Mark read', dark: 'Toggle dark/light', translate: 'Translate',
  'forward-eml': 'Forward as .eml', headers: 'View headers', 'download-eml': 'Download .eml', summarize: 'Summarize', refetch: 'Re-fetch from server', spam: 'Mark as spam', delete: 'Delete', source: 'Message source',
}
export const actionIcons = {
  reply: 'arrow-uturn-left', replyall: 'arrow-uturn-left', forward: 'arrow-uturn-right', archive: 'archive-box',
  star: 'star', unread: 'envelope', read: 'envelope-open', dark: 'moon', translate: 'language',
  'forward-eml': 'arrow-uturn-right', headers: 'code-bracket', 'download-eml': 'arrow-down-tray', summarize: 'sparkles', refetch: 'arrow-path', spam: 'exclamation-circle', delete: 'trash', source: 'code-bracket',
}
export const moveLabels = {archive: 'Archived', delete: 'Deleted', spam: 'Marked as spam', move: 'Moved'}
export const folderIcon = role => ({inbox: 'inbox', sent: 'paper-airplane', drafts: 'pencil', archive: 'archive-box', spam: 'exclamation-circle', trash: 'trash'}[role] || 'folder')
export const sender = m => m.FromName || m.FromAddress || 'Unknown sender'
export const subject = m => m.Subject || '(no subject)'
export const fullTime = value => new Date(value).toLocaleString(undefined, {dateStyle: 'medium', timeStyle: 'short'})
export function relativeTime(value) {
  const date = new Date(value)
  const minutes = Math.floor((Date.now() - date) / 60000)
  if (minutes < 1) return 'now'
  if (minutes < 60) return `${minutes}m`
  if (minutes < 1440) return `${Math.floor(minutes / 60)}h`
  if (minutes < 7 * 1440) return `${Math.floor(minutes / 1440)}d`
  return date.toLocaleDateString(undefined, {month: 'short', day: 'numeric', ...(date.getFullYear() !== new Date().getFullYear() && {year: 'numeric'})})
}
export function searchURL(query, scope = 'all', folder = '', account = '') {
  const params = new URLSearchParams({q: query, scope})
  if (folder) params.set('folder', folder)
  if (account && scope === 'account') params.set('account', account)
  return `/search?${params}`
}
export function getLocal(key, fallback) {
  try { return JSON.parse(localStorage.getItem(`mimux:${key}`)) ?? fallback } catch { return fallback }
}
export function saveLocal(key, value) {
  try { localStorage.setItem(`mimux:${key}`, JSON.stringify(value)) } catch { /* optional storage */ }
}
export function messageRow(message, day = {}) {
  return {
    RootID: message.ID, Count: 1, Subject: message.Subject, Latest: message.Date,
    LatestMessage: message, Unread: !message.IsRead, Starred: message.IsStarred,
    AllStarred: message.IsStarred, Members: [{id: message.ID, key: message.InstanceKey,
      folder: message.FolderID, account: message.Account, Read: message.IsRead, Revision: message.ReadRevision}], ...day,
  }
}
export function updateRead(message, update) {
  if (!message || message.ID !== update.id || (update.key != null && message.InstanceKey !== update.key) ||
    (update.revision != null && message.ReadRevision > update.revision)) return message
  return {...message, IsRead: update.read, ReadRevision: update.revision ?? message.ReadRevision}
}
export function updateRowRead(row, update) {
  const member = row.Members.find(m => m.id === update.id)
  if (!member || (update.key != null && member.key !== update.key) ||
    (update.revision != null && member.Revision > update.revision)) return row
  const members = row.Members.map(m => m === member ? {...m, Read: update.read, Revision: update.revision ?? m.Revision} : m)
  return {...row, Members: members, Unread: members.some(m => !m.Read), LatestMessage: updateRead(row.LatestMessage, update)}
}
export function selectedState(rows, selected) {
  const members = rows.flatMap(row => row.Members)
  const count = members.filter(member => {
    const target = selected.get(member.id)
    return target && target.key === member.key && target.folder === member.folder
  }).length
  return {checked: count > 0 && count === members.length, mixed: count > 0 && count < members.length}
}
export function priorMailUI() {
  try { return JSON.parse(localStorage.getItem('mimux.ui')) || {} } catch { return {} }
}
export function priorMailWidth() {
  try { return Number(localStorage.getItem('mimux.listw')) || 416 } catch { return 416 }
}
export function priorMessageTheme(id, fallback) {
  try {
    const old = localStorage.getItem(`mimux.msgtheme.${id}`)
    return old === null ? fallback : old === 'dark'
  } catch { return fallback }
}
export function highlight(text, terms) {
  const escaped = terms?.filter(Boolean).map(term => term.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
  if (!escaped?.length) return [{text, match: false}]
  return text.split(new RegExp(`(${escaped.join('|')})`, 'giu')).map((text, index) => ({text, match: index % 2 === 1}))
}

// Track persisted revisions per message instance. Optimistic changes can be
// painted over new pages without allowing a late response to undo newer edits.
export function readTracker(limit = 2000) {
  const known = new Map()
  const pending = new Map()
  const identity = (id, key) => `${id}:${key || ''}`
  function record(update) {
    const key = identity(update.id, update.key)
    if (known.get(key)?.revision > update.revision) return known.get(key)
    known.delete(key)
    known.set(key, update)
    if (known.size > limit) known.delete(known.keys().next().value)
    return update
  }
  function current(id, key) {
    const address = identity(id, key)
    const base = known.get(address)
    const next = pending.get(address)
    return next && base ? {...base, read: next.read} : base
  }
  function recorded(id, key) { return known.get(identity(id, key)) }
  function begin(members, read) {
    const token = Symbol()
    for (const member of members) {
      record(member)
      pending.set(identity(member.id, member.key), {token, read})
    }
    return token
  }
  function finish(members, token) {
    const restored = []
    for (const member of members) {
      const address = identity(member.id, member.key)
      if (pending.get(address)?.token !== token) continue
      pending.delete(address)
      restored.push(known.get(address) || member)
    }
    return restored
  }
  return {record, recorded, current, begin, finish}
}

export function mailReaderPath({threadID, messageID, scope}) {
  if (threadID) return `/t/${threadID}?src=${encodeURIComponent(scope)}`
  return messageID ? `/messages/${messageID}` : ''
}

export function mailGesture(kind, row, parent) {
  return {kind: kind === 'unread' && row.Unread ? 'read' : kind, whole: !parent && row.Count > 1}
}
