<script>
  import EmptyState from '../EmptyState.svelte'
  import Field from './Field.svelte'
  import GoogleExpiry from './GoogleExpiry.svelte'
  import { button, card, dateLabel, field, options, primary, row } from './ui.js'

  let { data, run, pending } = $props()
  let draft = $state(null)
  let editing = $state(false)
  let editID = $state(0)
  let reveal = $state(false)
  let supportsOAuth = $derived(data.Presets.some((item) => item.Name === draft?.provider && item.OAuth))

  function edit(item) {
    editing = !!item
    draft = { auth: 'password', provider: '', ...item, aliases: (item?.aliases || []).map((alias) => ({ ...alias })) }
    reveal = false
    editID++
  }

  function chooseProvider(event) {
    const provider = event.currentTarget.value
    const preset = data.PresetDetails[provider]
    draft.provider = provider
    if (!data.Presets.some((item) => item.Name === provider && item.OAuth)) draft.auth = 'password'
    if (preset) {
      draft.imap_host = preset.IMAPHost
      draft.imap_port = preset.IMAPPort
      draft.smtp_host = preset.SMTPHost
      draft.smtp_port = preset.SMTPPort
    }
  }

  async function save(event) {
    event.preventDefault()
    if (await run('/settings/accounts', event.currentTarget)) draft = null
  }
</script>

<section class={card}>
  <div class="flex flex-wrap items-center justify-between gap-2">
    <h3 class="font-medium">Mail accounts</h3>
    <button type="button" class={button} onclick={() => edit(null)}>Add account</button>
  </div>
  {#each data.AccountViews || [] as account (account.Editable.name)}
    {let item = $derived(account.Editable)}
    <div class={row}>
      <div class="min-w-0 flex-1">
        <p class="truncate text-sm font-medium">{account.Label}</p>
        <p class="break-words text-xs text-zinc-400">{item.email} · {item.provider || 'Custom'} · {item.auth}</p>
        {#if account.State}<p class="text-xs text-zinc-400">{account.Message || account.State} · {dateLabel(account.LastSync)}</p>{/if}
        {#if item.provider === 'gmail' && account.NeedsAuth && account.PreviouslyAuthorized}<GoogleExpiry />{/if}
      </div>
      {#if account.CanOAuth && item.auth === 'oauth2'}
        <a class={button} href={'/oauth/' + encodeURIComponent(item.name) + '/start'}>{account.PreviouslyAuthorized ? 'Reconnect' : 'Connect'}</a>
      {/if}
      <button type="button" class={button} onclick={() => edit(item)}>Edit</button>
      <button type="button" class={button} disabled={pending}
        onclick={() => confirm('Remove ' + account.Label + ' and its synced mail?') && run('/settings/accounts/' + encodeURIComponent(item.name) + '/delete', {})}>Remove</button>
    </div>
  {:else}
    {#if !draft}
      <EmptyState compact icon="envelope" title="No mail accounts are connected" description="Add an account to sync your folders and messages." />
    {/if}
  {/each}
</section>
{#if draft}
  {#key editID}
    <form class={card} onsubmit={save}>
      <h3 class="font-medium">{editing ? 'Edit account' : 'Add account'}</h3>
      <div class="grid gap-3 sm:grid-cols-2">
        {#if editing}
          <label class="block space-y-1 text-sm">Account name<input class={field} name="name" readonly value={draft.name} /></label>
        {:else}
          <Field label="Account name" name="name" required />
        {/if}
        <Field label="Display label" name="label" value={draft.label} />
        <Field label="Email address" name="email" type="email" value={draft.email} required />
        <Field label="Sender name" name="sender_name" value={draft.sender_name} />
      </div>
      <Field label="Provider" name="provider" value={draft.provider} onchange={chooseProvider}
        options={[{ ID: '', Label: 'Custom servers' }, ...data.Presets.map((item) => ({ ID: item.Name, Label: item.Name }))]} />
      <Field label="Authentication" name="auth" value={draft.auth}
        options={options(supportsOAuth ? [['password', 'Password'], ['oauth2', 'OAuth2']] : [['password', 'Password']])}
        onchange={(e) => draft.auth = e.currentTarget.value} />
      {#if draft.auth === 'oauth2'}
        <Field label="OAuth2 client ID" name="oauth2_client_id" value={draft.oauth2_client_id} autocomplete="off" />
        <Field label="OAuth2 client secret" name="oauth2_client_secret" type={reveal ? 'text' : 'password'}
          autocomplete="new-password" placeholder={draft.has_secret ? 'Leave blank to keep current secret' : ''} />
        <p class="text-xs text-zinc-400">Save the account, then use Connect or Reconnect to authorize.</p>
        {#if draft.provider === 'gmail'}<GoogleExpiry />{/if}
      {:else}
        <Field label="Password" name="password" type={reveal ? 'text' : 'password'} autocomplete="new-password"
          placeholder={draft.has_password ? 'Leave blank to keep current password' : 'App password'} />
      {/if}
      <button type="button" class={button} onclick={() => reveal = !reveal}>{reveal ? 'Hide' : 'Show'} {draft.auth === 'oauth2' ? 'secret' : 'password'}</button>
      <div class="grid grid-cols-[1fr_6rem] gap-3">
        <Field label="IMAP host" name="imap_host" value={draft.imap_host} />
        <Field label="IMAP port" name="imap_port" type="number" min="1" max="65535" value={draft.imap_port || ''} />
        <Field label="SMTP host" name="smtp_host" value={draft.smtp_host} />
        <Field label="SMTP port" name="smtp_port" type="number" min="1" max="65535" value={draft.smtp_port || ''} />
      </div>
      <fieldset class="space-y-2 border-t border-zinc-800 pt-3">
        <legend class="pr-3 text-sm font-medium">Aliases</legend>
        {#each draft.aliases as alias, index (alias)}
          <div class="grid grid-cols-[1fr_1fr_auto] items-end gap-2">
            <Field label="Alias name" name="alias_name" value={alias.name} oninput={(e) => alias.name = e.currentTarget.value} />
            <Field label="Alias email" name="alias_email" type="email" value={alias.email} oninput={(e) => alias.email = e.currentTarget.value} />
            <button type="button" class={button} aria-label={'Remove alias ' + (index + 1)} onclick={() => draft.aliases.splice(index, 1)}>×</button>
          </div>
        {/each}
        <button type="button" class={button} onclick={() => draft.aliases.push({ name: '', email: '' })}>Add alias</button>
      </fieldset>
      <div class="flex gap-2">
        <button class={primary} type="submit" disabled={pending}>Save account</button>
        <button type="button" class={button} onclick={() => draft = null}>Cancel</button>
      </div>
    </form>
  {/key}
{/if}
{#if data.AccountViews?.length}
  <form class={card} onsubmit={(e) => { e.preventDefault(); run('/settings', e.currentTarget) }}>
    <h3 class="font-medium">Account colors</h3>
    <input type="hidden" name="section" value="accounts" />
    <div class="flex flex-wrap gap-4">
      {#each data.AccountViews as account}
        <Field label={account.Label} type="color" name={'color:' + account.Editable.name}
          value={data.AccountColors[account.Editable.name] || '#6366f1'} />
      {/each}
    </div>
    <button class={primary} type="submit" disabled={pending}>Save colors</button>
  </form>
{/if}
