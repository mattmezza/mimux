<script>
  import { tick, untrack } from 'svelte'
  import { api, navigate } from '../api.js'
  import Icon from '../Icon.svelte'
  import {getDrawer} from '../drawer.js'
  import EmptyState from '../EmptyState.svelte'
  import WorkspaceSync from '../calendar/WorkspaceSync.svelte'
  import { button, errorClass, field, link, primary } from '../settings/ui.js'
  import Avatar from './Avatar.svelte'
  import ContactDetail from './ContactDetail.svelte'
  import ContactEditor from './ContactEditor.svelte'
  import '../../static/css/contacts.css'

  let { url, app, workspaceSyncTarget, drawerActions } = $props()
  let directory = $state(null)
  let current = $state(null)
  let pages = $state([])
  let loading = $state(true)
  let loadingPage = $state(false)
  let staleDirectory = false
  let problem = $state('')
  let pageProblem = $state('')
  let search = $state('')
  let searchTimer
  let reload = $state(0)
  const drawer = getDrawer()
  let sidebar = $derived(drawer.open)
  let collapsed = $state(false)
  function attachDrawer(element) {
    return drawer.register(element, () => !collapsed, () => collapsed = !collapsed)
  }
  let mobileSyncTarget = $state()
  let menu = $state(0)
  let searchField = $state()
  let results = $state()
  let loadedPath = ''
  let chunkRequest
  let path = $derived(url.split('?')[0])
  let showingDetail = $derived(/^\/people\/\d+$/.test(path))
  let editorMode = $derived(/\/(new|import|edit|delete)$/.test(path))
  let selected = $derived(current?.Mode === 'detail' ? current : current?.Backdrop)
  let sections = $derived(mergeSections(pages))
  let first = $derived(pages[0])
  let last = $derived(pages.at(-1))

  function paramsFor(target) {
    return new URL(target, location.href).searchParams
  }

  function scopeKey(target) {
    const params = paramsFor(target)
    return JSON.stringify([params.getAll('book').sort(), params.get('filter'), params.get('q')])
  }

  function routePage(target) {
    return Number(paramsFor(target).get('page') || 1)
  }

  function resource(target, shape) {
    const next = new URL(target, location.href)
    next.searchParams.set('view', shape)
    return next.pathname + next.search
  }

  function mergeSections(chunks) {
    const groups = []
    for (const chunk of chunks) {
      for (const group of chunk.Sections || []) {
        const previous = groups.at(-1)
        if (previous?.Letter.ID === group.Letter.ID) previous.Rows.push(...group.Rows)
        else groups.push({ ...group, Rows: [...group.Rows] })
      }
    }
    return groups
  }

  $effect(() => {
    const target = url
    reload
    const controller = new AbortController()
    const reuse = untrack(() => directory && loadedPath &&
      scopeKey(loadedPath) === scopeKey(target) && pages.some((page) => page.Page === routePage(target)) &&
      !paramsFor(target).has('letter') && !staleDirectory)
    staleDirectory = false
    problem = ''
    menu = 0
    loading = true
    if (!reuse) {
      chunkRequest?.abort()
      loadingPage = false
      pageProblem = ''
    }
    api(reuse ? resource(target, 'selection') : target, { signal: controller.signal }).then(async ({ Contacts: view }) => {
      if (controller.signal.aborted) return
      current = view
      if (!reuse) {
        directory = view
        loadedPath = target
        pages = [view]
        search = view.Query || ''
      }
      loading = false
      await tick()
      if (controller.signal.aborted) return
      const jump = view.JumpLetter
      if (jump) document.getElementById('people-letter-' + jump)?.scrollIntoView({ block: 'start' })
      else if (!reuse && results) results.scrollTop = 0
    }).catch((failure) => {
      if (controller.signal.aborted) return
      problem = failure.data?.Contacts?.Error || failure.message
      current = failure.data?.Contacts || null
      if (!reuse && current) {
        directory = current
        pages = [current]
      }
      loading = false
    })
    return () => controller.abort()
  })

  $effect(() => () => {
    clearTimeout(searchTimer)
    chunkRequest?.abort()
  })

  function runSearch(replace = true) {
    clearTimeout(searchTimer)
    const params = paramsFor(directory?.DirectoryURL || url)
    params.delete('page')
    params.delete('letter')
    if (search.trim()) params.set('q', search.trim())
    else params.delete('q')
    const target = '/people' + (params.size ? '?' + params : '')
    if (target !== url) navigate(target, replace)
  }

  function filterBooks(book, checked) {
    const ids = new Set((directory.BookGroups || []).flatMap((group) => group.Books.filter((item) => item.Checked).map((item) => item.id)))
    if (checked) ids.add(book)
    else ids.delete(book)
    const count = (directory.BookGroups || []).reduce((total, group) => total + group.Books.length, 0)
    const params = new URLSearchParams()
    if (!ids.size) params.set('filter', '1')
    if (ids.size !== count) for (const id of [...ids].sort((a, b) => a - b)) params.append('book', id)
    if (search.trim()) params.set('q', search.trim())
    navigate('/people' + (params.size ? '?' + params : ''))
  }

  function clearBooks() {
    navigate('/people' + (search.trim() ? '?' + new URLSearchParams({ q: search.trim() }) : ''))
  }

  function clearSearch() {
    search = ''
    runSearch(false)
  }

  function refresh() {
    staleDirectory = true
    reload++
  }

  function saved(target) {
    refresh()
    navigate(target, true)
  }

  function jumpTo(event, letter) {
    const heading = document.getElementById('people-letter-' + letter.ID)
    if (heading) {
      event.preventDefault()
      heading.focus({ preventScroll: true })
      heading.scrollIntoView({ block: 'start' })
    }
  }

  async function loadPage(next, earlier = false) {
    if (!next || loadingPage || loading) return
    const controller = new AbortController()
    chunkRequest = controller
    loadingPage = true
    pageProblem = ''
    try {
      const result = await api(resource(next, 'chunk'), { signal: controller.signal })
      if (controller.signal.aborted) return
      if (result.DirectoryVersion !== directory.DirectoryVersion) {
        refresh()
        return
      }
      if (!pages.some((page) => page.Page === result.Page)) {
        const height = results?.scrollHeight
        pages = earlier ? [result, ...pages] : [...pages, result]
        if (earlier && results) {
          await tick()
          if (results && height != null) results.scrollTop += results.scrollHeight - height
        }
      }
    } catch (error) {
      if (!controller.signal.aborted) pageProblem = error.message
    } finally {
      if (chunkRequest === controller && !controller.signal.aborted) loadingPage = false
    }
  }

  function watchNext(next) {
    return (node) => {
      if (!next || typeof IntersectionObserver === 'undefined') return
      const observer = new IntersectionObserver(([entry]) => {
        if (entry.isIntersecting && !pageProblem) loadPage(next)
      }, { root: results, rootMargin: '220px' })
      observer.observe(node)
      return () => observer.disconnect()
    }
  }

  function context(event, id) {
    event.preventDefault()
    menu = menu === id ? 0 : id
  }

  function handleKeys(event) {
    if (event.key !== 'Escape' && event.key !== '/') return
    if (event.defaultPrevented || event.isComposing || event.target?.closest?.('dialog') || document.querySelector('dialog:modal')) return
    if (event.key === 'Escape') {
      if (menu) menu = 0
    }
    if (!sidebar && !editorMode && event.key === '/' && !event.ctrlKey && !event.altKey && !event.metaKey &&
        !event.target.matches?.('input, textarea, select, [contenteditable]') && searchField) {
      event.preventDefault()
      searchField.focus()
    }
  }
</script>

<svelte:window onkeydown={handleKeys} />

<div class="relative flex min-h-0 min-w-0 flex-1 text-zinc-100">
  {#if directory}
    <aside id="people-navigation" tabindex="-1" {@attach attachDrawer} class={['people-sidebar', { 'people-sidebar-open': sidebar, 'md:hidden!': collapsed }]} aria-label="Address books">
      <div class="flex items-center justify-between gap-2">
        <h2 class="font-semibold">Address books</h2>
        <a class="workspace-sidebar-settings" href="/settings/people" aria-label="Manage address books" title="Manage address books"><Icon name="cog-6-tooth" class="size-5" /></a>
      </div>
      {#if directory.WritableBooks?.length}
        <a class={primary + ' w-full'} href={current?.NewURL || directory.NewURL} onclick={drawer.close}><Icon name="plus" /> New contact</a>
        <a class={button + ' w-full'} href={current?.ImportURL || directory.ImportURL} onclick={drawer.close}>Import contacts</a>
      {:else}
        <a class={primary + ' w-full'} href="/settings/people?connect=1">Connect address books</a>
      {/if}
      <div class="flex-1 space-y-3 md:min-h-0 md:overflow-y-auto">
        {#if directory.BooksFiltered}
          <button type="button" class={link} onclick={clearBooks}>Show all address books</button>
        {/if}
        {#each directory.BookGroups || [] as group}
          <fieldset class="space-y-1">
            <legend class="pb-1 text-xs font-medium text-zinc-400">{group.Name}</legend>
            {#each group.Books as book (book.id)}
              <label class="flex min-h-9 items-center gap-2 rounded-md px-2 text-sm hover:bg-zinc-800">
                <input type="checkbox" class="accent-indigo-500" checked={book.Checked}
                  onchange={(event) => filterBooks(book.id, event.currentTarget.checked)} />
                <span class="truncate">{book.name}</span>
              </label>
            {/each}
          </fieldset>
        {/each}
        <div class="md:hidden" bind:this={mobileSyncTarget}></div>
      </div>
      {@render drawerActions()}
    </aside>
    <WorkspaceSync area="people" csrf={app?.CSRF || directory.CSRF} desktopTarget={workspaceSyncTarget} mobileTarget={mobileSyncTarget} onrefresh={refresh} />
    {#if sidebar}
      <button type="button" class="absolute inset-0 z-10 bg-black/50 md:hidden" aria-label="Close address books" tabindex="-1" data-drawer-backdrop onclick={drawer.close}></button>
    {/if}
  {/if}

  <section class={['people-directory', { 'people-detail-mobile': showingDetail || editorMode && selected }]} aria-label="People directory">
    {#if directory}
      <div class="flex shrink-0 items-center gap-2 border-b border-zinc-800 p-2">
        <form class="flex min-w-0 flex-1 gap-2" role="search" onsubmit={(e) => { e.preventDefault(); runSearch(false) }}>
          <input class={field} type="search" aria-label="Search contacts" placeholder="Search contacts" maxlength="200" autocomplete="off"
            bind:this={searchField} bind:value={search} oninput={() => { clearTimeout(searchTimer); searchTimer = setTimeout(runSearch, 190) }} />
        </form>
        {#if directory.WritableBooks?.length}
          <a class={primary + ' md:hidden'} href={current?.NewURL || directory.NewURL} aria-label="New contact"><Icon name="plus" /></a>
        {/if}
      </div>
      <div class="relative flex min-h-0 flex-1">
        <div class="people-results" bind:this={results}>
          {#if loading && !sections.length}<p class="p-3 text-sm text-zinc-400">Loading contacts…</p>{/if}
          {#if problem && !selected}<p class={'m-2 ' + errorClass} role="alert">{problem}</p>{/if}
          {#if current?.Notice}<p class="p-3 text-sm text-emerald-300" role="status">{current.Notice}</p>{/if}
          {#if first?.PrevURL}
            <a class={link + ' m-3 inline-block'} href={first.PrevURL} onclick={(e) => { e.preventDefault(); loadPage(first.PrevURL, true) }}>Load earlier contacts</a>
          {/if}
          {#each sections as section (section.Letter.ID)}
            <section aria-labelledby={'people-letter-' + section.Letter.ID}>
              <h2 id={'people-letter-' + section.Letter.ID} tabindex="-1" class="people-letter-heading">{section.Letter.Label}</h2>
              <ul>
                {#each section.Rows as person (person.id)}
                  {let active = $derived(current?.SelectedID === person.id)}
                  {let badge = $derived(directory.BookLabels?.[person.book_id])}
                  <li class={'relative flex items-center border-b border-zinc-800 ' + (active ? 'bg-indigo-500/10' : '')}>
                    <a href={person.URL} aria-current={active ? 'page' : undefined}
                      aria-keyshortcuts="Shift+F10 ContextMenu"
                      oncontextmenu={(e) => context(e, person.id)}
                      onkeydown={(e) => { if (e.key === 'ContextMenu' || e.shiftKey && e.key === 'F10') context(e, person.id) }}
                      class="flex min-h-14 min-w-0 flex-1 items-center gap-2 p-2 pl-3 text-sm hover:bg-zinc-800/60">
                      <Avatar name={person.DisplayName} url={person.AvatarURL} />
                      <div class="min-w-0 flex-1">
                        <span class="block truncate font-medium">{person.DisplayName}</span>
                        <span class="block truncate text-xs text-zinc-400">{person.emails?.[0] || person.phones?.[0] || person.organization || ''}</span>
                      </div>
                      {#if badge && !directory.BookID}<span class="hidden max-w-24 truncate text-xs text-zinc-400 xl:block">{badge.Origin.Label || badge.Name}</span>{/if}
                    </a>
                    <button class="mr-1 rounded px-2 py-2 text-zinc-400 hover:bg-zinc-800" type="button"
                      aria-label={'Actions for ' + person.DisplayName} aria-expanded={menu === person.id} onclick={(e) => context(e, person.id)}>
                      <Icon name="ellipsis-horizontal" />
                    </button>
                    {#if menu === person.id}
                      <div class="absolute right-2 top-10 z-10 flex min-w-32 flex-col rounded-md border border-zinc-700 bg-zinc-800 p-1 text-sm shadow-lg">
                        <a class="rounded p-2 hover:bg-zinc-700" href={person.ExportURL} download onclick={() => menu = 0}>Export vCard</a>
                        {#if person.EditURL}<a class="rounded p-2 hover:bg-zinc-700" href={person.EditURL}>Edit</a>{/if}
                        {#if person.DeleteURL}<a class="rounded p-2 text-red-300 hover:bg-zinc-700" href={person.DeleteURL}>Delete</a>{/if}
                      </div>
                    {/if}
                  </li>
                {/each}
              </ul>
            </section>
          {:else}
            {#if !loading && !problem}
              {#if directory.Query}
                <EmptyState icon="magnifying-glass" title="No matching contacts" description="Try another name, email address, or phone number.">
                  <button type="button" class={button} onclick={clearSearch}>Clear search</button>
                </EmptyState>
              {:else if directory.BooksFiltered}
                <EmptyState icon="address-book" title="No contacts in these address books">
                  <button type="button" class={button} onclick={clearBooks}>Show all address books</button>
                </EmptyState>
              {:else}
                <EmptyState icon="address-book" title="No contacts yet" description={directory.WritableBooks?.length ? 'Create a contact or import contacts from a vCard file.' : 'Connect an address book to see its contacts here.'}>
                  {#if directory.WritableBooks?.length}
                    <a class={primary} href={current?.NewURL || directory.NewURL}>New contact</a>
                    <a class={button} href={current?.ImportURL || directory.ImportURL}>Import contacts</a>
                  {:else}
                    <a class={primary} href="/settings/people?connect=1">Connect address books</a>
                  {/if}
                </EmptyState>
              {/if}
            {/if}
          {/each}
          {#if pageProblem}<p class={'m-2 ' + errorClass} role="alert">{pageProblem}</p>{/if}
          {#if last?.NextURL}
            {#key last.NextURL}
              <a {@attach watchNext(last.NextURL)} class={link + ' m-3 inline-block'} href={last.NextURL}
                onclick={(e) => { e.preventDefault(); loadPage(last.NextURL) }}>{loadingPage ? 'Loading contacts…' : 'Load more contacts'}</a>
            {/key}
          {/if}
        </div>
        {#if directory.Letters?.some((letter) => letter.URL)}
          <nav class="people-letter-index" aria-label="Jump to contact letter">
            {#each directory.Letters as letter}
              {#if letter.URL}
                <a class="grid place-items-center rounded text-zinc-300 hover:bg-zinc-700" href={letter.URL} onclick={(e) => jumpTo(e, letter)}>{letter.Label}</a>
              {:else}
                <span class="grid place-items-center text-zinc-600" aria-hidden="true">{letter.Label}</span>
              {/if}
            {/each}
          </nav>
        {/if}
      </div>
    {:else if problem}
      <p class={'m-3 ' + errorClass} role="alert">{problem}</p>
    {:else}
      <p class="m-4 text-sm text-zinc-400" role="status">Loading People…</p>
    {/if}
  </section>

  <section class={['people-reading', { 'people-reading-active': showingDetail || editorMode && selected }]} aria-label="Contact details">
    {#if selected}
      <ContactDetail view={selected} />
    {:else if showingDetail && loading}
      <p class="p-4 text-sm text-zinc-400" role="status">Loading contact…</p>
    {:else if showingDetail && problem}
      <div class="space-y-3 p-4">
        <a class={button} href={directory?.DirectoryURL || '/people'}>Back to People</a>
        <p class={errorClass} role="alert">{problem}</p>
      </div>
    {:else if sections.length}
      <div class="flex min-h-full"><EmptyState icon="address-book" title="Select a contact" /></div>
    {/if}
  </section>
</div>

{#if editorMode && current && ['new','import','edit','delete'].includes(current.Mode)}
  {#key url}
    <ContactEditor view={current} onsaved={saved} />
  {/key}
{/if}
