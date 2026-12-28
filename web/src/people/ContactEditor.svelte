<script>
  import { navigate, post, toast } from '../api.js'
  import Icon from '../Icon.svelte'
  import Field from '../settings/Field.svelte'
  import { button, errorClass, link, primary, formParams } from '../settings/ui.js'

  let { view, onsaved } = $props()
  let changed = $state(false)
  let working = $state(false)
  let problem = $state('')
  let mode = $derived(view.Mode)
  let c = $derived(view.Contact)
  let title = $derived(mode === 'import' ? 'Import contacts' : mode === 'new' ? 'New contact' : mode === 'delete' ? 'Delete contact' : 'Edit contact')
  let allowed = $derived(mode === 'edit' || mode === 'delete' ? view.ContactBook.writable : !!view.WritableBooks?.length)

  function modal(node) {
    node.showModal()
    return () => node.close()
  }

  function close() {
    if (working) return
    if (!changed || confirm('Discard unsaved contact changes?')) navigate(view.ListURL, true)
  }

  async function save(event) {
    event.preventDefault()
    if (working) return
    working = true
    problem = ''
    const form = event.currentTarget
    const path = mode === 'import' ? view.ImportURL : mode === 'delete' ? view.DeleteURL : view.SaveURL
    try {
      const result = await post(path, mode === 'import' ? new FormData(form) : formParams(form))
      changed = false
      if (result.Notice) toast(result.Notice)
      onsaved(result.URL)
    } catch (error) {
      problem = error.data?.Contacts?.Error || error.message
    } finally {
      working = false
    }
  }

  function leave(event) {
    if (changed) event.preventDefault()
  }
</script>

<svelte:window onbeforeunload={leave} />
<dialog {@attach modal} class="people-dialog" aria-labelledby="people-editor-title" oncancel={(e) => { e.preventDefault(); close() }}>
  <header class="flex shrink-0 items-center justify-between gap-2 border-b border-zinc-800 px-4 py-3">
    <h2 class="font-semibold" id="people-editor-title">{title}</h2>
    <button class={button} type="button" aria-label="Close dialog" disabled={working} onclick={close}><Icon name="x-mark" /></button>
  </header>
  <form class="flex min-h-0 flex-col" onsubmit={save} oninput={() => changed = true}>
    <div class="space-y-3 overflow-y-auto p-4">
      {#if problem}<p class={errorClass} role="alert">{problem}</p>{/if}
      {#if !allowed}
        {#if mode === 'new' || mode === 'import'}
          <p class="text-sm text-zinc-300">Connect a writable CardDAV address book to add contacts.</p>
          <a class={link} href="/settings/people?connect=1">Connect an address book</a>
        {:else}
          <p class="text-sm text-zinc-300">This address book is read-only.</p>
        {/if}
      {:else if mode === 'delete'}
        <input type="hidden" name="revision" value={c.revision} />
        <p class="text-sm text-zinc-300">Delete {view.DisplayName} from {view.ContactBook.name}?</p>
      {:else}
        {#if mode === 'edit'}
          <input type="hidden" name="book_id" value={c.book_id} />
          <input type="hidden" name="revision" value={c.revision} />
          <p class="text-sm text-zinc-400">{view.ContactBook.name}</p>
        {:else}
          <Field label="Address book" name="book_id" value={c.book_id || view.WritableBooks[0].id} required
            options={view.WritableBooks.map((book) => ({ ID: book.id, Label: book.name }))} />
        {/if}
        {#if mode === 'import'}
          <Field label="vCard file" type="file" name="vcard" required placeholder=".vcf,text/vcard,text/x-vcard" />
        {:else}
          <div class="grid gap-3 sm:grid-cols-2">
            <Field label="First name" name="given_name" value={c.given_name} maxlength="240" autocomplete="off" />
            <Field label="Last name" name="family_name" value={c.family_name} maxlength="240" autocomplete="off" />
          </div>
          <Field label="Display name" name="name" value={c.name} maxlength="240" autocomplete="off" />
          <Field label="Email addresses" name="emails" type="textarea" rows={2} value={c.emails?.join('\n')} maxlength="13000" placeholder="One address per line" />
          <Field label="Phone numbers" name="phones" type="textarea" rows={2} value={c.phones?.join('\n')} maxlength="13000" placeholder="One number per line" />
          <details open={!!(c.organization || c.title || c.nickname || c.website || c.birthday || c.address || c.note)}>
            <summary class="cursor-pointer text-sm font-medium">More fields</summary>
            <div class="mt-3 grid gap-3 sm:grid-cols-2">
              <Field label="Organization" name="organization" value={c.organization} maxlength="240" />
              <Field label="Job title" name="title" value={c.title} maxlength="240" />
              <Field label="Nickname" name="nickname" value={c.nickname} maxlength="240" />
              <Field label="Birthday" name="birthday" value={c.birthday} maxlength="40" placeholder="YYYY-MM-DD" />
              <Field label="Website" name="website" type="url" value={c.website} maxlength="2000" />
              <Field label="Address" name="address" type="textarea" rows={2} value={c.address} maxlength="16000" />
            </div>
            <div class="mt-3"><Field label="Notes" name="note" type="textarea" rows={3} value={c.note} maxlength="16000" /></div>
          </details>
        {/if}
      {/if}
    </div>
    <footer class="flex shrink-0 justify-end gap-2 border-t border-zinc-800 px-4 py-3">
      <button class={button} type="button" disabled={working} onclick={close}>Cancel</button>
      {#if allowed}
        <button class={mode === 'delete' ? primary + ' bg-red-700 hover:bg-red-600' : primary}
          type="submit" disabled={working}>{working ? 'Working…' : mode === 'import' ? 'Import contacts' : mode === 'delete' ? 'Delete contact' : 'Save contact'}</button>
      {/if}
    </footer>
  </form>
</dialog>
