<script>
  import {post, toast} from '../api.js'

  let {id, info} = $props()
  const uid = $props.id()
  let dialog = $state()
  let description = $derived(info.Kind === 'one-click'
    ? `This sends a request to ${info.DisplayURL}.`
    : info.Kind === 'mailto'
      ? `This sends an unsubscribe email to ${info.Mailto}.`
      : 'The sender’s unsubscribe page will open in a new tab.')

  async function confirmUnsubscribe() {
    dialog.close()
    if (info.Kind === 'link') {
      window.open(info.URL, '_blank', 'noopener,noreferrer')
      return
    }
    try { await post(`/messages/${id}/unsubscribe`, {}) }
    catch (error) { toast(error.message) }
  }
</script>

<button type="button" aria-haspopup="dialog" class="-my-1 min-h-6 shrink-0 rounded px-1 text-zinc-400 underline decoration-dotted underline-offset-2 hover:bg-zinc-800 hover:text-zinc-100 focus-visible:outline-indigo-400" onclick={() => dialog.showModal()}>Unsubscribe</button>
<dialog bind:this={dialog} aria-labelledby={`${uid}-title`} aria-describedby={`${uid}-description`} class="m-auto w-[min(90vw,24rem)] rounded-lg border border-zinc-700 bg-zinc-900 p-4 text-zinc-300 backdrop:bg-black/60">
  <h2 id={`${uid}-title`} class="font-semibold text-zinc-100">Unsubscribe from this sender?</h2>
  <p id={`${uid}-description`} class="my-2 text-sm wrap-anywhere text-zinc-400">{description}</p>
  <div class="flex justify-end gap-2 text-sm">
    <button type="button" class="rounded bg-zinc-800 px-3 py-1.5 hover:bg-zinc-700" onclick={() => dialog.close()}>Cancel</button>
    <button type="button" class="rounded bg-red-700 px-3 py-1.5 text-white hover:bg-red-600" onclick={confirmUnsubscribe}>Unsubscribe</button>
  </div>
</dialog>
