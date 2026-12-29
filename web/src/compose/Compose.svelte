<script>
  import {onMount,tick,untrack} from 'svelte'
  import {compose,emit,post,toast} from '../api.js'
  import Icon from '../Icon.svelte'
  import Address from './Address.svelte'
  import Body from './Body.svelte'
  import Assistant from './Assistant.svelte'
  import DraftAttachment from './DraftAttachment.svelte'
  import SendButton from './SendButton.svelte'
  import {attachmentName, composeIsModal, composeShortcut, finishFilename, formatAttachmentSize, needsReminder, signatureBlock, withoutTextSignature} from './compose.js'

  let {initial,close} = $props()
  let view = $state(untrack(() => $state.snapshot(initial)))
  let cc = $state(!!(view.Cc || view.Bcc)), assistant = $state(false), dialog = $state(), fileInput
  let closeGuard = $state(), mounted = $state(false), narrow = $state(false), coveringDialog = $state(false)
  let opener, serial = 0, draggingFiles = $state(false)
  let dirty = $state(false), busy = $state(''), status = $state(''), problem = $state(view.Error || '')
  let scheduled = $state(false), when = $state(''), reminder = $state(''), files = $state([])
  let sendAt = $state()
  let excluded = $state([]), signature = $state(view.AutoSignature), previous = '', timer, revision=0
  let sig = $derived(view.Signatures?.[view.From.trim().toLowerCase()])
  let allowed = $derived(sig && !(sig.apply === 'first' && ['reply','reply_all'].includes(view.Kind)))
  let originals = $derived((view.ForwardAttachments || []).filter((_,i) => !excluded.includes(i)))
  let hasFiles = $derived(files.length || view.Attachments.length || originals.length || view.ForwardEMLID)
  const layouts = [['popup','square-2-stack'],['modal','window'],['fullscreen','arrows-pointing-out']]
  function changed() {
    revision++
    dirty = true
    status = ''
    reminder = ''
    clearTimeout(timer)
    if (view.Autosave) timer = setTimeout(() => save(true),3000)
  }
  function trackInput(event) {
    if (event.target.matches('#compose-wysiwyg, textarea[name=body], [name=to], [name=cc], [name=bcc], [name=subject], .attach-name')) changed()
  }
  function bodyWithoutSignature() {
    if (view.Mode !== 'html') return withoutTextSignature(view.Body, previous)
    if (!view.Body.includes('data-compose-signature')) return view.Body
    const template = document.createElement('template')
    template.innerHTML = view.Body
    for (const node of template.content.querySelectorAll('[data-compose-signature]')) node.remove()
    return template.innerHTML
  }
  function applySignature() {
    const body = bodyWithoutSignature()
    previous = signatureBlock(view.Mode, signature && allowed && sig[view.Mode])
    view.Body = body + previous
  }
  function recognizeSavedSignature() {
    const variant = allowed && sig[view.Mode]
    const block = signatureBlock(view.Mode,variant)
    if (!block) return
    if (view.Mode !== 'html') {
      if (view.Body.endsWith(block)) {signature=true;previous=block}
      return
    }
    const message = document.createElement('template')
    const signatureHTML = document.createElement('template')
    message.innerHTML = view.Body
    signatureHTML.innerHTML = variant
    const tail = message.content.lastElementChild
    if (tail?.tagName !== 'DIV' || tail.innerHTML !== signatureHTML.innerHTML) return
    if (tail.nextSibling?.textContent?.trim()) return
    tail.setAttribute('data-compose-signature','')
    signature = true
    previous = block
    view.Body = message.innerHTML
  }
  function request() {
    const form = new FormData()
    for (const key of ['From','To','Cc','Bcc','Subject','Mode','Body','Kind','References','Layout']) form.set(key.toLowerCase(),view[key] || '')
    form.set('draft_id',view.DraftID)
    form.set('in_reply_to',view.InReplyTo)
    form.set('forward_eml_id',view.ForwardEMLID)
    form.set('forward_source_id',view.ForwardSourceID)
    form.set('forward_attachments_initialized',view.ForwardAttachmentsInitialized ? '1':'0')
    for (const file of originals) form.append('forward_attachment',JSON.stringify(file))
    for (const {file,name} of files) form.append('attachments',file,attachmentName(name,file.name))
    return form
  }
  function add(list) {
    if (busy || !list?.length) return
    for (const file of list) files.push({id:++serial,file,name:file.name})
    changed()
  }
  function paste(event) {
    if (event.clipboardData?.files.length) {event.preventDefault();add(event.clipboardData.files)}
  }
  function dragover(event) {
    if (!event.dataTransfer?.types.includes('Files')) return
    event.preventDefault()
    draggingFiles = !busy
    event.dataTransfer.dropEffect = busy ? 'none' : 'copy'
  }
  function drop(event) {
    if (!event.dataTransfer?.types.includes('Files')) return
    event.preventDefault()
    draggingFiles = false
    add(event.dataTransfer.files)
  }
  function reconcile(data) {
    // A failed SMTP send can have already persisted the new files.
    const kept = Math.max(0,(data.Attachments?.length || 0) - view.Attachments.length)
    files = files.slice(kept)
    view.DraftID = data.DraftID
    view.Attachments = data.Attachments || []
    if (data.ForwardKept) view.ForwardEMLID = 0
  }
  async function save(auto=false, andClose=false) {
    if (busy) return
    if (auto && !dirty) return
    clearTimeout(timer)
    const version = revision
    busy = 'Saving…'
    problem = ''
    try {
      const result = await post('/compose/draft',request())
      reconcile(result)
      if (result.Error) problem = result.Error
      else if (version === revision) {
        dirty = false
        status = 'Draft saved'
        if (andClose) {closeGuard?.close();close()}
      }
      else if (view.Autosave) timer=setTimeout(() => save(true),3000)
      emit('drafts')
    } catch (error) {problem = error.message}
    finally {busy = ''}
  }
  async function remove(file) {
    if (busy) return
    busy = 'Removing…'
    try {view.Attachments = (await post(fileURL(file)+'/delete')).Attachments || []}
    catch (error) {problem = error.message}
    finally {busy=''}
  }
  const fileURL = file => '/compose/draft/'+view.DraftID+'/attachment/'+file.ID
  async function undo(id) {
    try {
      const data = await post('/outbox/'+id+'/undo')
      emit('drafts')
      if (data) compose(data)
    } catch (error) {toast(error.message)}
  }
  async function schedule() {
    reminder = ''
    scheduled = true
    await tick()
    sendAt?.focus()
  }
  async function send(mode = scheduled ? 'schedule' : 'later', skip = false) {
    if (busy) return
    reminder = ''
    if (!view.To.trim()) {problem='Add at least one recipient.';return}
    if (mode==='schedule' && !(new Date(when).getTime()>Date.now())) {problem='Select a future date and time.';return}
    if (!skip && needsReminder(view,hasFiles)) {reminder = mode;return}
    clearTimeout(timer)
    busy='Sending…'
    problem=''
    try {
      const form = request()
      form.set('send_mode',mode)
      if (mode==='schedule') form.set('send_at',new Date(when).toISOString())
      const result = await post('/compose',form)
      if (result?.Error) {
        reconcile(result)
        problem=result.Error
        return
      }
      dirty=false
      close()
      emit('drafts')
      if (result?.Scheduled) toast('Scheduled for '+new Date(result.SendAt).toLocaleString())
      else if (result?.OutboxID) toast('Sending…',{label:'Undo',run:() => undo(result.OutboxID)},view.UndoSendDelay*1000)
    } catch (error) {problem=error.message}
    finally {busy=''}
  }
  async function changeMode(mode) {
    if (busy || mode===view.Mode) return
    const body = bodyWithoutSignature()
    if (view.Mode==='html' && mode!=='html' && /<(?:b|strong|i|em|u|s|a|img|table|ul|ol|blockquote|font|h[1-6])\b|\bstyle\s*=/i.test(body) &&
      !confirm('Switching formats will remove rich text formatting. Continue?')) return
    busy='Converting…'
    try {
      const result = await post('/compose/preview?convert=1',{body,mode_from:view.Mode,mode})
      previous=''
      view.Mode=mode
      view.Body=result.Body
      applySignature()
      assistant=false
      changed()
    } catch (error) {problem=error.message}
    finally {busy=''}
  }
  function insert(text,subject) {
    if (subject && !view.Subject) view.Subject=subject
    view.Body=text+(view.Mode !== 'html' && view.Body ? '\n\n':'')+view.Body
    assistant=false
    changed()
  }
  function template(event) {
    const item = view.Templates.find(t => String(t.ID)===event.currentTarget.value)
    event.currentTarget.value=''
    if (!item) return
    const node=document.createElement('div')
    node.textContent=item.Body
    insert(view.Mode==='html' ? '<p>'+node.innerHTML.replaceAll('\n','<br>')+'</p>' : item.Body)
  }
  function dismiss() {
    if (busy) return
    if (!dirty) close()
    else if (!closeGuard?.open) {clearTimeout(timer);closeGuard?.showModal()}
  }
  function resumeAutosave() {
    if (dirty && view.Autosave && !busy) timer=setTimeout(() => save(true),3000)
  }
  function discard() {
    if (busy) return
    closeGuard?.close()
    close()
  }
  function keydown(event) {
    if (!dialog?.contains(event.target) && !closeGuard?.contains(event.target)) return
    event.stopPropagation()
    if (event.defaultPrevented || event.isComposing || closeGuard?.open) return
    if (event.key === 'Escape') {
      event.preventDefault()
      if (reminder) reminder = ''
      else dismiss()
      return
    }
    const action = composeShortcut(event, !!event.target.closest('[aria-label="Message body"]'))
    if (!action) return
    event.preventDefault()
    if (action === 'send') send()
    else save()
  }
  function focusInitial() {
    const body = dialog?.querySelector('[aria-label="Message body"]')
    const target = view.To ? body : dialog?.querySelector('[name=to]')
    target?.focus({preventScroll:true})
    if (target !== body || !body) return
    if (body instanceof HTMLTextAreaElement) {body.setSelectionRange(0,0);body.scrollTop=0;return}
    const range = document.createRange()
    range.selectNodeContents(body)
    range.collapse(true)
    const selection = getSelection()
    selection.removeAllRanges()
    selection.addRange(range)
    body.scrollTop=0
  }
  function present(modal) {
    if (!dialog || dialog.open && dialog.matches(':modal') === modal) return
    const active = dialog.contains(document.activeElement) ? document.activeElement : null
    const selection = getSelection()
    const range = selection?.rangeCount && active?.contains(selection.anchorNode) ? selection.getRangeAt(0).cloneRange() : null
    if (dialog.open) dialog.close()
    if (modal) dialog.showModal()
    else dialog.show()
    if (active) active.focus({preventScroll:true})
    if (range) {selection.removeAllRanges();selection.addRange(range)}
  }
  $effect(() => {
    const modal = composeIsModal(view.Layout,narrow,coveringDialog)
    if (mounted) untrack(() => present(modal))
  })
  onMount(() => {
    opener = document.activeElement
    coveringDialog = !!document.querySelector(':modal')
    const mobile = matchMedia('(max-width:767px)')
    const resize = () => narrow = mobile.matches
    resize()
    mobile.addEventListener('change',resize)
    if (view.AutoSignature) applySignature()
    else recognizeSavedSignature()
    mounted = true
    tick().then(focusInitial)
    return () => {
      clearTimeout(timer)
      mobile.removeEventListener('change',resize)
      closeGuard?.close()
      dialog?.close()
      if (opener?.isConnected) opener.focus({preventScroll:true})
    }
  })
</script>
<svelte:document onkeydown={keydown}/>
<svelte:window onbeforeunload={e => { if (dirty || busy) {e.preventDefault();e.returnValue=true} }}/>
<dialog bind:this={dialog} aria-label="Compose message" class="composer {view.Layout} border border-zinc-700 bg-zinc-900 text-zinc-200 shadow-2xl"
  oncancel={e => {e.preventDefault();dismiss()}} ondragover={dragover} ondragleave={e => {if (!dialog.contains(e.relatedTarget)) draggingFiles=false}} ondrop={drop}>
  <form class={["flex h-full flex-col", {"ring-2 ring-inset ring-indigo-500": draggingFiles}]} onsubmit={e => {e.preventDefault();send()}} oninput={trackInput} onpaste={paste}>
    <header class="flex shrink-0 items-center gap-2 border-b border-zinc-700 bg-zinc-800/60 px-4 py-2">
      <h2 class="flex-1 truncate font-semibold text-zinc-100">{view.Subject || 'New message'}</h2>
      <span class="text-xs text-zinc-400" role="status">{busy || status}</span>
      {#each layouts as [layout,icon]}
        <button type="button" class="ct-btn max-md:hidden!" title={layout} aria-label={layout} aria-pressed={layout===view.Layout} disabled={!!busy} onmousedown={e => {if (dialog.contains(document.activeElement)) e.preventDefault()}} onclick={() => view.Layout=layout}><Icon name={icon}/></button>
      {/each}
      <button type="button" class="ct-btn" aria-label="Close message" disabled={!!busy} onclick={dismiss}><Icon name="x-mark"/></button>
    </header>
    <fieldset class="flex min-h-0 min-w-0 flex-1 flex-col overflow-y-auto" disabled={!!busy && busy!=='Saving…'}>
      <div class="shrink-0 divide-y divide-zinc-800 px-4">
        {#if view.Identities?.length}
          <label class="flex h-10 items-center"><span class="w-16 shrink-0 text-zinc-400">From</span>
            <select class="min-w-0 flex-1 truncate bg-zinc-900" name="from" value={view.From} onchange={e => {view.From=e.currentTarget.value;applySignature();changed()}}>
              {#each view.Identities as identity}<option value={identity.Address}>{identity.Name} &lt;{identity.Address}&gt;</option>{/each}
            </select>
          </label>
        {:else}<p class="py-2 text-amber-300">Connect a mail account in Settings to send.</p>{/if}
        <div class="flex items-center gap-2"><Address label="To" bind:value={view.To} {changed}/><button type="button" class="text-xs text-indigo-400" aria-expanded={cc} onclick={() => cc=!cc}>Cc / Bcc</button></div>
        {#if cc}<Address label="Cc" bind:value={view.Cc} {changed}/><Address label="Bcc" bind:value={view.Bcc} {changed}/>{/if}
        <label class="flex items-center"><span class="w-16 shrink-0 text-zinc-400">Subject</span><input class="h-10 min-w-0 flex-1 px-1 text-zinc-100" name="subject" bind:value={view.Subject}></label>
      </div>
      {#key view.Mode}<Body {view} {changed} fail={error => problem=error} disabled={!!busy && busy!=='Saving…'}/>{/key}
      <div class="shrink-0 space-y-2 px-3 py-2">
        <div class="flex flex-wrap items-center gap-2">
          <input type="file" multiple hidden bind:this={fileInput} onchange={e => {add(e.currentTarget.files);e.currentTarget.value=''}}>
          <button type="button" class="compose-tool" disabled={!!busy} onclick={() => fileInput.click()}><Icon name="paper-clip"/>Attach</button>
          <select class="compose-tool" aria-label="Message format" disabled={!!busy} value={view.Mode} onchange={e => {changeMode(e.currentTarget.value);e.currentTarget.value=view.Mode}}>
            <option value="html">HTML</option><option value="plain">Plain text</option><option value="markdown">Markdown</option>
          </select>
          {#if view.Templates?.length}<select class="compose-tool max-w-36" aria-label="Insert template" onchange={template}><option value="">Template</option>
            {#each view.Templates as item}<option value={item.ID}>{item.Name}</option>{/each}
          </select>{/if}
          <button type="button" class="compose-tool" aria-expanded={assistant} onclick={() => assistant=!assistant}><Icon name="sparkles" class="size-4 text-indigo-400"/>Draft with AI</button>
          {#if draggingFiles}<span class="text-xs text-indigo-300" role="status">Drop files to attach</span>{/if}
          {#if allowed}<label class="flex items-center gap-1 text-xs"><input type="checkbox" checked={signature} onchange={e => {signature=e.currentTarget.checked;applySignature();changed()}}>Signature</label>{/if}
        </div>
        {#if assistant}<Assistant {view} {insert} close={() => assistant=false}/>{/if}
        {#if view.ForwardAttachmentsError}<p class="text-amber-300">{view.ForwardAttachmentsError}</p>{/if}
        <div class="flex flex-wrap gap-2 text-xs" aria-live="polite">
          {#if view.ForwardEMLID}<button class="chip" type="button" title="Remove attached message" onclick={() => {view.ForwardEMLID=0;changed()}}>Attached on save or send: {view.ForwardEMLName} ×</button>{/if}
          {#each view.ForwardAttachments || [] as file,i}
            <label class="chip"><input type="checkbox" checked={!excluded.includes(i)} onchange={e => {excluded=e.currentTarget.checked?excluded.filter(x => x!==i):[...excluded,i];changed()}}>From original · {file.filename} {excluded.includes(i)?'(excluded)':''}</label>
          {/each}
          {#each view.Attachments as file (file.ID)}
            <DraftAttachment {file} url={fileURL(file)} disabled={!!busy} remove={() => remove(file)}/>
          {/each}
          {#each files as item,i (item.id)}
            <span class="chip max-w-full"><input class="attach-name min-w-0 rounded px-1" aria-label={`Rename attachment ${item.file.name}`} size={Math.max(item.name.length,6)} disabled={!!busy} bind:value={item.name} onkeydown={finishFilename} onblur={() => item.name=attachmentName(item.name,item.file.name)}>
              <span class="shrink-0 text-zinc-500">{formatAttachmentSize(item.file.size)}</span>
              <button type="button" aria-label={'Remove '+item.name} disabled={!!busy} onclick={() => {files.splice(i,1);changed()}}><Icon name="x-mark"/></button></span>
          {/each}
        </div>
      </div>
    </fieldset>
    {#if problem}<p class="mx-3 mb-2 text-red-400" role="alert">{problem}</p>{/if}
    {#if reminder}<div role="alert" class="flex items-center gap-2 border-t border-zinc-700 p-3 text-amber-300">
      Did you forget an attachment? <button type="button" class="underline" onclick={() => send(reminder, true)}>Send anyway</button>
      <button type="button" onclick={() => reminder=''}>Cancel</button>
    </div>{/if}
    <footer class="flex shrink-0 flex-wrap items-center gap-2 border-t border-zinc-800 p-3">
      {#if scheduled}
        <div class="flex w-full items-center gap-2">
          <input class="workspace-field min-w-0 flex-1" type="datetime-local" aria-label="Send at" bind:value={when} bind:this={sendAt} disabled={!!busy} required>
          <button type="button" class="grid size-11 place-items-center rounded-lg hover:bg-zinc-800" aria-label="Cancel schedule" disabled={!!busy} onclick={() => {scheduled=false; reminder=''; problem=''}}><Icon name="x-mark"/></button>
        </div>
      {/if}
      <button type="button" class="min-h-11 rounded-lg border border-zinc-700 px-3 hover:bg-zinc-800 md:min-h-9" disabled={!!busy} onclick={() => save()}>Save draft</button>
      <SendButton {busy} {scheduled} delay={view.UndoSendDelay} {schedule} sendNow={() => send('now')}/>
    </footer>
  </form>
</dialog>
<dialog bind:this={closeGuard} aria-labelledby="compose-close-title" class="m-auto w-[min(90vw,26rem)] rounded-lg border border-zinc-700 bg-zinc-900 p-5 text-zinc-200 shadow-xl backdrop:bg-zinc-950/60"
  oncancel={e => {if (busy) e.preventDefault()}} onclose={resumeAutosave}>
  <h2 id="compose-close-title" class="font-semibold text-zinc-100">Save this draft?</h2>
  <p class="mt-1 text-sm text-zinc-400">You have unsaved changes.</p>
  {#if problem}<p class="mt-2 text-sm text-red-300" role="alert">{problem}</p>{/if}
  <div class="mt-4 flex flex-wrap justify-end gap-2 text-sm">
    <button type="button" disabled={!!busy} class="rounded px-3 py-1.5 hover:bg-zinc-800" onclick={() => closeGuard.close()}>Keep writing</button>
    <button type="button" disabled={!!busy} class="rounded px-3 py-1.5 text-red-300 hover:bg-zinc-800" onclick={discard}>Discard</button>
    <button type="button" disabled={!!busy} class="rounded bg-indigo-600 px-3 py-1.5 text-white hover:bg-indigo-500 disabled:opacity-60" onclick={() => save(false,true)}>{busy || 'Save draft and close'}</button>
  </div>
</dialog>
<style>
  .composer {position:fixed;inset:0;z-index:60;margin:auto;width:100%;height:100dvh;max-width:none;max-height:none}
  .composer::backdrop {background:rgb(9 9 11 / .55)}
  @media (width < 48rem) {
    .composer {padding:env(safe-area-inset-top) env(safe-area-inset-right) env(safe-area-inset-bottom) env(safe-area-inset-left)}
  }
  .chip {display:flex;align-items:center;gap:.45rem;background:var(--color-zinc-800);padding:.38rem .55rem;border-radius:.45rem}
  @media(min-width:768px) {
    .modal {width:min(54rem,95vw);height:min(48rem,91dvh);border-radius:.85rem}
    .popup {inset:auto 1rem 1rem auto;margin:0;width:min(41rem,95vw);height:min(42rem,92dvh);border-radius:.85rem}
  }
</style>
