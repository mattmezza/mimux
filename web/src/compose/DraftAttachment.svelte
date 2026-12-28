<script>
  import Icon from '../Icon.svelte'
  import {attachmentPreviewType,formatAttachmentSize} from './compose.js'

  let {file,url,disabled,remove} = $props()
  let kind = $derived(attachmentPreviewType(file.ContentType,file.Filename))
  let open = $state(false), text = $state(null), problem = $state(''), pdf = $state.raw(null)

  $effect(() => {
    if (!open) return
    problem = ''
    text = null
    const controller = new AbortController()
    if (kind === 'pdf') {
      import('../mail/PdfPreview.svelte').then(component => {if (!controller.signal.aborted) pdf = component.default})
        .catch(() => {if (!controller.signal.aborted) problem = 'PDF preview unavailable.'})
    } else if (kind === 'text') {
      fetch(url,{signal:controller.signal}).then(async response => {
        if (!response.ok) throw new Error()
        const reader = response.body.getReader(), decoder = new TextDecoder(), max = 128 * 1024
        let body = '', bytes = 0
        while (bytes < max) {
          const {done,value} = await reader.read()
          if (done) break
          body += decoder.decode(value.subarray(0,max-bytes),{stream:true})
          bytes += value.length
        }
        if (bytes >= max) void reader.cancel()
        if (!controller.signal.aborted) text = body + decoder.decode() + (bytes >= max ? '\n\n[Preview truncated]' : '')
      }).catch(() => {if (!controller.signal.aborted) problem = 'Text preview unavailable.'})
    }
    return () => controller.abort()
  })
</script>
<div class={["max-w-full overflow-hidden rounded border border-zinc-700 bg-zinc-800", {"w-full": open}]}>
  <div class="flex items-center gap-2 p-1.5">
    <Icon name="paper-clip" class="size-4 shrink-0 text-zinc-500"/>
    <span class="max-w-48 truncate" title={file.Filename}>{file.Filename}</span>
    <span class="shrink-0 text-zinc-500">{formatAttachmentSize(file.Size)}</span>
    {#if kind}<button type="button" aria-expanded={open} class="rounded px-1 py-0.5 text-indigo-300 hover:bg-zinc-700" onclick={() => open=!open}>{open ? 'Hide' : 'Preview'}</button>{/if}
    <a aria-label={'Download '+file.Filename} href={`${url}?dl=1`} download class="shrink-0 hover:text-indigo-300"><Icon name="arrow-down-tray"/></a>
    <button type="button" aria-label={'Remove '+file.Filename} {disabled} onclick={remove} class="shrink-0 hover:text-red-300 disabled:opacity-40"><Icon name="x-mark"/></button>
  </div>
  {#if open}
    <div class="max-h-64 overflow-auto border-t border-zinc-700 p-2">
      {#if problem}<p role="alert" class="text-red-300">{problem}</p>
      {:else if kind === 'image'}<img src={url} alt={file.Filename} class="mx-auto max-h-56 max-w-full rounded object-contain" onerror={() => problem='Image preview unavailable.'}>
      {:else if kind === 'pdf' && pdf}{const PDF = $derived(pdf)}<PDF {url}/>
      {:else if kind === 'text' && text !== null}<pre class="break-words whitespace-pre-wrap">{text}</pre>
      {:else}<p role="status" class="text-zinc-400">Loading preview…</p>{/if}
    </div>
  {/if}
</div>
