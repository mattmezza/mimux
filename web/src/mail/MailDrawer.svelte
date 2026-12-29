<script>
  import {api, navigate, post, toast} from '../api.js'
  import MailSidebar from './MailSidebar.svelte'
  import {saveLocal} from './state.js'

  // Mail tools can open the same drawer without mounting an inbox or its reader.
  let {app, syncing, statuses, unread, drawerActions, close} = $props()
  let folders = $state(null), saved = $state([]), refreshing = $state(false)
  let version = $state(0)
  $effect(() => {
    version
    const request = new AbortController()
    api('/mail/sidebar', {signal: request.signal}).then(data => {
      if (request.signal.aborted) return
      folders = data.Sidebar
      saved = data.Saved ?? []
    }).catch(error => { if (!request.signal.aborted) toast(error.message) })
    return () => request.abort()
  })

  function setFilter(value) {
    saveLocal('mail-filter', value)
    navigate('/?filter=' + value)
  }
  async function refresh() {
    if (refreshing) return
    refreshing = true
    try {
      await post('/refresh')
      toast('Syncing all accounts…')
    } catch (error) { toast(error.message) }
    finally { refreshing = false }
  }
</script>
<svelte:window onmimux:sync-status={event => { if (event.detail === '0') version++ }}/>
<div class="md:hidden">
  <MailSidebar {app} accounts={folders ?? app.Sidebar ?? []} {saved} {statuses} unread={{inbox: unread, folders: {}}}
    current="" filter={null} {setFilter} updateSaved={value => saved = value || []} {refresh}
    syncing={syncing || refreshing} open {close} {drawerActions}/>
</div>
