<script>
  import {onMount,untrack} from 'svelte'
  import {compose,emit,post,toast} from '../api.js'
  import Icon from '../Icon.svelte'
  import Address from './Address.svelte'
  import Body from './Body.svelte'
  import Assistant from './Assistant.svelte'
  import {needsReminder} from './compose.js'

  let {initial,close} = $props()
  let view = $state(untrack(() => $state.snapshot(initial)))
  let cc = $state(!!(view.Cc || view.Bcc)), assistant = $state(false), dialog, fileInput
  let dirty = $state(false), busy = $state(''), status = $state(''), problem = $state(view.Error || '')
  let sendMode = $state('later'), when = $state(''), reminder = $state(false), files = $state([])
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
    reminder = false
    clearTimeout(timer)
    if (view.Autosave) timer = setTimeout(() => save(true),3000)
  }
  function applySignature() {
    if (previous) view.Body = view.Body.replace(previous,'')
    const text = signature && allowed && sig[view.Mode]
    previous = text ? (view.Mode === 'html' ? '<div>'+text+'</div>' : '\n\n-- \n'+text) : ''
    view.Body += previous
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
    for (const {file,name} of files) form.append('attachments',file,name || file.name)
    return form
  }
  function add(list) {
    if (busy) return
    for (const file of list) files.push({file,name:file.name})
    changed()
  }
  function paste(event) {
    if (event.clipboardData?.files.length) {event.preventDefault();add(event.clipboardData.files)}
  }
  function reconcile(data) {
    // A failed SMTP send can have already persisted the new files.
    const kept = Math.max(0,(data.Attachments?.length || 0) - view.Attachments.length)
    files = files.slice(kept)
    view.DraftID = data.DraftID
    view.Attachments = data.Attachments || []
    if (data.ForwardKept) view.ForwardEMLID = 0
  }
  async function save(auto=false) {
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
      else if (version === revision) {dirty = false;status = 'Draft saved'}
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
  async function send(skip=false) {
    if (busy) return
    if (!view.To.trim()) {problem='Add at least one recipient.';return}
    if (sendMode==='schedule' && (!when || new Date(when).getTime()<=Date.now())) {problem='Select a future date and time.';return}
    if (!skip && needsReminder(view,hasFiles)) {reminder = true;return}
    clearTimeout(timer)
    reminder=false
    busy='Sending…'
    problem=''
    try {
      const form = request()
      form.set('send_mode',sendMode)
      if (sendMode==='schedule') form.set('send_at',new Date(when).toISOString())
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
    busy='Converting…'
    try {
      const body = previous ? view.Body.replace(previous,'') : view.Body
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
    if (!busy && (!dirty || confirm('Close this message and discard unsaved changes?'))) close()
  }
  function keydown(event) {
    if (!(event.metaKey || event.ctrlKey)) return
    if (event.key==='Enter') {event.preventDefault(); send()}
    if (event.key.toLowerCase()==='s') {event.preventDefault(); save()}
  }
  onMount(() => {
    if (view.AutoSignature) applySignature()
    dialog.showModal()
    dialog.querySelector(view.To ? '[aria-label="Message body"]' : '[name=to]')?.focus()
    return () => {clearTimeout(timer);dialog?.close()}
  })
</script>
<svelte:window onkeydown={keydown} onbeforeunload={e => { if (dirty || busy) {e.preventDefault();e.returnValue=true} }}/>
<dialog bind:this={dialog} aria-label="Compose message" class="composer {view.Layout} border border-zinc-700 bg-zinc-900 text-zinc-200 shadow-2xl"
  oncancel={e => {e.preventDefault();dismiss()}} ondragover={e => e.preventDefault()} ondrop={e => {if(e.dataTransfer.files.length){e.preventDefault();add(e.dataTransfer.files)}}}>
  <form class="flex h-full flex-col" onsubmit={e => {e.preventDefault();send()}} oninput={changed} onpaste={paste}>
    <header class="flex shrink-0 items-center gap-2 border-b border-zinc-700 bg-zinc-800/60 px-4 py-2">
      <h2 class="flex-1 truncate font-semibold text-zinc-100">{view.Subject || 'New message'}</h2>
      <span class="text-xs text-zinc-400" role="status">{busy || status}</span>
      {#each layouts as [layout,icon]}
        <button type="button" class="ct-btn max-md:hidden!" title={layout} aria-label={layout} aria-pressed={layout===view.Layout} onclick={() => view.Layout=layout}><Icon name={icon}/></button>
      {/each}
      <button type="button" class="ct-btn" aria-label="Close message" onclick={dismiss}><Icon name="x-mark"/></button>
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
          {#if allowed}<label class="flex items-center gap-1 text-xs"><input type="checkbox" checked={signature} onchange={e => {signature=e.currentTarget.checked;applySignature();changed()}}>Signature</label>{/if}
        </div>
        {#if assistant}<Assistant {view} {insert} close={() => assistant=false}/>{/if}
        {#if view.ForwardAttachmentsError}<p class="text-amber-300">{view.ForwardAttachmentsError}</p>{/if}
        <div class="flex max-h-32 flex-wrap gap-2 overflow-auto text-xs" aria-live="polite">
          {#if view.ForwardEMLID}<button class="chip" type="button" title="Remove attached message" onclick={() => {view.ForwardEMLID=0;changed()}}>{view.ForwardEMLName} ×</button>{/if}
          {#each view.ForwardAttachments || [] as file,i}
            <label class="chip"><input type="checkbox" checked={!excluded.includes(i)} onchange={e => excluded=e.currentTarget.checked?excluded.filter(x => x!==i):[...excluded,i]}>From original · {file.filename} {excluded.includes(i)?'(excluded)':''}</label>
          {/each}
          {#each view.Attachments as file}
            <span class="chip"><a href={fileURL(file)} target="_blank" rel="noopener" class="max-w-48 truncate">{file.Filename}</a> <a aria-label={'Download '+file.Filename} href={fileURL(file)+'?dl=1'} download><Icon name="arrow-down-tray"/></a>
              <button type="button" aria-label={'Remove '+file.Filename} onclick={() => remove(file)}><Icon name="x-mark"/></button></span>
          {/each}
          {#each files as item,i}
            <span class="chip"><input aria-label="Attachment filename" disabled={!!busy} bind:value={item.name}>
              <button type="button" aria-label={'Remove '+item.name} disabled={!!busy} onclick={() => {files.splice(i,1);changed()}}><Icon name="x-mark"/></button></span>
          {/each}
        </div>
      </div>
    </fieldset>
    {#if problem}<p class="mx-3 mb-2 text-red-400" role="alert">{problem}</p>{/if}
    {#if reminder}<div role="alert" class="flex items-center gap-2 border-t border-zinc-700 p-3 text-amber-300">
      Did you forget an attachment? <button type="button" class="underline" onclick={() => send(true)}>Send anyway</button>
      <button type="button" onclick={() => reminder=false}>Cancel</button>
    </div>{/if}
    <footer class="flex shrink-0 flex-wrap items-center gap-2 border-t border-zinc-800 p-3">
      <button class="flex items-center gap-1.5 rounded-md bg-indigo-600 px-4 py-2 font-semibold text-white hover:bg-indigo-500" disabled={!!busy}><Icon name="paper-airplane"/>{busy==='Sending…'?busy:sendMode==='schedule'?'Schedule':'Send'}</button>
      <select aria-label="Send options" class="min-w-0 rounded bg-zinc-800 py-2 text-xs" bind:value={sendMode} disabled={!!busy}>
        <option value="later">Undo for {view.UndoSendDelay}s</option><option value="now">Send now</option><option value="schedule">Schedule…</option>
      </select>
      {#if sendMode==='schedule'}<input class="workspace-field text-xs" type="datetime-local" aria-label="Send at" bind:value={when} required>{/if}
      <button type="button" class="ml-auto rounded-md border border-zinc-700 px-3 py-2 hover:bg-zinc-800" disabled={!!busy} onclick={() => save()}>Save draft</button>
    </footer>
  </form>
</dialog>
<style>
  .composer {width:100%;height:100dvh;max-width:none;max-height:none}
  .chip {display:flex;align-items:center;gap:.45rem;background:var(--color-zinc-800);padding:.38rem .55rem;border-radius:.45rem}
  @media(min-width:768px) {
    .modal {width:min(54rem,95vw);height:min(48rem,91dvh);border-radius:.85rem}
    .popup {margin:auto 1rem 1rem auto;width:min(41rem,95vw);height:min(42rem,92dvh);border-radius:.85rem}
  }
</style>
