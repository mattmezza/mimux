<script>
  import {tick} from 'svelte'
  import Icon from '../Icon.svelte'

  let {busy, scheduled, delay, sendNow, schedule} = $props()
  let open = $state(false), menu = $state(), group, toggle
  const id = $props.id()

  function outside(event) {
    if (open && !group.contains(event.target)) open = false
  }
  async function show(last = false) {
    open = true
    await tick()
    if (open) menu.querySelectorAll('button')[last ? 1 : 0].focus()
  }
  function close() {
    open = false
    toggle.focus()
  }
  function keys(event) {
    if (event.key === 'Escape') {
      if (!open) return
      event.preventDefault()
      event.stopPropagation()
      close()
    } else if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
      event.preventDefault()
      if (!open) return show(event.key === 'ArrowUp' || event.key === 'End')
      const buttons = menu.querySelectorAll('button')
      const last = event.key === 'End' || event.key !== 'Home' && document.activeElement === buttons[0]
      buttons[last ? 1 : 0].focus()
    }
  }
</script>

<svelte:document onpointerdown={outside} onfocusin={outside}/>
<div bind:this={group} class="relative ml-auto flex shrink-0 text-sm font-semibold text-white">
  <button type="submit" class="send flex items-center justify-center gap-2 rounded-l-lg px-4" disabled={!!busy}
    title={scheduled ? 'Schedule delivery' : `Send with ${delay} seconds to undo`}>
    <Icon name="paper-airplane"/>{busy === 'Sending…' ? busy : scheduled ? 'Schedule' : 'Send'}
  </button>
  <button type="button" class="send grid w-11 place-items-center rounded-r-lg border-l border-white/30 md:w-9"
    aria-label="Send options" title="Send options" aria-haspopup="menu" aria-expanded={open} aria-controls={open ? id : undefined}
    bind:this={toggle} disabled={!!busy} onclick={() => open ? close() : show()} onkeydown={keys}>
    <Icon name="chevron-down" class="size-4 transition-transform {open ? 'rotate-180' : ''}"/>
  </button>
  {#if open}
    <div bind:this={menu} {id} role="menu" aria-label="Send options" onkeydown={keys} tabindex="-1"
      class="absolute right-0 bottom-full z-10 mb-2 w-56 rounded-xl border border-zinc-700 bg-zinc-900 p-1.5 font-medium text-zinc-100 shadow-xl">
      <button type="button" role="menuitem" tabindex="-1" aria-label="Send now" aria-describedby={id+'-hint'}
        disabled={!!busy} onclick={() => {close(); sendNow()}}>
        <Icon name="paper-airplane" class="size-5 text-zinc-400"/>
        <span>Send now<span class="block text-xs font-normal text-zinc-400" id={id+'-hint'}>Skip the undo delay</span></span>
      </button>
      <button type="button" role="menuitem" tabindex="-1" disabled={!!busy} onclick={() => {close(); schedule()}}>
        <Icon name="clock" class="size-5 text-zinc-400"/>Schedule send
      </button>
    </div>
  {/if}
</div>
<style>
  .send { min-height:2.75rem; background:var(--color-indigo-600); transition:background-color .15s }
  .send:hover, .send[aria-expanded=true] { background:var(--color-indigo-500) }
  .send:focus-visible { z-index:1 }
  [role=menuitem] {
    display:flex; align-items:center; gap:.75rem; min-height:2.75rem;
    width:100%; padding:.5rem .625rem; text-align:left; border-radius:.5rem;
  }
  [role=menuitem]:is(:focus, :hover) { background:var(--color-zinc-800); outline-offset:-2px }
  @media (width >= 48rem) { .send { min-height:2.375rem } }
</style>
