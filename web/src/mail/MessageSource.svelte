<script>
  import {onMount} from 'svelte'
  import {api, compose, toast} from '../api.js'
  import Icon from '../Icon.svelte'
  let {id, close} = $props()
  let dialog = $state()
  let raw = $state('')
  let error = $state('')
  onMount(() => {
    dialog.showModal()
    const ctrl = new AbortController()
    api(`/messages/${id}/headers`, {signal: ctrl.signal}).then(data => raw = data.Raw).catch(err => { if (!ctrl.signal.aborted) error = err.message })
    return () => { ctrl.abort(); dialog?.close() }
  })
  async function copy() {
    try { await navigator.clipboard.writeText(raw); toast('Headers copied') } catch { toast('Could not copy headers') }
  }
</script>
<dialog bind:this={dialog} onclose={close} aria-labelledby="mail-headers-title" class="m-auto w-[min(90vw,48rem)] rounded-lg border border-zinc-700 bg-zinc-900 p-4 text-zinc-300 backdrop:bg-black/60">
  <header class="flex items-center gap-2"><h2 id="mail-headers-title" class="mr-auto font-semibold text-zinc-100">Message headers</h2><button aria-label="Close" onclick={() => dialog.close()} class="rounded p-1 hover:bg-zinc-800"><Icon name="x-mark" class="size-5"/></button></header>
  {#if error}<p role="alert" class="py-3 text-sm text-red-300">{error}</p>
  {:else if raw}<pre class="my-3 max-h-[55vh] overflow-auto rounded bg-zinc-950 p-3 text-xs whitespace-pre-wrap break-words">{raw}</pre>
  {:else}<p role="status" class="py-3 text-sm text-zinc-400">Loading headers…</p>{/if}
  <footer class="flex flex-wrap justify-end gap-2 text-xs">
    <button disabled={!raw} onclick={copy} class="rounded bg-zinc-800 px-3 py-1.5 disabled:opacity-40">Copy headers</button>
    <a href={`/messages/${id}/raw`} download class="rounded bg-zinc-800 px-3 py-1.5">Download .eml</a>
    <button onclick={() => {dialog.close(); compose(`/compose?reply=${id}&mode=forward-eml`)}} class="rounded bg-zinc-800 px-3 py-1.5">Forward as .eml</button>
  </footer>
</dialog>
