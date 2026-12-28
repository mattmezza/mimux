<script>
  import { field } from './ui.js'

  let {
    name, label, value = '', type = 'text', options, help, placeholder,
    disabled = false, required = false, min, max, maxlength, rows = 4,
    list, autocomplete, oninput, onchange,
  } = $props()
</script>

{#if type === 'checkbox'}
  <label class="flex items-start gap-2 text-sm text-zinc-200">
    <input type="checkbox" class="mt-0.5 size-4 accent-indigo-500" {name} value="1"
      checked={!!value} {disabled} {onchange} />
    <span>{label}{#if help}<small class="block text-zinc-400">{help}</small>{/if}</span>
  </label>
{:else}
  <label class="block space-y-1 text-sm text-zinc-200">
    <span>{label}</span>
    {#if options}
      <select class={field} {name} value={value ?? ''} {disabled} {required} {onchange}>
        {#each options as option}
          {#if typeof option === 'object'}
            <option value={option.ID} disabled={option.Disabled}>{option.Label}</option>
          {:else}
            <option value={option}>{option}</option>
          {/if}
        {/each}
      </select>
    {:else if type === 'textarea'}
      <textarea class={field} {name} {value} {placeholder} {disabled} {required} {maxlength} {rows} {oninput}></textarea>
    {:else if type === 'file'}
      <input class={field} type="file" {name} {disabled} {required} accept={placeholder} />
    {:else}
      <input class={type === 'color' ? 'block h-9 w-14 cursor-pointer rounded-md border border-zinc-700 bg-zinc-800 p-1' : field}
        {type} {name} value={value ?? ''} {placeholder} {disabled} {required} {min} {max} {maxlength} {list} {autocomplete} {oninput} {onchange} />
    {/if}
    {#if help}<small class="block text-zinc-400">{help}</small>{/if}
  </label>
{/if}
