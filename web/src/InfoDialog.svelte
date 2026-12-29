<script>
  import {api, post} from './api.js'
  import Icon from './Icon.svelte'
  import {fullTime} from './time.js'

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
  class={['max-h-[90dvh] max-w-[94vw] overflow-auto border border-zinc-700 bg-zinc-900',
    overlay === 'About mimux' ? 'about-dialog' : 'space-y-4 rounded-xl p-5 shadow-xl',
    overlay === 'Keyboard shortcuts' ? 'w-3xl' : overlay === 'Accounts' ? 'w-2xl' : 'w-[35rem]']}>
  {#if overlay === 'About mimux'}
    <header class="about-hero">
      <button type="button" class="about-close tool" aria-label="Close" onclick={() => dialog.close()}><Icon name="x-mark" /></button>
      <div class="about-brand">
        <img src={app.IconURL} alt="" width="72" height="72" class="about-mark" />
        <div>
          <h2 id="shell-dialog-title" class="about-wordmark"><span class="sr-only">About </span>mimux</h2>
          <p>Self-hosted mail, calendar and contacts.</p>
        </div>
      </div>
    </header>
    <div class="about-details">
      <dl class="about-metadata">
        <div>
          <dt>Version</dt>
          <dd><a href={releaseURL} target="_blank" rel="noopener noreferrer" title="Release notes">{app.Version} <Icon name="arrow-right" class="size-3 -rotate-45" /></a></dd>
        </div>
        <div><dt>Author</dt><dd>Matteo Merola</dd></div>
        <div class="about-repository">
          <dt>Repository</dt>
          <dd><a href={repository} target="_blank" rel="noopener noreferrer">github.com/mattmezza/mimux <Icon name="arrow-right" class="size-3 -rotate-45" /></a></dd>
        </div>
      </dl>
      <section class="about-licence" aria-labelledby="about-licence-title">
        <h3 id="about-licence-title">Licence</h3>
        <p>The client is free under <a href={repository + '/blob/main/LICENSE'} target="_blank" rel="noopener noreferrer">AGPL-3.0</a>. <a href="https://mimux.dev/pricing/" target="_blank" rel="noopener noreferrer">mimux Pro</a> includes the REST API, MCP server and webhook delivery.</p>
        <a href={repository + '/blob/main/LICENSING.md'} target="_blank" rel="noopener noreferrer">Licensing details</a>
      </section>
    </div>
    <nav class="about-resources" aria-label="mimux resources">
      <a href="https://mimux.dev" target="_blank" rel="noopener noreferrer">mimux.dev <Icon name="arrow-right" class="size-3 -rotate-45" /></a>
      <a href="https://docs.mimux.dev" target="_blank" rel="noopener noreferrer">Docs</a>
      <a href="https://mimux.dev/legal/" target="_blank" rel="noopener noreferrer">Legal</a>
      <a href="https://mimux.dev/privacy/" target="_blank" rel="noopener noreferrer">Privacy</a>
    </nav>
  {:else}
    <header class="flex items-center justify-between gap-3">
      <h2 id="shell-dialog-title" class="text-lg font-semibold text-zinc-100">{overlay}</h2>
      <button type="button" class="tool" aria-label="Close" onclick={() => dialog.close()}><Icon name="x-mark"/></button>
    </header>
  {/if}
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

  .about-dialog {
    --about-padding: clamp(1.125rem, 5vw, 2rem);
    border-radius: 1.125rem;
    overscroll-behavior: contain;
    box-shadow: 0 1.5rem 5rem rgb(0 0 0 / .34);
  }

  .about-dialog::backdrop {
    backdrop-filter: blur(4px);
    background: rgb(9 9 11 / .51);
  }

  .about-hero {
    position: relative;
    isolation: isolate;
    overflow: hidden;
    padding: var(--about-padding);
    padding-inline-end: 3.125rem;
    border-block-end: 1px solid var(--color-zinc-800);
    background: radial-gradient(ellipse at 86% 16%,
      color-mix(in srgb, var(--color-indigo-500) 23%, var(--color-zinc-900)),
      color-mix(in srgb, var(--color-indigo-500) 7%, var(--color-zinc-900)) 60%,
      var(--color-zinc-900));
  }

  .about-hero::before {
    content: '';
    position: absolute;
    z-index: -1;
    inset: 0 0 0 22%;
    background: repeating-radial-gradient(circle at 87% 35%, transparent 0 1.1rem,
      color-mix(in srgb, var(--color-indigo-500) 23%, transparent) 1.1rem 1.16rem);
    mask-image: radial-gradient(ellipse at 88% 35%, black 2%, transparent 78%);
  }

  .about-close {
    position: absolute;
    inset-block-start: .625rem;
    inset-inline-end: .625rem;
    display: grid;
    place-items: center;
    inline-size: 2.375rem;
    block-size: 2.375rem;
    border-radius: .625rem;
  }

  .about-brand {
    display: flex;
    align-items: center;
    gap: clamp(.875rem, 3.3vw, 1.375rem);
    min-inline-size: 0;
  }

  .about-mark {
    flex: none;
    inline-size: clamp(3rem, 12vw, 4.5rem);
    block-size: auto;
    filter: drop-shadow(0 .35rem .6rem rgb(0 0 0 / .16));
  }

  .about-wordmark {
    color: var(--color-zinc-100);
    font-size: calc(clamp(2.375rem, 8vw, 3rem) * var(--app-font-scale));
    font-weight: 720;
    letter-spacing: -.06em;
    line-height: 1;
  }

  .about-brand p {
    margin-block-start: .5rem;
    color: var(--color-zinc-300);
    line-height: 1.45;
    text-wrap: pretty;
  }

  .about-details {
    display: grid;
    gap: 1.125rem;
    padding: 1.25rem var(--about-padding);
  }

  .about-metadata {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: .875rem 1rem;
    padding: .875rem 1rem;
    border: 1px solid var(--color-zinc-800);
    border-radius: .75rem;
    background: color-mix(in srgb, var(--color-zinc-800) 28%, var(--color-zinc-900));
  }

  .about-metadata dt { color: var(--color-zinc-400); font-size: var(--text-xs); }
  .about-metadata dd { margin-block-start: .2rem; color: var(--color-zinc-100); font-weight: 550; }
  .about-metadata a { display: inline-flex; align-items: center; gap: .25rem; overflow-wrap: anywhere; }
  .about-metadata a :global(svg), .about-resources a :global(svg) { flex-shrink: 0; }
  .about-repository { grid-column: 1 / -1; }

  .about-licence { color: var(--color-zinc-400); line-height: 1.6; }
  .about-licence p a { white-space: nowrap; }
  .about-licence h3 { margin-block-end: .2rem; color: var(--color-zinc-100); font-weight: 600; }
  .about-licence > a { display: inline-block; margin-block-start: .4rem; font-size: calc(.8125rem * var(--app-font-scale)); }
  .about-dialog a { color: var(--color-indigo-300); text-underline-offset: .2em; }
  .about-dialog a:hover { text-decoration: underline; }

  .about-resources {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    column-gap: clamp(.625rem, 3vw, 1.25rem);
    padding: .5rem var(--about-padding);
    border-block-start: 1px solid var(--color-zinc-800);
    background: color-mix(in srgb, var(--color-zinc-800) 18%, var(--color-zinc-900));
    font-size: calc(.8125rem * var(--app-font-scale));
    font-weight: 550;
  }

  .about-resources a { display: inline-flex; min-block-size: 2.25rem; align-items: center; gap: .25rem; }

  @media (min-width: 34rem) {
    .about-metadata { grid-template-columns: minmax(0, 1fr) max-content max-content; }
    .about-repository { grid-column: auto; }
  }
</style>
