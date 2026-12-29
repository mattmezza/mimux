<script>
  import {onMount, untrack} from 'svelte'
  import {api, post, toast} from '../api.js'
  import {getLocal, priorMessageTheme, saveLocal} from './state.js'
  import BodyFrame from './BodyFrame.svelte'
  import Attachments from './Attachments.svelte'
  import Summary from './Summary.svelte'
  import Icon from '../Icon.svelte'
  let {message, view, inline = false, darkSignal = 0, command, onbodykey, onframescroll, onunsubscribe} = $props()
  let info = $state(null)
  let metaError = $state('')
  let loading = $state(false)
  let external = $state(false)
  let translation = $state(false)
  let translating = $state(false)
  let translationError = $state('')
  let summary = $state(false)
  let sourceLanguage = $state('')
  let targetLanguage = $state(untrack(() => view.TranslateTarget || 'en'))
  let currentURL = $state(untrack(() => `/messages/${message.ID}/body`))
  let dark = $state(untrack(() => view.RememberTheme ? getLocal(`message-theme:${message.ID}`, priorMessageTheme(message.ID, view.DarkDefault)) : view.DarkDefault))
  let Invitation = $state.raw(null)
  let invitationPreview = $state.raw(null)
  let seenDarkSignal = untrack(() => darkSignal)
  let lastCommand
  let serial = 0
  let controller
  let inviteRequest
  let previewRevision = -1
  async function loadInfo() {
    controller?.abort()
    const ctrl = new AbortController()
    controller = ctrl
    loading = true
    metaError = ''
    try {
      const metadata = await api(`/messages/${message.ID}/ext-banner`, {signal: ctrl.signal})
      if (ctrl.signal.aborted) return
      info = metadata
      onunsubscribe?.(metadata?.Unsub)
    }
    catch (error) { if (!ctrl.signal.aborted) metaError = error.message }
    finally { if (!ctrl.signal.aborted) loading = false }
  }
  onMount(() => {
    if (inline) void loadInfo()
    else info = {Blocked: view.Blocked, Busy: view.Busy, Unsub: view.Unsub}
    return () => { controller?.abort(); inviteRequest?.abort() }
  })
  async function refreshInvitation() {
    inviteRequest?.abort()
    const request = new AbortController()
    inviteRequest = request
    const viewport = matchMedia('(max-width: 767px)').matches ? 'mobile' : 'desktop'
    try {
      const preview = await api(`/messages/${message.ID}/invite`, {
        signal: request.signal, headers: {'X-Mimux-Calendar-Viewport': viewport},
      })
      if (request.signal.aborted) return
      if (preview?.HasCard && !Invitation) {
        const component = await import('../calendar/Invitation.svelte')
        if (request.signal.aborted) return
        Invitation = component.default
      }
      invitationPreview = preview
    } catch (error) {
      if (!request.signal.aborted && error.status !== 404) throw error
    }
  }
  function probeInvitation() {
    previewRevision = serial
    void refreshInvitation().catch(() => {})
  }
  function setURL(refresh = false, tr = translating) {
    const params = new URLSearchParams()
    if (external) params.set('ext', '1')
    if (refresh) {
      inviteRequest?.abort()
      params.set('refresh', '1')
      params.set('r', String(++serial))
    }
    if (tr) { params.set('tr', '1'); params.set('sl', sourceLanguage); params.set('tl', targetLanguage) }
    currentURL = `/messages/${message.ID}/body${params.size ? `?${params}` : ''}`
  }
  function flipDark() {
    dark = !dark
    if (view.RememberTheme) saveLocal(`message-theme:${message.ID}`, dark)
  }
  $effect(() => {
    if (darkSignal !== seenDarkSignal) { seenDarkSignal = darkSignal; flipDark() }
  })
  $effect(() => {
    if (!command || command === lastCommand || command.id !== message.ID) return
    lastCommand = command
    if (command.action === 'dark') flipDark()
    if (command.action === 'refetch') setURL(true)
    if (command.action === 'translate') { translation = !translation; if (translation) translate() }
    if (command.action === 'summarize') summary = !summary
  })
  $effect(() => {
    // Both reader paths fetch body metadata first, so the preview can use the hot body cache.
    if (info && !info.Busy && !serial) probeInvitation()
  })
  function bodyLoaded(state, loadedURL) {
    translationError = state === 'error' ? 'Translation unavailable. Showing original.' : ''
    // Wait for a forced body fetch to update the cache before probing again.
    if (previewRevision !== serial && loadedURL === new URL(currentURL, location.origin).href) probeInvitation()
  }
  function translate() { translating = true; translationError = ''; setURL(false, true) }
  function original() { translating = false; translationError = ''; setURL(false, false) }
  async function allow(always) {
    try {
      if (always) await post(`/messages/${message.ID}/allow-sender`, {})
      external = true
      setURL()
    } catch (error) { toast(error.message) }
  }
</script>
{#if info?.Blocked && !external}
  <div class="flex shrink-0 flex-wrap items-center gap-2 border-b border-amber-500/20 bg-amber-500/10 px-4 py-2 text-xs text-amber-300"><span class="mr-auto">External images are blocked.</span><button class="underline" onclick={() => allow(false)}>Load once</button><button class="underline" onclick={() => allow(true)}>Always allow from this sender</button></div>
{/if}
{#if translation}
  <form class="flex shrink-0 flex-wrap items-center gap-2 border-b border-zinc-800 px-4 py-2 text-xs text-zinc-300" onsubmit={e => {e.preventDefault(); translate()}}>
    <select aria-label="Translate from" bind:value={sourceLanguage} class="max-w-36 rounded border border-zinc-700 bg-zinc-900 p-1"><option value="">Detect language</option>{#each view.Languages || [] as language}<option value={language.Code}>{language.Name}</option>{/each}</select>
    <select aria-label="Translate to" bind:value={targetLanguage} class="max-w-36 rounded border border-zinc-700 bg-zinc-900 p-1">{#each view.Languages || [] as language}<option value={language.Code}>{language.Name}</option>{/each}</select>
    <button class="rounded bg-indigo-600 px-2 py-1 text-white">Translate</button>
    {#if translating}<button type="button" class="hover:text-indigo-300" onclick={original}>Show original</button>{/if}
    <button type="button" class="ml-auto hover:text-indigo-300" onclick={() => {translation = false; original()}}>Close</button>
    {#if translationError}<p class="w-full text-amber-300" role="alert">{translationError}</p>{/if}
  </form>
{/if}
{#if summary}<Summary id={message.ID} close={() => summary = false}/>{/if}
{#if message.StructureUnknown}<p class="px-4 py-2 text-xs text-zinc-500">Attachment status and preview unavailable for this message.</p>
{:else if message.HasAttachment && !info?.Busy}<Attachments id={message.ID}/>{/if}
{#if Invitation && info && !info.Busy}
  {#key message.ID}<Invitation id={message.ID} preview={invitationPreview} onrefreshpreview={refreshInvitation}/>{/key}
{/if}
{#if info?.Busy || metaError}
  <div class="grid min-h-40 flex-1 place-content-center gap-2 p-5 text-center text-sm text-zinc-400" role="alert">
    <p>{metaError || "This account is busy syncing, so the message wasn't loaded."}</p><button class="mx-auto rounded bg-zinc-800 px-3 py-1.5 text-zinc-100 hover:bg-zinc-700" onclick={loadInfo}>Try again</button>
  </div>
{:else if !info && loading}
  <p role="status" class="grid min-h-40 place-content-center text-sm text-zinc-400">Loading message body…</p>
{:else if info}
  <BodyFrame url={currentURL} {dark} {inline} {onbodykey} {onframescroll} translated={bodyLoaded}/>
{/if}
