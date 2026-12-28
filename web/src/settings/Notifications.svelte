<script>
  import EmptyState from '../EmptyState.svelte'
  import { api, post, toast } from '../api.js'
  import Field from './Field.svelte'
  import { button, card, dateLabel, errorClass, link, row } from './ui.js'

  let { data } = $props()
  let active = $state(false)
  let devices = $state([])
  let working = $state(false)
  let error = $state('')
  const secure = window.isSecureContext
  const iOS = /iPad|iPhone|iPod/.test(navigator.userAgent) || navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1
  const installed = navigator.standalone || matchMedia('(display-mode: standalone)').matches
  let supported = typeof PushManager !== 'undefined' && 'serviceWorker' in navigator && typeof Notification !== 'undefined'

  $effect(() => {
    devices = data.PushDevices ?? []
    if (supported) {
      navigator.serviceWorker.getRegistration().then((reg) => reg?.pushManager.getSubscription())
        .then((subscription) => active = !!subscription).catch(() => {})
    }
  })

  function keyBytes(key) {
    const padded = key.padEnd(Math.ceil(key.length / 4) * 4, '=').replaceAll('-', '+').replaceAll('_', '/')
    return Uint8Array.from(atob(padded), (char) => char.charCodeAt(0))
  }

  async function toggleDevice() {
    working = true
    error = ''
    try {
      const registration = await navigator.serviceWorker.getRegistration()
      if (!registration?.active) throw new Error('Push is available once the app’s service worker is active.')
      const current = await registration.pushManager.getSubscription()
      if (current) {
        const result = await post('/push/unsubscribe', { endpoint: current.endpoint })
        devices = result.Devices ?? []
        await current.unsubscribe()
        active = false
      } else {
        const permission = await Notification.requestPermission()
        if (permission !== 'granted') throw new Error('Allow notifications in this browser to enable push.')
        const subscription = await registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(data.VAPIDKey) })
        try {
          const { endpoint, keys } = subscription.toJSON()
          await post('/push/subscribe', { endpoint, ...keys })
          active = true
          devices = (await api('/push/devices')).Devices ?? []
        } catch (e) {
          if (!active) await subscription.unsubscribe()
          throw e
        }
      }
    } catch (e) {
      error = e.message
    } finally {
      working = false
    }
  }

  async function removeDevice(device) {
    working = true
    error = ''
    try {
      const result = await post('/push/unsubscribe', { device_id: device.ID })
      devices = result.Devices ?? []
      if (supported && active) {
        const current = await (await navigator.serviceWorker.getRegistration())?.pushManager.getSubscription()
        if (current) {
          const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(current.endpoint)))
          const id = Array.from(digest, (byte) => byte.toString(16).padStart(2, '0')).join('')
          if (id === device.ID) {
            await current.unsubscribe()
            active = false
          }
        }
      }
    } catch (e) {
      error = e.message
    } finally {
      working = false
    }
  }

  async function test() {
    try {
      await post('/push/test', {})
      toast('Test notification requested.')
    } catch (e) {
      error = e.message
    }
  }
</script>

<Field label="Notify me about" name="notify_scope" value={data.NotifyScope} options={data.NotifyScopes} />
<div class={card}>
  <div class="flex items-center justify-between gap-2">
    <h3 class="font-medium">Web Push</h3>
    {#if supported && secure && (!iOS || installed) && (active || Notification.permission !== 'denied')}
      <button type="button" class={button} disabled={working || !data.VAPIDKey} onclick={toggleDevice}>{active ? 'Disable this device' : 'Enable this device'}</button>
    {/if}
  </div>
  {#if !secure}
    <p class="text-sm text-zinc-400">Open mimux over HTTPS to enable Web Push.</p>
  {:else if iOS && !installed}
    <p class="text-sm text-zinc-400">On iPhone or iPad, add mimux to your Home Screen, then open it from there to enable notifications.</p>
  {:else if !supported}
    <p class="text-sm text-zinc-400">This browser does not support Web Push.</p>
  {:else if Notification.permission === 'denied'}
    <p class="text-sm text-zinc-400">Allow notifications for this site in your browser settings, then reopen this page.</p>
  {/if}
  {#each devices as device (device.ID)}
    <div class={row}>
      <div>
        <div class="text-sm">{device.Label}</div>
        <div class="text-xs text-zinc-400">{dateLabel(device.CreatedAt)}</div>
      </div>
      <button type="button" class={button} disabled={working} onclick={() => removeDevice(device)}>Remove device</button>
    </div>
  {:else}
    <EmptyState compact icon="bell" title="No registered devices" />
  {/each}
</div>
<input type="hidden" name="keep_ntfy_url" value="1" />
<Field label="ntfy topic URL" type="url" name="ntfy_url" placeholder={data.HasNtfyURL ? 'Topic saved' : 'https://ntfy.sh/your-topic'} />
{#if data.HasNtfyURL}<Field label="Remove the saved ntfy topic" type="checkbox" name="clear_ntfy_url" />{/if}
<div class="flex flex-wrap items-center gap-3">
  <button type="button" class={button} onclick={test}>Send a test notification</button>
  <a class={link} href="/filters">Manage notification rules</a>
</div>
{#if error}<p role="alert" class={errorClass}>{error}</p>{/if}
