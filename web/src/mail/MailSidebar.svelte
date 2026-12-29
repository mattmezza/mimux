<script>
  import {onMount} from 'svelte'
  import Icon from '../Icon.svelte'
  import {compose, post, toast} from '../api.js'
  import {fullTime, hasSyncTime, relativeTime} from '../time.js'
  import FolderTree from './FolderTree.svelte'
  import {getLocal, priorMailUI, saveLocal, searchURL} from './state.js'
  let {app, accounts, saved, statuses, unread, current, filter, setFilter, updateSaved, refresh, syncing = false, open, close, drawerActions} = $props()
  let closed = $state(getLocal('closed-folders', priorMailUI().accts || {}))
  let touchStart = 0
  let collapsed = $state(getLocal('mail-sidebar-collapsed', !!priorMailUI().collapsed))
  function toggle() {
    collapsed = !collapsed
    saveLocal('mail-sidebar-collapsed', collapsed)
  }
  onMount(() => {
    window.addEventListener('mimux:toggle-sidebar', toggle)
    return () => window.removeEventListener('mimux:toggle-sidebar', toggle)
  })
  async function remove(id) {
    try { updateSaved((await post(`/search/saved/${id}/delete`, {})).Saved) } catch (error) { toast(error.message) }
  }
</script>
<svelte:window onkeydown={e => {
  if (open && e.key === 'Escape' && !e.defaultPrevented && !document.querySelector('dialog:modal')) {
    e.preventDefault()
    close()
  }
}}/>
{#if open}<button class="fixed inset-0 z-40 bg-black/45 md:hidden" aria-label="Close mail navigation" onclick={close}></button>{/if}
<aside aria-label="Mail navigation" class="fixed bottom-0 left-0 top-0 z-50 flex w-72 max-w-full shrink-0 flex-col overflow-y-auto border-r border-zinc-800 bg-zinc-900 transition-transform max-md:pt-[env(safe-area-inset-top)] max-md:pb-[env(safe-area-inset-bottom)] max-md:pl-[env(safe-area-inset-left)] md:static md:z-auto md:w-56 md:translate-x-0 {open ? 'translate-x-0' : '-translate-x-full max-md:invisible'} {collapsed ? 'md:hidden' : ''}"
  ontouchstart={e => touchStart = e.touches[0]?.clientX || 0} ontouchend={e => { if (open && e.changedTouches[0]?.clientX - touchStart < -60) close() }}>
  <div class="flex items-center gap-2 px-3 pt-3 md:hidden">
    {#if app.IconURL}<img src={app.IconURL} alt="" class="size-7">{/if}
    <span class="flex-1 font-semibold text-zinc-100">mimux</span>
    <a href="/settings" aria-label="Settings" onclick={close} class="rounded p-2 text-zinc-400 hover:bg-zinc-800"><Icon name="cog-6-tooth" class="size-5"/></a>
  </div>
  <nav aria-label="Mail folders and tools" class="flex-1 space-y-4 p-3">
    <div class="flex items-center gap-2">
      <button onclick={() => {close(); compose()}} class="flex flex-1 items-center justify-center gap-2 rounded-md bg-indigo-500 py-2 text-sm font-medium text-white hover:bg-indigo-400"><Icon name="pencil-square" class="size-4"/>Compose</button>
      <button aria-label="Refresh now" aria-busy={syncing} title={syncing ? 'Syncing all accounts…' : 'Refresh all accounts now'} onclick={refresh} class="rounded-md border border-zinc-700 p-2 text-zinc-400 hover:bg-zinc-800 hover:text-zinc-100"><Icon name="arrow-path" class={`size-4 ${syncing ? 'motion-safe:animate-spin' : ''}`}/></button>
    </div>
    <div class="flex gap-1" role="group" aria-label="Quick filters">
      {#each ['', 'unread', 'starred'] as value}
        <button aria-pressed={filter === value} onclick={() => {setFilter(value); close()}} class="flex flex-1 items-center justify-center gap-1 rounded-md py-1 text-xs font-medium text-zinc-400 hover:bg-zinc-800 aria-pressed:bg-zinc-800 aria-pressed:text-zinc-100">
          {#if value === 'unread'}<span class="size-1.5 rounded-full bg-indigo-500"></span>{:else if value === 'starred'}<Icon name="star" class="size-3 text-amber-400"/>{/if}
          {({unread: 'Unread', starred: 'Starred'})[value] || 'All'}
        </button>
      {/each}
    </div>
    {#if accounts.length > 1}
      <a href="/?f=u" onclick={close} aria-current={current === 'u' ? 'page' : undefined} class="flex items-center gap-2 rounded-md px-2 py-1.5 text-sm font-medium text-zinc-200 hover:bg-zinc-800 aria-[current=page]:bg-zinc-800"><Icon name="inbox" class="size-4 shrink-0 text-zinc-500"/><span class="flex-1">All inboxes</span>{#if unread.inbox > 0}<span class="rounded-full bg-indigo-500/20 px-1.5 text-xs font-semibold text-indigo-300">{unread.inbox}</span>{/if}</a>
    {/if}
    {#each accounts as account (account.Name)}
      <div>
        <button aria-expanded={!closed[account.Name]} aria-label={`Toggle ${account.Label} folders`} class="mb-1 flex w-full items-center gap-2 px-2 text-left text-xs font-semibold tracking-wider text-zinc-500 uppercase hover:text-zinc-300" onclick={() => { closed = {...closed, [account.Name]: !closed[account.Name]}; saveLocal('closed-folders', closed) }}>
          <Icon name="chevron-right" class={`size-3 shrink-0 ${closed[account.Name] ? '' : 'rotate-90'}`}/><span class="size-2 shrink-0 rounded-full" style:background-color={app.Prefs?.AccountColors?.[account.Name] || '#6366f1'}></span><span class="truncate">{account.Label}</span>
        </button>
        {#if !closed[account.Name]}
          {#if account.NeedsAuth}
            <a href={`/oauth/${encodeURIComponent(account.Name)}/start`} data-native class="mx-2 block rounded-md bg-amber-500/10 px-2 py-1.5 text-xs text-amber-300 hover:bg-amber-500/20">{account.PreviouslyAuthorized ? 'Reconnect account' : 'Connect account'}</a>
          {/if}
          {#if account.Tree?.length}
            <FolderTree nodes={account.Tree} {current} counts={unread.folders} follow={close} account={account.Name}/>
          {:else if !account.NeedsAuth}
            <p class="px-2 text-xs text-zinc-500">Syncing folders…</p>
          {/if}
        {/if}
      </div>
    {:else}
      <a href="/settings/accounts" onclick={close} class="mx-2 block rounded-md bg-indigo-500/10 px-2 py-2 text-xs text-indigo-300 hover:bg-indigo-500/20">Add your first account</a>
    {/each}
    {#if saved.length}
      <div>
        <h2 class="mb-1 px-2 text-xs font-semibold tracking-wider text-zinc-500 uppercase">Saved searches</h2>
        {#each saved as item (item.ID)}
          <div class="group flex items-center rounded hover:bg-zinc-800">
            <a href={searchURL(item.Query)} onclick={close} title={item.Query} class="flex min-w-0 flex-1 items-center gap-2 px-2 py-1.5 text-sm text-zinc-400 hover:text-zinc-100"><Icon name="magnifying-glass" class="size-4 shrink-0 text-zinc-500"/><span class="truncate">{item.Name}</span></a>
            <button aria-label={`Delete saved search ${item.Name}`} onclick={() => remove(item.ID)} class="shrink-0 p-1.5 text-zinc-500 hover:text-red-400"><Icon name="x-mark" class="size-4"/></button>
          </div>
        {/each}
      </div>
    {/if}
    <div>
      <h2 class="mb-1 px-2 text-xs font-semibold tracking-wider text-zinc-500 uppercase">Tools</h2>
      {#each [['/filters', 'Filters', 'funnel'], ['/drafts', accounts.length > 1 ? 'All drafts' : 'Drafts', 'pencil'], ['/outgoing', 'Outgoing', 'clock']] as [href, label, icon]}
        <a {href} onclick={close} class="flex items-center gap-2 rounded-md px-2 py-1.5 text-sm text-zinc-400 hover:bg-zinc-800 hover:text-zinc-100"><Icon name={icon} class="size-4 text-zinc-500"/>{label}</a>
      {/each}
    </div>
  </nav>
  <div class="space-y-2 border-t border-zinc-800 p-3 md:hidden">
    {#each statuses as status (status.Account)}
      {const synced = $derived(hasSyncTime(status.LastSync))}
      <button title={status.Message || (synced ? fullTime(status.LastSync) : status.State)} onclick={() => {close(); window.dispatchEvent(new CustomEvent('mimux:accounts'))}} class="flex min-h-10 w-full items-center gap-2 rounded-md px-2 text-left text-xs text-zinc-400 hover:bg-zinc-800">
        <span class="size-1.5 rounded-full {status.State === 'ok' ? 'bg-green-500' : status.State === 'syncing' ? 'animate-pulse bg-amber-400' : 'bg-red-500'}"></span>
        <span class="flex-1 truncate">{accounts.find(a => a.Name === status.Account)?.Label || status.Account}</span>
        {#if status.State === 'ok' && synced}
          <time datetime={status.LastSync}><span class="sr-only">Last synced </span>{relativeTime(status.LastSync)}</time>
        {:else}
          {status.State === 'syncing' ? 'Syncing…' : status.State === 'error' ? 'Sync issue' : 'Awaiting sync'}
        {/if}
      </button>
    {/each}
    {@render drawerActions()}
  </div>
</aside>
