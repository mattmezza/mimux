<script>
  import {onMount} from 'svelte'
  import {api, post, setCSRF} from './api.js'
  let {url} = $props()
  let data = $state(), problem = $state(''), busy = $state(false), code = $state('')
  let cli = $derived(url.startsWith('/cli/auth'))
  let login = $derived(data?.Next !== undefined)
  onMount(() => {
    api(url).then(result => {
      data = result
      setCSRF(result.CSRF)
      if (!cli) {
        const path = login ? '/login' : '/setup'
        if (location.pathname !== path) history.replaceState({}, '', path)
      }
    }).catch(error => problem = error.message)
  })
  async function submit(event) {
    if (cli && !data.NoBrowser) return // native loopback redirect
    event.preventDefault()
    if (busy) return
    busy = true
    problem = ''
    try {
      const result = await post(location.pathname, new URLSearchParams(new FormData(event.currentTarget)))
      if (result.Redirect) location.replace(result.Redirect)
      else if (result.Code) code = result.Code
      else problem = result.Error || 'Sign-in failed. Reload the page and try again.'
    } catch (error) {problem = error.message}
    finally {busy = false}
  }
</script>

<main class="grid h-dvh overflow-auto p-4">
  <section class="m-auto w-full max-w-sm space-y-5 rounded-2xl border border-zinc-700 bg-zinc-800/40 p-7 shadow-lg">
    <div class="flex items-center gap-2 text-xl font-semibold tracking-tight text-zinc-100"><img src="/icon.svg" class="size-9" alt="">mimux</div>
    {#if problem}<p role="alert" class="text-red-400">{problem}</p>{/if}
    {#if data}
      <h1 class="text-lg font-semibold text-zinc-100">{cli ? 'Sign in a terminal' : login ? 'Sign in' : 'Create your account'}</h1>
      {#if code}
        <p>Paste this one-time code into the terminal within two minutes.</p>
        <code class="block break-all rounded bg-zinc-950 p-3">{code}</code>
      {:else if cli && !data.Pro.Active}
        <p>The terminal client requires <a class="text-indigo-400" href={data.Pro.BuyURL}>mimux pro</a>.</p><a href="/">Back to mail</a>
      {:else}
        <form class="space-y-4" method="post" action={location.pathname} onsubmit={submit}>
          <input type="hidden" name="csrf_token" value={data.CSRF}>
          {#if cli}
            <p>Approve only if you just ran <code>mimux mail login</code>. The selected permissions will apply to this terminal.</p>
            {#each ['Nonce','State','Challenge','Port'] as key}<input type="hidden" name={key.toLowerCase()} value={data[key]}>{/each}
            {#if data.NoBrowser}<input type="hidden" name="nb" value="1">{/if}
            <label class="grid gap-1">Name<input class="workspace-field" name="label" value={data.Label}></label>
            {#each data.Scopes as scope}
              <label class="flex items-center gap-2"><input type="checkbox" name="scopes" value={scope.ID} checked={data.Wanted[scope.ID]}>{scope.Label}</label>
            {/each}
            <label class="grid gap-1">Expires (optional)<input class="workspace-field" name="expires" type="date"></label>
          {:else}
            <input type="hidden" name="next" value={data.Next || '/'}>
            <label class="grid gap-2">Username<input class="workspace-field h-11" name="username" required autocomplete="username"></label>
            <label class="grid gap-2">Password<input class="workspace-field h-11" type="password" name="password" required minlength={login ? undefined : 8} autocomplete={login ? 'current-password' : 'new-password'}></label>
            {#if !login}<p class="text-xs text-zinc-400">Use at least eight characters. You can connect mail accounts after setup.</p>{/if}
          {/if}
          <button class="w-full rounded-md bg-indigo-600 py-2.5 font-semibold text-white hover:bg-indigo-500" disabled={busy}>{cli ? 'Approve' : login ? 'Sign in' : 'Create account'}</button>
          {#if cli}<a class="block text-center" href="/">Cancel</a>{/if}
        </form>
      {/if}
    {:else if problem}<button onclick={() => location.reload()}>Retry</button>
    {:else}<p>Connecting…</p>{/if}
  </section>
</main>
