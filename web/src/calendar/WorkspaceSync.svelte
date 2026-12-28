<script>
  import "../../static/css/calendar.css";
  import { api, post, toast } from "../api.js";
  import Icon from "../Icon.svelte";
  import { fullTime, relativeTime } from "../time.js";
  import Modal from "./Modal.svelte";

  let { area, csrf, desktopTarget, mobileTarget, onrefresh = () => {} } = $props();
  let status = $state.raw(null);
  let account = $state.raw(null);
  let detail = $state.raw(null);
  let current = $derived(status?.Accounts?.find((entry) => entry.URL === account?.URL) ?? account);
  let problem = $state("");
  let syncing = $state(false);
  let detailRequest;
  let statusRequest;
  let mounted = false;
  const labels = { syncing: "Syncing…", waiting: "First sync pending", error: "Sync issue", ok: "Up to date" };
  const colors = { syncing: "animate-pulse bg-amber-400", waiting: "bg-zinc-500", error: "bg-red-400", ok: "bg-green-500" };

  async function loadStatus(workspace) {
    statusRequest?.abort();
    const request = new AbortController();
    statusRequest = request;
    try {
      const result = await api(`/${workspace}/sync/status`, { signal: request.signal });
      if (!request.signal.aborted) status = result;
    } catch (error) {
      if (!request.signal.aborted) status = { Error: error.message };
    }
  }

  $effect(() => {
    const workspace = area;
    mounted = true;
    let updateTimer;
    function update() {
      if (document.hidden) return;
      clearTimeout(updateTimer);
      updateTimer = setTimeout(() => loadStatus(workspace), 120);
    }
    if (!document.hidden) void loadStatus(workspace);
    const timer = setInterval(update, 30000);
    const events = ["mimux:sync-status", "mimux:workspace-sync", "mimux:reconnect"];
    for (const event of events) window.addEventListener(event, update);
    document.addEventListener("visibilitychange", update);
    return () => {
      mounted = false;
      statusRequest?.abort();
      detailRequest?.abort();
      clearInterval(timer);
      clearTimeout(updateTimer);
      for (const event of events) window.removeEventListener(event, update);
      document.removeEventListener("visibilitychange", update);
    };
  });

  function placeIn(target) {
    return (node) => {
      target.append(node);
      return () => node.remove();
    };
  }

  function setDetail(result) {
    detail = result;
    if (!result.Account) return;
    account = result.Account;
    if (status?.Accounts) {
      status = { ...status, Accounts: status.Accounts.map((entry) => entry.URL === account.URL ? account : entry) };
    }
  }

  async function open(entry) {
    detailRequest?.abort();
    const controller = new AbortController();
    detailRequest = controller;
    account = entry;
    detail = null;
    problem = "";
    try {
      const result = await api(entry.URL, { signal: controller.signal });
      if (!controller.signal.aborted) setDetail(result);
    } catch (error) {
      if (!controller.signal.aborted) problem = error.message;
    }
  }

  async function sync() {
    if (syncing || current.State === "syncing" || !current.Collections?.length) return;
    const url = account.URL;
    detailRequest?.abort();
    syncing = true;
    problem = "";
    try {
      const result = await post(url, { csrf_token: detail?.CSRF || csrf });
      if (mounted && account?.URL === url) setDetail(result);
      else if (result?.Feedback || result?.Notice) toast(result.Feedback || result.Notice);
      if (!mounted) return;
      await loadStatus(area);
      if (mounted) await onrefresh();
    } catch (error) {
      if (mounted && account?.URL === url) problem = error.message;
      else toast(error.message);
    } finally {
      syncing = false;
    }
  }

  function close() {
    detailRequest?.abort();
    account = null;
  }

  function timestamp(value) {
    return value && !value.startsWith("0001-") ? fullTime(value) : "";
  }

  function summary(entry) {
    if (entry.State !== "ok" || !timestamp(entry.LastSynced)) return labels[entry.State];
    const age = relativeTime(entry.LastSynced);
    if (age === "now") return "Synced just now";
    return Date.now() - Date.parse(entry.LastSynced) < 7 * 86_400_000 ? `Synced ${age} ago` : `Synced ${age}`;
  }
</script>

{#snippet entries(mobile)}
  {#if status?.Error}<p class="truncate text-xs text-zinc-400" role="status">{status.Error}</p>{/if}
  {#each status?.Accounts ?? [] as entry (entry.URL)}
    <button type="button" class={['flex min-w-0 items-center gap-1.5 rounded text-left text-xs hover:bg-zinc-800 hover:text-zinc-100 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-indigo-400', mobile ? 'min-h-11 w-full px-2' : 'max-w-64 shrink-0 px-1.5 py-0.5']}
      aria-haspopup="dialog" aria-label={`Sync details for ${entry.Name}, ${summary(entry)}`}
      title={[entry.Name, timestamp(entry.LastSynced)].filter(Boolean).join(" · ")} onclick={() => open(entry)}>
      <span class={['size-1.5 shrink-0 rounded-full', colors[entry.State] || 'bg-zinc-500']} aria-hidden="true"></span>
      <span class="min-w-0 truncate">{entry.Name}</span>
      <span class={['shrink-0 text-zinc-400', mobile && 'ml-auto']}>{mobile ? labels[entry.State] : summary(entry)}</span>
    </button>
  {/each}
{/snippet}

{#if desktopTarget}
  <div hidden>
    <section {@attach placeIn(desktopTarget)} class="flex min-w-0 items-center gap-2 overflow-x-auto [scrollbar-width:none]" aria-label={area === "calendar" ? "Calendar sync status" : "People sync status"}>
      {#if status?.Error || status?.Accounts?.length}
        {@render entries(false)}
      {:else}
        <p class="px-1.5 text-xs text-zinc-400">{status ? "No connected sync accounts" : "Loading sync status…"}</p>
      {/if}
    </section>
  </div>
{/if}

{#if mobileTarget && (status?.Error || status?.Accounts?.length)}
  <div hidden>
    <section {@attach placeIn(mobileTarget)} class="mt-3 border-t border-zinc-800 pt-2" aria-label="Sync status">
      <h3 class="px-2 pt-1 text-xs font-medium text-zinc-400">Sync status</h3>
      {@render entries(true)}
    </section>
  </div>
{/if}

{#if account}
  <Modal title={area === "calendar" ? "Calendar sync" : "People sync"} {close} class="calendar-removal-dialog">
    <div class="calendar-dialog-content space-y-3">
      <div>
        <h3 class="font-semibold">{current.Name}</h3>
        <p class="text-xs text-zinc-400">{[current.Server, current.Login].filter(Boolean).join(" · ")}</p>
      </div>
      <p class="text-sm text-zinc-300">{labels[current.State]}{timestamp(current.LastSynced) ? " · " + timestamp(current.LastSynced) : ""}</p>
      {#if !detail && !problem}<p role="status" class="text-sm text-zinc-400">Loading sync details…</p>{/if}
      <ul class="divide-y divide-zinc-800">
        {#each current.Collections ?? [] as item (item.ID)}
          <li class="py-2">
            <h4 class="text-sm">{item.Name}</h4>
            <p class="text-xs text-zinc-400">{item.Syncing ? "Syncing…" : timestamp(item.LastSynced) ? "Last synced " + timestamp(item.LastSynced) : "Awaiting first sync"}</p>
            {#if item.Error}<p class="text-xs text-amber-300">{item.Error}</p>{/if}
          </li>
        {/each}
      </ul>
      {#if problem || detail?.Feedback}<p class="text-sm text-red-400" role="alert">{problem || detail.Feedback}</p>{/if}
      {#if detail?.Notice}<p class="text-sm text-emerald-300" role="status">{detail.Notice}</p>{/if}
    </div>
    {#snippet footer()}
      <footer class="calendar-dialog-footer">
        <button type="button" class="calendar-control" onclick={close}>Close</button>
        <button type="button" class="calendar-control calendar-primary" onclick={sync} disabled={syncing || current.State === "syncing" || !current.Collections?.length}><Icon name={syncing ? "loader" : "arrow-path"} class={syncing ? "size-4 animate-spin" : "size-4"} /> {syncing ? "Syncing…" : "Sync now"}</button>
      </footer>
    {/snippet}
  </Modal>
{/if}
