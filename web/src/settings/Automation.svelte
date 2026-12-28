<script>
  import EmptyState from '../EmptyState.svelte'
  import { navigate, toast } from '../api.js'
  import Field from './Field.svelte'
  import { button, card, dateLabel, hasDate, options, primary, row } from './ui.js'

  let { data, run, pending, secret } = $props()
  let rotated = $state(null)
  const base = '/settings/webhooks'

  function submit(e, path) {
    e.preventDefault()
    return run(path, e.currentTarget)
  }

  async function copySecret() {
    try {
      await navigator.clipboard.writeText(secret)
      toast('Secret copied.')
    } catch (error) {
      toast(error.message)
    }
  }

  function filterDeliveries(event) {
    event.preventDefault()
    const params = new URLSearchParams(new FormData(event.currentTarget))
    for (const [k,v] of [...params]) if (!v) params.delete(k)
    const query = params.toString()
    navigate(base + '/' + data.Endpoint.ID + '/deliveries' + (query ? '?' + query : ''))
  }
</script>

{#if secret}
  <section class="space-y-2 rounded-xl border border-emerald-500/30 bg-emerald-500/10 p-4">
    <h3 class="font-medium">Copy your new {data.Section === 'api' ? 'API token' : 'signing secret'}</h3>
    <p class="text-sm text-zinc-300">It is shown only once.</p>
    <code class="block select-all break-all text-sm">{secret}</code>
    <button class={button} type="button" onclick={copySecret}>Copy to clipboard</button>
  </section>
{/if}

{#snippet stats(item)}
  <p class="text-sm text-zinc-400">
    {item.OK} delivered · {item.Pending} pending · {item.Retrying} retrying · {item.Dead} failed
    {#if item.OK + item.Dead} · {Math.floor(item.OK * 100 / (item.OK + item.Dead))}% delivered{/if}
  </p>
{/snippet}

{#snippet delivery(item, endpoint, full)}
  <details class={card}>
    <summary class="cursor-pointer text-sm">
      <span class="font-medium">{item.EventType}</span>
      <span class="text-zinc-400"> · {item.Status}{item.LastStatusCode ? ' (' + item.LastStatusCode + ')' : ''} · {dateLabel(item.CreatedAt)}</span>
    </summary>
    <p class="text-sm text-zinc-400">Delivery {item.DeliveryID} · {item.Attempts} attempts · {item.DurationMS} ms</p>
    {#if item.LastError}<p class="break-words text-sm text-red-300">{item.LastError}</p>{/if}
    {#if hasDate(item.NextAttemptAt) && ['pending', 'failed'].includes(item.Status)}<p class="text-sm text-zinc-400">Next attempt {dateLabel(item.NextAttemptAt)}</p>{/if}
    {#if full}
      <h4 class="text-sm font-medium">Request payload</h4>
      <pre class="overflow-auto rounded-md bg-zinc-800 p-3 text-xs">{item.Payload}</pre>
      {#if item.ResponseBody}
        <h4 class="text-sm font-medium">Receiver response</h4>
        <pre class="overflow-auto rounded-md bg-zinc-800 p-3 text-xs">{item.ResponseBody}</pre>
      {/if}
    {/if}
    <button class={button} type="button" disabled={pending} onclick={() => run(base + '/' + endpoint + '/deliveries/' + item.ID + '/replay', {})}>Replay delivery</button>
  </details>
{/snippet}

{#if data.Section === 'api'}
  {#if data.Pro.Active}
    <form class={card} onsubmit={(e) => submit(e, '/settings/api')}>
      <h3 class="font-medium">Create an API token</h3>
      <div class="grid gap-3 sm:grid-cols-2">
        <Field label="Token label" name="label" required />
        <Field label="Expiry date (optional)" type="date" name="expires" />
      </div>
      <fieldset class="space-y-2">
        <legend class="mb-2 text-sm font-medium">Permissions</legend>
        {#each data.APIScopes as scope}
          <label class="flex items-start gap-2 text-sm text-zinc-300">
            <input type="checkbox" class="mt-0.5 accent-indigo-500" name="scopes" value={scope.ID} checked={scope.ID === 'mail:read'} />
            {scope.Label} <code class="ml-auto text-xs text-zinc-400">{scope.ID}</code>
          </label>
        {/each}
      </fieldset>
      <button class={primary} type="submit" disabled={pending}>Create token</button>
    </form>
  {/if}
  {#each data.APITokens || [] as token}
    <div class={row}>
      <div class="min-w-0 flex-1">
        <p class="font-medium">{token.Label}</p>
        <p class="break-words text-sm text-zinc-400">{token.Scopes}</p>
        <p class="text-sm text-zinc-400">
          {hasDate(token.RevokedAt) ? 'Revoked · ' : !token.Live ? 'Expired · ' : ''}
          Created {dateLabel(token.CreatedAt)} · Last used {dateLabel(token.LastUsedAt)}
          {#if hasDate(token.ExpiresAt)} · Expires {dateLabel(token.ExpiresAt)}{/if}
        </p>
      </div>
      {#if !hasDate(token.RevokedAt)}
        <button class={button} type="button" disabled={pending} onclick={() => confirm('Revoke ' + token.Label + '?') && run('/settings/api/' + token.ID + '/revoke', {})}>Revoke</button>
      {/if}
    </div>
  {:else}
    <EmptyState compact icon="tag" title="No API tokens" />
  {/each}
{:else if data.Endpoint}
  <a class={button} href={base}>Back to webhooks</a>
  <div class={card}>
    <h3 class="break-all font-medium">{data.Endpoint.URL}</h3>
    {@render stats(data.Stats)}
  </div>
  <form class="grid items-end gap-3 sm:grid-cols-[1fr_1fr_auto]" onsubmit={filterDeliveries}>
    <Field label="Status" name="status" value={data.Filter.Status}
      options={options([['', 'All statuses'], ...data.Statuses.map((status) => [status, status])])} />
    <Field label="Event" name="event" value={data.Filter.Event}
      options={[{ ID: '', Label: 'All events' }, ...data.WebhookEvents.map((event) => ({ ID: event.ID, Label: event.ID }))]} />
    <button class={button} type="submit">Filter</button>
  </form>
  {#each data.Deliveries || [] as item (item.ID)}
    {@render delivery(item, data.Endpoint.ID, true)}
  {:else}
    <EmptyState compact icon="queue-list" title="No matching deliveries" description="Try a different status or event filter." />
  {/each}
  <nav class="flex items-center justify-between gap-2" aria-label="Delivery pages">
    {#if data.PrevURL}<a class={button} href={data.PrevURL}>Previous</a>{/if}
    <span class="text-sm text-zinc-400">Page {data.PageNo} of {Math.max(data.Pages, 1)} · {data.Total} deliveries</span>
    {#if data.NextURL}<a class={button} href={data.NextURL}>Next</a>{/if}
  </nav>
{:else}
  {#each data.Webhooks || [] as endpoint (endpoint.ID)}
    {let path = $derived(base + '/' + endpoint.ID)}
    <section class={card}>
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="min-w-0 flex-1">
          <h3 class="break-all font-medium">{endpoint.URL}</h3>
          <p class="text-sm text-zinc-400">{endpoint.Active ? 'Active' : hasDate(endpoint.AutoDisabledAt) ? 'Auto-paused' : 'Paused'} · {endpoint.Events || 'No events selected'}</p>
        </div>
        <a class={button} href={path + '/deliveries'}>Delivery log</a>
      </div>
      {@render stats(endpoint.Stats)}
      <div class="flex flex-wrap gap-2">
        <button type="button" class={button} disabled={pending} onclick={() => run(path + (endpoint.Active ? '/pause' : '/enable'), {})}>{endpoint.Active ? 'Pause' : 'Enable'}</button>
        <button type="button" class={button} aria-expanded={rotated === endpoint.ID} onclick={() => rotated = rotated === endpoint.ID ? null : endpoint.ID}>Change signing secret</button>
        <button type="button" class={button} disabled={pending} onclick={() => confirm('Delete this webhook and its delivery history?') && run(path + '/delete', {})}>Delete</button>
      </div>
      {#if rotated === endpoint.ID}
        <form class="space-y-2" onsubmit={async (e) => { if (await submit(e, path + '/secret')) rotated = null }}>
          <Field label="Signing secret" type="password" name="secret" placeholder="Leave blank to generate a secret" />
          <button type="submit" class={primary} disabled={pending}>Update secret</button>
        </form>
      {/if}
      {#if endpoint.Deliveries?.length}
        <details>
          <summary class="cursor-pointer text-sm text-zinc-300">Recent deliveries</summary>
          <div class="mt-2 space-y-2">
            {#each endpoint.Deliveries as item (item.ID)}{@render delivery(item, endpoint.ID, false)}{/each}
          </div>
        </details>
      {/if}
    </section>
  {:else}
    <EmptyState compact icon="link" title="No webhook endpoints" description="Add an endpoint to receive updates from mimux." />
  {/each}

  <form class={card} onsubmit={(e) => submit(e, base)}>
    <h3 class="font-medium">Add endpoint</h3>
    <Field label="Endpoint URL" type="url" name="url" required placeholder="https://" />
    <Field label="Signing secret" type="password" name="secret" placeholder="Leave blank to generate a secret" />
    <fieldset class="space-y-2">
      <legend class="mb-2 text-sm font-medium">Events</legend>
      {#each data.WebhookEvents as event}
        <label class="flex items-start gap-2 text-sm text-zinc-300">
          <input type="checkbox" class="mt-0.5 accent-indigo-500" name="events" value={event.ID} checked={event.ID === 'message.received'} />
          {event.Label}
        </label>
      {/each}
    </fieldset>
    <button class={primary} type="submit" disabled={pending}>Add webhook</button>
  </form>
  <form class={card} onsubmit={(e) => submit(e, '/settings')}>
    <input type="hidden" name="section" value="webhooks" />
    <Field label="External change burst limit" type="number" min="0" name="external_burst_limit" value={data.ExternalBurstLimit}
      help="Prevent large catch-up syncs from sending a burst of message-updated webhooks. Set 0 to disable the limit." />
    <button class={primary} type="submit" disabled={pending}>Save limit</button>
  </form>
{/if}
