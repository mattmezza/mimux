<script>
  import Icon from '../Icon.svelte'
  import {compose, toast} from '../api.js'
  import Actions from './Actions.svelte'
  import Avatar from './Avatar.svelte'
  import MessageBody from './MessageBody.svelte'
  import MessageLabels from './MessageLabels.svelte'
  import MessageSource from './MessageSource.svelte'
  import Summary from './Summary.svelte'
  import Unsubscribe from './Unsubscribe.svelte'
  import {fullTime, scrollReveal, sender, subject} from './state.js'

  let {view, prefs, back, onaction, onexpanded, onbodykey, onlabels, focus = $bindable()} = $props()
  let latest = $derived(view.Latest || view.Msg)
  let isThread = $derived(!!view.Thread)
  let open = $state({})
  let threadSummary = $state(false)
  let source = $state('')
  let command = $state(null)
  let theme = $state(0)
  let unsubscribe = $state({})
  let header = $state()
  let headerHeight = $state(0)
  let headerHidden = $state(false)
  const headerScroll = scrollReveal()

  function scrolled(node) {
    headerHidden = headerScroll.read(node, {
      reserve: headerHeight,
      hold: header?.matches(':focus-within, :has(details[open], dialog[open])'),
    })
  }

  function expanded(message) { return open[message.ID] ?? message.ID === latest.ID }
  function toggle(message) {
    const opening = !expanded(message)
    open = {...open, [message.ID]: opening}
    onexpanded(message, opening)
  }
  async function copy(address) {
    try { await navigator.clipboard.writeText(address); toast('Address copied') } catch { toast('Could not copy address') }
  }
  function run(action, message, whole = false) {
    if (action === 'headers') { source = message.ID; return }
    if (action === 'dark' && whole) { theme++; return }
    if (action === 'summarize' && whole) { threadSummary = !threadSummary; return }
    if (['dark', 'translate', 'summarize', 'refetch'].includes(action)) {
      if (isThread && !expanded(message)) {
        open = {...open, [message.ID]: true}
        onexpanded(message, true)
      }
      command = {id: message.ID, action}
      return
    }
    const unread = whole ? view.Ordered.some(m => !m.IsRead) : !message.IsRead
    const allStarred = whole ? view.Thread.AllStarred : message.IsStarred
    onaction(action === 'unread' && unread ? 'read' : action, message, whole, {allStarred, reader: true})
  }
</script>

{#snippet addresses(message, unsub)}
  <div class="min-w-0 space-y-0.5 text-xs text-zinc-400">
    <div class="flex min-w-0 items-center gap-2">
      <div class="min-w-0 truncate" title={`${message.FromName} ${message.FromAddress}`}><span class="text-zinc-500">From</span> {message.FromName} <button type="button" title="Copy address" class="hover:text-indigo-300 hover:underline" onclick={() => copy(message.FromAddress)}>{message.FromAddress}</button></div>
      {#if unsub?.Kind}<Unsubscribe id={message.ID} info={unsub}/>{/if}
    </div>
    {#each [['To', message.To], ['Cc', message.Cc]] as [label, list]}
      {#if list?.length}<div class="truncate" title={list.join(', ')}><span class="text-zinc-500">{label}</span> {#each list as address, index}{index ? ', ' : ''}<button type="button" class="hover:text-indigo-300 hover:underline" title="Copy address" onclick={() => copy(address)}>{address}</button>{/each}</div>{/if}
    {/each}
    {#if message.ReceivedAlias}<div class="truncate"><span class="text-zinc-500">Via</span> <span class="text-indigo-300">{message.ReceivedAlias}</span></div>{/if}
    <div class="flex flex-wrap items-center gap-2 text-zinc-500">
      <time datetime={message.Date}>{fullTime(message.Date)}</time>
      <MessageLabels {message} known={view.Known} changed={onlabels}/>
    </div>
  </div>
{/snippet}

<section bind:this={focus} tabindex="-1" id="message-detail" class="flex h-full w-full min-w-0 flex-col outline-none">
  <header bind:this={header} bind:offsetHeight={headerHeight} class="relative z-20 shrink-0 border-b border-zinc-800 bg-zinc-900 px-4 py-3"
    data-scroll-hidden={headerHidden ? '' : undefined} style:--reader-header-height={`${headerHeight}px`}>
    <div class="flex flex-wrap items-center gap-1">
      <button onclick={back} aria-label="Back to list" title="Back to list" class="mr-auto rounded p-1.5 text-zinc-400 hover:bg-zinc-800 hover:text-zinc-100 md:hidden"><Icon name="arrow-left" class="size-5"/></button>
      <span class="mr-auto hidden md:block"></span>
      <Actions message={latest} bar={view.QABar} menu={view.QAMenu} folders={view.Folders} thread={isThread} unread={isThread ? view.Ordered.some(m => !m.IsRead) : !latest.IsRead} starred={isThread ? view.Thread.Starred : latest.IsStarred} allStarred={isThread ? view.Thread.AllStarred : latest.IsStarred} run={action => run(action, latest, isThread)} choose={folder => onaction('move', latest, false, {folder})}/>
      <button onclick={back} aria-label="Close reading pane" title="Close reading pane" class="hidden rounded p-1.5 text-zinc-400 hover:bg-zinc-800 hover:text-zinc-100 md:block"><Icon name="x-mark" class="size-4"/></button>
    </div>
    <div class="mt-2 flex items-start gap-3">
      {#if !isThread && prefs.ShowAvatar !== false}<span class={prefs.HideAvatarMobile ? 'max-md:hidden' : ''}><Avatar message={latest} {prefs} reader/></span>{/if}
      <div class="min-w-0 flex-1">
        <h1 class="max-h-[min(6rem,15dvh)] overflow-y-auto text-base font-semibold wrap-anywhere text-zinc-100">{subject(view.Thread || latest)}</h1>
        {#if isThread}<p class="mt-1 truncate text-xs text-zinc-500">{view.Thread.Count} messages · {view.Thread.Participants?.join(', ')}</p>
        {:else}<div class="mt-1">{@render addresses(latest, unsubscribe[latest.ID] ?? view.Unsub)}</div>{/if}
      </div>
    </div>
  </header>
  {#if isThread}
    {#if threadSummary}<Summary id={view.ThreadSeedID} thread close={() => threadSummary = false}/>{/if}
    <div data-thread-scroll class="min-h-0 flex-1 divide-y divide-zinc-800 overflow-y-auto overscroll-y-contain" onscroll={e => scrolled(e.currentTarget)}>
      {#each view.Ordered as message (message.ID)}
        <article class="min-w-0" aria-label={subject(message)}>
          <button type="button" aria-expanded={expanded(message)} aria-controls={`thread-message-${message.ID}`} onclick={() => toggle(message)} class="flex w-full items-center gap-2 px-4 py-2 text-left hover:bg-zinc-800/50">
            <Icon name="chevron-right" class={`size-3.5 shrink-0 text-zinc-500 ${expanded(message) ? 'rotate-90' : ''}`}/>
            {#if !message.IsRead}<span aria-label="Unread" class="size-1.5 shrink-0 rounded-full bg-indigo-500"></span>{/if}
            {#if prefs.ShowAvatar !== false}<span class={prefs.HideAvatarMobile ? 'max-md:hidden' : ''}><Avatar {message} {prefs} reader/></span>{/if}
            <span class="min-w-0 flex-1"><span class="block truncate text-sm {message.IsRead ? 'text-zinc-300' : 'font-semibold text-zinc-100'}">{sender(message)}</span>{#if !expanded(message)}<span class="block truncate text-xs text-zinc-500">{message.Snippet}</span>{/if}</span>
            {#if view.DraftLinks?.[message.ID]}<span class="rounded bg-amber-500/15 px-1.5 text-[10px] text-amber-300">Draft</span>{/if}
            {#if message.IsStarred}<Icon name="star" class="size-4 shrink-0 fill-current text-amber-400"/>{/if}
            <time class="shrink-0 text-xs text-zinc-500" datetime={message.Date}>{fullTime(message.Date)}</time>
          </button>
          {#if expanded(message) || open[message.ID] === false}
            <div id={`thread-message-${message.ID}`} hidden={!expanded(message)} class="px-4 pb-4">
              <div class="flex flex-wrap items-start gap-2 pb-2">
                <div class="mr-auto min-w-0">{@render addresses(message, unsubscribe[message.ID])}</div>
                <div class="flex flex-wrap items-center gap-1">
                  {#if view.DraftLinks?.[message.ID]}<button class="rounded-md bg-amber-500/15 px-2 py-1 text-xs text-amber-300 hover:bg-amber-500/25" onclick={() => compose(view.DraftLinks[message.ID])}>Edit draft</button>{/if}
                  <Actions {message} bar={view.MsgQABar} menu={view.MsgQAMenu} folders={view.FoldersByAccount?.[message.Account]} unread={!message.IsRead} starred={message.IsStarred} allStarred={message.IsStarred} run={action => run(action, message)} choose={folder => onaction('move', message, false, {folder})}/>
                </div>
              </div>
              <MessageBody {message} {view} inline darkSignal={theme} {command} {onbodykey} onframescroll={scrolled} onunsubscribe={info => unsubscribe[message.ID] = info}/>
            </div>
          {/if}
        </article>
      {/each}
    </div>
  {:else}
    <div class="flex min-h-0 flex-1 flex-col overflow-y-auto overscroll-y-contain" onscroll={e => scrolled(e.currentTarget)}>
      <MessageBody message={latest} {view} {command} {onbodykey} onframescroll={scrolled} onunsubscribe={info => unsubscribe[latest.ID] = info}/>
    </div>
  {/if}
</section>
{#if source}<MessageSource id={source} close={() => source = ''}/>{/if}

<style>
  header { transition: margin-block-start 180ms cubic-bezier(.2, .75, .3, 1); }
  header[data-scroll-hidden]:not(:focus-within, :has(details[open], dialog[open])) {
    margin-block-start: calc(-1 * var(--reader-header-height));
    pointer-events: none;
  }
  header:focus-within { transition-duration: 0s; }
</style>
