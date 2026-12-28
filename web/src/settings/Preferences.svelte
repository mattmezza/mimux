<script>
  import Field from './Field.svelte'
  import { button, card, options } from './ui.js'

  let { data } = $props()
  let p = $derived(data.Prefs ?? {})
  let avatars = $state(true)
  let quote = $state('')
  let language = $state('')
  let dateFormat = $state('')
  let template = $state('')
  let actions = $state([])
  let bindings = $state({})
  let recording = $state('')
  let firstKey = $state('')
  let keyHelp = $state('')
  let handlerStatus = $state('')
  const canRegisterHandler = typeof navigator.registerProtocolHandler === 'function'
  const canUnregisterHandler = typeof navigator.unregisterProtocolHandler === 'function'

  function changeEmailHandler(remove) {
    try {
      if (remove) {
        navigator.unregisterProtocolHandler('mailto', '/compose?mailto=%s')
        handlerStatus = 'Asked the browser to stop opening email links in mimux.'
      } else {
        navigator.registerProtocolHandler('mailto', '/compose?mailto=%s')
        handlerStatus = 'Asked the browser to open email links in mimux. Confirm the request if prompted.'
      }
    } catch (error) {
      handlerStatus = error.message
    }
  }
  let placements = options([['bar', 'Action bar'], ['menu', 'More menu'], ['hidden', 'Hidden']])
  let layouts = options([['fullscreen', 'Full screen'], ['popup', 'Popup'], ['modal', 'Modal']])
  let syncFields = [
    ['sync_interval_min', 'Sync interval (minutes)', 'SyncIntervalMin', 1],
    ['max_per_sync', 'Messages per sync', 'MaxPerSync', 1],
    ['sync_months', 'History to sync (months, 0 for all)', 'SyncMonths', 0],
    ['body_cache', 'Cached inbox bodies (0 to disable)', 'BodyCache', 0],
  ]
  let readingChecks = [
    ['close_on_mark_read', 'Close the message after marking read', 'CloseOnMarkRead'],
    ['show_account_badge', 'Show account badge', 'ShowAccountBadge'],
    ['show_attach_marker', 'Show attachment marker', 'ShowAttachMarker'],
    ['show_list_labels', 'Show labels on message rows', 'ShowListLabels'],
    ['day_separators', 'Group messages by day', 'DaySeparators'],
    ['dark_messages', 'Open message bodies in dark mode', 'DarkMessages'],
    ['remember_msg_theme', 'Remember the theme of each message', 'RememberMsgTheme'],
  ]
  let sample = $derived(language === 'custom'
    ? template.replace('{date}', data.ReplyDates?.find((item) => item.ID === dateFormat)?.Example || '').replace('{sender}', data.ReplySender)
    : data.ReplyLanguages?.find((item) => item.ID === language)?.Example)
  let serialized = $derived(actions.filter((action) => action.place !== 'hidden').map((action) => action.id + '=' + action.place).join(','))

  $effect(() => {
    avatars = p.ShowAvatar
    quote = p.ReplyQuote
    language = p.ReplyAttribution?.language
    dateFormat = p.ReplyAttribution?.date_format
    template = p.ReplyAttribution?.template
    actions = (data.QAEditor || []).map((action) => ({ ...action }))
    bindings = { ...data.Keybindings }
  })

  function moveAction(id, direction) {
    const index = actions.findIndex((item) => item.id === id)
    const target = index + direction
    if (target < 0 || target >= actions.length) return
    const ordered = actions.slice()
    ordered[index] = actions[target]
    ordered[target] = actions[index]
    actions = ordered
  }

  function record(event, action) {
    if (recording !== action.ID) return
    if (event.key === 'Tab') {
      recording = ''
      return
    }
    event.preventDefault()
    event.stopPropagation()
    if (event.key === 'Escape') {
      recording = ''
      keyHelp = ''
      return
    }
    if (event.repeat) return
    if (event.ctrlKey || event.metaKey || event.altKey || [...event.key].length !== 1 || event.key === '+') {
      keyHelp = 'Press a printable key. Browser shortcuts are reserved.'
      return
    }
    const key = event.key === ' ' ? 'Space' : event.key
    if (action.Binding.includes(' ') && !firstKey) {
      firstKey = key
      keyHelp = 'Press the second key.'
      return
    }
    bindings[action.ID] = firstKey ? firstKey + ' ' + key : key
    recording = ''
    keyHelp = ''
  }
</script>

{#if data.Section === 'reading'}
  <div class="grid gap-3 sm:grid-cols-2">
    <Field type="number" label="Mark as read after (seconds)" name="mark_read_delay" min="0" value={p.MarkReadDelay} />
    <Field label="Thread order" name="thread_order" value={p.ThreadOrder} options={options([['oldest', 'Oldest first'], ['newest', 'Newest first']])} />
  </div>
  <div class={card}>
    <h3 class="font-medium">Message list previews</h3>
    <div class="grid gap-4 sm:grid-cols-2">
      <div class="space-y-2">
        <Field type="checkbox" label="Preview on desktop" name="preview_desktop" value={p.PreviewDesktop} />
        <Field type="number" label="Desktop lines" name="preview_desktop_lines" value={p.PreviewDesktopLines} min="1" max="5" />
      </div>
      <div class="space-y-2">
        <Field type="checkbox" label="Preview on mobile" name="preview_mobile" value={p.PreviewMobile} />
        <Field type="number" label="Mobile lines" name="preview_mobile_lines" value={p.PreviewMobileLines} min="1" max="5" />
      </div>
    </div>
  </div>
  <div class={card}>
    <h3 class="font-medium">Sender avatars</h3>
    <Field type="checkbox" label="Show sender avatars" name="show_avatar" value={avatars} onchange={(e) => avatars = e.currentTarget.checked} />
    <Field type="checkbox" label="Use sender domain favicon" name="show_favicon" value={p.ShowFavicon} disabled={!avatars} />
    <Field type="checkbox" label="Hide avatars on mobile" name="hide_avatar_mobile" value={p.HideAvatarMobile} disabled={!avatars} />
    <Field label="Avatar shape" name="avatar_shape" value={p.AvatarShape} options={data.AvatarShapes} disabled={!avatars} />
  </div>
  {#each readingChecks as [name, label, property]}
    <Field type="checkbox" {name} {label} value={p[property]} />
  {/each}
  <div class="grid gap-3 sm:grid-cols-3">
    <Field label="Double-click or double-tap" name="row_double_action" value={p.RowDoubleAction} options={data.RowActions} />
    <Field label="Swipe left" name="swipe_left_action" value={p.SwipeLeftAction} options={data.RowActions} />
    <Field label="Swipe right" name="swipe_right_action" value={p.SwipeRightAction} options={data.RowActions} />
  </div>
{:else if data.Section === 'composing'}
  <Field label="Editor format" name="compose_mode" value={p.ComposeMode} options={options([['plain', 'Plain text'], ['html', 'Rich text'], ['markdown', 'Markdown']])} />
  <div class="grid gap-3 sm:grid-cols-2">
    <Field label="New message layout" name="compose_layout" value={p.ComposeLayout} options={layouts} />
    <Field label="Reply and forward layout" name="reply_layout" value={p.ReplyLayout} options={layouts} />
  </div>
  <Field label="Quote original message when replying" name="reply_quote" value={quote} options={data.ReplyQuotes}
    onchange={(e) => quote = e.currentTarget.value} />
  <div class={{ hidden: quote !== 'lines' }}>
    <Field type="number" label="Lines quoted" name="reply_quote_lines" value={p.ReplyQuoteLines} min="1" max="200" />
  </div>
  <div class={card}>
    <h3 class="font-medium">Reply attribution</h3>
    <Field label="Language" name="reply_attribution_language" value={language}
      options={[...(data.ReplyLanguages || []), { ID: 'custom', Label: 'Custom' }]} onchange={(e) => language = e.currentTarget.value} />
    <div class={['space-y-3', { hidden: language !== 'custom' }]}>
      <Field label="Custom attribution" name="reply_attribution_template" value={template} maxlength={data.ReplyTemplateMax}
        help={'Include {date} and {sender} once each.'} oninput={(e) => template = e.currentTarget.value} />
      <Field label="Date format" name="reply_attribution_date" value={dateFormat} options={data.ReplyDates}
        onchange={(e) => dateFormat = e.currentTarget.value} />
    </div>
    <p class="rounded bg-zinc-800 px-3 py-2 text-sm text-zinc-300">{sample}</p>
  </div>
  <Field label="Undo send delay" name="undo_send_delay" value={p.UndoSendDelay} options={options([[3, '3 seconds'], [5, '5 seconds'], [10, '10 seconds']])} />
  <Field type="checkbox" label="Autosave drafts" name="compose_autosave" value={p.ComposeAutosave} />
  {#if canRegisterHandler}
    <section class={card}>
      <h3 class="font-medium">Email links</h3>
      <p class="text-sm text-zinc-400">Open email links from other sites in mimux with the recipient, subject, and body filled in.</p>
      <div class="flex flex-wrap gap-2">
        <button type="button" class={button} onclick={() => changeEmailHandler(false)}>Use mimux for email links</button>
        {#if canUnregisterHandler}
          <button type="button" class={button} onclick={() => changeEmailHandler(true)}>Stop using mimux</button>
        {/if}
      </div>
      {#if !canUnregisterHandler}
        <p class="text-sm text-zinc-400">To remove mimux, use this browser’s application or link handler settings.</p>
      {/if}
      {#if handlerStatus}<p role="status" class="text-sm text-zinc-300">{handlerStatus}</p>{/if}
    </section>
  {/if}
{:else if data.Section === 'search'}
  <Field label="Default search scope" name="search_scope" value={data.SearchScope}
    options={options([['all', 'All mail'], ['account', 'Current account'], ['folder', 'Current folder']])} />
{:else if data.Section === 'quick-actions'}
  <p class="text-sm text-zinc-400">Choose which actions appear above messages and in the More menu. Use the arrows to change their order.</p>
  <input type="hidden" name="quick_actions" value={serialized} />
  <div class="divide-y divide-zinc-800">
    {#each actions as action, index (action.id)}
      <div class="flex flex-wrap items-center gap-2 py-2">
        <span class="min-w-32 flex-1 text-sm">{action.label}</span>
        <select class="rounded-md border border-zinc-700 bg-zinc-800 px-2 py-1 text-sm" aria-label={action.label + ' placement'} bind:value={action.place}>
          {#each placements as item}<option value={item.ID}>{item.Label}</option>{/each}
        </select>
        <button type="button" class={button} disabled={index === 0} aria-label={'Move ' + action.label + ' up'} onclick={() => moveAction(action.id, -1)}>↑</button>
        <button type="button" class={button} disabled={index === actions.length - 1} aria-label={'Move ' + action.label + ' down'} onclick={() => moveAction(action.id, 1)}>↓</button>
      </div>
    {/each}
  </div>
{:else if data.Section === 'keybindings'}
  <p class="text-sm text-zinc-400">Activate a shortcut, then press its new key or key sequence. Escape cancels recording.</p>
  {#if keyHelp}<p role="status" class="text-sm text-zinc-300">{keyHelp}</p>{/if}
  {#each data.KeybindingActions as action, index}
    {#if !index || action.Category !== data.KeybindingActions[index - 1].Category}
      <h3 class="border-b border-zinc-800 pt-3 pb-2 text-sm font-medium">{action.Category}</h3>
    {/if}
    <div class="flex items-center gap-2">
      <div class="min-w-0 flex-1">
        <div class="text-sm">{action.Label}</div>
        <div class="text-xs text-zinc-400">{action.Description}</div>
      </div>
      <input type="hidden" name={'binding:' + action.ID} value={bindings[action.ID] || ''} />
      <button type="button" class={button + ' min-w-24 font-mono'} aria-label={'Record ' + action.Label}
        aria-pressed={recording === action.ID} onblur={() => recording = ''}
        onclick={() => { recording = action.ID; firstKey = ''; keyHelp = 'Press the new shortcut.' }}
        onkeydown={(e) => record(e, action)}>{recording === action.ID ? (firstKey ? firstKey + ' …' : '…') : bindings[action.ID] || 'Unassigned'}</button>
      {#if ['new_calendar_event', 'new_contact', 'toggle_selection'].includes(action.ID)}
        <button type="button" class={button} aria-label={'Clear ' + action.Label} onclick={() => bindings[action.ID] = ''}>Clear</button>
      {/if}
      <button type="button" class={button} aria-label={'Reset ' + action.Label} onclick={() => bindings[action.ID] = action.Binding}>Reset</button>
    </div>
  {/each}
  <button type="button" class={button} onclick={() => bindings = Object.fromEntries(data.KeybindingActions.map((action) => [action.ID, action.Binding]))}>Reset all to defaults</button>
{:else if data.Section === 'syncing'}
  <p class="text-sm text-zinc-400">{data.MessageCount} messages · {data.DBSize} on disk</p>
  <div class="grid gap-3 sm:grid-cols-2">
    {#each syncFields as [name, label, property, min]}
      <Field type="number" {name} {label} {min} value={p[property]} />
    {/each}
  </div>
  {#snippet workspaceFields(settings, suffix, placeholder)}
    <div class="grid gap-3 sm:grid-cols-2">
      <Field type="number" name={'calendar_sync_interval_min' + suffix} label="Calendar sync interval (minutes)" min="1"
        value={settings?.calendar} {placeholder} />
      <Field type="number" name={'people_sync_interval_min' + suffix} label="People sync interval (minutes)" min="1"
        value={settings?.people} {placeholder} />
    </div>
  {/snippet}
  {@render workspaceFields(data.WorkspaceSyncSettings.default, '', 'Use Mail interval')}
  {#each data.Accounts || [] as account}
    <details class={card}>
      <summary class="cursor-pointer font-medium">{account.Label}</summary>
      <div class="grid gap-3 sm:grid-cols-2">
        {#each syncFields as [name, label, property, min]}
          <Field type="number" name={name + ':' + account.Name} {label} {min}
            value={account[property]} placeholder={p[property]} />
        {/each}
      </div>
      {@render workspaceFields(data.WorkspaceSyncSettings.accounts?.[account.Name], ':' + account.Name, 'Use default interval')}
      <h4 class="text-sm font-medium">Folders synced continuously</h4>
      {#each data.AccountFolders[account.Name] || [] as folder}
        {let inbox = $derived(folder.Name.toLowerCase() === 'inbox')}
        {#if inbox}<input type="hidden" name={'sync_folder:' + account.Name} value={folder.ID} />{/if}
        <label class="flex items-center gap-2 text-sm">
          <input type="checkbox" name={'sync_folder:' + account.Name} value={folder.ID}
            checked={inbox || folder.Sync} disabled={inbox} class="accent-indigo-500" /> {folder.Name}
        </label>
      {:else}
        <p class="text-sm text-zinc-400">Folders appear after the first sync.</p>
      {/each}
    </details>
  {/each}
{/if}
