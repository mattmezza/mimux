<script>
  import Icon from '../Icon.svelte'
  import {folderIcon} from './state.js'
  let {nodes = [], current, counts = {}, choose, follow, account} = $props()
</script>
{#snippet tree(items)}
  <ul class="space-y-0.5">
    {#each items as node (node.Label)}
      {const folder = $derived(node.Folder)}
      <li>
        {#if folder}
          {#if choose}
            <button type="button" class="flex w-full items-center gap-2 rounded-md p-1.5 text-left text-xs text-zinc-300 hover:bg-zinc-800 disabled:opacity-40" disabled={String(current) === folder.ID} onclick={() => choose(folder.ID)}>
              <Icon name={folderIcon(folder.SpecialUse)} class="size-4 shrink-0 text-zinc-500"/><span class="truncate" title={folder.Name}>{node.Label}</span>
            </button>
          {:else}
            <a href={folder.SpecialUse === 'drafts' ? `/drafts?account=${encodeURIComponent(account)}` : `/?f=${folder.ID}`} aria-current={String(current) === folder.ID ? 'page' : undefined} onclick={follow} class="flex items-center gap-2 rounded-md px-2 py-1.5 text-sm text-zinc-400 hover:bg-zinc-800 hover:text-zinc-100 aria-[current=page]:bg-zinc-800 aria-[current=page]:text-zinc-100">
              <Icon name={folderIcon(folder.SpecialUse)} class="size-4 shrink-0 text-zinc-500"/><span class="min-w-0 flex-1 truncate" title={folder.Name}>{node.Label}</span>
              {#if (counts[folder.ID] ?? folder.UnreadCount) > 0}
                <span class="rounded-full bg-zinc-800 px-1.5 text-[11px] text-zinc-300">{counts[folder.ID] ?? folder.UnreadCount}</span>
              {/if}
            </a>
          {/if}
        {:else if node.Children.length}
          <span class="flex items-center gap-2 px-2 py-1.5 text-xs text-zinc-500"><Icon name="folder" class="size-4 shrink-0"/>{node.Label}</span>
        {/if}
        {#if node.Children.length}<div class="ml-3 border-l border-zinc-800 pl-1">{@render tree(node.Children)}</div>{/if}
      </li>
    {/each}
  </ul>
{/snippet}
{@render tree(nodes || [])}
