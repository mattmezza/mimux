<script>
  import {api, toast} from '../api.js'
  let {id, thread = false, close} = $props()
  let level = $state('')
  let result = $state(null)
  let error = $state('')
  let busy = $state(true)
  $effect(() => {
    const ctrl = new AbortController()
    const endpoint = thread ? `/t/${id}/summary` : `/messages/${id}/summary`
    const query = level ? `?level=${encodeURIComponent(level)}` : ''
    busy = true
    error = ''
    api(endpoint + query, {signal: ctrl.signal}).then(data => {
      result = data
    }).catch(err => { if (!ctrl.signal.aborted) error = err.message }).finally(() => { if (!ctrl.signal.aborted) busy = false })
    return () => ctrl.abort()
  })
  async function copy() {
    try { await navigator.clipboard.writeText(result.Summary); toast('Summary copied') } catch { toast('Could not copy summary') }
  }
</script>
<section aria-label={thread ? 'Thread summary' : 'Message summary'} class="border-b border-indigo-500/20 bg-indigo-500/10 px-4 py-2 text-xs text-zinc-300">
  <div class="flex flex-wrap items-center gap-2">
    <h2 class="mr-auto font-medium text-indigo-200">{thread ? 'Thread summary' : 'Summary'}</h2>
    <select value={level || result?.Level || ''} aria-label="Summary detail" onchange={e => level = e.currentTarget.value} class="rounded border border-zinc-700 bg-zinc-900 px-1.5 py-1">
      <option value="" disabled>Detail</option><option value="oneline">One line</option><option value="brief">Brief</option><option value="detailed">Detailed</option>
    </select>
    {#if result?.Summary && !busy}<button class="rounded px-1.5 py-1 hover:bg-zinc-800" onclick={copy}>Copy summary</button>{/if}
    <button class="rounded px-1.5 py-1 hover:bg-zinc-800" onclick={close}>Close</button>
  </div>
  {#if busy}<p class="mt-1 text-zinc-400" role="status">Summarizing…</p>
  {:else if error || result?.Err}<p class="mt-1 text-red-300" role="alert">{error || result.Err}</p>
  {:else}<p class="mt-2 whitespace-pre-wrap">{result?.Summary}</p>{#if result?.Truncated}<p class="mt-1 text-zinc-500">The source exceeded the summary limit.</p>{/if}{/if}
</section>
