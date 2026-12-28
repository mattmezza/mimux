<script>
  import Icon from '../Icon.svelte'
  import FolderTree from './FolderTree.svelte'
  import {actionLabels, actionIcons} from './state.js'
  let {message, bar = [], menu = [], folders = [], thread = false, unread = false, starred = false, allStarred = false, run, choose, contextual = false} = $props()
  let more = $state()
  function title(action) {
    if (action === 'unread') return `Mark ${thread ? 'thread ' : ''}${unread ? 'read' : 'unread'}`
    if (action === 'star') return `${allStarred ? 'Unstar' : 'Star'}${thread ? ' thread' : ''}`
    return actionLabels[action] || action
  }
  function invoke(action) {
    if (more) more.open = false
    run(action)
  }
</script>
{#snippet item(action, full)}
  {const label = $derived(title(action))}
  {const icon = $derived(action === 'unread' && unread ? 'envelope-open' : actionIcons[action] || 'ellipsis-horizontal')}
  {const classes = $derived(`flex items-center gap-2 rounded-md p-1.5 hover:bg-zinc-800 hover:text-zinc-100 ${full ? 'w-full text-left text-xs' : ''} ${action === 'star' && starred ? 'text-amber-400' : 'text-zinc-400'}`)}
  {#if action === 'download-eml'}
    <a class={classes} title={label} aria-label={label} download href={`/messages/${message.ID}/raw`}><Icon name={icon} class="size-4 shrink-0"/>{#if full}{label}{/if}</a>
  {:else}
    <button class={classes} title={label} aria-label={label} aria-pressed={action === 'star' ? allStarred ? 'true' : starred ? 'mixed' : 'false' : undefined} onclick={() => invoke(action)}><Icon name={icon} class={`size-4 shrink-0 ${action === 'star' && allStarred ? 'fill-current' : ''}`}/>{#if full}{label}{/if}</button>
  {/if}
{/snippet}
{#snippet contents()}
  {#each menu || [] as action}{@render item(action, true)}{/each}
  {#if folders?.some(node => node.Children.length || node.Folder?.ID !== message.FolderID)}
    <details class="mt-1 border-t border-zinc-800 pt-1">
      <summary class="flex cursor-pointer list-none items-center gap-2 rounded-md p-1.5 text-xs text-zinc-400 hover:bg-zinc-800 hover:text-zinc-100"><Icon name="folder" class="size-4 shrink-0"/>Move to<Icon name="chevron-down" class="ml-auto size-3"/></summary>
      <FolderTree nodes={folders} current={message.FolderID} choose={folder => {if (more) more.open = false; choose(folder)}}/>
    </details>
  {/if}
{/snippet}
{#each bar || [] as action}{@render item(action, false)}{/each}
{#if contextual}
  {@render contents()}
{:else if menu?.length || folders?.length}
  <details bind:this={more} class="relative shrink-0">
    <summary onkeydown={e => { if(e.key === 'Escape' && more.open) { e.stopPropagation(); more.open = false } }} aria-label="More actions" title="More actions" class="cursor-pointer list-none rounded-md p-1.5 text-zinc-400 hover:bg-zinc-800 hover:text-zinc-100"><Icon name="ellipsis-horizontal" class="size-4"/></summary>
    <div class="absolute top-full right-0 z-30 max-h-[60vh] w-48 overflow-y-auto rounded-md border border-zinc-700 bg-zinc-900 p-1 shadow-xl">
      {@render contents()}
    </div>
  </details>
{/if}
