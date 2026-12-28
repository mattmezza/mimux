<script>
  import {onMount} from 'svelte'
  import {api, compose, emit, followLink, post, setCSRF, toast} from './api.js'
  import Auth from './Auth.svelte'
  import Icon from './Icon.svelte'
  import {shortcutHandler} from './keys.js'
  import {fullTime, relativeTime} from './mail/state.js'

  const routes = {
    Mail: () => import('./mail/Mail.svelte'),
    Calendar: () => import('./calendar/Calendar.svelte'),
    Invitation: () => import('./calendar/Invitation.svelte'),
    People: () => import('./people/People.svelte'),
    Settings: () => import('./settings/Settings.svelte'),
    Filters: () => import('./settings/Filters.svelte'),
    Drafts: () => import('./compose/Queue.svelte'),
    Outgoing: () => import('./compose/Queue.svelte'),
  }
  const tabs = [['Mail','envelope','/'],['Calendar','calendar-days','/calendar'],['People','address-book','/people']]
  const repository = 'https://github.com/mattmezza/mimux'
  const statusColors = {ok: 'bg-green-500', syncing: 'animate-pulse bg-amber-400', error: 'bg-red-400'}
  const authPage = ['/setup','/login','/cli/auth'].includes(location.pathname)
  let url = $state(location.pathname + location.search)
  let workspace = $state(''), Page = $state.raw(null), Editor = $state.raw(null)
  let app = $state(), problem = $state(''), offline = $state(!navigator.onLine)
  let sidebar = $state(false), overlay = $state(''), stats = $state(), dialog = $state()
  let statsError = $state(''), syncPending = $state(false), syncFeedback = $state('')
  let editor = $state(), loadingEditor = $state(false), syncing = $state(false)
  let notices = $state([]), nextID = 0, update = $state(false)
  let statuses = $state([]), unread = $state(0), serial = 0
  let releaseURL = $derived(`${repository}/releases/tag/${app?.ReleaseTag}`)
  let shortcutCategories = $derived([...new Set(app?.KeybindingActions.map(action => action.Category))])
  const path = () => location.pathname + location.search
  const keys = shortcutHandler(() => app, () => show('Keyboard shortcuts'))

  function route() {
    const id = ++serial
    sidebar = false
    overlay = ''
    const dest = path()
    const root = location.pathname.split('/')[1]
    let name = root.charAt(0).toUpperCase()+root.slice(1)
    if (root === 'messages' && location.pathname.endsWith('/invite/activity')) name = ['calendar','calendar-invitations'].includes(new URLSearchParams(location.search).get('from')) ? 'Calendar' : 'Invitation'
    if (!Object.hasOwn(routes,name)) name = 'Mail'
    if (workspace === name && Page) {url = dest; return}
    workspace = name
    problem = ''
    Page = null
    document.title = name+' — mimux'
    routes[name]().then(module => {
      if (serial !== id) return
      url = dest
      Page = module.default
    }).catch(() => { if (serial === id) problem = 'Could not load this workspace. Reload to check for updates.' })
  }

  async function bootstrap() {
    try {
      const current = await api('/app')
      setCSRF(current.CSRF)
      app = current
      unread = app.TotalUnread
      syncing = app.Syncing
      statuses = app.Statuses || []
      const style = document.getElementById('accent') || document.createElement('style')
      style.id = 'accent'
      style.textContent = app.AccentCSS
      document.head.append(style)
    } catch (error) {
      if (error.status !== 401) problem = 'Could not connect to mimux. Check your connection and try again.'
    }
  }

  $effect(() => {
    if (!app) return
    document.querySelector('link[rel=icon]').href = unread ? app.IconDotURL : app.IconURL
    if (navigator.setAppBadge) (unread ? navigator.setAppBadge(unread) : navigator.clearAppBadge()).catch(() => {})
  })
  async function counts() {
    try {unread = (await api('/unread')).inbox} catch { /* SSE reconnect retries */ }
  }
  function listen() {
    const stream = new EventSource('/events')
    let connected = false
    let healthTimer, healthRequest
    function refreshHealth() {
      clearTimeout(healthTimer)
      healthTimer = setTimeout(async () => {
        healthRequest?.abort()
        const request = new AbortController()
        healthRequest = request
        try {
          const current = await api('/health', {signal: request.signal})
          if (!request.signal.aborted) statuses = current || []
        } catch { /* The next status frame or poll will retry. */ }
      }, 120)
    }
    function refreshVisibleHealth() {
      if (!document.hidden) refreshHealth()
    }
    const healthPoll = setInterval(refreshVisibleHealth, 60_000)
    document.addEventListener('visibilitychange', refreshVisibleHealth)
    stream.onopen = () => {
      if (connected) {emit('reconnect'); counts()}
      connected = true
    }
    stream.onerror = () => {if (stream.readyState === EventSource.CLOSED) bootstrap()}
    stream.addEventListener('toast', e => toast(e.data))
    stream.addEventListener('sync-status', e => {
      syncing = e.data === '1'
      // The aggregate may stay the same as individual accounts transition.
      refreshVisibleHealth()
    })
    for (const type of ['read-state','new-mail','search-started','search-results','search-done','sync-status','workspace-sync']) {
      stream.addEventListener(type, e => {
        emit(type,e.data)
        if (workspace !== 'Mail' && ['read-state','new-mail'].includes(type)) counts()
      })
    }
    return () => {
      stream.close()
      clearTimeout(healthTimer)
      clearInterval(healthPoll)
      healthRequest?.abort()
      document.removeEventListener('visibilitychange', refreshVisibleHealth)
    }
  }

  async function openEditor({detail}) {
    if (loadingEditor || editor) return toast('Finish the open message first.')
    loadingEditor = true
    try {
      const [module, data] = await Promise.all([import('./compose/Compose.svelte'), typeof detail === 'string' ? api(detail) : detail])
      if (data) {
        Editor = module.default
        editor = data
      }
    } catch (error) {toast(error.message)}
    finally {loadingEditor = false}
  }
  function dismiss(id) {notices = notices.filter(item => item.id !== id)}
  function notify({detail}) {
    const id = ++nextID
    const item = typeof detail === 'string' ? {message:detail} : detail
    notices = [...notices.slice(-4),{...item,id}]
    setTimeout(() => dismiss(id), item.duration || 4500)
  }
  function show(name) {
    overlay = name
  }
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
  const accountLabel = name => app.Sidebar.find(account => account.Name === name)?.Label || name
  const megabytes = n => (n/1048576).toFixed(1)+' MB'
  const hasSyncTime = value => value && !value.startsWith('0001')
  function syncAge(value) {
    const age = relativeTime(value)
    return age === 'now' || Date.now() - Date.parse(value) >= 7 * 86_400_000 ? age : `${age} ago`
  }
  const colorScheme = matchMedia('(prefers-color-scheme: dark)')
  function theme(value) {
    try {
      if (value) localStorage.setItem('mimux.theme', value)
      value = localStorage.getItem('mimux.theme') || 'system'
    } catch { value = 'system' }
    document.documentElement.dataset.theme = value === 'dark' || value === 'system' && colorScheme.matches ? 'dark' : 'light'
  }
  async function logout() {
    if (!confirm('Sign out of mimux?')) return
    try {await post('/logout'); location.replace('/login')} catch (error) {toast(error.message)}
  }
  function applyUpdate() {
    if (editor) return toast('Save and close your message before updating.')
    navigator.serviceWorker?.getRegistration().then(reg => {
      if (!reg?.waiting) return location.reload()
      navigator.serviceWorker.addEventListener('controllerchange', () => location.reload(), {once:true})
      reg.waiting.postMessage('activate')
    })
  }
  onMount(() => {
    if (authPage) return
    const refreshTheme = () => theme()
    window.setTheme = theme
    colorScheme.addEventListener('change', refreshTheme)
    window.addEventListener('storage', refreshTheme)
    document.addEventListener('click',followLink)
    let stop
    const initialEditor = location.pathname === '/compose' ? path() : null
    bootstrap().then(() => {
      if (!app) return
      if (initialEditor) history.replaceState({},'','/')
      stop = listen()
      route()
      if (initialEditor) compose(initialEditor)
    })
    return () => {
      stop?.()
      colorScheme.removeEventListener('change',refreshTheme)
      window.removeEventListener('storage',refreshTheme)
      document.removeEventListener('click',followLink)
    }
  })
</script>

<svelte:window onpopstate={route} onmimux:route={route} onmimux:compose={openEditor} onmimux:reload={bootstrap}
  onmimux:unread={e => unread = e.detail} onmimux:accounts={() => show('Accounts')} onmimux:toast={notify}
  onmimux:update={() => update = true} onoffline={() => offline = true}
  ononline={() => {offline = false; if (!app) location.reload()}}
  onkeydown={e => { if (!overlay && app) keys(e) }}/>
{#if authPage}
  <Auth {url}/>
{:else}
  <div class="flex h-dvh flex-col">
    {#if app}
      <a href="#main-content" class="skip-link">Skip to content</a>
      <header class="flex h-12 shrink-0 items-center gap-1 border-b border-zinc-800 px-2 md:gap-3 md:px-4">
        {#if workspace === 'Mail'}
          <button class="tool md:hidden" aria-label="Show mail navigation" onclick={() => sidebar = true}><Icon name="bars-3" class="size-5"/></button>
          <button class="tool max-md:hidden" title="Toggle sidebar" aria-label="Toggle sidebar" onclick={() => emit('toggle-sidebar')}><Icon name="sidebar" class="size-5"/></button>
        {/if}
        <a href="/" class="mr-3 flex items-center gap-1.5 text-base font-semibold tracking-tight text-zinc-100 max-md:hidden"><img src={app.IconURL} alt="" class="size-7">mimux</a>
        <nav class="flex h-full flex-1 items-stretch gap-1" aria-label="Workspaces">
          {#each tabs as [name,icon,href]}
            <a {href} aria-current={workspace === name ? 'page' : undefined}
              class="flex items-center gap-1.5 border-b-2 border-transparent px-2 text-xs font-medium text-zinc-400 hover:text-zinc-100 aria-[current=page]:border-indigo-400 aria-[current=page]:text-indigo-300 md:px-3 md:text-sm">
              <Icon name={icon} class="hidden size-4 sm:block"/>{name}
              {#if name === 'Mail' && unread}<span class="hidden rounded bg-indigo-500/15 px-1 text-[11px] text-indigo-300 sm:block">{unread}</span>{/if}
            </a>
          {/each}
        </nav>
        {#if syncing || loadingEditor}<Icon name="loader" class="size-4 animate-spin text-indigo-400"/>{/if}
        <button class="tool max-md:hidden" title="Keyboard shortcuts" aria-label="Keyboard shortcuts" onclick={() => show('Keyboard shortcuts')}><Icon name="question-mark-circle" class="size-5"/></button>
        <a class="tool" href="/settings/appearance" title="Settings" aria-label="Settings"><Icon name="cog-6-tooth" class="size-5"/></a>
        <button class="tool max-sm:hidden" title="Sign out" aria-label="Sign out" onclick={logout}><Icon name="arrow-right-start-on-rectangle" class="size-5"/></button>
      </header>
    {/if}
    {#if offline}<p class="bg-amber-500/10 py-1 text-center text-xs text-amber-300" role="status">Offline. Reconnect to load or save changes.</p>{/if}
    {#if update}<div class="bg-indigo-500/15 p-1 text-center text-xs">Update available. <button class="underline" onclick={applyUpdate}>Reload</button> <button class="ml-3" onclick={() => update = false}>Later</button></div>{/if}
    <main id="main-content" tabindex="-1" class="relative flex min-h-0 min-w-0 flex-1">
      {#if problem}
        <div class="m-auto max-w-md space-y-3 p-6 text-center"><p role="alert">{problem}</p><button class="rounded-md bg-indigo-600 px-4 py-2 text-white" onclick={() => location.reload()}>Retry</button></div>
      {:else if app && Page}
        <Page {app} {url} {sidebar} closeSidebar={() => sidebar = false}/>
      {:else}
        <div class="m-auto flex items-center gap-2 text-zinc-400" role="status"><Icon name="loader" class="size-5 animate-spin"/>Connecting…</div>
      {/if}
    </main>
    {#if app}
      <footer class="hidden h-7 shrink-0 items-center justify-between gap-3 border-t border-zinc-800 px-4 text-xs text-zinc-400 md:flex">
        <div class="flex min-w-0 items-center gap-2 overflow-x-auto [scrollbar-width:none]">
          {#each statuses as status (status.Account)}
            {@const label = accountLabel(status.Account)}
            {@const detail = status.State === 'syncing' ? 'syncing…' : status.State === 'error' ? 'error' : hasSyncTime(status.LastSync) ? `(${syncAge(status.LastSync)})` : ''}
            <button type="button" class="footer-link flex shrink-0 items-center gap-1.5" onclick={() => show('Accounts')}
              title={status.Message || (hasSyncTime(status.LastSync) ? fullTime(status.LastSync) : status.State)}
              aria-label={`Account details for ${label}${detail ? ' ' + detail : ''}`}>
              <span class="size-1.5 rounded-full {statusColors[status.State] || 'bg-zinc-500'}" aria-hidden="true"></span>
              {label} {detail}
            </button>
          {:else}
            <button type="button" class="footer-link" onclick={() => show('Accounts')} title="Account status and storage">Accounts</button>
          {/each}
        </div>
        <div class="flex shrink-0 items-center gap-1">
          <a class="footer-link" href={releaseURL} target="_blank" rel="noopener noreferrer" title="Open release notes">{app.Version}</a>
          <button type="button" class="footer-link" onclick={() => show('About mimux')}>About</button>
          <button type="button" class="footer-link" onclick={() => show('Keyboard shortcuts')}>Press {app.Keybindings.help} for shortcuts</button>
        </div>
      </footer>
    {/if}
  </div>
  {#if overlay}
    <dialog bind:this={dialog} {@attach modal} aria-labelledby="shell-dialog-title" closedby="any"
      onclose={e => { if (e.currentTarget === dialog) overlay = '' }}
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
          {#each stats.Accounts as account (account.Name)}
            {@const status = statuses.find(item => item.Account === account.Name) || account}
            {@const needsAuth = app.Sidebar.find(item => item.Name === account.Name)?.NeedsAuth}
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
  {/if}
  {#if Editor && editor}<Editor initial={editor} close={() => editor = null}/>{/if}
{/if}
<div aria-live="polite" class="pointer-events-none fixed right-3 bottom-10 z-[100] flex max-w-[90vw] flex-col items-end gap-2">
  {#each notices as notice (notice.id)}
    <div class="pointer-events-auto flex items-center gap-3 rounded-lg border border-zinc-600 bg-zinc-800 px-4 py-3 text-zinc-100 shadow-xl">
      {notice.message}
      {#if notice.action}<button class="font-semibold text-indigo-300" onclick={() => {dismiss(notice.id); notice.action.run()}}>{notice.action.label}</button>{/if}
      <button onclick={() => dismiss(notice.id)} aria-label="Dismiss"><Icon name="x-mark"/></button>
    </div>
  {/each}
</div>
<script module>
  function modal(node) {
    node.showModal()
    return () => node.close()
  }
</script>
<style>
  .tool { padding:.45rem; color:var(--color-zinc-400); border-radius:.4rem }
  .tool:hover {background:var(--color-zinc-800); color:var(--color-zinc-100)}
  .footer-link { padding:.17rem .35rem; border-radius:.25rem }
  .footer-link:hover {background:var(--color-zinc-800); color:var(--color-zinc-100)}
  .shortcut-key { display:inline-block; padding:0 .35rem; border-radius:.25rem; background:var(--color-zinc-800); color:var(--color-zinc-100) }
</style>
