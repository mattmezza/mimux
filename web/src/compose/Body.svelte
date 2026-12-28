<script>
  import Icon from '../Icon.svelte'
  import {post} from '../api.js'
  import {linkURL,pasteLink} from './compose.js'
  import './editor.css'
  let {view,changed,fail,disabled} = $props()
  let editor = $state(), preview = $state(null), range
  const commands = [
    ['bold','bold','Bold'],['italic','italic','Italic'],['underline','underline','Underline'],
    ['strikeThrough','strikethrough','Strikethrough'],['insertUnorderedList','list-bullet','Bulleted list'],
    ['insertOrderedList','numbered-list','Numbered list'],['formatBlock','quote','Quote'],
    ['createLink','link','Insert link'],['unlink','link-slash','Remove link'],['removeFormat','backspace','Clear formatting'],
  ]
  function remember() {
    const selection = getSelection()
    if (editor && selection.rangeCount && editor.contains(selection.anchorNode)) range = selection.getRangeAt(0).cloneRange()
  }
  function command(name, value) {
    if (name==='createLink') {
      value = linkURL(prompt('Link URL','https://') || '')
      if (!value) return
    }
    if (name==='formatBlock') value='blockquote'
    editor.focus()
    if (range && editor.contains(range.commonAncestorContainer)) {
      const selection = getSelection()
      selection.removeAllRanges()
      selection.addRange(range)
    }
    document.execCommand(name,false,value)
    view.Body = editor.innerHTML
    changed()
  }
  async function showPreview() {
    const body = view.Body
    try {
      const result = await post('/compose/preview',{body})
      if (view.Body === body) preview = result.HTML
    } catch (error) {fail(error.message)}
  }
</script>
<svelte:document onselectionchange={remember}/>
{#if view.Mode === 'html'}
  <div class="flex shrink-0 items-center gap-1 overflow-x-auto bg-zinc-800/60 px-2 py-1">
    {#each commands as [cmd,icon,label]}
      <button type="button" class="ct-btn" aria-label={label} title={label} onmousedown={e => e.preventDefault()} onclick={() => command(cmd)}><Icon name={icon}/></button>
    {/each}
    <select class="ct-select" aria-label="Font" onchange={e => command('fontName',e.currentTarget.value)}>
      {#each ['Arial','Georgia','Times New Roman','Verdana','Courier New','Tahoma'] as font}<option>{font}</option>{/each}
    </select>
    <select class="ct-select" aria-label="Size" onchange={e => command('fontSize',e.currentTarget.value)}>
      {#each ['Tiny','Small','Normal','Large','Larger','Huge','Largest'] as size,i}<option value={i+1} selected={i===2}>{size}</option>{/each}
    </select>
    <input type="color" aria-label="Text color" class="size-6 shrink-0" onchange={e => command('foreColor',e.currentTarget.value)}>
  </div>
  <div id="compose-wysiwyg" bind:this={editor} role="textbox" aria-multiline="true" aria-label="Message body" tabindex="0" contenteditable="true"
    inert={disabled} bind:innerHTML={view.Body} onpaste={pasteLink} class="compose-wysiwyg min-h-32 flex-1 overflow-auto p-4"></div>
{:else}
  {#if view.Mode === 'markdown'}
    <div class="flex gap-3 p-2 text-xs">
      <button type="button" class={preview===null ? 'text-indigo-400':''} onclick={() => preview=null}>Write</button>
      <button type="button" class={preview!==null ? 'text-indigo-400':''} onclick={showPreview}>Preview</button>
    </div>
  {/if}
  {#if preview !== null && view.Mode==='markdown'}
    <div class="compose-wysiwyg min-h-32 flex-1 overflow-auto p-4">{@html preview}</div>
  {:else}
    <textarea name="body" aria-label="Message body" placeholder="Write your message…" data-md-write={view.Mode==='markdown'?true:undefined}
      class={['min-h-32 flex-1 resize-none bg-zinc-950 p-4 text-zinc-100', {'font-mono':view.Mode==='markdown'}]} bind:value={view.Body} onpaste={pasteLink}></textarea>
  {/if}
{/if}
