<script>
  import {onMount, tick, untrack} from 'svelte'
  import {SvelteSet} from 'svelte/reactivity'
  import EmptyState from '../EmptyState.svelte'
  import Icon from '../Icon.svelte'
  import {api, compose, emit, navigate, post, toast} from '../api.js'
  import Actions from './Actions.svelte'
  import MailRow from './MailRow.svelte'
  import MailSearch from './MailSearch.svelte'
  import MailSidebar from './MailSidebar.svelte'
  import MessageLabels from './MessageLabels.svelte'
  import Reader from './Reader.svelte'
  import {attachPullRefresh} from './pullRefresh.js'
  import {getLocal, mailGesture, mailPageRows, mailRange, mailReaderPath, messageRow, moveLabels, priorMailUI, priorMailWidth, readTracker, retainOlderRows, saveLocal, scrollReveal, selectedState, subject, updateRead, updateRowRead} from './state.js'

  let {url, app, syncing = false, statuses = [], drawerActions, sidebar = false, closeSidebar = () => {}} = $props()
  let page = $derived(new URL(url, location.origin))
  let searching = $derived(page.pathname === '/search')
  let threadID = $derived(page.searchParams.get('t') || (/^\/t\/(\d+)$/.exec(page.pathname)?.[1] ?? ''))
  let messageID = $derived(page.searchParams.get('m') || (/^\/messages\/(\d+)$/.exec(page.pathname)?.[1] ?? ''))
  let scope = $derived(page.searchParams.get('f') || page.searchParams.get('src') || (/^\/f\/(\d+)$/.exec(page.pathname)?.[1] ?? (page.pathname === '/u' ? 'u' : '')))
  let date = $derived(page.searchParams.get('date') || '')
  let searchPath = $derived.by(() => {
    if (!searching) return ''
    const params = new URLSearchParams(page.search)
    params.delete('m'); params.delete('t'); params.delete('filter')
    return `/search?${params}`
  })
  let defaultScope = $derived((app.Sidebar?.length || 0) > 1 ? 'u' : app.Sidebar?.[0]?.Folders?.find(f => f.SpecialUse === 'inbox')?.ID || '')
  let listPath = $derived(!scope || scope === defaultScope ? '/' : scope === 'u' ? '/u' : `/f/${scope}`)
  let readerPath = $derived(mailReaderPath({threadID, messageID, scope}))
  let explicitFilter = $derived(page.searchParams.get('filter'))
  let storedFilter = $state(getLocal('mail-filter', priorMailUI().filter || ''))
  let filter = $derived(searching ? '' : explicitFilter ?? storedFilter)
  let listRequest = $derived.by(() => {
    if (searchPath) return searchPath
    const query = new URLSearchParams()
    if (date) query.set('date', date)
    if (filter === 'starred') query.set('filter', filter)
    return listPath + (query.size ? `?${query}` : '')
  })
  let prefs = $derived(app.Prefs || {})
  let list = $state(null)
  let moreRows = $state([])
  let listing = $state(true)
  let listError = $state('')
  let loadingMore = $state(false)
  let pageError = $state('')
  let paged = false
  let pageRequest
  const pageAhead = 320
  let cursor = $state('')
  let pageThrough = $state('')
  let meta = $state(null)
  let accounts = $derived(meta?.Sidebar ?? app.Sidebar ?? [])
  let saved = $state(untrack(() => app.Saved || []))
  let unread = $state(untrack(() => ({inbox: app.TotalUnread || 0, folders: {}})))
  let focused = $state('')
  let selection = $state(new Map())
  let selectionMode = $state(false)
  let swipeRow = $state(null)
  const arrivingRows = new SvelteSet()
  const departingRows = new SvelteSet()
  let rangeAnchor = ''
  let disclosure = $state({})
  let contextMenu = $state(null)
  let readView = $state(null)
  let readPending = $state(false)
  let readError = $state('')
  let readWaiting = $state(false)
  let searchField = $state()
  let listScroller = $state()
  let listHeader = $state()
  let listHeaderHeight = $state(0)
  let listHeaderHidden = $state(false)
  const listHeaderScroll = scrollReveal()
  let readerFocus = $state()
  let listScrolled = $state(false)
  let refreshing = $state(false)
  let pullProgress = $state(0)
  let sentinel = $state()
  let width = $state(getLocal('mail-list-width', priorMailWidth()))
  let dateDialog = $state()
  let jumpDate = $state('')
  let bulkDialog = $state()
  let bulkFolders = $state([])
  let bulkFolder = $state('')
  let bulkError = $state('')
  let bulkBusy = $state(false)
  let providerMessages = $state.raw([])
  let providerPhase = $state('idle')
  let providerLimit = $state(100)
  let pageEpoch = 0
  let moveVersion = 0
  let currentRequest = ''
  let pendingList = null
  let pendingReader = null
  let closing = false
  let eventsTimer, unreadTimer, prefetchTimer
  let resizer
  const delayedReads = new Map()
  const reads = readTracker()
  const prefetchCache = new Set()
  const readQueues = new Map()
  const bulkKeys = new Set()

  let currentFolder = $derived(list?.Folder || accounts.flatMap(a => a.Folders || []).find(f => f.ID === String(list?.Folder || list?.CurrentFolder || scope)))
  let scopeValue = $derived(list?.Src || scope)
  let rows = $derived.by(() => {
    if (searching) return (list?.Groups || []).flatMap(group => group.Msgs.map(m => messageRow(m, {Group: group.Account, GroupLabel: group.Label})))
    return mailPageRows(list?.Threads || [], moreRows)
  })
  let visibleRows = $derived(rows.filter(row => !filter || (filter === 'unread' ? row.Unread : row.Starred)))
  let additional = $derived.by(() => {
    if (!providerMessages.length) return []
    const localIDs = new Set(rows.map(row => row.RootID))
    return providerMessages.filter(m => !localIDs.has(m.ID))
  })
  let providerRows = $derived(additional.slice(0, providerLimit).map(m => messageRow(m)))
  let groups = $derived.by(() => {
    const groups = []
    for (const row of visibleRows) {
      const key = searching ? row.Group || '' : prefs.DaySeparators ? row.Day : ''
      const label = searching ? row.GroupLabel : prefs.DaySeparators ? row.DayLabel : ''
      if (!groups.length || groups.at(-1).key !== key) groups.push({key, label, rows: []})
      groups.at(-1).rows.push(row)
    }
    return groups
  })
  let listTitle = $derived(searching ? 'Search' : list?.Unified ? 'All inboxes' : currentFolder?.Label || 'Inbox')
  let visibleTargets = $derived([...providerRows, ...visibleRows].flatMap(row => {
    const subs = disclosure[row.RootID]
    return [{row, key: row.RootID}, ...(subs?.open ? (subs.data?.Msgs || []).map(m => ({row: messageRow(m), key: `sub:${m.ID}`, parent: row.RootID})) : [])]
  }))
  let selectedAccounts = $derived(new Set([...selection.values()].map(member => member.account)))

  function readSnapshot(msg) {
    return {id: msg.ID, key: msg.InstanceKey, revision: msg.ReadRevision, read: msg.IsRead}
  }
  function patchMessage(msg) {
    const base = readSnapshot(msg)
    reads.record(base)
    return updateRead(msg, reads.current(base.id, base.key))
  }
  function patchRow(row) {
    return row.Members.reduce((current, member) => {
      reads.record({id: member.id, key: member.key, revision: member.Revision, read: member.Read})
      return updateRowRead(current, reads.current(member.id, member.key))
    }, row)
  }
  function patchPage(data) {
    if (data?.Threads) data.Threads = data.Threads.map(patchRow)
    if (data?.Groups) data.Groups = data.Groups.map(group => ({...group, Msgs: group.Msgs.map(patchMessage)}))
    return data
  }
  function patchReader(data) {
    if (!data) return data
    if (data.Msg) data.Msg = patchMessage(data.Msg)
    if (data.Ordered) data.Ordered = data.Ordered.map(patchMessage)
    if (data.Latest) data.Latest = patchMessage(data.Latest)
    return data
  }
  async function loadList(path = listRequest, {reset = false, signal} = {}) {
    const request = ++pageEpoch
    const moved = moveVersion
    const data = await api(path, {signal})
    if (request !== pageEpoch || signal?.aborted || listRequest !== currentRequest || moved !== moveVersion) return
    if (data.Sidebar) {
      meta = {Sidebar: data.Sidebar}
      saved = data.Saved || []
    }
    const previous = list?.Threads || []
    if (!reset && data.Threads) {
      const known = new Set(rows.map(row => row.RootID))
      arrivingRows.clear()
      for (const row of data.Threads) if (!known.has(row.RootID)) arrivingRows.add(row.RootID)
    }
    list = patchPage(data)
    if (!reset && paged && data.NextCursor) {
      moreRows = retainOlderRows(previous, moreRows, data.Threads || [], data.NextCursor)
    } else {
      moreRows = []
      paged = false
      cursor = data.NextCursor || ''
      pageThrough = data.PageThrough || ''
    }
    if (!searching) {
      for (const row of data.Threads || []) {
        const previous = disclosure[row.RootID]
        if (previous?.open && previous.data?.MemberLocations !== row.MemberLocations) void refreshThreadRows(row.RootID)
      }
    }
  }
  $effect(() => {
    const path = listRequest
    if (currentRequest === path) return
    currentRequest = path
    const ctrl = new AbortController()
    pendingList = ctrl
    untrack(() => {
      listing = true
      listError = ''
      list = null
      moreRows = []
      pageRequest?.abort()
      pageRequest = undefined
      loadingMore = false
      pageError = ''
      paged = false
      cursor = ''
      pageThrough = ''
      selection = new Map()
      selectionMode = false
      swipeRow = null
      arrivingRows.clear()
      departingRows.clear()
      rangeAnchor = ''
      disclosure = {}
      focused = ''
      contextMenu = null
      providerMessages = []
      providerPhase = 'idle'
      providerLimit = 100
      listScrolled = false
      listHeaderHidden = listHeaderScroll.reset()
      listScroller?.scrollTo({top: 0})
      void loadList(path, {reset: true, signal: ctrl.signal}).catch(error => {
        if (!ctrl.signal.aborted) listError = error.message
      }).finally(() => { if (!ctrl.signal.aborted) listing = false })
    })
    return () => ctrl.abort()
  })
  async function loadMore() {
    if (!cursor || filter === 'unread' || loadingMore || searching) return
    const ctrl = new AbortController()
    pageRequest = ctrl
    const path = listRequest
    const after = cursor
    const moved = moveVersion
    const params = new URLSearchParams({before: after})
    if (date) params.set('date', date)
    if (filter === 'starred') params.set('filter', filter)
    loadingMore = true
    pageError = ''
    try {
      const data = await api(`${list?.ListURL || listPath}?${params}`, {signal: ctrl.signal})
      if (ctrl.signal.aborted || path !== listRequest || after !== cursor || moved !== moveVersion) return
      if (data.NextCursor === after) throw new Error('The next page did not advance.')
      const seen = new Set(rows.map(row => row.RootID))
      moreRows = [...moreRows, ...(data.Threads || []).filter(row => !seen.has(row.RootID)).map(patchRow)]
      paged = true
      cursor = data.NextCursor || ''
      pageThrough = data.PageThrough || ''
    } catch (error) {
      if (!ctrl.signal.aborted) pageError = error.message
    } finally {
      if (pageRequest === ctrl) {
        loadingMore = false
        pageRequest = undefined
      }
    }
  }
  function pageIfNearEnd(node) {
    if (!pageError && node.clientHeight && node.scrollHeight - node.clientHeight - node.scrollTop <= pageAhead) void loadMore()
  }
  $effect(() => {
    const root = listScroller
    const target = sentinel
    if (!root || !target || !cursor || loadingMore || pageError) return
    if (!window.IntersectionObserver) {
      const frame = requestAnimationFrame(() => pageIfNearEnd(root))
      return () => cancelAnimationFrame(frame)
    }
    // Observe again after each page. The sentinel can stay on screen when
    // deduplication produces few new rows or the viewport is tall.
    const observer = new IntersectionObserver(entries => {
      if (entries.some(item => item.isIntersecting)) void loadMore()
    }, {root, rootMargin: `0px 0px ${pageAhead}px`})
    observer.observe(target)
    return () => observer.disconnect()
  })

  function basePath() {
    if (searching) return searchPath
    const params = new URLSearchParams()
    if ((scope && scope !== defaultScope) || date) params.set('f', scope || scopeValue)
    if (date) params.set('date', date)
    if (explicitFilter !== null) params.set('filter', filter)
    return params.size ? `/?${params}` : '/'
  }
  function readerLink(row, sub = false) {
    const draft = sub ? Object.values(disclosure).find(state => state.data?.DraftLinks?.[row.RootID])?.data?.DraftLinks?.[row.RootID] : list?.DraftLinks?.[row.RootID] || row.DraftLink
    if (draft && !searching) return draft
    const prefix = basePath()
    const separator = prefix.includes('?') ? '&' : '?'
    if (searching || sub) return `${prefix}${separator}m=${row.RootID}`
    return `${prefix}${separator}t=${row.RootID}${scopeValue ? `&src=${scopeValue}` : ''}`
  }
  function back() {
    closing = true
    clearDelayed()
    navigate(basePath(), true)
    tick().then(() => { listScroller?.querySelector(`[data-row-key="${CSS.escape(focused)}"]`)?.focus({preventScroll: true}); closing = false })
  }
  function openRow(row, sub) {
    swipeRow = null
    const target = readerLink(row, sub)
    if (selection.size && !selectionMode) clearSelection()
    if (target.startsWith('/compose')) compose(target)
    else if (target !== url) navigate(target)
  }
  function clearDelayed() {
    for (const timer of delayedReads.values()) clearTimeout(timer)
    delayedReads.clear()
  }
  function scheduleRead(message, opening) {
    clearTimeout(delayedReads.get(message.ID))
    delayedReads.delete(message.ID)
    if (!opening || message.IsRead || filter === 'unread') return
    const delay = readView?.MarkReadDelay || 0
    delayedReads.set(message.ID, setTimeout(() => {
      delayedReads.delete(message.ID)
      const latest = reads.recorded(message.ID, message.InstanceKey)
      if (!latest || latest.revision === message.ReadRevision && !latest.read) void action('read', message, false, {automatic: true})
    }, delay * 1000))
  }
  function loadReader(path, noAuto, ctrl) {
    const wait = setTimeout(() => readWaiting = true, 600)
    readView = null
    readPending = true
    readWaiting = false
    readError = ''
    const headers = noAuto ? {'X-Mimux-No-Auto-Read': '1'} : undefined
    api(path, {headers, signal: ctrl.signal}).then(data => {
      if (ctrl.signal.aborted) return
      if (!data) { back(); return }
      const serverLatest = data.Latest || data.Msg
      readView = patchReader(data)
      if (serverLatest) {
        applyRead(readSnapshot(serverLatest))
        if (readView.MarkReadPending) scheduleRead(readView.Latest || readView.Msg, true)
      }
      queueUnread()
      readPending = false
      tick().then(() => { if (!closing) readerFocus?.focus({preventScroll: true}) })
    }).catch(error => { if (!ctrl.signal.aborted) readError = error.message }).finally(() => {
      clearTimeout(wait)
      if (!ctrl.signal.aborted) { readPending = false; readWaiting = false }
    })
    return wait
  }
  $effect(() => {
    const path = readerPath
    const ctrl = new AbortController()
    pendingReader = ctrl
    let wait
    untrack(() => {
      clearDelayed()
      contextMenu = null
      if (path) wait = loadReader(path, filter === 'unread', ctrl)
      else { readView = null; readPending = false; readError = '' }
    })
    return () => { clearTimeout(wait); ctrl.abort() }
  })
  $effect(() => {
    const title = readView ? subject(readView.Thread || readView.Msg) : listTitle
    document.title = `${title} — mimux`
  })

  function onLabels(data) {
    const msg = data.M
    const patch = m => m?.ID === msg.ID ? {...m, Labels: msg.Labels} : m
    if (readView) readView = {...readView, Msg: patch(readView.Msg), Latest: patch(readView.Latest), Ordered: readView.Ordered?.map(patch), Known: data.Known}
    if (list?.Threads) list = {...list, Threads: list.Threads.map(row => ({...row, LatestMessage: patch(row.LatestMessage)}))}
    moreRows = moreRows.map(row => ({...row, LatestMessage: patch(row.LatestMessage)}))
    patchMessages(patch)
  }
  function patchMessages(patch) {
    if (list?.Groups) list = {...list, Groups: list.Groups.map(group => ({...group, Msgs: group.Msgs.map(patch)}))}
    if (providerMessages.length) providerMessages = providerMessages.map(patch)
    for (const [id, state] of Object.entries(disclosure)) {
      if (state.data) disclosure = {...disclosure, [id]: {...state, data: {...state.data, Msgs: state.data.Msgs.map(patch)}}}
    }
  }
  function applyRead(data) {
    const update = {...data, id: String(data.id)}
    reads.record(update)
    reflectRead(reads.current(update.id, update.key))
  }
  function reflectRead(update) {
    if (update.read) { clearTimeout(delayedReads.get(update.id)); delayedReads.delete(update.id) }
    const patch = m => updateRead(m, update)
    if (readView) readView = {...readView, Msg: patch(readView.Msg), Latest: patch(readView.Latest), Ordered: readView.Ordered?.map(patch)}
    const updateThread = row => {
      const next = updateRowRead(row, update)
      if (filter === 'unread' && next.Unread !== row.Unread) {
        (next.Unread ? arrivingRows : departingRows).add(row.RootID)
      }
      return next
    }
    if (list?.Threads) list = {...list, Threads: list.Threads.map(updateThread)}
    moreRows = moreRows.map(updateThread)
    patchMessages(patch)
  }
  async function markRead(kind, msg, whole, id, options) {
    const parent = rows.find(row => row.Members.some(member => member.id === msg.ID))
    const wholeReader = whole && options.reader && readView?.Ordered
    const members = wholeReader ? readView.Ordered.map(readSnapshot) : whole && parent ? parent.Members.map(member => ({
      id: member.id, key: member.key, revision: member.Revision, read: member.Read,
    })) : [readSnapshot(msg)]
    const original = members.map(member => reads.recorded(member.id, member.key) || member)
    for (const member of members) {
      clearTimeout(delayedReads.get(member.id))
      delayedReads.delete(member.id)
    }
    const token = reads.begin(original, kind === 'read')
    for (const member of original) reflectRead(reads.current(member.id, member.key))
    const grouping = parent?.RootID || readView?.ThreadSeedID || id
    const giveUndo = kind === 'read' && filter === 'unread' && !options.automatic
    const currentReader = readerPath
    const request = (readQueues.get(grouping) || Promise.resolve()).catch(() => {}).then(() => post(`/messages/${id}/${kind}`,
      {undo: giveUndo ? '1' : null}, {headers: whole ? {'X-Mimux-Thread': wholeReader ? 'all' : '1'} : undefined}))
    readQueues.set(grouping, request)
    try {
      const result = await request
      applyBulkRead(result)
      if (giveUndo && result.undo_token) offerReadUndo('Marked read', result.undo_token)
      if (!options.automatic && kind === 'read' && prefs.CloseOnMarkRead && readerPath && readerPath === currentReader && (options.reader || (readView?.Latest?.ID || readView?.Msg?.ID) === msg.ID || whole && String(readView?.ThreadSeedID) === id)) back()
    } finally {
      if (readQueues.get(grouping) === request) readQueues.delete(grouping)
      for (const update of reads.finish(original, token)) reflectRead(update)
    }
  }
  function applyStars(result) {
    const patch = m => m && m.ID in result.messages ? {...m, IsStarred: result.messages[m.ID]} : m
    const patchThread = row => {
      if (!(row.RootID in result.messages)) return row
      const starred = row.Count > 1 ? result.starred : result.messages[row.RootID]
      if (filter === 'starred' && row.Starred && !starred) departingRows.add(row.RootID)
      return {...row, Starred: starred, AllStarred: row.Count > 1 ? result.all_starred : starred, LatestMessage: patch(row.LatestMessage)}
    }
    if (list?.Threads) list = {...list, Threads: list.Threads.map(patchThread)}
    moreRows = moreRows.map(patchThread)
    if (readView) readView = {...readView, Msg: patch(readView.Msg), Latest: patch(readView.Latest), Ordered: readView.Ordered?.map(patch), Thread: readView.Thread ? patchThread(readView.Thread) : null}
    patchMessages(patch)
  }
  async function action(kind, msg, whole = false, options = {}) {
    const id = String(whole ? options.seed || (readView?.Latest?.ID === msg.ID ? readView.ThreadSeedID : '') || msg.ID : msg.ID)
    if (['reply', 'replyall', 'forward', 'forward-eml'].includes(kind)) {
      compose(`/compose?reply=${msg.ID}&mode=${kind === 'replyall' ? 'all' : kind}`)
      return
    }
    try {
      if (kind === 'star') {
        const result = await post(`${whole ? '/t' : '/messages'}/${id}/${options.allStarred ? 'unstar' : 'star'}`, {})
        if (result) applyStars(result)
      } else if (kind === 'read' || kind === 'unread') {
        await markRead(kind, msg, whole, id, options)
      } else if (moveLabels[kind]) {
        const response = await post(`${whole && kind !== 'move' ? '/t' : '/messages'}/${id}/${kind}`, {folder: options.folder})
        const ids = response?.ids || []
        if (!ids.length) return
        applyMoves(ids)
        offerMoveUndo(moveLabels[kind], ids, response.undo_token, msg)
      }
    } catch (error) { toast(error.message); if (error.status === 409) queueRefresh() }
  }
  function applyBulkRead(result) {
    for (const id of result?.ids || []) applyRead({id, read: result.read, ...result.versions?.[id]})
    queueUnread()
  }
  function offerReadUndo(text, token) {
    const run = async () => {
      try { applyBulkRead(await post('/messages/bulk/undo-read', {undo_token: token})); toast('Read status restored') }
      catch (error) { toast(error.message) }
    }
    toast(text, token ? {label: 'Undo', run} : undefined, 10000)
  }
  function applyMoves(ids) {
    moveVersion++
    const removed = new Set(ids.map(String))
    for (const id of removed) departingRows.add(id)
    if (readView && removed.has((readView.Latest || readView.Msg)?.ID)) back()
    else if (readView?.Ordered) readView = {...readView, Ordered: readView.Ordered.filter(m => !removed.has(m.ID))}
    if (removed.has(threadID) || removed.has(messageID)) {
      if (readerPath && !closing) back()
    }
    if (list?.Threads) list = {...list, Threads: list.Threads.filter(row => !removed.has(row.RootID))}
    if (list?.Groups) list = {...list, Groups: list.Groups.map(group => ({...group, Msgs: group.Msgs.filter(m => !removed.has(m.ID))}))}
    if (providerMessages.length) providerMessages = providerMessages.filter(m => !removed.has(m.ID))
    moreRows = moreRows.filter(row => !removed.has(row.RootID))
    for (const [id, state] of Object.entries(disclosure)) {
      if (removed.has(id)) { delete disclosure[id]; continue }
      if (state.data) disclosure = {...disclosure, [id]: {...state, data: {...state.data, Msgs: state.data.Msgs.filter(m => !removed.has(m.ID))}}}
    }
    selection = new Map([...selection].filter(([id]) => !removed.has(id)))
    queueRefresh()
    queueUnread()
  }
  function offerMoveUndo(text, ids, token, msg) {
    const run = async () => {
      try {
        if (token) await post('/messages/undo-moves', {id: ids, undo_token: token})
        else await post(`/messages/${ids[0]}/undo-move`, {folder: msg.FolderID})
        queueRefresh(); queueUnread(); toast('Move undone')
      } catch (error) { toast(error.message) }
    }
    toast(text, {label: 'Undo', run}, 10000)
  }
  async function refreshThreadRows(id) {
    try {
      const data = await api(`/t/${id}/rows`)
      if (!data || !disclosure[id]) return
      data.Msgs = data.Msgs.map(patchMessage)
      disclosure = {...disclosure, [id]: {...disclosure[id], data, busy: false}}
    } catch (error) {
      if (disclosure[id]) disclosure = {...disclosure, [id]: {...disclosure[id], busy: false, error: error.message}}
    }
  }
  function toggleThread(id) {
    const state = disclosure[id]
    disclosure = {...disclosure, [id]: {...state, open: !state?.open, error: ''}}
    if (!state?.open && !state?.data) {
      disclosure[id].busy = true
      void refreshThreadRows(id)
    }
  }
  function canSelect() { return !searching }
  function select(key, row, event) {
    if (!canSelect() || bulkBusy) return
    swipeRow = null
    const next = new Map(selection)
    if (event?.shiftKey) {
      const range = mailRange(visibleTargets, rangeAnchor, key)
      if (range.length < 2) rangeAnchor = key
      for (const target of range) for (const member of target.row.Members) next.set(member.id, member)
    } else {
      const remove = selectedState([row], selection).checked
      for (const member of row.Members) {
        if (remove) next.delete(member.id)
        else next.set(member.id, member)
      }
      rangeAnchor = key
    }
    selection = next
  }
  function selectGroup(group) {
    const next = new Map(selection)
    const remove = selectedState(group, selection).checked
    for (const row of group) for (const member of row.Members) {
      if (remove) next.delete(member.id)
      else next.set(member.id, member)
    }
    selection = next
  }
  function clearSelection() {
    selection = new Map()
    selectionMode = false
    rangeAnchor = ''
  }
  async function bulk(kind, folder) {
    if (!selection.size || bulkBusy) return
    const members = [...selection.values()]
    bulkBusy = true
    try {
      const response = await post('/messages/bulk', {action: kind, folder, message: members.map(m => `${m.id}:${m.folder}:${m.key}`)})
      bulkDialog?.close()
      clearSelection()
      if (kind === 'read' || kind === 'unread') {
        applyBulkRead(response)
        offerReadUndo(kind === 'read' ? 'Marked read' : 'Marked unread', response.undo_token)
      } else if (response?.ids?.length) {
        applyMoves(response.ids)
        offerMoveUndo(moveLabels[kind], response.ids, response.undo_token)
      }
    } catch (error) {
      bulkError = error.message
      toast(error.message)
      if (error.status === 409) queueRefresh()
    } finally { bulkBusy = false }
  }
  async function moveSelection() {
    if (selectedAccounts.size !== 1) return
    bulkFolders = []
    bulkError = ''
    bulkFolder = ''
    bulkDialog.showModal()
    try { bulkFolders = await api(`/messages/bulk/folders?account=${encodeURIComponent([...selectedAccounts][0])}`) }
    catch (error) { bulkError = error.message }
  }
  async function showMenu(event, item) {
    const {row, parent, key} = item
    focused = key
    const menu = {x: event.clientX, y: event.clientY, key}
    contextMenu = menu
    const thread = !parent && row.Count > 1
    try {
      const data = await api(`/rowmenu/${row.RootID}${thread ? '?t=1' : ''}`)
      if (contextMenu?.key === menu.key) contextMenu = {...menu, data, row, thread}
    } catch (error) { contextMenu = null; toast(error.message) }
  }
  function revealSwipe(key, direction) {
    if (direction) swipeRow = {key, direction, top: listScroller?.scrollTop || 0}
    else if (swipeRow?.key === key) swipeRow = null
  }
  function closeOtherSwipe(event) {
    if (swipeRow && event.target.closest('[data-swipe-row]')?.dataset.swipeRow !== swipeRow.key) swipeRow = null
  }
  function gesture(kind, item) {
    const {row, parent} = item
    if (kind === 'open') { openRow(row, !!parent); return }
    if (!kind || kind === 'none') return
    const intent = mailGesture(kind, row, parent)
    return action(intent.kind, row.LatestMessage, intent.whole, {seed: row.RootID, allStarred: row.AllStarred})
  }
  function prefetch(id) {
    clearTimeout(prefetchTimer)
    if (!id || prefetchCache.has(id) || navigator.connection?.saveData) return
    prefetchTimer = setTimeout(() => {
      prefetchCache.add(id)
      if (prefetchCache.size > 40) prefetchCache.delete(prefetchCache.values().next().value)
      fetch(`/messages/${id}/body`, {priority: 'low'}).then(response => response.body?.cancel()).catch(() => {})
    }, 210)
  }
  function setFilter(value) {
    storedFilter = value
    saveLocal('mail-filter', value)
    const path = new URL(url, location.origin)
    path.searchParams.set('filter', value)
    navigate(path.pathname + path.search, true)
    clearSelection()
    if (value === 'unread') clearDelayed()
  }
  async function saveSearch(event) {
    event.preventDefault()
    try {
      const form = event.currentTarget
      const result = await post('/search/saved', form)
      saved = result.Saved || []
      return true
    } catch (error) { toast(error.message) }
  }
  function queueUnread() {
    clearTimeout(unreadTimer)
    unreadTimer = setTimeout(async () => {
      try { unread = await api('/unread'); emit('unread', unread.inbox) } catch { /* refreshed after reconnect */ }
    }, 120)
  }
  function queueRefresh() {
    clearTimeout(eventsTimer)
    eventsTimer = setTimeout(() => {
      if (listing) return
      const path = searching ? searchPath + '&save=0' : listRequest
      void loadList(path).catch(() => {})
      if ((listPath !== '/' || searching) && (!accounts.length || accounts.some(account => !account.Folders?.length))) void refreshSidebar()
    }, 220)
  }
  async function refreshSidebar() {
    try {
      const data = await api('/mail/sidebar')
      if (data.Sidebar) meta = {Sidebar: data.Sidebar}
      saved = data.Saved || []
    } catch { /* existing folders remain visible */ }
  }
  async function refresh() {
    if (refreshing) return
    refreshing = true
    try {
      await post('/refresh', {})
      toast('Syncing all accounts…')
      queueRefresh()
    } catch (error) { toast(error.message) }
    finally { refreshing = false }
  }
  function resize(value) {
    width = Math.max(240, Math.min(700, value))
    saveLocal('mail-list-width', width)
  }
  function startResize(event) {
    event.currentTarget.setPointerCapture(event.pointerId)
    resizer = {x: event.clientX, width}
  }
  function resizeDrag(event) { if (resizer) resize(resizer.width + event.clientX - resizer.x) }
  function resizeKey(event) {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
    event.preventDefault()
    resize(event.key === 'Home' ? 240 : event.key === 'End' ? 700 : width + (event.key === 'ArrowLeft' ? -20 : 20))
  }
  function listScroll(event) {
    const node = event.currentTarget
    listScrolled = node.scrollTop > 1
    if (swipeRow && Math.abs(node.scrollTop - swipeRow.top) > 8) swipeRow = null
    listHeaderHidden = listHeaderScroll.read(node, {
      threshold: listHeaderHeight,
      hold: selectionMode || selection.size > 0 || listHeader?.matches(':focus-within'),
    })
    if (!window.IntersectionObserver) pageIfNearEnd(node)
  }
  function searchFocus() {
    listHeaderHidden = listHeaderScroll.reset()
    searchField?.focus({preventScroll: true})
  }
  function listTop() {
    return Math.max(listScroller.getBoundingClientRect().top, listHeader?.getBoundingClientRect().bottom || 0)
  }
  function scrollToTop() {
    const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches
    listScroller?.scrollTo({top: 0, behavior: reduced ? 'instant' : 'smooth'})
  }
  function openDate() {
    const first = visibleRows.find(row => {
      const anchor = listScroller?.querySelector(`[data-row-key="${CSS.escape(row.RootID)}"]`)
      return anchor && anchor.getBoundingClientRect().bottom > listTop()
    })
    const now = new Date()
    const today = [now.getFullYear(), now.getMonth() + 1, now.getDate()].map((part, i) => i ? String(part).padStart(2, '0') : part).join('-')
    jumpDate = date || first?.Day || today
    dateDialog.showModal()
  }
  function jump(event) {
    event.preventDefault()
    if ((!pageThrough || jumpDate >= pageThrough) && (!date || jumpDate <= date)) {
      const row = visibleRows.find(row => row.Day <= jumpDate)
      const anchor = row && listScroller?.querySelector(`[data-row-key="${CSS.escape(row.RootID)}"]`)
      if (anchor) {
        dateDialog.close()
        const top = listScroller.scrollTop + anchor.getBoundingClientRect().top - listTop()
        const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches
        listScroller.scrollTo({top, behavior: reduced ? 'instant' : 'smooth'})
        if (!reduced) anchor.animate([{backgroundColor: 'rgb(99 102 241 / .35)'}, {}], {duration: 650})
        return
      }
    }
    const params = new URLSearchParams({f: scopeValue || 'u', date: jumpDate})
    if (explicitFilter !== null) params.set('filter', filter)
    dateDialog.close()
    navigate(`/?${params}`)
  }
  function attachRefresh(node) {
    const view = url
    return attachPullRefresh(node, {
      enabled: () => !refreshing && !sidebar && url === view,
      update: progress => pullProgress = progress,
      refresh,
    })
  }
  function moveFocus(next) {
    if (!visibleTargets.length) return
    const index = visibleTargets.findIndex(item => item.key === focused)
    const target = next === Infinity ? visibleTargets.at(-1) : next === -Infinity ? visibleTargets[0] : visibleTargets[Math.max(0, Math.min(visibleTargets.length - 1, index + next))]
    focused = target.key
    tick().then(() => {
      const node = listScroller?.querySelector(`[data-row-key="${CSS.escape(target.key)}"]`)
      node?.focus({preventScroll: true}); node?.scrollIntoView({block: 'nearest'})
    })
  }
  function keyboard(event, body = false) {
    if (event.defaultPrevented || event.isComposing || event.metaKey || event.ctrlKey || event.altKey || contextMenu && event.key !== 'Escape') return
    const target = event.target
    if (target?.closest?.('input,textarea,select,[contenteditable=true],dialog') || (!body && document.querySelector('dialog:modal'))) return
    if (event.key === 'Escape') {
      if (contextMenu) contextMenu = null
      else if (swipeRow) swipeRow = null
      else if (sidebar) closeSidebar()
      else if (selection.size || selectionMode) clearSelection()
      else if (target?.closest?.('details[open]')) { const details = target.closest('details'); details.open = false; details.querySelector('summary')?.focus() }
      else if (readerPath) back()
      else return
      event.preventDefault()
      return
    }
    if (event.key === 'Enter' && target?.closest?.('button,a,summary')) return
    const pressed = event.key === ' ' ? 'Space' : event.key
    const key = Object.entries(app.Keybindings || prefs.Keybindings || {}).find(([, binding]) => binding === pressed)?.[0]
    const selected = visibleTargets.find(item => item.key === focused) || visibleTargets[0]
    const readerMsg = readView?.Latest || readView?.Msg
    const inReader = body || readerFocus?.contains(document.activeElement)
    if (key === 'search') searchFocus()
    else if (key === 'focus_list') moveFocus(0)
    else if (key === 'focus_reading' && readerMsg) readerFocus?.focus()
    else if (key === 'cycle_filter' && !searching) setFilter(({'': 'unread', unread: 'starred', starred: ''})[filter] || '')
    else if (['next', 'previous', 'first', 'last'].includes(key)) {
      const amount = ({next: 1, previous: -1, first: -Infinity, last: Infinity})[key]
      if (inReader) {
        const scroll = body ? target?.ownerDocument?.scrollingElement : readerFocus?.querySelector('[data-thread-scroll]') || readerFocus?.querySelector('iframe')?.contentDocument?.scrollingElement
        if (scroll) {
          if (Number.isFinite(amount)) scroll.scrollBy({top: amount * 100})
          else scroll.scrollTo({top: amount > 0 ? scroll.scrollHeight : 0})
        }
      } else {
        if (!focused && amount === -1) moveFocus(-Infinity)
        else moveFocus(amount)
      }
    } else if (['reply', 'reply_all', 'forward'].includes(key) && readerMsg) {
      void action(key === 'reply_all' ? 'replyall' : key, readerMsg)
    } else if (key === 'open' && selected) openRow(selected.row, !!selected.parent)
    else if (key === 'toggle_thread' && !inReader && selected?.row.Count > 1) toggleThread(selected.row.RootID)
    else if (key === 'toggle_selection' && selected && !inReader && canSelect()) select(selected.key, selected.row)
    else if (['mark_read', 'mark_unread', 'star', 'archive', 'delete', 'delete_alt', 'spam'].includes(key)) {
      const kind = ({mark_read: 'read', mark_unread: 'unread', delete_alt: 'delete'})[key] || key
      const held = event.code || event.key
      if (!event.repeat) bulkKeys.delete(held)
      if (event.repeat && bulkKeys.has(held)) { event.preventDefault(); return }
      if (selection.size && kind !== 'star') { if (!event.repeat) { bulkKeys.add(held); void bulk(kind) } }
      else if (inReader && readerMsg) void action(kind, readerMsg, !!readView.Thread, {allStarred: readView.Thread?.AllStarred ?? readerMsg.IsStarred, reader: true})
      else if (selected) void action(kind, selected.row.LatestMessage, selected.row.Count > 1, {seed: selected.row.RootID, allStarred: selected.row.AllStarred})
      else return
    } else return
    event.preventDefault()
  }
  onMount(() => {
    const listeners = new Map()
    function listen(type, fn) { window.addEventListener(`mimux:${type}`, fn); listeners.set(type, fn) }
    listen('read-state', event => {
      try {
        const data = JSON.parse(event.detail)
        const exists = rows.some(row => row.Members.some(member => member.id === data.id))
        applyRead(data)
        if (!exists && !data.read && !searching) queueRefresh()
        queueUnread()
      } catch { /* tolerate interrupted streams */ }
    })
    for (const type of ['new-mail', 'reconnect']) listen(type, () => { queueRefresh(); queueUnread() })
    listen('sync-status', () => { queueUnread(); if (!accounts.length || accounts.some(account => !account.Folders?.length)) queueRefresh() })
    if (listPath !== '/' || searching) void refreshSidebar()
    queueUnread()
    const visibility = () => { if (!document.hidden) {queueRefresh(); queueUnread()} }
    document.addEventListener('visibilitychange', visibility)
    return () => {
      for (const [type, fn] of listeners) window.removeEventListener(`mimux:${type}`, fn)
      document.removeEventListener('visibilitychange', visibility)
      clearTimeout(eventsTimer); clearTimeout(unreadTimer); clearTimeout(prefetchTimer)
      pendingList?.abort(); pendingReader?.abort(); pageRequest?.abort(); clearDelayed()
    }
  })
</script>

<svelte:window onkeydown={keyboard}/>
<MailSidebar {app} {accounts} {saved} {statuses} {drawerActions} {unread} current={scopeValue} {filter} {setFilter} updateSaved={value => saved = value || []} {refresh} syncing={syncing || refreshing} open={sidebar} close={closeSidebar}/>

{#snippet rowItem(row, options = {})}
  {const parent = $derived(options.parent)}
  {const key = $derived(parent ? `sub:${row.RootID}` : row.RootID)}
  {const item = $derived({row, parent, key})}
  {const href = $derived(readerLink(row, !!parent))}
  {const checked = $derived(selectedState([row], selection))}
  <MailRow {row} {prefs} {href} unified={!!list?.Unified} active={focused === key || (parent ? messageID : threadID || messageID) === row.RootID} editing={href.startsWith('/compose')} terms={searching ? list?.Terms : []} sub={!!parent} selected={checked.checked} mixed={checked.mixed} selecting={selection.size > 0 || selectionMode} selectable={canSelect()}
    swipeOpen={swipeRow?.key === key ? swipeRow.direction : 0} onreveal={direction => revealSwipe(key, direction)}
    arriving={() => arrivingRows.has(row.RootID)} departing={() => departingRows.has(row.RootID)}
    expanded={disclosure[row.RootID]?.open} open={() => openRow(row, !!parent)} focus={() => focused = key} toggle={() => toggleThread(row.RootID)} select={event => select(key, row, event)} star={() => gesture('star', item)} menu={event => showMenu(event, item)} gesture={kind => gesture(kind, item)} {prefetch}/>
{/snippet}

<div class="relative flex min-w-0 flex-1">
  <section aria-label="Message list" class={["mail-list relative flex min-h-0 min-w-0 flex-col max-md:w-full md:shrink-0 md:border-r md:border-zinc-800", {"mobile-hidden": !!readerPath}]} style:--list-width={`${width}px`}>
    {#if pullProgress > 0}
      <div aria-hidden="true" data-pull-refresh={pullProgress === 1 ? 'ready' : 'pulling'}
        class="pull-refresh pointer-events-none absolute top-16 left-1/2 z-[31] grid size-9 place-items-center rounded-full border border-zinc-600 bg-zinc-800 text-zinc-100 shadow-lg"
        style:--pull-progress={pullProgress}>
        <Icon name="arrow-path" class={`size-4 ${refreshing ? 'motion-safe:animate-spin' : ''}`}/>
      </div>
    {/if}
    <div bind:this={listScroller} {@attach attachRefresh} role="group" aria-label="Scrollable messages" tabindex="-1"
      class="flex min-h-0 flex-1 flex-col overflow-y-auto overscroll-y-none outline-none"
      onscroll={listScroll} onpointerdown={closeOtherSwipe}>
      <div bind:this={listHeader} bind:offsetHeight={listHeaderHeight}
        class="list-header sticky top-0 z-30 shrink-0 bg-zinc-900"
        data-scroll-hidden={listHeaderHidden && !selectionMode && !selection.size ? '' : undefined}>
        <MailSearch current={currentFolder} results={searching ? list : null} {prefs} bind:field={searchField}/>
        <div class="flex items-center gap-2 border-b border-zinc-800 px-3 py-1.5">
          {#if searching}<a href="/" title="Back to inbox" aria-label="Back to inbox" class="rounded p-1 text-zinc-400 hover:bg-zinc-800 hover:text-zinc-100"><Icon name="arrow-left" class="size-4"/></a>{/if}
          {#if !searching && visibleRows.length && (selectionMode || selection.size)}
            {const state = $derived(selectedState(visibleRows, selection))}
            <input type="checkbox" aria-label="Select all shown messages" checked={state.checked} indeterminate={state.mixed} onchange={() => selectGroup(visibleRows)} class="cursor-pointer accent-indigo-500">
          {/if}
          <h1 class="min-w-0 flex-1 truncate text-sm font-medium text-zinc-100">{listTitle}</h1>
          {#if searching && list}<span class="text-xs text-zinc-500">{list.Count} local {list.Count === 1 ? 'result' : 'results'}</span>{/if}
          <button aria-label="Go to top" title="Go to top" disabled={!listScrolled} class="rounded p-1 text-zinc-400 hover:bg-zinc-800 disabled:invisible" onclick={scrollToTop}><Icon name="arrow-up" class="size-4"/></button>
          {#if !searching && visibleRows.length}<button aria-pressed={selectionMode || selection.size > 0} title="Select messages" aria-label="Select messages" class="rounded p-1 text-zinc-400 hover:bg-zinc-800 aria-pressed:text-indigo-300" onclick={() => {if (selectionMode || selection.size) clearSelection(); else selectionMode = true}}><Icon name="check-circle" class="size-4"/></button>{/if}
          {#if !searching}<button aria-label="Jump to date" title="Jump to date" class="rounded p-1 text-zinc-400 hover:bg-zinc-800" onclick={openDate}><Icon name="calendar-days" class="size-4"/></button>{/if}
        </div>
        {#if selection.size || selectionMode}
          <div class="flex flex-wrap items-center gap-1 border-b border-indigo-500/25 bg-indigo-500/10 px-2 py-1.5 text-xs text-zinc-300" aria-label="Bulk actions">
            <span class="mr-auto px-1 text-indigo-300">{selection.size} selected</span>
            {#each [['read', 'Mark read', 'envelope-open'], ['unread', 'Mark unread', 'envelope'], ['archive', 'Archive', 'archive-box'], ['spam', 'Spam', 'exclamation-circle'], ['delete', 'Delete', 'trash']] as [kind, label, icon]}
              <button disabled={bulkBusy || !selection.size} aria-label={label} title={label} class="rounded p-1 hover:bg-zinc-800 disabled:opacity-40" onclick={() => bulk(kind)}><Icon name={icon} class="size-4"/></button>
            {/each}
            <button disabled={bulkBusy || selectedAccounts.size !== 1} aria-label="Move selected" title="Move selected" class="rounded p-1 hover:bg-zinc-800 disabled:opacity-40" onclick={moveSelection}><Icon name="folder" class="size-4"/></button>
            <button aria-label="Clear selection" class="rounded p-1 hover:bg-zinc-800" onclick={clearSelection}><Icon name="x-mark" class="size-4"/></button>
          </div>
        {/if}
        {#if date && !searching}
          <div class="flex items-center gap-2 border-b border-zinc-800 px-3 py-1.5 text-xs text-zinc-400"><span class="mr-auto">Through {list?.JumpLabel || date}</span><a href={scopeValue ? `/?f=${scopeValue}` : '/'} class="text-indigo-300 hover:underline">Back to newest</a></div>
        {/if}
      </div>
      {#if listing}
        <div role="status" class="space-y-3 p-3"><span class="sr-only">Loading messages…</span>{#each Array(6) as _}<div class="flex animate-pulse gap-3" aria-hidden="true"><div class="size-8 shrink-0 rounded-full bg-zinc-800"></div><div class="flex-1 space-y-2"><div class="h-2 w-1/3 rounded bg-zinc-800"></div><div class="h-3 w-2/3 rounded bg-zinc-800"></div></div></div>{/each}</div>
      {:else if listError}
        <p role="alert" class="p-6 text-center text-sm text-red-300">{listError}</p>
      {:else}
        {#if searching && list}
          {#await import('./ProviderSearch.svelte')}
            <div class="min-h-12" aria-busy="true"></div>
          {:then {default: ProviderSearch}}
            <ProviderSearch {list} {accounts} {patchMessage} {saveSearch} additional={additional.length}
              bind:messages={providerMessages} bind:phase={providerPhase}/>
          {:catch}
            <p class="p-3 text-xs text-amber-300" role="alert">Couldn’t load provider search. Reload to try again.</p>
          {/await}
          {#if providerRows.length}
            <ul aria-label="Additional provider matches">{#each providerRows as row (row.RootID)}{@render rowItem(row)}{/each}</ul>
            {#if additional.length > providerRows.length}
              <button onclick={() => providerLimit += 100} class="w-full py-3 text-xs text-indigo-300 hover:bg-zinc-800">Show more provider matches ({additional.length - providerRows.length} remaining)</button>
            {/if}
            {#if groups.length}<h2 class="bg-zinc-800 px-3 py-2 text-xs font-medium text-zinc-200">Local results</h2>{/if}
          {/if}
        {/if}
        {#if groups.length}
          {#each groups as group (group.key)}
            {#if group.label}
              {const state = $derived(selectedState(group.rows, selection))}
              <div class="flex items-center gap-2 border-b border-zinc-800/60 px-3 py-1.5 text-xs font-medium text-zinc-500">
                {#if !searching && (selectionMode || selection.size)}<input type="checkbox" aria-label={`Select all shown conversations from ${group.label}`} checked={state.checked} indeterminate={state.mixed} onchange={() => selectGroup(group.rows)} class="cursor-pointer accent-indigo-500">{/if}
                <span>{group.label}</span>{#if searching}<span class="ml-auto">{group.rows.length}</span>{/if}
              </div>
            {/if}
            <ul>
              {#each group.rows as row (row.RootID)}
                {@render rowItem(row)}
                {#if disclosure[row.RootID]?.open}
                  {const state = $derived(disclosure[row.RootID])}
                  {#if state.busy}<li class="px-9 py-2 text-xs text-zinc-500" role="status">Loading conversation…</li>
                  {:else if state.error}<li class="px-9 py-2 text-xs text-red-300">{state.error}<button class="ml-2 underline" onclick={() => refreshThreadRows(row.RootID)}>Retry</button></li>
                  {:else if state.data}{#each state.data.Msgs as message (message.ID)}{@render rowItem(messageRow(message), {parent: row.RootID})}{/each}{/if}
                {/if}
              {/each}
            </ul>
          {/each}
        {:else if !cursor && !providerRows.length && !['searching', 'partial'].includes(providerPhase)}
          {#if searching}
            <EmptyState icon="magnifying-glass" title={list?.Q ? providerPhase === 'idle' ? 'No local matches' : 'No matches found' : 'Search your mail'}
              description={list?.Q ? 'Try different keywords or remove a filter.' : 'Enter a name, subject or phrase to get started.'}/>
          {:else if filter}
            <EmptyState icon={filter === 'unread' ? 'check-circle' : 'star'} title={filter === 'unread' ? 'All caught up' : 'No starred messages'}
              description={filter === 'unread' ? 'You’ve read every message in this view.' : 'Star a message to find it here.'}>
              <button onclick={() => setFilter('')} class="rounded-md bg-zinc-800 px-3 py-2 text-sm text-indigo-300 hover:bg-zinc-700">Show all messages</button>
            </EmptyState>
          {:else}
            <EmptyState icon="inbox" title="No messages here" description={date ? 'Try a more recent date.' : 'Messages will appear here as they arrive.'}/>
          {/if}
        {/if}
        {#if cursor && filter !== 'unread' && !searching}<button bind:this={sentinel} onclick={loadMore} disabled={loadingMore} class="w-full px-3 py-3 text-xs text-zinc-500 hover:bg-zinc-800/60 hover:text-zinc-300">{loadingMore ? 'Loading older messages…' : pageError ? 'Retry loading older messages' : 'Load older messages'}</button>{#if pageError}<p role="alert" class="px-3 pb-3 text-center text-xs text-red-300">{pageError}</p>{/if}{/if}
      {/if}
    </div>
  </section>

  <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (A focusable separator exposes the window splitter keyboard interaction.) -->
  <div class="relative z-20 hidden w-1.5 shrink-0 cursor-col-resize hover:bg-indigo-500/40 focus-visible:bg-indigo-500/40 md:block" role="separator" aria-label="Resize message list" aria-orientation="vertical" aria-valuemin="240" aria-valuemax="700" aria-valuenow={width} tabindex="0" onpointerdown={startResize} onpointermove={resizeDrag} onpointerup={() => resizer = undefined} onpointercancel={() => resizer = undefined} onkeydown={resizeKey}></div>

  <div id="reading-pane" aria-label="Reading pane" class={["relative min-w-0 flex-1 overflow-hidden", {"mobile-hidden": !readerPath}]} aria-busy={readPending}>
    {#if readPending}
      <div class="p-4" role="status"><button onclick={back} aria-label="Back to list" class="mb-4 rounded p-1.5 text-zinc-400 hover:bg-zinc-800 md:hidden"><Icon name="arrow-left" class="size-5"/></button><div class="space-y-3 motion-safe:animate-pulse" aria-hidden="true"><div class="h-4 w-2/3 rounded bg-zinc-800"></div><div class="h-3 w-1/2 rounded bg-zinc-800"></div><div class="h-3 w-3/4 rounded bg-zinc-800"></div></div><p class="mt-4 text-sm text-zinc-500" data-reading-waiting>{readWaiting ? 'Waiting for this account to finish syncing…' : 'Loading message…'}</p></div>
    {:else if readError}
      <div class="grid h-full place-content-center gap-2 p-6 text-center text-sm text-zinc-400" role="alert"><p>{readError}</p><button class="rounded bg-zinc-800 px-3 py-1.5" onclick={() => {pendingReader?.abort(); pendingReader = new AbortController(); loadReader(readerPath, filter === 'unread', pendingReader)}}>Try again</button><button class="rounded px-3 py-1.5 hover:bg-zinc-800" onclick={back}>Back to list</button></div>
    {:else if readView}
      {#key readerPath}<Reader view={readView} {prefs} {back} onaction={action} onexpanded={scheduleRead} onlabels={onLabels} onbodykey={e => keyboard(e, true)} bind:focus={readerFocus}/>{/key}
    {:else}
      <div class="flex h-full overflow-auto">
        <EmptyState icon="envelope-open" title="Select a message" description="Open a conversation to read it here."/>
      </div>
    {/if}
  </div>
</div>

<dialog bind:this={dateDialog} aria-labelledby="mail-date-title" class="m-auto w-[min(90vw,24rem)] rounded-md border border-zinc-700 bg-zinc-900 p-4 text-zinc-300 backdrop:bg-black/60">
  <form class="grid gap-3" onsubmit={jump}>
    <h2 id="mail-date-title" class="font-semibold text-zinc-100">Jump to date</h2>
    <label class="grid gap-1 text-sm">Date<input bind:value={jumpDate} type="date" required min="0001-01-01" max="9999-12-31" class="rounded border border-zinc-700 bg-zinc-950 px-2 py-1.5"></label>
    <div class="flex justify-end gap-2 text-sm"><button type="button" class="rounded px-3 py-1.5 hover:bg-zinc-800" onclick={() => dateDialog.close()}>Cancel</button><button class="rounded bg-indigo-600 px-3 py-1.5 text-white hover:bg-indigo-500">Jump</button></div>
  </form>
</dialog>
<dialog bind:this={bulkDialog} aria-labelledby="mail-bulk-move-title" class="m-auto w-[min(90vw,24rem)] rounded-md border border-zinc-700 bg-zinc-900 p-4 text-zinc-300 backdrop:bg-black/60">
  <form class="grid gap-3" onsubmit={event => {event.preventDefault(); bulk('move', bulkFolder)}}>
    <h2 id="mail-bulk-move-title" class="font-semibold text-zinc-100">Move selected messages</h2>
    <label class="grid gap-1 text-sm">Folder<select bind:value={bulkFolder} required class="rounded border border-zinc-700 bg-zinc-950 px-2 py-1.5"><option value="" disabled>Choose a folder</option>{#each bulkFolders as folder (folder.id)}<option value={folder.id}>{folder.label}</option>{/each}</select></label>
    {#if bulkError}<p class="text-xs text-red-300" role="alert">{bulkError}</p>{/if}
    <div class="flex justify-end gap-2 text-sm"><button type="button" class="rounded px-3 py-1.5 hover:bg-zinc-800" onclick={() => bulkDialog.close()}>Cancel</button><button disabled={bulkBusy || !bulkFolder} class="rounded bg-indigo-600 px-3 py-1.5 text-white disabled:opacity-40">Move</button></div>
  </form>
</dialog>
{#if contextMenu}
  <button aria-label="Close message actions" class="fixed inset-0 z-40 cursor-default" onclick={() => contextMenu = null}></button>
  <div class="fixed z-50 max-h-[60vh] w-48 overflow-y-auto rounded-md border border-zinc-700 bg-zinc-900 p-1 shadow-xl" style:left={`${Math.max(4, Math.min(innerWidth - 196, contextMenu.x))}px`} style:top={`${Math.max(4, Math.min(innerHeight - 240, contextMenu.y))}px`}>
    {#if contextMenu.data}
      {const {data, row, thread} = $derived(contextMenu)}
      <Actions message={data.Msg} menu={data.QAMenu} folders={data.Folders} {thread} unread={row.Unread} starred={row.Starred} allStarred={row.AllStarred} contextual run={kind => {contextMenu = null; void action(kind === 'unread' && row.Unread ? 'read' : kind, data.Msg, thread, {seed: row.RootID, allStarred: row.AllStarred})}} choose={folder => {contextMenu = null; void action('move', data.Msg, false, {folder})}}/>
      <div class="border-t border-zinc-800 px-1.5 py-1"><MessageLabels message={data.Msg} known={data.Known} changed={value => { onLabels(value); contextMenu = null }}/></div>
    {:else}<p class="p-2 text-xs text-zinc-500" role="status">Loading actions…</p>{/if}
  </div>
{/if}

<style>
  .pull-refresh {
    opacity: min(1, calc(2 * var(--pull-progress)));
    translate: -50% calc(1.25rem * var(--pull-progress));
    transition: opacity 100ms, translate 75ms ease-out;
  }
  .pull-refresh[data-pull-refresh="ready"] { background: var(--color-indigo-600); border-color: var(--color-indigo-300); color: white; }
  @media (prefers-reduced-motion: reduce) { .pull-refresh { translate: -50% 0; transition: none; } }
  .list-header { transition: transform 180ms cubic-bezier(.2, .75, .3, 1); }
  .list-header[data-scroll-hidden]:not(:focus-within) { transform: translateY(-100%); pointer-events: none; }
  .list-header:focus-within { transition-duration: 0s; }
  @media (min-width: 48rem) { .mail-list { width: min(var(--list-width), 47vw) } }
  @media (max-width: 47.999rem) { .mobile-hidden { display: none } }
</style>
