<script>
  import Field from './Field.svelte'
  import GoogleConnect from './GoogleConnect.svelte'
  import { button, card, dateLabel, errorClass, link, options, primary, row } from './ui.js'

  let { data, run, pending } = $props()
  let view = $derived(data.CalendarSettings)
  let management = $derived(view.Management)
  let selected = $derived(management.Selected)
  let selectedPath = $derived('/' + selected?.id)
  const base = '/settings/calendar'
  let writable = $derived((view.Writable || []).map((item) => ({ ID: item.id, Label: item.name })))
  let senders = $derived((view.Identities || []).map((item) => ({ ID: item.Address, Label: item.Address + (item.Label ? ' · ' + item.Label : '') })))
  let palette = $derived([{ ID: 0, Label: 'Automatic' }, ...(management.Colors || []).map((item) => ({ ID: item.Value, Label: item.Name }))])
  let personalAgenda = $state(false)

  $effect(() => personalAgenda = view.Email.Agenda.selected_only || false)

  function submit(e, page) {
    e.preventDefault()
    return run(base + page, e.currentTarget)
  }
</script>

{#if view.Error}<p class={errorClass} role="alert">{view.Error}</p>{/if}
{#if view.Notice}<p class="text-sm text-emerald-300" role="status">{view.Notice}</p>{/if}
<section class={card}>
  <div class="flex flex-wrap items-center justify-between gap-2">
    <h3 class="font-medium">Calendars</h3>
    <div class="flex flex-wrap gap-2">
      {#if management.Targets?.length || management.CreateLinks?.length}<a class={button} href={base + '?create=1'}>Create calendar</a>{/if}
      <a class={primary} href={base + '?connect=1'}>Connect calendar</a>
    </div>
  </div>
  {#each view.Groups || [] as group}
    {#if !group.HideLabel}<h4 class="text-xs font-medium text-zinc-400">{group.Label}</h4>{/if}
    {#each group.Sources || [] as item (item.id)}
      <div class={row}>
        <div class="min-w-0 flex-1">
          <div class="break-words text-sm font-medium">{item.name}</div>
          <div class="text-xs text-zinc-400">{item.kind === 'local' ? 'Local' : item.kind === 'ics' ? 'Subscription' : item.writable ? 'Writable' : 'Read-only'}</div>
        </div>
        <a class={button} href={selected?.id === item.id ? base : base + '?manage=' + item.id}
          aria-expanded={selected?.id === item.id}>{selected?.id === item.id ? 'Done' : 'Manage'}</a>
      </div>
    {/each}
  {/each}
</section>

{#if selected}
  <section class={card}>
    <h3 class="font-medium">Manage {selected.name}</h3>
    {#if selected.kind === 'local'}
      <a class={button} download href={base + selectedPath + '/export'}>Export calendar (.ics)</a>
    {:else}
      <p class="text-sm text-zinc-400">{view.SelectedGoogle ? 'Google Calendar' : selected.kind === 'ics' ? 'iCalendar subscription' : 'CalDAV'} · {dateLabel(selected.last_synced)}</p>
      {#if selected.sync_error}<p class="text-sm text-red-300">{selected.sync_error}</p>{/if}
      <div class="flex gap-2">
        {#if view.SelectedGoogle}<GoogleConnect {base} csrf={data.CSRF} connection={selected.id} saved />{/if}
        <button type="button" class={button} disabled={pending} onclick={() => run(base + selectedPath + '/sync', {})}>Sync now</button>
      </div>
    {/if}
    {#if management.Permissions.Rename}
      <form class="grid items-end gap-2 sm:grid-cols-[1fr_auto]" onsubmit={(e) => submit(e, selectedPath + '/rename')}>
        <Field label="Name" name="name" value={selected.name} maxlength="120" required />
        <button class={button} type="submit" disabled={pending}>Rename</button>
      </form>
    {/if}
    <form class="grid items-end gap-2 sm:grid-cols-[1fr_auto]" onsubmit={(e) => submit(e, selectedPath + '/color')}>
      <Field label="Color" name="color" value={selected.palette_color || 0} options={palette} />
      <button class={button} type="submit" disabled={pending}>Save color</button>
    </form>
    {#if selected.kind === 'caldav'}
      <details>
        <summary class="cursor-pointer text-sm">Sharing</summary>
        {#if management.Permissions.Share}
          <form class="mt-2 space-y-3" onsubmit={(e) => submit(e, selectedPath + '/share')}>
            <div class="grid gap-3 sm:grid-cols-2">
              <Field label="Email address" name="address" type="email" required maxlength="320" />
              <Field label="Access" name="access" value="read" options={options([['read','Can view'],['read-write','Can edit'],['no-access','Remove access']])} />
            </div>
            <button type="submit" class={button} disabled={pending}>Save access</button>
          </form>
        {:else if management.Provider.URL}
          <a class={link} href={management.Provider.URL} target="_blank" rel="noopener noreferrer">Open {management.Provider.Label} sharing settings</a>
        {:else}
          <p class="mt-2 text-sm text-zinc-400">Manage sharing with your calendar provider.</p>
        {/if}
      </details>
    {/if}
    {#if data.Pro.Active}
      <div class="flex items-center justify-between gap-2">
        <p class="text-sm text-zinc-400">Pro access · {selected.automation ? 'On' : 'Off'}</p>
        <button type="button" class={button} disabled={pending} onclick={() => run(base + selectedPath + '/automation', { automation: selected.automation ? 0 : 1 })}>
          {selected.automation ? 'Turn off access' : 'Allow access'}
        </button>
      </div>
    {/if}
    {#if selected.kind !== 'local'}
      <button type="button" class={button} disabled={pending} onclick={() => confirm('Disconnect ' + selected.name + ' and remove its synced events from this app?') && run(base + selectedPath + '/disconnect', { confirm: 1 })}>Disconnect</button>
    {/if}
  </section>
{/if}

{#if view.Create}
  <section class={card}>
    <div class="flex items-center justify-between gap-2">
      <h3 class="font-medium">Create calendar</h3>
      <a class={button} href={base}>Cancel</a>
    </div>
    {#if management.Targets?.length}
      <form class="space-y-3" onsubmit={(e) => submit(e, '/create')}>
        <input type="hidden" name="key" value={management.CreateKey} />
        <Field label="Calendar name" name="name" maxlength="120" required />
        <Field label="Account" name="target" value={management.Targets[0].ID} options={management.Targets} />
        <Field label="Color" name="color" value={0} options={palette} />
        <button class={primary} type="submit" disabled={pending}>Create calendar</button>
      </form>
    {/if}
    {#each management.CreateLinks || [] as item}
      <a class={link} href={item.URL} target="_blank" rel="noopener noreferrer">Create in {item.Label}</a>
    {/each}
  </section>
{/if}
{#if view.Ticket}
  <form class={card} onsubmit={(e) => submit(e, '/connect')}>
    <input type="hidden" name="setup" value={view.Ticket} />
    <h3 class="font-medium">Choose calendars</h3>
    {#each view.Candidates as item}
      <label class="flex items-center gap-2 text-sm"><input type="checkbox" class="accent-indigo-500" name="calendar" value={item.Path}
        checked={view.Candidates.length === 1} />{item.Name}{item.Writable ? '' : ' · Read-only'}</label>
    {/each}
    <div class="flex gap-2">
      <button class={primary} type="submit" disabled={pending}>Connect selected calendars</button>
      <button class={button} type="button" disabled={pending} onclick={() => run(base + '/connect', { setup: view.Ticket, cancel: 1 })}>Cancel</button>
    </div>
  </form>
{:else if view.Connect || view.GoogleConnect}
  <section class={card}>
    <div class="flex items-center justify-between gap-2">
      <h3 class="font-medium">Connect a calendar</h3>
      <a class={button} href={base}>Cancel</a>
    </div>
    {#if view.GoogleConnect}
      <GoogleConnect {base} csrf={data.CSRF} redirect={view.GoogleRedirectURL} />
    {:else}
      {#if view.MailAccounts?.length}
        <form class="space-y-3" onsubmit={(e) => submit(e, '/discover-mail')}>
          <Field label="Use a Mail account" name="mail_account" required
            options={[{ ID: '', Label: 'Choose an account' }, ...view.MailAccounts.map((item) => ({ ID: item.Name, Label: item.Label + ' · ' + item.Address }))]} />
          <button class={button} type="submit" disabled={pending}>Find calendars</button>
        </form>
      {/if}
      <a class={button} href={base + '?connect=1&google=1'}>Connect Google Calendar</a>
      <details open={view.ManualDiscovery}>
        <summary class="cursor-pointer text-sm">Connect manually</summary>
        <form class="mt-3 space-y-3" onsubmit={(e) => submit(e, '/discover')}>
          <div class="grid gap-3 sm:grid-cols-2">
            <Field label="Connection type" name="kind" value="caldav" options={options([['caldav', 'CalDAV'], ['ics', 'iCalendar subscription']])} />
            <Field label="Display name" name="name" maxlength="120" />
          </div>
          <Field label="Calendar URL" name="url" type="url" maxlength="2048" placeholder="https://" required />
          <div class="grid gap-3 sm:grid-cols-2">
            <Field label="Username" name="username" maxlength="320" autocomplete="username" />
            <Field label="Password" name="password" maxlength="1024" type="password" autocomplete="new-password" />
          </div>
          <button class={primary} type="submit" disabled={pending}>Find calendars</button>
        </form>
      </details>
    {/if}
  </section>
{/if}

<form class={card} onsubmit={(e) => submit(e, '/event-defaults')}>
  <h3 class="font-medium">New event defaults</h3>
  <div class="grid gap-3 sm:grid-cols-2">
    <Field label="Calendar" name="calendar" value={view.EventDefaults.calendar_id} options={writable} disabled={!writable.length} />
    <Field label="Sending identity" name="identity" value={view.EventDefaults.identity} options={senders} disabled={!senders.length} />
  </div>
  <button class={primary} type="submit" disabled={pending}>Save defaults</button>
</form>
{#if view.Defaults?.length && writable.length}
  <details class={card}>
    <summary class="cursor-pointer font-medium">Invitation defaults by mailbox</summary>
    {#each view.Defaults as mailbox}
      <form class="grid items-end gap-2 sm:grid-cols-[1fr_auto]" onsubmit={(e) => submit(e, '/defaults')}>
        <input type="hidden" name="account" value={mailbox.Name} />
        <Field label={mailbox.Address} name="calendar_id" value={mailbox.CalendarID} options={writable} />
        <button class={button} type="submit" disabled={pending}>Save</button>
      </form>
    {/each}
  </details>
{/if}

<datalist id="calendar-settings-zones">
  {#each view.Email.Zones || [] as zone}<option value={zone}></option>{/each}
</datalist>
{#snippet clockFields(clock)}
  <div class="grid gap-3 sm:grid-cols-2">
    <Field label="Time" type="time" name="time" value={clock.time} />
    <Field label="Time zone" name="timezone" value={clock.timezone} list="calendar-settings-zones" placeholder={'Default · ' + view.Email.DefaultZone} />
  </div>
{/snippet}
<form class={card} onsubmit={(e) => submit(e, '/reminder-clock')}>
  <h3 class="font-medium">All-day event reminders</h3>
  {@render clockFields(view.Email.Reminder)}
  <button class={primary} type="submit" disabled={pending}>Save reminder time</button>
</form>
<form class={card} onsubmit={(e) => submit(e, '/daily-agenda')}>
  <input type="hidden" name="delivery_channels" value="1" />
  <h3 class="font-medium">Daily agenda</h3>
  <Field label="Send a daily agenda" type="checkbox" name="enabled" value={view.Email.Agenda.enabled} />
  <div class="flex gap-5">
    <Field label="Email" type="checkbox" name="email" value={!view.Email.Agenda.no_email} />
    <Field label="Push" type="checkbox" name="push" value={view.Email.Agenda.push} />
  </div>
  {#if !view.Email.PushReady}<p class="text-sm text-zinc-400">Register a device in <a class={link} href="/settings/notifications">Notifications</a> for push delivery.</p>{/if}
  {@render clockFields(view.Email.Agenda)}
  <Field label="Send from" name="sender" value={view.Email.Agenda.sender} options={[{ ID: '', Label: 'Default sender' }, ...senders]} />
  <Field label="Recipient" name="recipient" value={view.Email.Agenda.recipient} placeholder={view.Email.MainAddress || 'Main email address'} />
  <Field label="Include" name="scope" value={personalAgenda ? 'selected' : 'all'}
    options={options([['all', 'All calendars'], ['selected', 'Selected calendars']])} onchange={(e) => personalAgenda = e.currentTarget.value === 'selected'} />
  <div class={['space-y-2', { hidden: !personalAgenda }]}>
    {#each view.Email.Calendars || [] as item}
      <label class="flex items-center gap-2 text-sm"><input type="checkbox" name="calendar" value={item.ID} checked={item.Selected} class="accent-indigo-500" />{item.Name}</label>
    {/each}
  </div>
  <button class={primary} type="submit" disabled={pending}>Save agenda</button>
</form>
