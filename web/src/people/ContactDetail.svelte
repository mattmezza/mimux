<script>
  import Icon from '../Icon.svelte'
  import { compose, toast } from '../api.js'
  import { button, link } from '../settings/ui.js'
  import Avatar from './Avatar.svelte'

  let { view } = $props()
  let contact = $derived(view.Contact)
  let website = $derived(/^https?:\/\//i.test(contact.website || '') ? contact.website : '')
  let book = $derived(view.BookLabel?.Origin?.Label || view.BookLabel?.Name || view.ContactBook?.name)

  async function copy(value) {
    try {
      await navigator.clipboard.writeText(value)
      toast('Copied to clipboard.')
    } catch (error) {
      toast(error.message)
    }
  }
</script>

<div class="mx-auto max-w-2xl space-y-5 p-4 sm:p-6">
  <div class="flex flex-wrap items-center justify-between gap-2">
    <a class={button + ' md:hidden'} href={view.ListURL}>Back to People</a>
    <div class="ml-auto flex flex-wrap gap-2">
      <a class={button} download href={view.ExportURL}>Export vCard</a>
      {#if view.ContactBook?.writable}
        <a class={button} href={view.EditURL}>Edit</a>
        <a class={button} href={view.DeleteURL}>Delete</a>
      {/if}
    </div>
  </div>
  <div class="flex min-w-0 items-center gap-4">
    <Avatar name={view.DisplayName} url={view.AvatarURL} class="size-16 text-xl" />
    <div class="min-w-0">
      <h1 class="break-words text-xl font-semibold">{view.DisplayName}</h1>
      {#if contact.title || contact.organization}
        <p class="break-words text-sm text-zinc-400">{[contact.title, contact.organization].filter(Boolean).join(' · ')}</p>
      {/if}
      {#if book}<p class="text-sm text-zinc-400">{book}{view.ContactBook?.writable ? '' : ' · Read-only'}</p>{/if}
    </div>
  </div>
  <dl class="space-y-4">
    {#if contact.emails?.length}
      <div>
        <dt class="text-xs font-medium text-zinc-400">Email</dt>
        {#each contact.emails as address}
          <dd class="flex items-center justify-between gap-2 border-b border-zinc-800 py-1">
            <a class={link + ' break-all'} href={'mailto:' + address} onclick={(e) => {
              if (view.AllowCompose && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey) {
                e.preventDefault()
                compose('/compose?mailto=' + encodeURIComponent('mailto:' + address))
              }
            }}>{address}</a>
            <button type="button" class={button} aria-label={'Copy ' + address} title="Copy email address" onclick={() => copy(address)}><Icon name="document-duplicate" /></button>
          </dd>
        {/each}
      </div>
    {/if}
    {#if contact.phones?.length}
      <div>
        <dt class="text-xs font-medium text-zinc-400">Phone</dt>
        {#each contact.phones as phone}
          <dd class="flex items-center justify-between gap-2 border-b border-zinc-800 py-1">
            <a class={link} href={'tel:' + phone}>{phone}</a>
            <button type="button" class={button} aria-label={'Copy ' + phone} title="Copy phone number" onclick={() => copy(phone)}><Icon name="document-duplicate" /></button>
          </dd>
        {/each}
      </div>
    {/if}
    {#if contact.website}
      <div><dt class="text-xs font-medium text-zinc-400">Website</dt><dd class="break-all text-sm">
        {#if website}<a class={link} href={website} target="_blank" rel="noopener noreferrer">{website}</a>{:else}{contact.website}{/if}
      </dd></div>
    {/if}
    {#each [['Nickname', contact.nickname], ['Birthday', contact.birthday], ['Address', contact.address], ['Notes', contact.note]] as [label, value]}
      {#if value}<div><dt class="text-xs font-medium text-zinc-400">{label}</dt><dd class="whitespace-pre-wrap break-words text-sm">{value}</dd></div>{/if}
    {/each}
  </dl>
</div>
