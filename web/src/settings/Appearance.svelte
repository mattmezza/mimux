<script>
  import Field from './Field.svelte'
  import { options } from './ui.js'

  let { data } = $props()
  let accent = $state('')
  let background = $state('')
  let mark = $state('')
  let markOverride = $state('')
  let leaf = $state('')
  let shape = $state('')
  let theme = $state(localStorage.getItem('mimux.theme') || 'system')
  let fontFamily = $state(document.documentElement.dataset.fontFamily || 'inter')
  let fontSize = $state(document.documentElement.dataset.fontSize || 'default')
  let icon = $derived('/icon.svg?' + new URLSearchParams({ bg: background, accent: mark, leaf, shape }))
  $effect(() => {
    const appearance = data.Appearance
    accent = appearance.Accent
    background = appearance.IconBG
    mark = appearance.IconMark
    markOverride = appearance.IconAccent
    leaf = appearance.IconLeaf
    shape = appearance.IconShape
  })

  function selectAccent(id, color) {
    accent = id
    mark = color
    markOverride = ''
  }

  function selectTheme(event) {
    theme = event.currentTarget.value
    if (window.setTheme) {
      window.setTheme(theme)
    } else {
      localStorage.setItem('mimux.theme', theme)
      const resolved = theme === 'system' ? (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light') : theme
      document.documentElement.dataset.theme = resolved
      document.documentElement.style.colorScheme = resolved
    }
  }

  function applyTypography(key, value) {
    document.documentElement.dataset[key] = value
    try { localStorage.setItem('mimux.' + key, value) }
    catch { /* The preference still applies to this page. */ }
  }
</script>

<div class="space-y-2">
  <div class="grid gap-3 sm:grid-cols-3">
    <Field label="App theme" value={theme} options={options([['system', 'System'], ['dark', 'Dark'], ['light', 'Light']])}
      onchange={selectTheme} />
    <Field label="Font family" value={fontFamily} options={options([['inter', 'Inter'], ['geist', 'Geist']])} onchange={(event) => {
      fontFamily = event.currentTarget.value
      applyTypography('fontFamily', fontFamily)
    }} />
    <Field label="Font size" value={fontSize} options={options([['smaller', 'Smaller'], ['default', 'Default'], ['larger', 'Larger'], ['largest', 'Largest']])} onchange={(event) => {
      fontSize = event.currentTarget.value
      applyTypography('fontSize', fontSize)
    }} />
  </div>
  <p class="text-xs text-zinc-400">These preferences apply immediately in this browser.</p>
</div>
<fieldset class="space-y-3 border-t border-zinc-800 pt-4">
  <legend class="pr-3 text-sm font-medium">Accent color</legend>
  <input type="hidden" name="ui_accent" value={accent} />
  <div class="flex flex-wrap items-center gap-3">
    {#each data.Accents as item}
      <button type="button" class={['size-7 rounded-full ring-offset-2 ring-offset-zinc-900', { 'ring-2': accent === item.ID }]}
        style:background-color={item.Steps[3]} aria-label={item.Label}
        aria-pressed={accent === item.ID} title={item.Label} onclick={() => selectAccent(item.ID, item.Steps[3])}></button>
    {/each}
    <Field type="color" label="Custom color" value={accent.startsWith('#') ? accent : '#6366f1'}
      oninput={(event) => selectAccent(event.currentTarget.value, event.currentTarget.value)} />
  </div>
</fieldset>
<fieldset class="space-y-3 border-t border-zinc-800 pt-4">
  <legend class="pr-3 text-sm font-medium">App icon</legend>
  <div class="flex items-center gap-4">
    <img src={icon} width="64" height="64" alt="App icon preview" />
    <img src={icon} width="16" height="16" alt="" />
  </div>
  <input type="hidden" name="icon_bg" value={background} />
  <input type="hidden" name="icon_accent" value={markOverride} />
  <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
    <Field type="color" label="Background" value={background === 'transparent' ? '#18181b' : background}
      disabled={background === 'transparent'} oninput={(event) => background = event.currentTarget.value} />
    <Field type="color" label="Envelope" value={mark}
      oninput={(event) => { mark = event.currentTarget.value; markOverride = mark }} />
    <Field type="color" label="Leaf" name="icon_leaf" value={leaf} oninput={(event) => leaf = event.currentTarget.value} />
    <Field name="icon_shape" label="Corners" value={shape} options={data.IconShapes}
      onchange={(event) => shape = event.currentTarget.value} />
  </div>
  <Field type="checkbox" label="Transparent background" value={background === 'transparent'}
    onchange={(event) => background = event.currentTarget.checked ? 'transparent' : '#18181b'} />
</fieldset>
