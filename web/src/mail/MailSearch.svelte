<script>
  import Icon from '../Icon.svelte'
  import {api, navigate, post, toast} from '../api.js'
  import {sender, subject, searchURL} from './state.js'
  import Highlight from './Highlight.svelte'

  let {current, date, results, prefs, hidden = false, reveal = $bindable(false), field = $bindable(), pick} = $props()
  let query = $state('')
  let scope = $state('all')
  let focused = $state(false)
  let suggestion = $state(null)
  let selected = $state(-1)
  let folder = $derived(String(results?.Folder || current?.ID || ''))
  let account = $derived(results?.Account || current?.Account || '')
  let entries = $derived(suggestion?.Msgs ?? suggestion?.History ?? [])

  $effect(() => {
    query = results?.Q ?? ''
    const preferred = results?.Scope ?? prefs.SearchScope ?? 'all'
    scope = preferred !== 'all' && !folder ? 'all' : preferred
  })
  $effect(() => {
    if (!focused) return
    const params = new URLSearchParams({q: query, scope, folder, account})
    const ctrl = new AbortController()
    const timer = setTimeout(() => api(`/search/suggest?${params}`, {signal: ctrl.signal}).then(data => {
      suggestion = data
      selected = -1
    }).catch(() => {}), query ? 145 : 0)
    return () => {clearTimeout(timer); ctrl.abort()}
  })
  function submit(value = query, message) {
    focused = false
    field?.blur()
    navigate(searchURL(value.trim(), scope, folder, account) + (message ? `&m=${message.ID}` : ''))
  }
  function key(event) {
    if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); field?.blur(); return }
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      if (!entries.length) return
      event.preventDefault()
      selected = (selected + (event.key === 'ArrowDown' ? 1 : entries.length - 1) + entries.length) % entries.length
    }
  }
  function choose(entry) {
    if (typeof entry === 'string') submit(entry)
    else if (entry.ID) submit(query, entry)
    else submit(entry.Query)
  }
  async function clearHistory() {
    try { await post('/search/history/clear', {}); suggestion = null } catch (error) { toast(error.message) }
  }
</script>
<div class={["relative border-b border-zinc-800 bg-zinc-900 px-2.5 py-2", {hidden: hidden && !reveal}]}>
  <form role="search" class="flex min-w-0 gap-1.5" onsubmit={event => { event.preventDefault(); if (selected >= 0 && entries[selected]) choose(entries[selected]); else submit() }}>
    <div class="relative min-w-0 flex-1">
      <Icon name="magnifying-glass" class="pointer-events-none absolute top-2.5 left-2.5 size-4 text-zinc-500"/>
      <input bind:this={field} bind:value={query} aria-label="Search mail" aria-expanded={focused && entries.length > 0} aria-controls="mail-search-suggestions" aria-activedescendant={selected >= 0 ? `mail-suggest-${selected}` : undefined} role="combobox" aria-autocomplete="list" autocomplete="off" placeholder="Search mail" onfocus={() => focused = true} onblur={() => focused = false} onkeydown={key}
        class="h-9 w-full rounded-md border border-zinc-700 bg-zinc-950 pr-2 pl-8 text-sm text-zinc-200 outline-none placeholder:text-zinc-500 focus:border-indigo-400">
    </div>
    <select bind:value={scope} aria-label="Search scope" class="max-w-28 rounded-md border border-zinc-700 bg-zinc-950 px-1.5 text-xs text-zinc-300 focus:border-indigo-400">
      <option value="all">All mail</option><option value="account" disabled={!account}>Account</option><option value="folder" disabled={!folder}>Folder</option>
    </select>
  </form>
  {#if focused && entries.length}
    <div id="mail-search-suggestions" role="listbox" aria-label="Search suggestions" class="absolute inset-x-2.5 top-full z-30 max-h-80 overflow-y-auto rounded-md border border-zinc-700 bg-zinc-900 p-1 shadow-xl">
      {#if suggestion.History}
        <div class="flex items-center justify-between px-2 py-1 text-xs text-zinc-500"><span>Recent searches</span><button type="button" class="hover:text-zinc-200" onpointerdown={e => e.preventDefault()} onclick={clearHistory}>Clear history</button></div>
      {/if}
      {#each entries as entry, index}
        <button type="button" id={`mail-suggest-${index}`} role="option" aria-selected={selected === index} onpointerdown={e => e.preventDefault()} onclick={() => choose(entry)} class="block w-full truncate rounded px-2 py-1.5 text-left text-xs text-zinc-300 hover:bg-zinc-800 aria-selected:bg-zinc-800">
          {#if entry.ID}<span class="mr-2 text-zinc-500">{sender(entry)}</span><Highlight text={subject(entry)} terms={suggestion.Terms}/>{:else}{typeof entry === 'string' ? entry : entry.Query}{/if}
        </button>
      {/each}
    </div>
  {/if}
</div>
