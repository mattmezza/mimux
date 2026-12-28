<script>
  import {onMount} from 'svelte'
  import {post} from '../api.js'
  let {view,insert,close} = $props()
  let pending = $state(false), problem = $state(''), options = $state([]), direction = $state('')
  let draft = $state(''), subject = $state('')
  async function ask(task, fields) {
    if (pending) return
    pending = true
    problem = ''
    try {
      const result = await post('/ai/'+task,{mode:view.Mode,...fields})
      if (result.options) options = result.options
      if (result.draft) draft = result.draft
      if (result.subject) subject = result.subject
    } catch (e) {problem = e.message}
    finally {pending = false}
  }
  onMount(() => { if (view.ThreadContext) ask('options',{context:view.ThreadContext}) })
  function generate() {ask('draft',{context:view.ThreadContext, direction, want_subject:view.Subject ? '0':'1'})}
</script>
<section class="max-h-[42dvh] space-y-3 overflow-y-auto rounded-lg border border-indigo-500/30 bg-zinc-900 p-3">
  <div class="flex items-center justify-between font-semibold">Draft with AI <button type="button" onclick={close}>Close</button></div>
  {#if problem}<p role="alert" class="text-red-400">{problem}</p>{/if}
  {#if pending}<p role="status">Thinking…</p>
  {:else if draft}
    {#if subject}<p class="font-medium">{subject}</p>{/if}
    {#if view.Mode === 'html'}<div class="compose-wysiwyg p-3">{@html draft}</div>{:else}<p class="whitespace-pre-wrap">{draft}</p>{/if}
    <div class="flex flex-wrap gap-2">
      <button type="button" class="rounded bg-indigo-600 px-3 py-1 text-white" onclick={() => insert(draft,subject)}>Insert</button>
      {#each ['shorter','formal','friendlier'] as action}<button type="button" class="compose-tool" onclick={() => ask('refine',{action,text:draft})}>{action}</button>{/each}
      <button type="button" class="compose-tool" onclick={() => {draft='';subject=''}}>Back</button>
    </div>
  {:else}
    <div class="flex flex-wrap gap-2">
      {#each options as option}<button type="button" class="compose-tool" onclick={() => {direction=option.gist;generate()}}>{option.label}</button>
      {:else}{#each ['Introduce myself','Follow up','Request a meeting','Say thank you'] as starter}<button type="button" class="compose-tool" onclick={() => direction=starter}>{starter}</button>{/each}{/each}
    </div>
    <div class="flex gap-2"><input class="workspace-field flex-1" aria-label="What should I write?" placeholder="What should I write?" bind:value={direction} onkeydown={e => {if(e.key==='Enter'){e.preventDefault();generate()}}}>
      <button type="button" class="rounded bg-indigo-600 px-3 py-1 text-white" disabled={!direction.trim()} onclick={generate}>Generate</button></div>
  {/if}
</section>
