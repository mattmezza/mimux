<script>
  import EmptyState from '../EmptyState.svelte'
  import Field from './Field.svelte'
  import GoogleConnect from './GoogleConnect.svelte'
  import { button, card, dateLabel, errorClass, link, options, primary, row } from './ui.js'

  let { data, run, pending } = $props()
  let view = $derived(data.ContactSettings)
  let base = '/settings/people'

  function submit(e, page) {
    e.preventDefault()
    return run(base + page, e.currentTarget)
  }
</script>

{#if view.Error}<p class={errorClass} role="alert">{view.Error}</p>{/if}
{#if view.Notice}<p class="text-sm text-emerald-300" role="status">{view.Notice}</p>{/if}

{#snippet automation(book, connection)}
  {#if data.Pro.Active}
    <div class="flex flex-wrap items-center justify-between gap-2">
      <span class="text-sm text-zinc-400">Pro access · {book.automation ? 'On' : 'Off'}</span>
      <button class={button} type="button" disabled={pending}
        onclick={() => run(base + '/books/' + book.id + '/automation', { connection, automation: book.automation ? 0 : 1 })}>
        {book.automation ? 'Turn off access' : 'Allow access'}
      </button>
    </div>
  {/if}
{/snippet}

<section class={card}>
  <h3 class="font-medium">Local address books</h3>
  {#each view.Books || [] as book (book.id)}
    <div class={row}>
      <span class="text-sm">{book.name}</span>
      <a class={button} href={view.ManageBook === book.id ? base : base + '?book=' + book.id}
        aria-expanded={view.ManageBook === book.id}>{view.ManageBook === book.id ? 'Done' : 'Manage'}</a>
    </div>
    {#if view.ManageBook === book.id}
      <a class={button} download href={base + '/books/' + book.id + '/export'}>Export address book (.vcf)</a>
      {@render automation(book)}
    {/if}
  {/each}
</section>
<section class={card}>
  <div class="flex flex-wrap items-center justify-between gap-2">
    <h3 class="font-medium">Connected address books</h3>
    <a class={primary} href={base + '?connect=1'}>Connect address books</a>
  </div>
  {#each view.Connections || [] as connection (connection.ID)}
    {let open = $derived(connection.ID === view.ManageConnection)}
    {let path = $derived(base + '/connections/' + connection.ID)}
    <div class={row}>
      <div class="min-w-0 flex-1">
        <p class="break-words text-sm font-medium">{connection.Name}</p>
        <p class="text-xs text-zinc-400">{connection.Google ? 'Google Contacts' : 'CardDAV'} · {connection.Books?.length || 0} address {(connection.Books?.length || 0) === 1 ? 'book' : 'books'} · {connection.State}</p>
      </div>
      {#if connection.Google && !connection.GoogleSetup}
        <GoogleConnect {base} csrf={data.CSRF} connection={connection.ID} saved compact />
      {/if}
      <a class={button} href={open ? base : base + '?connection=' + connection.ID} aria-expanded={open}>{open ? 'Done' : 'Manage'}</a>
    </div>
    {#if open}
      <div class="space-y-3 border-l border-zinc-700 pl-3">
        <p class="break-words text-sm text-zinc-400">{connection.Server} · {connection.Login} · {dateLabel(connection.LastSynced)}</p>
        <button type="button" class={button} disabled={pending} onclick={() => run(path + '/sync', {})}>Sync now</button>
        {#if connection.GoogleSetup}
          <GoogleConnect {base} csrf={data.CSRF} connection={connection.ID} redirect={view.GoogleRedirectURL} saved={connection.SavedClient} />
        {:else if connection.Google}
          <details>
            <summary class="cursor-pointer text-sm">Google OAuth credentials</summary>
            <div class="pt-3"><GoogleConnect {base} csrf={data.CSRF} connection={connection.ID} redirect={view.GoogleRedirectURL} /></div>
          </details>
        {/if}
        {#each connection.Books || [] as book (book.id)}
          <div class={card}>
            <p class="text-sm font-medium">{book.name} · <span class="text-zinc-400">{book.writable ? 'Writable' : 'Read-only'}</span></p>
            {#if book.sync_error}<p class="text-sm text-red-300">{book.sync_error}</p>{/if}
            {@render automation(book, connection.ID)}
          </div>
        {/each}
        <button type="button" class={button} disabled={pending}
          onclick={() => confirm('Disconnect ' + connection.Name + ' and remove its synced contacts from this app?') && run(path + '/disconnect', {})}>Disconnect</button>
      </div>
    {/if}
  {:else}
    {#if !view.Discovery && !view.Connect && !view.GoogleConnect}
      <EmptyState compact icon="address-book" title="No connected address books" description="Connect Google Contacts or a CardDAV account to sync more contacts." />
    {/if}
  {/each}
</section>

{#if view.Discovery}
  <form class={card} onsubmit={(e) => submit(e, '/connect-mail')}>
    <input type="hidden" name="setup" value={view.Discovery.Token} />
    <h3 class="font-medium">Choose address books from {view.Discovery.Name}</h3>
    {#each view.Discovery.Books as book}
      <label class="flex items-center gap-2 text-sm"><input class="accent-indigo-500" type="checkbox" name="book" value={book.Path} checked />{book.Name}{book.Writable ? '' : ' · Read-only'}</label>
    {/each}
    <Field type="checkbox" label="Connect as read-only" name="read_only" />
    <div class="flex gap-2">
      <button class={primary} type="submit" disabled={pending}>Connect selected address books</button>
      <button class={button} type="button" disabled={pending} onclick={() => run(base + '/connect-mail', { setup: view.Discovery.Token, cancel: 1 })}>Cancel</button>
    </div>
  </form>
{:else if view.Connect || view.GoogleConnect && !view.ManageConnection}
  <section class={card}>
    <div class="flex items-center justify-between gap-2">
      <h3 class="font-medium">Connect address books</h3>
      <a class={button} href={base}>Cancel</a>
    </div>
    {#if view.GoogleConnect}
      <GoogleConnect {base} csrf={data.CSRF} redirect={view.GoogleRedirectURL} />
    {:else}
      {#if view.MailAccounts?.length}
        <form class="space-y-3" onsubmit={(e) => submit(e, '/discover-mail')}>
          <Field label="Use a Mail account" name="mail_account" required
            options={[{ ID: '', Label: 'Choose an account' }, ...view.MailAccounts.map((item) => ({ ID: item.Name, Label: item.Label + ' · ' + item.Address }))]} />
          <button type="submit" class={button} disabled={pending}>Find address books</button>
        </form>
      {/if}
      <a class={button} href={base + '?connect=1&google=1'}>Connect Google Contacts</a>
      <details open={view.ConnectError}>
        <summary class="cursor-pointer text-sm">Connect manually</summary>
        <form class="mt-3 space-y-3" onsubmit={(e) => submit(e, '/connect')}>
          <Field label="Connection name" name="connection_name" maxlength="120" required />
          <Field label="CardDAV URL" name="url" type="url" maxlength="4096" required />
          <div class="grid gap-3 sm:grid-cols-2">
            <Field label="Username" name="username" maxlength="512" autocomplete="username" />
            <Field label="Password" name="password" type="password" maxlength="1024" autocomplete="new-password" />
          </div>
          <Field type="checkbox" label="Connect as read-only" name="read_only" />
          <button class={primary} type="submit" disabled={pending}>Connect address book</button>
        </form>
      </details>
    {/if}
  </section>
{/if}

<form class={card} onsubmit={(e) => submit(e, '/display')}>
  <Field label="Contact name format" name="name_format" value={view.NameFormat} help="People are sorted by the displayed name."
    options={options([['saved', 'Display name as saved'], ['first-last', 'First Last'], ['last-first', 'Last First'], ['last-comma-first', 'Last, First']])} />
  <button class={primary} type="submit" disabled={pending}>Save display</button>
</form>
<a class={link} href="/people">Open People</a>
