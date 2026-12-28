<script>
  import {api} from '../api.js'
  let {label, value=$bindable(''), changed} = $props()
  let active = $state(false), matches = $state([]), selected = $state(-1), input
  const id = $props.id()
  $effect(() => {
    const term = value
    matches = []
    selected = -1
    if (!active || term.split(',').at(-1).trim().length < 2) return
    const controller = new AbortController()
    const timer = setTimeout(async () => {
      try {
        const {Suggestions} = await api('/compose/suggest?to='+encodeURIComponent(term), {signal:controller.signal})
        if (!controller.signal.aborted) matches = Suggestions || []
      } catch { /* Suggestions are optional. */ }
    },150)
    return () => {clearTimeout(timer); controller.abort()}
  })
  function choose({Address,Name}) {
    const prefix = value.slice(0, value.lastIndexOf(',')+1).trim()
    const display = Name && !/[,<>"]/.test(Name) ? Name+' <'+Address+'>' : Address
    value = (prefix ? prefix+' ' : '') + display + ', '
    input.focus()
    changed()
  }
  function keydown(event) {
    if (!matches.length) return
    if (event.key === 'ArrowDown') selected = (selected+1)%matches.length
    else if (event.key === 'ArrowUp') selected = selected <= 0 ? matches.length-1 : selected-1
    else if (event.key === 'Escape') matches = []
    else if (['Tab','Enter'].includes(event.key) && selected !== -1) choose(matches[selected])
    else return
    event.preventDefault()
    event.stopPropagation()
  }
</script>
<div class="relative flex min-w-0 flex-1 items-center">
  <label for={id} class="w-16 shrink-0 text-zinc-400">{label}</label>
  <input {id} bind:this={input} name={label.toLowerCase()} bind:value autocomplete="off" type="text" inputmode="email" placeholder={label==='To'?'name@example.com':''}
    class="h-10 min-w-0 flex-1 px-1 text-zinc-100" role="combobox" aria-controls={id+'-options'} aria-expanded={!!matches.length}
    aria-activedescendant={selected >= 0 ? id+'-'+selected : undefined} onfocus={() => active=true} onblur={() => active=false} onkeydown={keydown}/>
  {#if matches.length}
    <div role="listbox" id={id+'-options'} class="absolute inset-x-0 top-full z-20 max-h-52 overflow-auto rounded-lg border border-zinc-700 bg-zinc-900 p-1 shadow-xl">
      {#each matches as item,i}
        <button type="button" id={id+'-'+i} tabindex="-1" role="option" aria-selected={selected===i} class="block w-full truncate rounded p-2 text-left hover:bg-zinc-800 aria-selected:bg-zinc-800"
          onpointerdown={e => e.preventDefault()} onclick={() => choose(item)}>{item.Name} <span class="text-zinc-400">{item.Address}</span></button>
      {/each}
    </div>
  {/if}
</div>
