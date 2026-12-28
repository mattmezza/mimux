<script>
  import {onDestroy} from 'svelte'
  import {post} from '../api.js'
  import Icon from '../Icon.svelte'
  import {searchURL} from './state.js'

  let {list, accounts, patchMessage, saveSearch, messages = $bindable(), phase = $bindable(), additional} = $props()
  let providers = $state.raw({})
  let running = $derived(phase === 'searching')
  let entries = $derived(Object.entries(providers))
  let completed = $derived(entries.filter(([, entry]) => entry.done).length)
  // Share the bar equally between accounts, advancing each as its folders finish.
  let checked = $derived(entries.reduce((sum, [, entry]) =>
    sum + (entry.done ? 1 : entry.total ? entry.processed / entry.total : 0), 0))
  let problem = $state('')
  let saving = $state(false)
  let request, id, timer, awaitingResponse
  const seen = new Set()

  function stop() {
    clearTimeout(timer)
    id = null
    request?.abort()
  }
  onDestroy(stop)

  function finish() {
    if (awaitingResponse || completed !== entries.length) return
    phase = entries.some(([, entry]) => entry.incomplete) ? 'partial' : 'complete'
    stop()
  }
  function interrupted(message) {
    stop()
    phase = 'partial'
    problem = message
  }
  async function search() {
    if (!list.Q || running) return
    id = crypto.randomUUID?.() ?? `${Date.now()}-${Math.random()}`
    seen.clear()
    messages = []
    providers = {}
    phase = 'searching'
    problem = ''
    awaitingResponse = true
    request = new AbortController()
    const {signal} = request
    // Each provider gets 10s on the server. An interrupted SSE stream may
    // miss a final event, so always leave a way to retry.
    timer = setTimeout(() => interrupted('Search timed out. Try again to check for more matches.'), 20_000)
    try {
      const result = await post('/search/server', {
        q: list.Q, scope: list.Scope, folder: list.Folder, account: list.Account, request_id: id,
      }, {signal})
      if (signal.aborted) return
      awaitingResponse = false
      if (result?.Cached) {
        messages = result.Rows.map(patchMessage)
        phase = 'cached'
        stop()
      } else if (!result?.Accounts?.length) {
        interrupted('No accounts are available for this search.')
      } else {
        // A fast provider can finish before the POST returns its roster.
        providers = Object.fromEntries(result.Accounts.map(name => [name, Object.hasOwn(providers, name) ? providers[name] : {count:0}]))
        finish()
      }
    } catch (error) {
      if (!signal.aborted) interrupted(error.message)
    }
  }
  function progress(event) {
    if (!id) return
    let data
    try { data = JSON.parse(event.detail) } catch { return }
    if (data?.request_id !== id) return
    const name = data.account
    const entry = Object.hasOwn(providers, name) ? providers[name] : {count:0}
    if (entry.done) return
    const next = {...entry, processed:data.processed, total:data.total}
    if (data.rows?.length) {
      const hits = []
      for (const msg of data.rows) {
        if (seen.has(msg.ID)) continue
        seen.add(msg.ID)
        hits.push(patchMessage(msg))
      }
      messages = messages.concat(hits)
      next.count += hits.length
    }
    if (event.type === 'mimux:search-done') {
      next.done = true
      next.incomplete = data.incomplete || data.count !== next.count
    }
    providers = {...providers, [name]: next}
    finish()
  }
</script>

<svelte:window onmimux:search-started={progress} onmimux:search-progress={progress} onmimux:search-results={progress} onmimux:search-done={progress}/>

<div class="shrink-0 space-y-2 border-b border-zinc-800 px-3 py-2.5 text-xs">
  {#if list.Pills?.length}
    <div class="flex flex-wrap gap-1">
      {#each list.Pills as pill}
        <a class="rounded-full border border-zinc-700 bg-zinc-800 px-2 py-1 text-zinc-300 hover:text-zinc-100"
          title={`Remove filter ${pill.Label}`} href={searchURL(pill.Query, list.Scope, list.Folder, list.Account)}>{pill.Label} ×</a>
      {/each}
    </div>
  {/if}
  <div class="flex flex-wrap items-center gap-2">
    <button aria-busy={running} disabled={running || !list.Q} class="provider-button inline-flex min-h-8 items-center gap-1.5 rounded-md bg-indigo-600 px-2.5 py-1.5 font-medium text-white hover:bg-indigo-500" onclick={search}>
      {#if running}<Icon name="loader" class="size-4 motion-safe:animate-spin"/>Searching providers…
      {:else}<Icon name="magnifying-glass" class="size-3.5"/>Search on provider servers{/if}
    </button>
    <button class="min-h-8 rounded-md bg-zinc-800 px-2.5 py-1.5 text-zinc-200 hover:bg-zinc-700" aria-expanded={saving} onclick={() => saving = !saving}>{saving ? 'Cancel' : 'Save search'}</button>
  </div>
  {#if saving}
    <form onsubmit={async e => { if (await saveSearch(e)) saving = false }} class="flex gap-2">
      <input type="hidden" name="query" value={list.Q}>
      <input required name="name" aria-label="Search name" placeholder="Search name" class="min-w-0 flex-1 rounded border border-zinc-700 bg-zinc-950 px-2 py-1.5 text-zinc-100">
      <button class="rounded bg-indigo-600 px-3 text-white">Save</button>
    </form>
  {/if}
  {#if phase !== 'idle'}
    <section class="space-y-2 rounded-lg border border-zinc-800 bg-zinc-800/35 p-2.5" aria-label="Provider search">
      <div role="status" class="flex flex-wrap items-center justify-between gap-1.5 font-medium text-zinc-200">
        {#if running}
          <span>{entries.length > 1 ? `${completed} of ${entries.length} accounts checked` : entries.length ? 'Checking folders…' : 'Connecting to providers…'}</span>
        {:else if phase === 'partial'}
          <span class="text-amber-300">Search incomplete</span>
        {:else}
          <span>{phase === 'cached' ? 'Cached provider results' : 'Provider results'}</span>
        {/if}
        <span class="text-indigo-300 tabular-nums">{messages.length} {messages.length === 1 ? 'match' : 'matches'}</span>
      </div>
      {#if running}
        <progress aria-label="Accounts checked" class="block h-1 w-full" max={entries.length || 1} value={entries.length ? checked : undefined}></progress>
      {/if}
      {#each entries as [name, entry] (name)}
        <div class="flex items-center gap-1.5 tabular-nums">
          {#if entry.incomplete || !entry.done && !running}
            <Icon name="exclamation-circle" class="size-3.5 text-amber-300"/><span class="sr-only">Incomplete</span>
          {:else if entry.done}
            <Icon name="check-circle" class="size-3.5 text-emerald-500"/><span class="sr-only">Complete</span>
          {:else}
            <Icon name="loader" class="size-3.5 text-indigo-400 motion-safe:animate-spin"/>
          {/if}
          <span class="min-w-0 flex-1 truncate" title={name}>{accounts.find(a => a.Name === name)?.Label || name}</span>
          {#if !entry.done && running}
            <span class="text-zinc-400">{entry.total ? `${entry.processed}/${entry.total} ${entry.total === 1 ? 'folder' : 'folders'}` : 'Connecting…'}</span>
          {/if}
          <span>{entry.count}</span>
        </div>
      {/each}
      {#if phase === 'partial'}<p class="text-amber-300">{problem || 'Some folders could not be checked. Try again to see all matches.'}</p>{/if}
      {#if !running && messages.length > additional}
        <p class="text-zinc-400">{additional ? `${additional} additional ${additional === 1 ? 'message' : 'messages'} below.` : 'All matches are in the local results.'}</p>
      {/if}
    </section>
  {/if}
</div>

<style>
  .provider-button[aria-busy="true"] { opacity: 1; cursor: progress }
  progress {
    appearance: none;
    overflow: hidden;
    border: 0;
    border-radius: 1rem;
    background: var(--color-zinc-700);
  }
  progress::-webkit-progress-bar { background: transparent }
  progress::-webkit-progress-value { background: var(--color-indigo-500); border-radius: inherit }
  progress::-moz-progress-bar { background: var(--color-indigo-500); border-radius: inherit }
</style>
