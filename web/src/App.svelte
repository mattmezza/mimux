<script>
  import {onMount, tick} from 'svelte'
  import {api, compose, emit, followLink, post, setCSRF, toast} from './api.js'
  import Auth from './Auth.svelte'
  import {setDrawer} from './drawer.js'
  import Icon from './Icon.svelte'
  import {shortcutHandler} from './keys.js'
  import {fullTime, hasSyncTime, relativeTime} from './time.js'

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
  let mailTool = $derived(['Drafts', 'Outgoing', 'Filters', 'Invitation'].includes(workspace))
  let panelLabel = $derived(workspace === 'Calendar' ? 'Toggle calendar list' : workspace === 'People' ? 'Address books' : '')
  let app = $state(), problem = $state(''), offline = $state(!navigator.onLine)
  const drawerViewport = matchMedia('(width < 48rem)')
  let isMobile = $state(drawerViewport.matches)
  let drawerPanel = $state.raw(null)
  let drawerTrigger
  let sidebar = $state(false), overlay = $state(''), InfoDialog = $state.raw(null)
  let expanded = $derived(isMobile ? sidebar : (drawerPanel?.desktopExpanded() ?? false))
  let editor = $state(), loadingEditor = $state(false), syncing = $state(false)
  let notices = $state([]), nextID = 0, update = $state(false)
  let workspaceSyncTarget = $state()
  let statuses = $state([]), unread = $state(0), serial = 0
  let releaseURL = $derived(app?.ReleaseTag === 'dev' ? `${repository}/releases` : `${repository}/releases/tag/${app?.ReleaseTag}`)
  const path = () => location.pathname + location.search
  const keys = shortcutHandler(() => app, () => show('Keyboard shortcuts'))

  function route() {
    const id = ++serial
    overlay = ''
    const dest = path()
    const root = location.pathname.split('/')[1]
    let name = root.charAt(0).toUpperCase()+root.slice(1)
    if (root === 'messages' && location.pathname.endsWith('/invite/activity')) name = ['calendar','calendar-invitations'].includes(new URLSearchParams(location.search).get('from')) ? 'Calendar' : 'Invitation'
    if (!Object.hasOwn(routes,name)) name = 'Mail'
    if (name !== workspace || !panelLabel) sidebar = false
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

  setDrawer({
    get open() { return sidebar },
    close: closeSidebar,
    register(element, desktopExpanded, toggle) {
      drawerPanel = {element, desktopExpanded, toggle}
      return () => { if (drawerPanel?.element === element) drawerPanel = null }
    },
  })

  function overlayBlocksDrawer() {
    return overlay || loadingEditor || document.querySelector('dialog:modal')
  }

  function toggleDrawer(event) {
    if (!isMobile) drawerPanel?.toggle()
    else if (sidebar) closeSidebar()
    else {
      drawerTrigger = event.currentTarget
      sidebar = true
    }
  }

  function closeSidebar() {
    if (!sidebar) return
    const revision = serial
    const panel = drawerPanel?.element
    const opener = drawerTrigger
    const previousFocus = document.activeElement
    sidebar = false
    void tick().then(() => {
      if (sidebar || serial !== revision || overlayBlocksDrawer()) return
      const focused = document.activeElement
      if (focused !== document.body && focused !== previousFocus) return
      if (!isMobile && panel?.contains(focused) && panel.getClientRects().length) return
      const trigger = opener?.getClientRects().length ? opener
        : [...document.querySelectorAll('[data-drawer-toggle]')].find(button => !button.disabled && button.getClientRects().length)
      trigger?.focus({preventScroll: true})
    })
  }

  $effect(() => {
    const panel = drawerPanel?.element
    if (!isMobile || !sidebar || !panel) return
    void tick().then(() => {
      if (sidebar && drawerPanel?.element === panel && !overlayBlocksDrawer()) {
        panel.scrollTop = 0
        panel.focus({preventScroll: true})
      }
    })
  })

  function drawerFocusChanged(event) {
    const target = event.target
    const panel = drawerPanel?.element
    if (sidebar && panel && target !== drawerTrigger && !panel.contains(target)
        && !target.closest?.('[data-drawer-backdrop], dialog')) sidebar = false
  }

  function handleKeys(event) {
    if (sidebar) {
      if (event.key === 'Escape' && !event.defaultPrevented && !event.isComposing
          && !event.target.closest?.('dialog') && !overlayBlocksDrawer()) {
        event.preventDefault()
        closeSidebar()
      }
      return
    }
    if (!overlay && app) keys(event)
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
    const icon = document.querySelector('link[rel=icon]')
    // Share one cache entry for counts displayed as 99+.
    const href = unread > 0 ? `${app.IconDotURL}&n=${Math.min(unread, 100)}` : app.IconURL
    if (icon && icon.getAttribute('href') !== href) {
      // Replacing the link also updates browsers that ignore href mutations.
      const next = icon.cloneNode(true)
      next.setAttribute('href', href)
      icon.replaceWith(next)
    }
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
    for (const type of ['read-state','new-mail','search-started','search-progress','search-results','search-done','sync-status','workspace-sync']) {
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
  async function show(name) {
    overlay = name
    if (InfoDialog) return
    try {
      InfoDialog = (await import('./InfoDialog.svelte')).default
    } catch {
      if (overlay !== name) return
      overlay = ''
      toast('Could not load this dialog. Reload to check for updates.')
    }
  }
  const accountLabel = name => app.Sidebar?.find(account => account.Name === name)?.Label || name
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
    const refreshDrawer = () => {
      isMobile = drawerViewport.matches
      if (!isMobile) closeSidebar()
    }
    drawerViewport.addEventListener('change', refreshDrawer)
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
      drawerViewport.removeEventListener('change', refreshDrawer)
      colorScheme.removeEventListener('change',refreshTheme)
      window.removeEventListener('storage',refreshTheme)
      document.removeEventListener('click',followLink)
    }
  })
</script>

{#snippet drawerActions()}
  <div class="mt-auto flex shrink-0 items-center gap-2 border-t border-zinc-800 pt-2 text-sm text-zinc-400 md:hidden">
    <button type="button" class="drawer-action" aria-label="About mimux" onclick={() => show('About mimux')}>
      <Icon name="information-circle" class="size-5"/>About
    </button>
    <button type="button" class="drawer-action ml-auto" onclick={logout}>
      <Icon name="arrow-right-start-on-rectangle" class="size-5"/>Sign out
    </button>
  </div>
{/snippet}

<svelte:window onpopstate={route} onmimux:route={route} onmimux:compose={openEditor} onmimux:reload={bootstrap}
  onmimux:unread={e => unread = e.detail} onmimux:accounts={() => show('Accounts')} onmimux:toast={notify}
  onmimux:update={() => update = true} onoffline={() => offline = true}
  ononline={() => {offline = false; if (!app) location.reload()}}
  onkeydown={handleKeys} onfocusin={drawerFocusChanged}/>
{#if authPage}
  <Auth {url}/>
{:else}
  <div class="app-shell flex h-dvh flex-col">
    {#if app}
      <a href="#main-content" class="skip-link">Skip to content</a>
      <header class="contents md:grid md:h-12 md:shrink-0 md:grid-cols-[1fr_auto_1fr] md:items-center md:border-b md:border-zinc-800 md:px-4">
        <div class="flex h-12 shrink-0 items-center justify-between border-b border-zinc-800 px-2 md:contents">
          <div class="flex items-center gap-2 md:gap-3">
            {#if panelLabel}
              <button class="tool" aria-label={panelLabel} title={panelLabel} aria-expanded={expanded} aria-controls={drawerPanel?.element.id}
                disabled={!drawerPanel} data-drawer-toggle onclick={toggleDrawer}>
                <Icon name="bars-3" class="size-5 md:hidden"/><Icon name="sidebar" class="size-5 max-md:hidden"/>
              </button>
            {:else}
              <button class="tool md:hidden" aria-label="Show mail navigation" aria-expanded={sidebar}
                aria-controls={workspace === 'Mail' ? drawerPanel?.element.id : 'mail-tools-navigation'}
                disabled={!Page || workspace === 'Mail' && !drawerPanel} data-drawer-toggle onclick={toggleDrawer}><Icon name="bars-3" class="size-5"/></button>
              {#if workspace === 'Mail'}
                <button class="tool max-md:hidden" title="Toggle sidebar" aria-label="Toggle sidebar" aria-expanded={expanded}
                  aria-controls={drawerPanel?.element.id} disabled={!drawerPanel} data-drawer-toggle onclick={toggleDrawer}><Icon name="sidebar" class="size-5"/></button>
              {/if}
            {/if}
            <a href="/" class="flex items-center gap-1.5 text-base font-semibold tracking-tight text-zinc-100"><img src={app.IconURL} alt="" class="size-7">mimux</a>
          </div>
          <div class="flex items-center gap-1 md:col-start-3 md:row-start-1 md:justify-self-end md:gap-2">
            {#if loadingEditor || syncing && workspace === 'Mail'}
              <Icon name="loader" class="size-4 animate-spin text-indigo-400"/>
            {/if}
            <button class="tool max-md:hidden" title="Keyboard shortcuts" aria-label="Keyboard shortcuts" onclick={() => show('Keyboard shortcuts')}><Icon name="question-mark-circle" class="size-5"/></button>
            <a class="tool" href="/settings/appearance" title="Settings" aria-label="Settings"><Icon name="cog-6-tooth" class="size-5"/></a>
            <button class="tool max-md:hidden" title="Sign out" aria-label="Sign out" onclick={logout}><Icon name="arrow-right-start-on-rectangle" class="size-5"/></button>
          </div>
        </div>
        <nav class="tabs order-last flex shrink-0 items-stretch gap-1 md:col-start-2 md:row-start-1 md:h-full" aria-label="Workspaces">
          {#each tabs as [name,icon,href]}
            <a {href} aria-current={workspace === name || name === 'Mail' && mailTool ? 'page' : undefined}
              class="flex items-center justify-center font-medium text-zinc-400 hover:text-zinc-100 aria-[current=page]:text-indigo-300 md:gap-1.5 md:border-b-2 md:border-transparent md:px-3 md:aria-[current=page]:border-indigo-400">
              <Icon name={icon} class="size-5 md:size-4"/>{name}
              {#if name === 'Mail' && unread}<span class="badge rounded bg-indigo-500/15 px-1 text-xs tabular-nums text-indigo-300">{unread}</span>{/if}
            </a>
          {/each}
        </nav>
      </header>
    {/if}
    {#if offline}<p class="bg-amber-500/10 py-1 text-center text-xs text-amber-300" role="status">Offline. Reconnect to load or save changes.</p>{/if}
    {#if update}<div class="bg-indigo-500/15 p-1 text-center text-xs">Update available. <button class="underline" onclick={applyUpdate}>Reload</button> <button class="ml-3" onclick={() => update = false}>Later</button></div>{/if}
    <main id="main-content" tabindex="-1" class="relative flex min-h-0 min-w-0 flex-1">
      {#if problem}
        <div class="m-auto max-w-md space-y-3 p-6 text-center"><p role="alert">{problem}</p><button class="rounded-md bg-indigo-600 px-4 py-2 text-white" onclick={() => location.reload()}>Retry</button></div>
      {:else if app && Page}
        <Page {app} {url} {sidebar} {syncing} {statuses} {drawerActions} {workspaceSyncTarget} {closeSidebar}/>
      {:else}
        <div class="m-auto flex items-center gap-2 text-zinc-400" role="status"><Icon name="loader" class="size-5 animate-spin"/>Connecting…</div>
      {/if}
      {#if workspace !== 'Mail' && !panelLabel}
        <div id="mail-tools-navigation" hidden={!sidebar}>
          {#if sidebar && app && Page}
            {#await import('./mail/MailDrawer.svelte') then {default: Drawer}}
              <Drawer {app} {syncing} {statuses} {unread} {drawerActions} close={closeSidebar}/>
            {:catch}
              <button class="absolute inset-x-0 top-0 bg-zinc-800 p-3" onclick={closeSidebar}>Could not load navigation. Dismiss</button>
            {/await}
          {/if}
        </div>
      {/if}
    </main>
    {#if app}
      <footer class="hidden h-7 shrink-0 items-center justify-between gap-3 border-t border-zinc-800 px-4 text-xs text-zinc-400 md:flex">
        {#if workspace === 'Calendar' || workspace === 'People'}
          <div bind:this={workspaceSyncTarget} class="min-w-0 flex-1" id="workspace-sync"></div>
        {:else}
          <div class="flex min-w-0 items-center gap-2 overflow-x-auto [scrollbar-width:none]">
            {#each statuses as status (status.Account)}
              {const label = $derived(accountLabel(status.Account))}
              {const detail = $derived(status.State === 'syncing' ? 'syncing…' : status.State === 'error' ? 'error' : hasSyncTime(status.LastSync) ? `(${syncAge(status.LastSync)})` : '')}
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
        {/if}
        <div class="flex shrink-0 items-center gap-1">
          <a class="footer-link" href={releaseURL} target="_blank" rel="noopener noreferrer" title="Open release notes">{app.Version}</a>
          <button type="button" class="footer-link" onclick={() => show('About mimux')}>About</button>
          <button type="button" class="footer-link" onclick={() => show('Keyboard shortcuts')}>Press {app.Keybindings.help} for shortcuts</button>
        </div>
      </footer>
    {/if}
  </div>
  {#if app && overlay && InfoDialog}
    <InfoDialog {overlay} {app} {statuses} {repository} {releaseURL} {statusColors} {hasSyncTime} {syncAge} close={() => overlay = ''}/>
  {/if}
  {#if Editor && editor}<Editor initial={editor} close={() => editor = null}/>{/if}
{/if}
<div aria-live="polite" class="notices pointer-events-none fixed right-3 bottom-10 z-[100] flex max-w-[90vw] flex-col items-end gap-2">
  {#each notices as notice (notice.id)}
    <div class="pointer-events-auto flex items-center gap-3 rounded-lg border border-zinc-600 bg-zinc-800 px-4 py-3 text-zinc-100 shadow-xl">
      {notice.message}
      {#if notice.action}<button class="font-semibold text-indigo-300" onclick={() => {dismiss(notice.id); notice.action.run()}}>{notice.action.label}</button>{/if}
      <button onclick={() => dismiss(notice.id)} aria-label="Dismiss"><Icon name="x-mark"/></button>
    </div>
  {/each}
</div>
<style>
  .app-shell {
    padding: env(safe-area-inset-top) env(safe-area-inset-right) 0 env(safe-area-inset-left);
  }
  @media (width < 48rem) {
    .tabs {
      border-top: 1px solid var(--color-zinc-800);
      padding: .375rem 1.25rem max(.625rem, env(safe-area-inset-bottom));
    }
    .tabs a {
      position: relative; flex: 1; flex-direction: column; min-height: 3rem;
      gap: .125rem; border-radius: .75rem; font-size: var(--text-xs);
    }
    .tabs a[aria-current] { background: color-mix(in srgb, var(--color-indigo-500) 12%, transparent) }
    .badge {
      position: absolute; top: .125rem; left: calc(50% + .5rem);
      line-height: 1rem; border-radius: 1rem; background: var(--color-indigo-600); color: white;
      font-variant-numeric: tabular-nums; box-shadow: 0 0 0 1.5px var(--color-zinc-900);
    }
    .notices { bottom: calc(4rem + max(.625rem, env(safe-area-inset-bottom))) }
  }
  .tool { padding:.45rem; color:var(--color-zinc-400); border-radius:.4rem }
  @media (width < 48rem) { .tool { padding: .75rem } }
  .tool:hover {background:var(--color-zinc-800); color:var(--color-zinc-100)}
  .drawer-action { display:flex; align-items:center; gap:.5rem; min-height:2.75rem; padding:0 .5rem; border-radius:.5rem }
  .drawer-action:hover { background:var(--color-zinc-800); color:var(--color-zinc-100) }
  .footer-link { padding:.17rem .35rem; border-radius:.25rem }
  .footer-link:hover {background:var(--color-zinc-800); color:var(--color-zinc-100)}
</style>
