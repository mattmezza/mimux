<script>
  import {onMount} from 'svelte'
  import Icon from '../Icon.svelte'
  import {api} from '../api.js'
  let {id} = $props()
  let items = $state([])
  let open = $state('')
  let preview = $state(null)
  let text = $state('')
  let error = $state('')
  onMount(() => {
    const ctrl = new AbortController()
    api(`/messages/${id}/attachments`, {signal: ctrl.signal}).then(data => items = data?.Attachments || []).catch(() => {})
    return () => ctrl.abort()
  })
  function url(item) { return `/messages/${id}/attachment/${item.Part}` }
  $effect(() => {
    const item = items.find(attachment => attachment.Part === open)
    if (!item) return
    const ctrl = new AbortController()
    text = ''
    error = ''
    if (item.Kind === 'text') {
      fetch(url(item), {signal: ctrl.signal}).then(async response => {
        if (!response.ok) throw new Error()
        const reader = response.body.getReader()
        const decoder = new TextDecoder()
        let output = ''
        let bytes = 0
        const limit = 128 * 1024
        while (bytes < limit) {
          const {done, value} = await reader.read()
          if (done) break
          output += decoder.decode(value.subarray(0, limit - bytes), {stream: true})
          bytes += value.length
        }
        if (bytes >= limit) void reader.cancel()
        text = output + decoder.decode() + (bytes >= limit ? '\n\n[Preview truncated]' : '')
      }).catch(() => { if (!ctrl.signal.aborted) error = 'Could not load preview.' })
    } else if (item.Kind === 'pdf' && !preview) {
      import('./PdfPreview.svelte').then(module => preview = module.default).catch(() => error = 'Could not load PDF preview.')
    }
    return () => ctrl.abort()
  })
</script>
{#if items.length}
  <ul aria-label="Attachments" class="space-y-1 px-4 py-2">
    {#each items as item (item.Part)}
      <li class="rounded-md border border-zinc-800 bg-zinc-900/70">
        <div class="flex items-center gap-2 p-2 text-xs">
          <Icon name="paper-clip" class="size-4 shrink-0 text-zinc-500"/><span class="min-w-0 flex-1 truncate text-zinc-300" title={item.Name}>{item.Name || 'Attachment'}</span><span class="shrink-0 text-zinc-500">{item.Size}</span>
          {#if item.Kind !== 'other'}<button type="button" class="rounded px-1.5 py-1 text-indigo-300 hover:bg-zinc-800" aria-expanded={open === item.Part} onclick={() => open = open === item.Part ? '' : item.Part}>{open === item.Part ? 'Hide' : 'Preview'}</button>{/if}
          <a href={`${url(item)}?dl=1`} download class="rounded px-1.5 py-1 text-indigo-300 hover:bg-zinc-800">Download</a>
        </div>
        {#if open === item.Part}
          <div class="max-h-[70vh] overflow-auto border-t border-zinc-800 p-2">
            {#if error}<p role="alert" class="text-xs text-red-300">{error}</p>
            {:else if item.Kind === 'image'}<img src={url(item)} alt={item.Name} class="mx-auto max-h-[60vh] max-w-full object-contain" onerror={() => error = 'Could not load preview.'}>
            {:else if item.Kind === 'text'}<pre class="whitespace-pre-wrap break-words text-xs text-zinc-300">{text || 'Loading preview…'}</pre>
            {:else if preview}{const Pdf = $derived(preview)}<Pdf url={url(item)}/>
            {:else}<p class="text-xs text-zinc-400" role="status">Loading PDF…</p>{/if}
          </div>
        {/if}
      </li>
    {/each}
  </ul>
{/if}
