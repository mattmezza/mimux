<script>
  import Field from './Field.svelte'
  import GoogleExpiry from './GoogleExpiry.svelte'
  import { button, primary } from './ui.js'

  let { base, csrf, connection, redirect, saved = false, compact = false } = $props()
</script>

<form action={base + '/google/start'} method="post" class="space-y-3">
  <input type="hidden" name="csrf_token" value={csrf} />
  {#if connection}<input type="hidden" name={base.endsWith('/people') ? 'connection_id' : 'calendar_id'} value={connection} />{/if}
  {#if !saved}
    <p class="text-sm text-zinc-400">Enable the {base.endsWith('/people') ? 'CardDAV' : 'CalDAV'} API and add this authorized redirect URI to your Google web application OAuth client.</p>
    <GoogleExpiry />
    <code class="block break-all text-xs text-zinc-300">{redirect}</code>
    <div class="grid gap-3 sm:grid-cols-2">
      <Field label="OAuth client ID" name="client_id" required maxlength="512" autocomplete="off" />
      <Field label="OAuth client secret" name="client_secret" type="password" required maxlength="1024" autocomplete="new-password" />
    </div>
  {/if}
  <button type="submit" class={compact ? button : primary}
    aria-label={connection ? 'Reconnect Google ' + (base.endsWith('/people') ? 'Contacts' : 'Calendar') : undefined}>
    {connection ? (compact ? 'Reconnect' : 'Reconnect Google') : 'Continue with Google'}
  </button>
</form>
