<script>
  import {api, post} from './api.js'
  import Icon from './Icon.svelte'
  import {fullTime} from './mail/state.js'

  let {overlay, app, statuses, repository, releaseURL, statusColors, hasSyncTime, syncAge, close} = $props()
  let stats = $state(), dialog = $state()
  let statsError = $state(''), syncPending = $state(false), syncFeedback = $state('')
  const shortcutCategories = $derived([...new Set((app.KeybindingActions || []).map(action => action.Category))])
  const megabytes = n => (n/1048576).toFixed(1)+' MB'

  $effect(() => {
    if (overlay !== 'Accounts') return
    const controller = new AbortController()
    stats = null
    statsError = ''
    syncFeedback = ''
    api('/accounts/info', {signal: controller.signal}).then(result => {
      if (!controller.signal.aborted) stats = result
    }).catch(error => {
      if (!controller.signal.aborted) statsError = error.message
    })
    return () => controller.abort()
  })
  async function refreshAccounts() {
    if (syncPending) return
    syncPending = true
    syncFeedback = ''
    try { await post('/refresh'); syncFeedback = 'Sync requested for all accounts.' }
    catch (error) { syncFeedback = error.message }
    finally { syncPending = false }
  }
</script>

<dialog bind:this={dialog} {@attach modal} aria-labelledby="shell-dialog-title" closedby="any"
  onclose={e => { if (e.currentTarget === dialog) close() }}
  class="max-h-[90dvh] max-w-[94vw] space-y-4 overflow-auto rounded-xl border border-zinc-700 bg-zinc-900 p-5 shadow-xl {overlay === 'Keyboard shortcuts' ? 'w-3xl' : overlay === 'Accounts' ? 'w-2xl' : 'w-md'}">
  <header class="flex items-center justify-between gap-3">
    <div class="flex items-center gap-2">
      {#if overlay === 'About mimux'}<img src={app.IconURL} alt="" class="size-8"/>{/if}
      <h2 id="shell-dialog-title" class="text-lg font-semibold text-zinc-100">{overlay}</h2>
    </div>
    <button type="button" class="tool" aria-label="Close" onclick={() => dialog.close()}><Icon name="x-mark"/></button>
  </header>
  {#if overlay === 'Keyboard shortcuts'}
    {#each shortcutCategories as category (category)}
      <section aria-label={category}>
        <h3 class="mb-2 border-b border-zinc-800 pb-1 text-xs font-medium text-zinc-400">{category}</h3>
        <dl class="grid gap-x-6 gap-y-2 sm:grid-cols-2">
          {#each app.KeybindingActions.filter(action => action.Category === category) as action (action.ID)}
            <div class="grid grid-cols-[5.5rem_1fr] items-start gap-2 text-sm">
              <dt>{#if app.Keybindings[action.ID]}<kbd class="shortcut-key">{app.Keybindings[action.ID]}</kbd>{:else}<span class="text-xs text-zinc-400">Unassigned</span>{/if}</dt>
              <dd>{action.Label}<span class="block text-xs text-zinc-400">{action.Description}</span></dd>
            </div>
          {/each}
        </dl>
      </section>
    {/each}
    <div class="flex flex-wrap items-center justify-between gap-3 border-t border-zinc-800 pt-3 text-xs">
      <p class="max-w-md leading-relaxed text-zinc-400"><kbd class="shortcut-key">Enter</kbd> opens a selected message. <kbd class="shortcut-key">Esc</kbd> closes panes and dialogs. <kbd class="shortcut-key">Ctrl/⌘ Enter</kbd> sends while composing. These keys are reserved.</p>
      <a class="rounded-md bg-indigo-600 px-3 py-2 font-medium text-white hover:bg-indigo-500" href="/settings/keybindings">Customize shortcuts</a>
    </div>
  {:else if overlay === 'Accounts'}
    {#if stats}
      {#each (stats.Accounts || []) as account (account.Name)}
        {const status = $derived(statuses.find(item => item.Account === account.Name) || account)}
        {const needsAuth = $derived(app.Sidebar?.find(item => item.Name === account.Name)?.NeedsAuth)}
        <section class="space-y-2 rounded-md border border-zinc-800 p-3">
          <div class="flex flex-wrap items-center gap-2">
            <span class="size-2 rounded-full {statusColors[status.State] || 'bg-zinc-500'}" role="img" aria-label={status.State || 'Idle'}></span>
            <div class="min-w-0 flex-1">
              <h3 class="truncate font-medium">{account.Label || account.Name}</h3>
              <p class="truncate text-xs text-zinc-400">{account.Email} · {account.Provider || 'Custom'}</p>
            </div>
            <span class="text-xs text-zinc-400" title={hasSyncTime(status.LastSync) ? fullTime(status.LastSync) : undefined}>{hasSyncTime(status.LastSync) ? `Synced ${syncAge(status.LastSync)}` : 'Never synced'}</span>
          </div>
          {#if status.State === 'error' && status.Message}<p class="rounded bg-red-500/10 px-2 py-1 text-xs break-words text-red-300">{status.Message}</p>{/if}
          {#if needsAuth}<a href={'/oauth/' + encodeURIComponent(account.Name) + '/start'} class="text-sm text-amber-300 hover:underline">Connect to authorize this account</a>{/if}
          <dl class="grid grid-cols-2 gap-2 text-xs sm:grid-cols-4">
            <div><dt class="text-zinc-400">Messages</dt><dd>{account.Messages}</dd></div>
            <div><dt class="text-zinc-400">Unread</dt><dd>{account.Unread}</dd></div>
            <div><dt class="text-zinc-400">Folders</dt><dd>{account.Folders}</dd></div>
            <div><dt class="text-zinc-400">Mail size</dt><dd>{megabytes(account.Bytes)}</dd></div>
          </dl>
        </section>
      {:else}
        <p class="text-sm text-zinc-400">No accounts yet.</p>
      {/each}
      <dl class="grid grid-cols-2 gap-2 text-xs sm:grid-cols-4">
        <div><dt class="text-zinc-400">Total messages</dt><dd>{stats.Total.Messages}</dd></div>
        <div><dt class="text-zinc-400">Total unread</dt><dd>{stats.Total.Unread}</dd></div>
        <div><dt class="text-zinc-400">Total folders</dt><dd>{stats.Total.Folders}</dd></div>
        <div><dt class="text-zinc-400">Total mail size</dt><dd>{megabytes(stats.Total.Bytes)}</dd></div>
      </dl>
      <p class="text-xs text-zinc-400">Database on disk <span class="text-zinc-200">{megabytes(stats.DBSize)}</span>. Mail size includes attachments on your mail server.</p>
      <footer class="flex flex-wrap items-center gap-3 border-t border-zinc-800 pt-3 text-sm">
        <a class="mr-auto text-indigo-400 hover:underline" href="/settings/accounts">Manage accounts</a>
        {#if syncFeedback}<span class="text-xs text-zinc-400" role="status">{syncFeedback}</span>{/if}
        <button type="button" class="rounded-md bg-indigo-600 px-3 py-2 text-white hover:bg-indigo-500 disabled:opacity-60" disabled={syncPending} onclick={refreshAccounts}>Sync now</button>
      </footer>
    {:else if statsError}<p class="text-sm text-red-300" role="alert">{statsError}</p>
    {:else}<p class="text-sm text-zinc-400" role="status">Loading accounts…</p>{/if}
  {:else}
    <p class="text-sm text-zinc-400">Self-hosted mail, calendar and contacts.</p>
    <dl class="space-y-3 text-sm">
      <div><dt class="font-medium">Version</dt><dd><a class="text-indigo-400 hover:underline" href={releaseURL} target="_blank" rel="noopener noreferrer">{app.Version}</a></dd></div>
      <div><dt class="font-medium">Author</dt><dd>Matteo Merola</dd></div>
      <div><dt class="font-medium">Repository</dt><dd><a class="text-indigo-400 hover:underline" href={repository} target="_blank" rel="noopener noreferrer">github.com/mattmezza/mimux</a></dd></div>
      <div><dt class="font-medium">Licence</dt><dd class="text-zinc-400">The client is free under <a class="text-indigo-400 hover:underline" href={repository + '/blob/main/LICENSE'} target="_blank" rel="noopener noreferrer">AGPL-3.0</a>. The REST API, MCP server and webhook delivery are part of <a class="text-indigo-400 hover:underline" href="https://mimux.dev/pricing/" target="_blank" rel="noopener noreferrer">mimux Pro</a>. <a class="text-indigo-400 hover:underline" href={repository + '/blob/main/LICENSING.md'} target="_blank" rel="noopener noreferrer">Licensing details</a></dd></div>
    </dl>
    <nav class="flex flex-wrap gap-3 border-t border-zinc-800 pt-3 text-sm text-indigo-400" aria-label="mimux resources">
      <a class="hover:underline" href="https://mimux.dev" target="_blank" rel="noopener noreferrer">mimux.dev</a>
      <a class="hover:underline" href="https://docs.mimux.dev" target="_blank" rel="noopener noreferrer">Docs</a>
      <a class="hover:underline" href="https://mimux.dev/legal/" target="_blank" rel="noopener noreferrer">Legal</a>
      <a class="hover:underline" href="https://mimux.dev/privacy/" target="_blank" rel="noopener noreferrer">Privacy</a>
    </nav>
  {/if}
</dialog>

<script module>
  function modal(node) {
    node.showModal()
    return () => node.close()
  }
</script>
<style>
  .tool { padding:.45rem; color:var(--color-zinc-400); border-radius:.4rem }
  .tool:hover {background:var(--color-zinc-800); color:var(--color-zinc-100)}
  .shortcut-key { display:inline-block; padding:0 .35rem; border-radius:.25rem; background:var(--color-zinc-800); color:var(--color-zinc-100) }
</style>
