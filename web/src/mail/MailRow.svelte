<script>
  import Icon from '../Icon.svelte'
  import Avatar from './Avatar.svelte'
  import Highlight from './Highlight.svelte'
  import {actionIcons, actionLabels, fullTime, relativeTime, sender, subject} from './state.js'

  let {row, prefs, unified = false, href, active = false, editing = false, terms = [], sub = false,
    selected = false, mixed = false, selecting = false, selectable = true, expanded = false, open, focus, toggle, select, star,
    menu, gesture, prefetch} = $props()
  let msg = $derived(row.LatestMessage)
  let avatars = $derived(prefs.ShowAvatar !== false)
  let showCheckbox = $derived(selecting || selected || mixed || !avatars)
  let swiping = $state(0)
  let ghost = $state('')
  let tracking
  let suppressClick = false
  let tapTimer
  let tapTime = 0
  let anchor = $state()
  $effect(() => () => clearTimeout(tapTimer))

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
    if (suppressClick) { suppressClick = false; return }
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
    if (event.button !== 0 || !event.target.closest('a[data-message-link]') || selecting) return
    suppressClick = false
    tracking = {id: event.pointerId, x: event.clientX, y: event.clientY}
  }
  function move(event) {
    if (tracking?.id !== event.pointerId) return
    const dx = event.clientX - tracking.x, dy = event.clientY - tracking.y
    if (!tracking.active && Math.abs(dy) > 10 && Math.abs(dy) > Math.abs(dx)) { tracking = null; return }
    const action = dx < 0 ? prefs.SwipeLeftAction : prefs.SwipeRightAction
    if (!action || action === 'none' || Math.abs(dx) < 12 && !tracking.active) return
    if (!tracking.active) anchor?.setPointerCapture(event.pointerId)
    tracking.active = true
    ghost = action
    swiping = Math.max(-116, Math.min(116, dx))
  }
  function end(event) {
    if (tracking?.id !== event.pointerId) return
    if (tracking.active) {
      suppressClick = true
      clearTimeout(tapTimer)
      tapTimer = null
      if (event.type === 'pointerup' && Math.abs(swiping) > 66 && ghost) gesture(ghost)
    }
    tracking = null
    swiping = 0
  }
</script>
<li class={["relative overflow-hidden border-b border-zinc-800/60", {"bg-zinc-800": active}]}>
  {#if swiping}
    <div aria-hidden="true" class="absolute inset-0 flex items-center gap-2 bg-indigo-800/70 px-4 text-xs text-white {swiping < 0 ? 'justify-end' : ''}"><Icon name={actionIcons[ghost]} class="size-4"/>{actionLabels[ghost]}</div>
  {/if}
  <div class="relative flex min-w-0 items-start gap-2 px-2 py-2 hover:bg-zinc-800/80 {sub ? 'pl-7' : ''} {active ? 'bg-zinc-800' : 'bg-zinc-900'}" style:transform={swiping ? `translateX(${swiping}px)` : null}>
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
    <a bind:this={anchor} data-message-link data-row-key={sub ? `sub:${row.RootID}` : row.RootID} {href} tabindex={active ? 0 : -1} aria-current={active ? 'true' : undefined}
      onclick={click} onfocus={focus} onpointerenter={() => prefetch?.(msg.ID)} onpointerleave={() => prefetch?.('')} onpointerdown={down} onpointermove={move} onpointerup={end} onpointercancel={end}
      oncontextmenu={event => { if (!selecting) {event.preventDefault(); menu(event)} }}
      class="min-w-0 flex-1 touch-pan-y rounded outline-none focus-visible:ring-1 focus-visible:ring-indigo-400">
      <div class="flex items-center gap-1.5">
        {#if row.Unread}<span class="size-1.5 shrink-0 rounded-full bg-indigo-500" aria-label="Unread"></span>{/if}
        <span class="truncate text-xs {row.Unread ? 'font-semibold text-zinc-100' : 'text-zinc-400'}"><Highlight text={row.Participants?.join(', ') || sender(msg)} {terms}/></span>
        {#if editing}<span class="shrink-0 rounded bg-amber-500/15 px-1 text-[10px] text-amber-300">Draft</span>{/if}
        {#if unified && prefs.ShowAccountBadge}<span style:background-color={prefs.AccountColors?.[msg.Account] || '#6366f1'} title={msg.AccountLabel} class="max-w-24 shrink-0 truncate rounded px-1 text-[10px] text-white">{msg.AccountLabel}</span>{/if}
        {#if prefs.ShowAttachMarker && (msg.StructureUnknown || msg.HasAttachment)}
          <span title={msg.StructureUnknown ? 'Attachment status unknown' : 'Has attachment'} class="shrink-0 text-zinc-500"><Icon name={msg.StructureUnknown ? 'question-mark-circle' : 'paper-clip'} class="size-3.5"/></span>
        {/if}
        {#if row.Count > 1}<span title={`${row.Count} messages`} class="shrink-0 rounded-full bg-zinc-700 px-1.5 text-[11px] text-zinc-200">{row.Count}</span>{/if}
        <time datetime={row.Latest} title={fullTime(row.Latest)} class="ml-auto shrink-0 text-[11px] text-zinc-500">{relativeTime(row.Latest)}</time>
      </div>
      <div class="truncate text-sm {row.Unread ? 'font-medium text-zinc-100' : 'text-zinc-400'}"><Highlight text={subject(row)} {terms}/></div>
      {#if msg.Snippet}
        <div class={["snippet text-xs text-zinc-500", {"hide-desktop": prefs.PreviewDesktop === false, "hide-mobile": prefs.PreviewMobile === false}]} style:--desktop-lines={prefs.PreviewDesktopLines || 1} style:--mobile-lines={prefs.PreviewMobileLines || 1}><Highlight text={msg.Snippet} {terms}/></div>
      {/if}
      {#if prefs.ShowListLabels && msg.Labels?.length}<div class="mt-0.5 flex flex-wrap gap-1">{#each msg.Labels as label}<span class="rounded bg-zinc-800 px-1 text-[10px] text-zinc-400">{label}</span>{/each}</div>{/if}
    </a>
    <button onclick={star} title={row.AllStarred ? 'Unstar' : 'Star'} aria-label={`${row.AllStarred ? 'Unstar' : 'Star'}${row.Count > 1 ? ' thread' : ''}`} aria-pressed={row.AllStarred ? 'true' : row.Starred ? 'mixed' : 'false'} class="shrink-0 rounded p-0.5 hover:bg-zinc-700 hover:text-amber-300 {row.Starred ? 'text-amber-400' : 'text-zinc-600'}"><Icon name="star" class={`size-4 ${row.AllStarred ? 'fill-current' : ''}`}/></button>
  </div>
</li>

<style>
  .snippet { display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: var(--mobile-lines); line-clamp: var(--mobile-lines); overflow: hidden }
  .row-check { visibility: hidden }
  .row-select.show-check .row-check, .row-select:hover .row-check, .row-select:focus-visible .row-check { visibility: visible }
  .row-select:hover .row-avatar, .row-select:focus-visible .row-avatar { visibility: hidden }
  @media (max-width: 47.999rem) { .snippet.hide-mobile { display: none } }
  @media (min-width: 48rem) { .snippet { -webkit-line-clamp: var(--desktop-lines); line-clamp: var(--desktop-lines) } .snippet.hide-desktop { display: none } }
</style>
