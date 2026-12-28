<script>
  import {post, toast} from '../api.js'
  import {searchURL} from './state.js'
  let {message, known = [], changed} = $props()
  let menu = $state()
  let label = $state('')
  const listID = $props.id()
  async function change(value, remove = false) {
    if (!value.trim()) return
    try {
      const data = await post(`/messages/${message.ID}/label`, {label: value, remove: remove ? '1' : null})
      changed(data)
      label = ''
      if (menu) menu.open = false
    } catch (error) { toast(error.message) }
  }
</script>
<div class="flex flex-wrap items-center gap-1">
  {#each message.Labels || [] as value (value)}
    {const href = $derived(searchURL(`label:${value.replace(/\s+/g, '_')}`))}
    <span class="inline-flex items-center gap-0.5 rounded bg-indigo-500/10 px-1 text-[10px] text-indigo-300"><a {href} class="hover:underline">{value}</a><button type="button" aria-label={`Remove label ${value}`} onclick={() => change(value, true)} class="px-0.5 text-indigo-300 hover:text-zinc-100">×</button></span>
  {/each}
  <details bind:this={menu} class="relative">
    <summary class="cursor-pointer list-none rounded px-1.5 py-0.5 text-xs text-zinc-500 hover:bg-zinc-800 hover:text-zinc-200" aria-label="Add label">+ Label</summary>
    <form class="absolute top-full left-0 z-30 flex gap-1 rounded border border-zinc-700 bg-zinc-900 p-2 shadow-xl" onsubmit={event => {event.preventDefault(); change(label)}}>
      <input aria-label="Label" list={listID} bind:value={label} placeholder="Add label" class="w-32 rounded border border-zinc-700 bg-zinc-950 px-1.5 py-1 text-zinc-200">
      <datalist id={listID}>{#each known || [] as item}<option value={item}></option>{/each}</datalist>
      <button class="rounded bg-indigo-600 px-2 py-1 text-white">Add</button>
    </form>
  </details>
</div>
