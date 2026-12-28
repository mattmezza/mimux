<script>
  import {onMount, untrack} from 'svelte'
  import {api, post, toast} from '../api.js'
  import {getLocal, priorMessageTheme, saveLocal} from './state.js'
  import BodyFrame from './BodyFrame.svelte'
  import Attachments from './Attachments.svelte'
  import Summary from './Summary.svelte'
  import Icon from '../Icon.svelte'
  let {message, view, inline = false, darkSignal = 0, command, onscroll, onbodykey} = $props()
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
  let confirmUnsubscribe = $state()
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
    try { info = await api(`/messages/${message.ID}/ext-banner`, {signal: ctrl.signal}) }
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
  async function unsubscribe() {
    confirmUnsubscribe.close()
    if (info.Unsub.Kind === 'link') window.open(info.Unsub.URL, '_blank', 'noopener,noreferrer')
    else {
      try { await post(`/messages/${message.ID}/unsubscribe`, {}) } catch (error) { toast(error.message) }
    }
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
{#if info?.Unsub?.Kind}
  <button type="button" class="mx-4 my-2 self-start text-xs text-zinc-500 underline decoration-dotted hover:text-red-300" onclick={() => confirmUnsubscribe.showModal()}>Unsubscribe</button>
  <dialog bind:this={confirmUnsubscribe} aria-label="Unsubscribe from this sender" class="m-auto w-[min(90vw,24rem)] rounded-lg border border-zinc-700 bg-zinc-900 p-4 text-zinc-300 backdrop:bg-black/60">
    <h2 class="font-semibold text-zinc-100">Unsubscribe from this sender?</h2>
    <p class="my-2 text-sm text-zinc-400">{info.Unsub.Kind === 'one-click' ? `This sends a request to ${info.Unsub.DisplayURL}.` : info.Unsub.Kind === 'mailto' ? `This sends an unsubscribe email to ${info.Unsub.Mailto}.` : 'The sender’s unsubscribe page will open in a new tab.'}</p>
    <div class="flex justify-end gap-2 text-sm"><button class="rounded bg-zinc-800 px-3 py-1.5" onclick={() => confirmUnsubscribe.close()}>Cancel</button><button class="rounded bg-red-700 px-3 py-1.5 text-white" onclick={unsubscribe}>Unsubscribe</button></div>
  </dialog>
{/if}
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
  <BodyFrame url={currentURL} {dark} {inline} {onscroll} {onbodykey} translated={bodyLoaded}/>
{/if}
