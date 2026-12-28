<script>
  import EmptyState from '../EmptyState.svelte'
  import Field from './Field.svelte'
  import { button, card, options, primary, row } from './ui.js'

  let { data, run, pending } = $props()
  let signature = $derived(data.Section === 'signatures')
  let entries = $derived((signature ? data.Signatures : data.Templates) || [])
  let path = $derived('/settings/' + data.Section)
  let draft = $state(null)
  let editID = $state(0)
  let noun = $derived(signature ? 'signature' : 'template')

  function edit(item) {
    draft = { ...item }
    editID++
  }

  async function save(event) {
    event.preventDefault()
    if (await run(path, event.currentTarget)) draft = null
  }
</script>

{#if entries.length}
  <div class="flex items-center justify-between gap-2">
    <p class="text-sm text-zinc-400">{signature ? 'Add signatures to your sending identities.' : 'Reuse a saved message body when composing.'}</p>
    <button type="button" class={button} onclick={() => edit(null)}>New {noun}</button>
  </div>
{/if}
{#each entries as entry (entry.ID)}
  <div class={row}>
    <div class="min-w-0 flex-1">
      <div class="text-sm font-medium">{entry.Name}</div>
      {#if signature}<p class="text-xs text-zinc-400">{entry.Account || 'Any account'} · {entry.ApplyMode === 'first' ? 'First message only' : 'Every message'}</p>{/if}
    </div>
    <button type="button" class={button} onclick={() => edit(entry)}>Edit</button>
    <button type="button" class={button} disabled={pending} onclick={() => confirm('Delete ' + entry.Name + '?') && run(path + '/' + entry.ID + '/delete', {})}>Delete</button>
  </div>
{:else}
  {#if !draft}
    <EmptyState compact={signature} icon={signature ? 'pencil' : 'document-text'}
      title={signature ? 'No signatures yet' : 'No templates yet'}
      description={signature ? 'Add a signature you can attach to any sending identity.' : 'Save a message body to reuse when composing.'}>
      <button type="button" class={primary} onclick={() => edit(null)}>New {noun}</button>
    </EmptyState>
  {/if}
{/each}
{#if draft}
  {#key editID}
    <form class={card} onsubmit={save}>
      <h3 class="font-medium">{draft.ID ? 'Edit' : 'New'} {noun}</h3>
      <input type="hidden" name="id" value={draft.ID || ''} />
      <Field label="Name" name="name" required value={draft.Name} />
      {#if signature}
        <Field label="Account" name="account" value={draft.Account} options={[{ ID: '', Label: 'Any account' }, ...(data.Accounts || []).map((item) => ({ ID: item.Name, Label: item.Label }))]} />
        <Field label="Apply to" name="apply_mode" value={draft.ApplyMode || 'always'} options={options([['always', 'Every message'], ['first', 'First message only']])} />
        <Field label="Plain text" type="textarea" name="text_plain" value={draft.TextPlain} />
        <Field label="HTML" type="textarea" name="html" value={draft.HTML} />
        <Field label="Markdown" type="textarea" name="markdown" value={draft.Markdown} />
      {:else}
        <Field label="Template body" type="textarea" rows={8} name="body" value={draft.Body} />
      {/if}
      <div class="flex gap-2">
        <button class={primary} type="submit" disabled={pending}>Save {noun}</button>
        <button class={button} type="button" onclick={() => draft = null}>Cancel</button>
      </div>
    </form>
  {/key}
{/if}
{#if signature && data.Identities?.length}
  <section class={card}>
    <h3 class="font-medium">Sending identities</h3>
    {#each data.Identities as identity}
      <Field label={identity.Name + ' · ' + identity.Address + (identity.IsAlias ? ' (alias)' : '')}
        value={identity.SignatureID} disabled={pending} options={[{ ID: 0, Label: 'No signature' }, ...entries.map((item) => ({ ID: item.ID, Label: item.Name }))]}
        onchange={(e) => run(path + '/link', { address: identity.Address, ['signature_id:' + identity.Address]: e.currentTarget.value })} />
    {/each}
  </section>
{/if}
