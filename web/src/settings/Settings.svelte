<script>
  import { tick, untrack } from 'svelte'
  import { api, navigate, post, reloadApp, toast } from '../api.js'
  import Appearance from './Appearance.svelte'
  import Preferences from './Preferences.svelte'
  import Notifications from './Notifications.svelte'
  import Integrations from './Integrations.svelte'
  import Accounts from './Accounts.svelte'
  import CalendarSettings from './CalendarSettings.svelte'
  import PeopleSettings from './PeopleSettings.svelte'
  import Snippets from './Snippets.svelte'
  import Automation from './Automation.svelte'
  import Field from './Field.svelte'
  import { button, card, errorClass, formParams, link, primary } from './ui.js'

  let { url, app } = $props()
  let data = $state(null)
  let loadedURL = $state('')
  let error = $state('')
  let pending = $state(false)
  let secret = $state('')
  let feedback = $state('')
  let sections = $state([])
  let panel = $state()
  let revision = $state(0)
  let requested = $derived(url === '/settings' ? '/settings/appearance' : url)
  let current = $derived(requested.split(/[/?]/)[2])
  let pro = $derived(data?.Pro || app?.Pro)
  const sectionsWithSave = new Set(['appearance', 'reading', 'composing', 'keybindings', 'quick-actions', 'notifications', 'syncing', 'search', 'integrations'])
  const settingsFormID = $props.id()
  const showSave = $derived(loadedURL === requested && sectionsWithSave.has(data?.Section))

  $effect(() => {
    const target = requested
    revision
    const routeChanged = untrack(() => loadedURL !== target)
    const controller = new AbortController()
    api(target, { signal: controller.signal }).then(async (result) => {
      if (controller.signal.aborted) return
      data = result
      sections = result.Sections
      loadedURL = target
      if (routeChanged && panel) {
        await tick()
        panel.scrollTop = 0
      }
    }).catch((failure) => {
      if (controller.signal.aborted) return
      loadedURL = target
      data = null
      error = failure.message
    })
    return () => controller.abort()
  })

  $effect(() => {
    if (current) {
      secret = ''
      feedback = ''
      error = ''
    }
  })

  async function run(path, fields) {
    if (pending) return false
    const startedOn = requested
    pending = true
    error = ''
    feedback = ''
    const form = fields instanceof HTMLFormElement ? fields : null
    const body = form ? (form.querySelector('input[type="file"]') ? new FormData(form) : formParams(form)) : fields
    try {
      const result = await post(path, body)
      if (requested !== startedOn) return true
      if (result?.Error) {
        error = result.Error
        if (result.URL && result.URL !== requested) {
          navigate(result.URL, true)
        }
        return false
      }
      if (result?.NewSecret) secret = result.NewSecret
      if (result?.Notice) feedback = result.Notice
      if (typeof result === 'string') feedback = result
      if (result?.URL && result.URL !== requested) {
        navigate(result.URL, true)
      } else {
        revision++
      }
      if (path === '/settings' || path === '/settings/import' || path.startsWith('/settings/accounts')) reloadApp()
      if (path === '/settings') toast('Settings saved.')
      if (form && ['/settings/api', '/settings/webhooks', '/settings/licence', '/settings/import'].includes(path)) form.reset()
      return true
    } catch (failure) {
      if (requested === startedOn) error = failure.message
      return false
    } finally {
      pending = false
    }
  }

  function submit(e, path) {
    e.preventDefault()
    return run(path, e.currentTarget)
  }
</script>

<div class="mx-auto flex min-h-0 min-w-0 flex-1 flex-col md:flex-row md:max-w-5xl">
  <nav class="shrink-0 overflow-auto border-b border-zinc-800 md:w-49 md:border-r md:border-b-0 md:py-4" aria-label="Settings sections">
    <ul class="flex max-w-full gap-1 px-2 py-2 md:flex-col md:px-3 md:py-0">
      {#each sections || [] as section (section.ID)}
        <li class="shrink-0">
          <a href={'/settings/' + section.ID} aria-current={current === section.ID ? 'page' : undefined}
            class={'flex items-center gap-2 whitespace-nowrap rounded-md px-3 py-1.5 text-sm font-medium hover:bg-zinc-800 ' +
              (current === section.ID ? 'bg-indigo-500/15 text-indigo-300' : 'text-zinc-400 hover:text-zinc-100')}>
            {section.Label}
            {#if section.Pro && !pro?.Active}<span class="text-xs text-amber-300">Pro</span>{/if}
          </a>
        </li>
      {/each}
    </ul>
  </nav>

  <div class="flex min-h-0 min-w-0 flex-1 flex-col">
    <div class="min-h-0 flex-1 overflow-y-auto" bind:this={panel}>
      <div class="mx-auto max-w-3xl space-y-4 p-4 sm:p-6">
        {#if error}<p class={errorClass} role="alert">{error}</p>{/if}
        {#if feedback}<p class="rounded-md border border-emerald-500/20 bg-emerald-500/10 px-3 py-2 text-sm text-emerald-300" role="status">{feedback}</p>{/if}
        {#if !data || loadedURL !== requested}
          {#if !error || loadedURL !== requested}<p class="text-sm text-zinc-400" role="status">Loading settings…</p>{/if}
        {:else}
          <h1 class="text-xl font-semibold text-zinc-100">{data.Endpoint ? 'Webhook deliveries' : data.Page.Label}</h1>
          {#if data.Page.Pro && !pro?.Active}
            <div class="rounded-lg border border-amber-500/20 bg-amber-500/10 px-3 py-2 text-sm text-amber-200">
              <p>{data.Section === 'webhooks' ? 'Webhook configuration is saved. Delivery requires mimux Pro.'
                : data.Section === 'licence' ? 'A saved licence takes effect when you switch to a Pro build, such as ghcr.io/mattmezza/mimux:pro.'
                : 'API tokens are used by the mimux Pro API, MCP server, and terminal client.'}</p>
              <a class="underline" href={pro?.BuyURL} target="_blank" rel="noopener noreferrer">Get mimux Pro</a>
              <a class="ml-3 underline" href={'mailto:' + pro?.Contact}>Contact support</a>
            </div>
          {/if}

          {#key current}
            {#if showSave}
              <form id={settingsFormID} class="space-y-4" onsubmit={(e) => submit(e, '/settings')}>
                <input type="hidden" name="section" value={data.Section} />
                {#if data.Section === 'appearance'}<Appearance {data} />
                {:else if data.Section === 'notifications'}<Notifications {data} />
                {:else if data.Section === 'integrations'}<Integrations {data} />
                {:else}<Preferences {data} />{/if}
              </form>
            {:else if data.Section === 'accounts'}
              <Accounts {data} {run} {pending} />
            {:else if data.Section === 'calendar'}
              <CalendarSettings {data} {run} {pending} />
            {:else if data.Section === 'people'}
              <PeopleSettings {data} {run} {pending} />
            {:else if data.Section === 'signatures' || data.Section === 'templates'}
              <Snippets {data} {run} {pending} />
            {:else if data.Section === 'api' || data.Section === 'webhooks'}
              <Automation {data} {run} {pending} {secret} />
            {:else if data.Section === 'backup'}
              <section class={card}>
                <h2 class="font-medium">Export configuration</h2>
                <p class="text-sm text-zinc-400">Export accounts, settings, filters, signatures, templates, and supported calendar and address book data. The JSON file contains credentials. Keep it private.</p>
                <a class={button} download href="/settings/export">Download configuration</a>
              </section>
              <form class={card} onsubmit={(e) => submit(e, '/settings/import')}>
                <h2 class="font-medium">Restore configuration</h2>
                <p class="text-sm text-zinc-400">Import a mimux configuration export to restore its accounts and settings.</p>
                <Field label="Configuration file" type="file" name="file" required placeholder=".json,application/json" />
                <button type="submit" class={primary} disabled={pending}>{pending ? 'Importing…' : 'Import configuration'}</button>
              </form>
            {:else if data.Section === 'licence'}
              <section class={card}>
                {#if data.Licence.FromEnv}
                  <p class="text-sm">The active key is configured through <code>MIMUX_LICENCE_KEY</code>.</p>
                {:else if data.Licence.Key}
                  <p class="break-words text-sm">Saved key <code>{data.Licence.Key}</code></p>
                {:else}
                  <p class="text-sm text-zinc-400">No licence key is saved.</p>
                {/if}
                {#if data.Licence.Status}<p class="text-sm">{data.Licence.Status}</p>
                {:else if data.Licence.Key && pro?.Active}<p class="text-sm text-zinc-400">Validation can take up to a minute.</p>{/if}
                <div class="flex flex-wrap gap-3">
                  <a class={link} href={pro?.BuyURL} target="_blank" rel="noopener noreferrer">Buy a licence</a>
                  <a class={link} href={'mailto:' + pro?.Contact}>Contact support</a>
                </div>
              </section>
              <form class={card} onsubmit={(e) => submit(e, '/settings/licence')}>
                <Field label="Licence key" name="licence_key" type="password" required autocomplete="off" />
                <div class="flex flex-wrap gap-2">
                  <button class={primary} type="submit" disabled={pending}>Save licence key</button>
                  {#if data.Licence.Key}
                    <button class={button} type="button" disabled={pending} onclick={() => confirm('Remove the saved licence key?') && run('/settings/licence/remove', {})}>Remove key</button>
                  {/if}
                </div>
              </form>
            {/if}
          {/key}
        {/if}
      </div>
    </div>
    {#if showSave}
      <footer class="shrink-0 border-t border-zinc-800">
        <div class="mx-auto flex max-w-3xl justify-end px-4 py-3 sm:px-6">
          <button class={primary} type="submit" form={settingsFormID} disabled={pending}>{pending ? 'Saving…' : 'Save settings'}</button>
        </div>
      </footer>
    {/if}
  </div>
</div>
