<script>
  import {slide} from 'svelte/transition'
  import Icon from '../Icon.svelte'
  import Avatar from './Avatar.svelte'
  import Highlight from './Highlight.svelte'
  import {actionIcons, actionLabels, fullTime, mailGesture, mailSwipe, relativeTime, sender, subject, swipeActionWidth} from './state.js'

  let {row, prefs, unified = false, href, active = false, editing = false, terms = [], sub = false,
    selected = false, mixed = false, selecting = false, selectable = true, expanded = false, open, focus, toggle, select, star,
    menu, gesture, prefetch, swipeOpen = 0, onreveal, arriving = () => false, departing = () => false} = $props()
  let msg = $derived(row.LatestMessage)
  let avatars = $derived(prefs.ShowAvatar !== false)
  let showCheckbox = $derived(selecting || selected || mixed || !avatars)
  let rowKey = $derived(sub ? `sub:${row.RootID}` : row.RootID)
  let sides = $derived([[-1, swipeKind(prefs.SwipeLeftAction)], [1, swipeKind(prefs.SwipeRightAction)]])
  let drag = $state(null)
  let commit = $state(null)
  let offset = $derived(commit?.offset ?? drag?.offset ?? swipeOpen * swipeActionWidth)
  let tracking
  let suppressClick = false
  let tapTimer, commitTimer
  let tapTime = 0
  const motion = () => !matchMedia('(prefers-reduced-motion: reduce)').matches
  const tones = {archive: 'bg-indigo-700', delete: 'bg-red-700', star: 'bg-amber-700'}
  $effect(() => () => { clearTimeout(tapTimer); clearTimeout(commitTimer) })

  function swipeKind(kind) { return kind && kind !== 'none' ? kind : '' }
  function actionFor(direction) { return direction < 0 ? sides[0][1] : direction > 0 ? sides[1][1] : '' }
  function swipeLabel(kind) {
    if (kind === 'open') return 'Open message'
    if (kind === 'star' && row.AllStarred) return 'Unstar'
    return actionLabels[mailGesture(kind, row).kind]
  }
  function rowTransition(node, enabled) {
    return enabled() && motion() ? slide(node, {duration: 170}) : {duration: 0}
  }

  function click(event) {
    if (event.altKey || event.button) return
    if (selectable && (event.ctrlKey || event.metaKey || event.shiftKey)) {
      event.preventDefault()
      select(event)
      focus()
      return
    }
    if (event.ctrlKey || event.metaKey || event.shiftKey) return
    event.preventDefault()
    if (suppressClick && event.detail) { suppressClick = false; return }
    if (commit) return
    if (swipeOpen) { onreveal(0); return }
    focus()
    if (editing || !prefs.RowDoubleAction || prefs.RowDoubleAction === 'none' || event.detail === 0) { open(); return }
    const now = performance.now()
    if (now - tapTime < 270 && tapTimer) {
      clearTimeout(tapTimer)
      tapTimer = null
      tapTime = 0
      gesture(prefs.RowDoubleAction)
    } else {
      tapTime = now
      tapTimer = setTimeout(() => { tapTimer = null; open() }, 245)
    }
  }
  function selectKey(event) {
    if (event.key !== ' ' && event.key !== 'Enter') return
    event.stopPropagation()
    if (!event.shiftKey) return
    event.preventDefault()
    if (!event.repeat) select(event)
  }
  function down(event) {
    if (event.button !== 0 || !event.isPrimary || selecting || commit || !event.target.closest('a[data-message-link]')) return
    suppressClick = false
    if (!actionFor(-1) && !actionFor(1)) return
    tracking = {id: event.pointerId, x: event.clientX, y: event.clientY, start: offset, width: event.currentTarget.clientWidth}
  }
  function move(event) {
    if (tracking?.id !== event.pointerId) return
    const dx = event.clientX - tracking.x, dy = event.clientY - tracking.y
    if (!drag) {
      if (Math.abs(dy) > 10 && Math.abs(dy) > Math.abs(dx)) { tracking = null; return }
      if (Math.abs(dx) < 12 || Math.abs(dx) < Math.abs(dy) * 1.2) return
      if (!tracking.start && !actionFor(Math.sign(dx))) return
      event.currentTarget.setPointerCapture(event.pointerId)
      clearTimeout(tapTimer)
      tapTimer = null
    }
    const movement = tracking.start + dx
    drag = mailSwipe(actionFor(Math.sign(movement)) ? movement : 0, tracking.width)
  }
  function end(event) {
    if (tracking?.id !== event.pointerId) return
    // A touch starts with implicit capture on the original child. Taking
    // capture on the row releases the child and bubbles its lost event here.
    if (event.type === 'lostpointercapture' && event.target !== event.currentTarget) return
    const width = tracking.width
    const release = drag
    tracking = null
    drag = null
    if (!release) return
    suppressClick = true
    if (event.type !== 'pointerup') { onreveal(0); return }
    const direction = Math.sign(release.offset)
    if (release.commit) {
      const kind = actionFor(direction)
      commit = {offset: direction * width}
      onreveal(0)
      commitTimer = setTimeout(async () => {
        try { await gesture(kind) }
        finally { commit = null }
      }, motion() ? 160 : 0)
    } else onreveal(release.reveal ? direction : 0)
  }
  function tapAction(kind) {
    onreveal(0)
    void gesture(kind)
  }
</script>
<li data-swipe-row={rowKey} data-swipe-open={swipeOpen || undefined} data-swipe-armed={drag?.commit || undefined}
  class={["relative isolate overflow-hidden border-b border-zinc-800/60", {"bg-zinc-800": active}]}
  onpointerdown={down} onpointermove={move} onpointerup={end} onpointercancel={end} onlostpointercapture={end}
  in:rowTransition|global={arriving} out:rowTransition|global={departing}>
  {#each sides as [side, kind] (side)}
    {#if kind}
      {const enabled = $derived(swipeOpen === side && !drag && !commit)}
      <button type="button" class={["swipe-action absolute inset-y-0 flex flex-col items-center justify-center gap-0.5 px-1 text-center text-xs font-medium text-white", side === -1 ? 'right-0' : 'left-0', tones[kind] || 'bg-blue-700', {"pointer-events-none": !enabled, dragging: !!drag, exposed: Math.sign(offset) === side}]}
        style:width={`${Math.max(swipeActionWidth, offset * side)}px`} style:z-index={Math.sign(offset) === side ? 1 : 0}
        aria-label={`${swipeLabel(kind)}: ${subject(row)}`} aria-hidden={!enabled} tabindex={enabled ? 0 : -1} onclick={() => tapAction(kind)}>
        <Icon name={kind === 'open' ? 'envelope-open' : actionIcons[mailGesture(kind, row).kind]} class="size-5"/>
        <span>{swipeLabel(kind)}</span>
      </button>
    {/if}
  {/each}
  <div class={["swipe-content relative z-10 flex min-w-0 items-start gap-2 px-2 py-2 hover:bg-zinc-800", sub ? 'pl-7' : '', active ? 'bg-zinc-800' : 'bg-zinc-900', {dragging: !!drag}]}
    style:transform={offset ? `translateX(${offset}px)` : null}>
    {#if row.Count > 1}
      <button onclick={toggle} aria-expanded={expanded} aria-label={`${expanded ? 'Hide' : 'Show'} the ${row.Count} messages in this thread`} class="mt-0.5 shrink-0 rounded p-1 text-zinc-500 hover:bg-zinc-700 hover:text-zinc-100"><Icon name="chevron-right" class={`size-3 ${expanded ? 'rotate-90' : ''}`}/></button>
    {/if}
    {#if selectable}
      <button type="button" role="checkbox" aria-label={`Select ${subject(row)}`} aria-checked={mixed ? 'mixed' : selected} onclick={select} onkeydown={selectKey}
        class={["row-select relative mt-0.5 grid shrink-0 cursor-pointer place-items-center rounded outline-none focus-visible:ring-2 focus-visible:ring-indigo-400", avatars ? 'size-8' : 'size-6', {"show-check": showCheckbox, "max-md:hidden": !showCheckbox && prefs.HideAvatarMobile}]}>
        {#if !showCheckbox}<span class="row-avatar pointer-events-none"><Avatar message={msg} {prefs}/></span>{/if}
        <span aria-hidden="true" class={["row-check pointer-events-none absolute grid size-4 place-items-center rounded border", selected || mixed ? 'border-indigo-500 bg-indigo-500 text-white' : 'border-zinc-500 bg-zinc-900']}>
          {#if selected}<Icon name="check" class="size-3"/>{:else if mixed}<span class="h-px w-2.5 bg-current"></span>{/if}
        </span>
      </button>
    {:else if prefs.ShowAvatar !== false}
      <span class={prefs.HideAvatarMobile ? 'max-md:hidden' : ''}><Avatar message={msg} {prefs}/></span>
    {/if}
    <a data-message-link data-row-key={rowKey} draggable="false" {href} tabindex={active ? 0 : -1} aria-current={active ? 'true' : undefined}
      onclick={click} onfocus={focus} onpointerenter={() => prefetch?.(msg.ID)} onpointerleave={() => prefetch?.('')}
      oncontextmenu={event => { if (!selecting) {event.preventDefault(); menu(event)} }}
      class="message-link min-w-0 flex-1 rounded outline-none focus-visible:ring-1 focus-visible:ring-indigo-400">
      <div class="flex items-center gap-1.5">
        <span class={["size-1.5 shrink-0 rounded-full bg-indigo-500 transition-[opacity,scale] duration-150", {"scale-75 opacity-0": !row.Unread}]}
          aria-label={row.Unread ? 'Unread' : undefined} aria-hidden={!row.Unread}></span>
        <span class="truncate text-xs transition-colors {row.Unread ? 'font-semibold text-zinc-100' : 'text-zinc-400'}"><Highlight text={row.Participants?.join(', ') || sender(msg)} {terms}/></span>
        {#if editing}<span class="shrink-0 rounded bg-amber-500/15 px-1 text-xs text-amber-300">Draft</span>{/if}
        {#if unified && prefs.ShowAccountBadge}<span style:background-color={prefs.AccountColors?.[msg.Account] || '#6366f1'} title={msg.AccountLabel} class="max-w-24 shrink-0 truncate rounded px-1 text-xs text-white">{msg.AccountLabel}</span>{/if}
        {#if prefs.ShowAttachMarker && (msg.StructureUnknown || msg.HasAttachment)}
          <span title={msg.StructureUnknown ? 'Attachment status unknown' : 'Has attachment'} class="shrink-0 text-zinc-500"><Icon name={msg.StructureUnknown ? 'question-mark-circle' : 'paper-clip'} class="size-3.5"/></span>
        {/if}
        {#if row.Count > 1}<span title={`${row.Count} messages`} class="shrink-0 rounded-full bg-zinc-700 px-1.5 text-xs text-zinc-200">{row.Count}</span>{/if}
        <time datetime={row.Latest} title={fullTime(row.Latest)} class="ml-auto shrink-0 text-xs text-zinc-500">{relativeTime(row.Latest)}</time>
      </div>
      <div class="truncate text-sm transition-colors {row.Unread ? 'font-medium text-zinc-100' : 'text-zinc-400'}"><Highlight text={subject(row)} {terms}/></div>
      {#if msg.Snippet}
        <div class={["snippet text-xs text-zinc-500", {"hide-desktop": prefs.PreviewDesktop === false, "hide-mobile": prefs.PreviewMobile === false}]} style:--desktop-lines={prefs.PreviewDesktopLines || 1} style:--mobile-lines={prefs.PreviewMobileLines || 1}><Highlight text={msg.Snippet} {terms}/></div>
      {/if}
      {#if prefs.ShowListLabels && msg.Labels?.length}<div class="mt-0.5 flex flex-wrap gap-1">{#each msg.Labels as label}<span class="rounded bg-zinc-800 px-1 text-xs text-zinc-400">{label}</span>{/each}</div>{/if}
    </a>
    <button onclick={star} title={row.AllStarred ? 'Unstar' : 'Star'} aria-label={`${row.AllStarred ? 'Unstar' : 'Star'}${row.Count > 1 ? ' thread' : ''}`} aria-pressed={row.AllStarred ? 'true' : row.Starred ? 'mixed' : 'false'} class="shrink-0 rounded p-0.5 hover:bg-zinc-700 hover:text-amber-300 {row.Starred ? 'text-amber-400' : 'text-zinc-600'}"><Icon name="star" class={`size-4 ${row.AllStarred ? 'fill-current' : ''}`}/></button>
  </div>
</li>

<style>
  .message-link { touch-action: pan-y pinch-zoom; }
  .swipe-content { transition: transform 165ms cubic-bezier(.2, .8, .25, 1), background-color 150ms; }
  .swipe-action {
    visibility: hidden;
    transition: width 165ms cubic-bezier(.2, .8, .25, 1), visibility 0s linear 165ms;
  }
  .swipe-action.exposed { visibility: visible; transition-delay: 0s; }
  .swipe-content.dragging, .swipe-action.dragging { transition: none; user-select: none; }
  .snippet { display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: var(--mobile-lines); line-clamp: var(--mobile-lines); overflow: hidden }
  .row-check { visibility: hidden }
  .row-select.show-check .row-check, .row-select:hover .row-check, .row-select:focus-visible .row-check { visibility: visible }
  .row-select:hover .row-avatar, .row-select:focus-visible .row-avatar { visibility: hidden }
  @media (max-width: 47.999rem) { .snippet.hide-mobile { display: none } }
  @media (min-width: 48rem) { .snippet { -webkit-line-clamp: var(--desktop-lines); line-clamp: var(--desktop-lines) } .snippet.hide-desktop { display: none } }
</style>
