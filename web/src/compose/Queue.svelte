<script>
  import {api,compose,post,toast} from '../api.js'
  import EmptyState from '../EmptyState.svelte'
  import Icon from '../Icon.svelte'
  let {url,app} = $props()
  let drafts = $derived(url.startsWith('/drafts')), data = $state(), problem = $state(''), busy = $state(false), now = $state(Date.now())
  const groups = [['Soon','Sending soon'],['Scheduled','Scheduled'],['Failed','Failed'],['Sent','Sent in the last 24 hours']]
  let version = 0
  async function load(path) {
    const id = ++version
    try {
      const result = await api(path)
      if (id===version) {data=result;problem=''}
    } catch (e) {if (id===version) problem=e.message}
  }
  function refresh() {load(drafts ? url : '/outgoing/list')}
  $effect(() => {
    const path = url
    data = null
    refresh()
    const poll = setInterval(() => { if (!document.hidden && !busy && path.startsWith('/outgoing')) refresh() },10000)
    const clock = setInterval(() => now=Date.now(),1000)
    return () => {version++;clearInterval(poll);clearInterval(clock)}
  })
  async function action(path, confirmText) {
    if (busy || (confirmText && !confirm(confirmText))) return
    busy=true
    version++
    try {
      const result = await post(path)
      if (path.endsWith('/undo') && result) compose(result)
      refresh()
    } catch (e) {toast(e.message)} finally {busy=false}
  }
</script>
<svelte:window onmimux:drafts={refresh} onmimux:new-mail={refresh}/>
<section class="w-full overflow-y-auto p-4 md:p-8">
  <div class="mx-auto max-w-4xl space-y-5">
    <header class="flex flex-wrap items-center gap-3">
      <h1 class="mr-auto text-xl font-semibold text-zinc-100">{drafts?'Drafts':'Outgoing'}</h1>
      <a class="text-indigo-400" href={drafts?'/outgoing':'/drafts'}>{drafts?'Outgoing':'Drafts'}</a>
      <button onclick={() => compose()} class="flex items-center gap-2 rounded-md bg-indigo-600 px-3 py-2 font-semibold text-white"><Icon name="pencil-square"/>Compose</button>
    </header>
    {#if problem}<p role="alert" class="text-red-400">{problem} <button onclick={refresh}>Retry</button></p>
    {:else if !data}<p>Loading…</p>
    {:else if drafts}
      <nav class="flex flex-wrap gap-3" aria-label="Filter drafts">
        <a href="/drafts" class={!data.Account ? 'text-indigo-400':''}>All accounts</a>
        {#each app.Sidebar as account}<a href={'/drafts?account='+encodeURIComponent(account.Name)} class={data.Account===account.Name ? 'text-indigo-400':''}>{account.Label || account.Name}</a>{/each}
      </nav>
      {#each data.Drafts as row}
        <article class="flex items-center gap-3 border-b border-zinc-800 pb-3">
          <button class="min-w-0 flex-1 text-left" onclick={() => compose('/compose?'+(row.Edit?'draft='+row.Edit:'adopt='+row.Message))}>
            <strong class="block truncate text-zinc-100">{row.Subject || '(no subject)'}</strong>
            <span class="block truncate text-zinc-400">{row.To || 'No recipients'} {row.Message?'· From another client':''}</span>
            <span class="text-xs text-zinc-500">{data.ShowAccount?row.Account+' · ':''}{new Date(row.Updated).toLocaleString()}</span>
          </button>
          {#if row.Message}<a href={'/?t='+row.Message+'&src='+row.FolderID}>Read</a>{/if}
          <button aria-label="Delete draft" class="p-2 text-red-400" disabled={busy} onclick={() => action('/drafts/'+(row.Edit || 'message/'+row.Message)+'/delete','Delete this draft?')}><Icon name="trash"/></button>
        </article>
      {:else}
        <EmptyState icon="pencil-square" title="No unfinished messages" description="Messages you save as drafts appear here." />
      {/each}
      {#if data.Scheduled?.length}<a class="text-indigo-400" href="/outgoing">{data.Scheduled.length} queued for delivery</a>{/if}
    {:else}
      {#each groups as [key,title]}
        {#if data[key]?.length}
          <h2 class="font-semibold">{title} · {data[key].length}</h2>
          {#each data[key] as item}

            <article class="flex flex-wrap items-center gap-3 rounded-lg border border-zinc-700 p-3">
              <div class="min-w-48 flex-1 space-y-1">
                <p class="truncate font-medium text-zinc-100">{item.Subject || '(no subject)'} {item.Attachments?' · '+item.Attachments+' attached':''}</p>
                <p class="truncate text-sm text-zinc-400">{item.To} · {item.Account}</p>
                <p class="truncate text-sm text-zinc-500">{item.Snippet}</p>
                {#if item.Error}<p class="text-red-400">{item.Error}</p>{/if}
                <p class="text-xs text-zinc-400">{key==='Soon'?Math.max(0,Math.ceil((Date.parse(item.SendAt)-now)/1000))+'s':new Date(item.SendAt).toLocaleString()}</p>
              </div>
              {#if key==='Failed'}
                <button disabled={busy} onclick={() => action('/outbox/'+item.ID+'/'+'retry')}>Retry</button>
                <button disabled={busy} class="text-red-400" onclick={() => action('/outbox/'+item.ID+'/'+'delete','Delete this failed message?')}>Delete</button>
              {:else if key!=='Sent'}
                <button disabled={busy} class="text-indigo-400" onclick={() => action('/outbox/'+item.ID+'/'+'undo')}>Edit</button>
                <button disabled={busy} onclick={() => action('/outbox/'+item.ID+'/'+'cancel','Cancel this send?')}>Cancel</button>
              {/if}
            </article>
          {/each}
        {/if}
      {/each}
      {#if groups.every(([key]) => !data[key]?.length)}
        <EmptyState icon="paper-airplane" title="Nothing waiting to send" description="Scheduled messages and recent sends appear here." />
      {/if}
    {/if}
  </div>
</section>
