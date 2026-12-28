<script>
  import { api, navigate, post, toast } from '../api.js'
  import EmptyState from '../EmptyState.svelte'
  import Field from './Field.svelte'
  import { button, card, errorClass, field, formParams, options, primary } from './ui.js'

  let { url } = $props()
  let data = $state(null)
  let draft = $state(null)
  let error = $state('')
  let pending = $state(false)
  let revision = $state(0)
  const fields = options([['from', 'From'], ['to', 'To'], ['subject', 'Subject'], ['body', 'Body']])
  const ops = options([['contains', 'Contains'], ['regex', 'Matches regex']])
  const actions = options([['mark_read', 'Mark as read'], ['star', 'Star'], ['label', 'Label'], ['move', 'Move to folder'], ['delete', 'Move to Trash'], ['forward', 'Forward to'], ['notify', 'Notify me']])

  function needsArg(type) {
    return ['move', 'forward', 'label'].includes(type)
  }

  $effect(() => {
    revision
    const path = url
    const controller = new AbortController()
    error = ''
    api(path, { signal: controller.signal }).then((result) => {
      if (controller.signal.aborted) return
      data = result
      draft = result.Form ?? null
    }).catch((failure) => {
      if (!controller.signal.aborted) error = failure.message
    })
    return () => controller.abort()
  })

  async function mutate(path, values, finishedEditing = false) {
    if (pending) return
    pending = true
    error = ''
    try {
      await post(path, values)
      if (finishedEditing && url !== '/filters') {
        toast('Filter saved.')
        navigate('/filters')
      } else {
        revision++
      }
    } catch (failure) {
      error = failure.message
    } finally {
      pending = false
    }
  }

  function save(event) {
    event.preventDefault()
    return mutate('/filters' + (draft.id ? '/' + draft.id : ''), formParams(event.currentTarget), true)
  }
</script>

<div class="min-h-0 min-w-0 flex-1 overflow-y-auto">
  <div class="mx-auto max-w-3xl space-y-4 p-4 sm:p-6">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h1 class="text-xl font-semibold">Filters</h1>
      {#if !draft && data?.Rules?.length}<a href="/filters?new=1" class={primary}>New rule</a>{/if}
    </div>
    {#if error || data?.Error}<p class={errorClass} role="alert">{error || data.Error}</p>{/if}
    {#if draft}
      <form class={card} onsubmit={save}>
        <h2 class="font-medium">{draft.id ? 'Edit rule' : 'New rule'}</h2>
        <div class="grid gap-3 sm:grid-cols-2">
          <Field label="Rule name" name="name" value={draft.name} required />
          <Field label="Account" name="account" value={draft.account} options={[
            { ID: '', Label: 'All accounts' },
            ...(data.Accounts || []).map((a) => ({ ID: a.Name, Label: a.Label })),
            ...(draft.account && !data.Accounts?.some((a) => a.Name === draft.account) ? [{ ID: draft.account, Label: draft.account + ' (removed account)' }] : []),
          ]} />
        </div>
        <Field type="checkbox" label="Enabled" name="enabled" value={draft.enabled} />
        <fieldset class="space-y-2 border-t border-zinc-800 pt-3">
          <legend class="pr-3 text-sm font-medium">When all conditions match</legend>
          {#each draft.conditions as condition, index (condition)}
            <div class="grid grid-cols-2 gap-2 sm:grid-cols-[1fr_1fr_2fr_auto]">
              <select aria-label={'Field for condition ' + (index + 1)} class={field} name="cond_field" bind:value={condition.field}>
                {#each fields as item}<option value={item.ID}>{item.Label}</option>{/each}
              </select>
              <select aria-label={'Operator for condition ' + (index + 1)} class={field} name="cond_op" bind:value={condition.op}>
                {#each ops as item}<option value={item.ID}>{item.Label}</option>{/each}
              </select>
              <input aria-label={'Value for condition ' + (index + 1)} class={field} name="cond_value" bind:value={condition.value} placeholder="Value" required />
              <button type="button" class={button} aria-label={'Remove condition ' + (index + 1)} disabled={draft.conditions.length === 1}
                onclick={() => draft.conditions.splice(index, 1)}>Remove</button>
            </div>
          {/each}
          <button type="button" class={button} onclick={() => draft.conditions.push({ field: 'from', op: 'contains', value: '' })}>Add condition</button>
        </fieldset>
        <fieldset class="space-y-2 border-t border-zinc-800 pt-3">
          <legend class="pr-3 text-sm font-medium">Then apply these actions</legend>
          {#each draft.actions as action, index (action)}
            <div class="grid grid-cols-[1fr_auto] gap-2 sm:grid-cols-[1fr_2fr_auto]">
              <select aria-label={'Type for action ' + (index + 1)} class={field} name="act_type" bind:value={action.type}>
                {#each actions as item}<option value={item.ID}>{item.Label}</option>{/each}
              </select>
              {#if needsArg(action.type)}
                <input aria-label={'Value for action ' + (index + 1)} class={field + ' col-start-1 row-start-2 col-span-2 sm:col-span-1 sm:col-start-2 sm:row-start-1'}
                  name="act_arg" bind:value={action.arg} type={action.type === 'forward' ? 'email' : 'text'}
                  list={action.type === 'move' ? 'filter-folders' : action.type === 'label' ? 'filter-labels' : undefined}
                  placeholder={action.type === 'label' ? 'Label' : action.type === 'move' ? 'Folder' : 'Email address'} required />
              {:else}
                <input type="hidden" name="act_arg" value="" />
              {/if}
              <button type="button" class={button + ' col-start-2 sm:col-start-3'} aria-label={'Remove action ' + (index + 1)} disabled={draft.actions.length === 1}
                onclick={() => draft.actions.splice(index, 1)}>Remove</button>
            </div>
          {/each}
          <button type="button" class={button} onclick={() => draft.actions.push({ type: 'mark_read', arg: '' })}>Add action</button>
        </fieldset>
        <div class="flex flex-wrap gap-2">
          <button type="submit" class={primary} disabled={pending}>Save rule</button>
          <a class={button} href="/filters">Cancel</a>
          {#if draft.id}<a class={button} href={'/filters?edit=' + draft.id + '&test=1'}>Test saved rule</a>{/if}
        </div>
      </form>
      <datalist id="filter-folders">{#each data.Folders || [] as name}<option value={name}></option>{/each}</datalist>
      <datalist id="filter-labels">{#each data.Labels || [] as name}<option value={name}></option>{/each}</datalist>
    {/if}

    {#if data?.DryRun}
      <section class={card}>
        <h2 class="font-medium">Dry run</h2>
        <p class="text-sm text-zinc-400">{(data.DryRun.Matches?.length || 0) + data.DryRun.More} of {data.DryRun.Scanned} recent inbox messages matched.</p>
        <ul class="divide-y divide-zinc-800">
          {#each data.DryRun.Matches || [] as message}
            <li class="py-2 text-sm"><span>{message.subject || '(no subject)'}</span><span class="ml-2 text-zinc-400">{message.from}</span></li>
          {/each}
        </ul>
        {#if data.DryRun.More}<p class="text-sm text-zinc-400">And {data.DryRun.More} more</p>{/if}
      </section>
    {/if}

    {#each data?.Rules || [] as rule (rule.id)}
      <article class={card}>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h2 class="font-medium">{rule.name}</h2>
          <div class="text-sm text-zinc-400">{data.Accounts?.find((a) => a.Name === rule.account)?.Label || rule.account || 'All accounts'} · {rule.enabled ? 'Enabled' : 'Disabled'}</div>
        </div>
        <p class="text-sm text-zinc-300">{rule.ConditionLabels?.join(' and ')}</p>
        <p class="text-sm text-zinc-400">{rule.ActionLabels?.join(', ')}</p>
        <div class="flex flex-wrap gap-2">
          <button class={button} type="button" aria-label={'Move ' + rule.name + ' up'} disabled={pending || !rule.UpIDs} onclick={() => mutate('/filters/reorder', { ids: rule.UpIDs })}>↑</button>
          <button class={button} type="button" aria-label={'Move ' + rule.name + ' down'} disabled={pending || !rule.DownIDs} onclick={() => mutate('/filters/reorder', { ids: rule.DownIDs })}>↓</button>
          <a class={button} href={'/filters?edit=' + rule.id}>Edit</a>
          <a class={button} href={'/filters?edit=' + rule.id + '&test=1'}>Test</a>
          <button class={button} type="button" disabled={pending} onclick={() => mutate('/filters/' + rule.id + '/toggle', {})}>{rule.enabled ? 'Disable' : 'Enable'}</button>
          <button class={button} type="button" disabled={pending} onclick={() => confirm('Delete ' + rule.name + '?') && mutate('/filters/' + rule.id + '/delete', {})}>Delete</button>
        </div>
      </article>
    {:else}
      {#if data && !draft}
        <EmptyState icon="funnel" title="No filters yet" description="Create rules to label, move or act on incoming mail automatically.">
          <a href="/filters?new=1" class={primary}>New rule</a>
        </EmptyState>
      {/if}
      {#if !data && !error}<p class="text-sm text-zinc-400" role="status">Loading filters…</p>{/if}
    {/each}
  </div>
</div>
