<script>
  import {onMount} from 'svelte'
  import libraryURL from '../../static/js/pdf.min.mjs?url'
  import workerURL from '../../static/js/pdf.worker.min.mjs?url'
  let {url} = $props()
  let pdf = $state.raw(null)
  let error = $state('')
  let page = $state(1)
  let canvas = $state()
  let busy = $state(true)
  onMount(() => {
    let stopped = false
    let loading
    async function load() {
      try {
        const library = await import(/* @vite-ignore */ libraryURL)
        if (stopped) return
        library.GlobalWorkerOptions.workerSrc = workerURL
        loading = library.getDocument({url, isEvalSupported: false})
        const doc = await loading.promise
        if (!stopped) pdf = doc
      } catch {
        if (!stopped) { error = 'Could not preview this PDF.'; busy = false }
      }
    }
    void load()
    return () => { stopped = true; loading?.destroy().catch(() => {}) }
  })
  $effect(() => {
    if (!pdf || !canvas) return
    const number = page
    const doc = pdf
    const target = canvas
    let stopped = false
    let render
    busy = true
    async function draw() {
      try {
        const item = await doc.getPage(number)
        if (stopped) return
        const natural = item.getViewport({scale: 1})
        const width = Math.min(1200, target.parentElement.clientWidth || 600)
        const scale = Math.min(width / natural.width * Math.min(devicePixelRatio, 2), 4096 / Math.max(natural.width, natural.height), Math.sqrt(12_000_000 / (natural.width * natural.height)))
        const viewport = item.getViewport({scale})
        target.width = viewport.width
        target.height = viewport.height
        render = item.render({canvasContext: target.getContext('2d'), viewport})
        await render.promise
      } catch {
        if (!stopped) error = 'Could not display this page.'
      } finally {
        if (!stopped) busy = false
      }
    }
    void draw()
    return () => { stopped = true; render?.cancel() }
  })
</script>
{#if pdf}
  <div class="flex items-center justify-center gap-3 text-xs text-zinc-400">
    <button class="rounded bg-zinc-800 px-2 py-1 disabled:opacity-40" disabled={page <= 1} onclick={() => page--}>Previous page</button>
    <span>{page} of {pdf.numPages}</span>
    <button class="rounded bg-zinc-800 px-2 py-1 disabled:opacity-40" disabled={page >= pdf.numPages} onclick={() => page++}>Next page</button>
    <a href={url} target="_blank" rel="noopener noreferrer" class="text-indigo-300 hover:underline">Open in accessible PDF viewer</a>
  </div>
{/if}
{#if busy}<p class="py-2 text-xs text-zinc-400" role="status">Loading PDF…</p>{/if}
{#if error}<p class="py-2 text-xs text-red-300" role="alert">{error}</p>{/if}
<div class="mt-2 overflow-auto"><canvas bind:this={canvas} class="max-w-full" aria-label={`PDF page ${page}`}></canvas></div>
