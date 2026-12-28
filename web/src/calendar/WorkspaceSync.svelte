<script>
  import "../../static/css/calendar.css";
  import { api, post, toast } from "../api.js";
  import Icon from "../Icon.svelte";
  import Modal from "./Modal.svelte";

  let { area, csrf, active = true, onrefresh = () => {} } = $props();
  let status = $state(null);
  let account = $state(null);
  let detail = $state(null);
  let current = $derived(detail?.Account || account);
  let problem = $state("");
  let syncing = $state(false);
  let detailRequest;
  const labels = { syncing: "Syncing…", waiting: "First sync pending", error: "Sync issue", ok: "Up to date" };
  const time = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

  async function loadStatus(workspace, signal) {
    try {
      const result = await api(`/${workspace}/sync/status`, { signal });
      if (!signal?.aborted) status = result;
    } catch (error) {
      if (!signal?.aborted) status = { Error: error.message };
    }
  }

  $effect(() => {
    const workspace = area;
    if (!active) return;
    const controller = new AbortController();
    const update = () => { if (!document.hidden) void loadStatus(workspace, controller.signal); };
    update();
    const timer = setInterval(update, 30000);
    window.addEventListener("mimux:sync-status", update);
    return () => {
      controller.abort();
      detailRequest?.abort();
      clearInterval(timer);
      window.removeEventListener("mimux:sync-status", update);
    };
  });

  async function open(entry) {
    detailRequest?.abort();
    const controller = new AbortController();
    detailRequest = controller;
    account = entry;
    detail = null;
    problem = "";
    try {
      const result = await api(entry.URL, { signal: controller.signal });
      if (!controller.signal.aborted) detail = result;
    } catch (error) {
      if (!controller.signal.aborted) problem = error.message;
    }
  }

  async function sync() {
    if (syncing) return;
    const url = account.URL;
    syncing = true;
    problem = "";
    try {
      const result = await post(url, { csrf_token: detail?.CSRF || csrf });
      if (account?.URL === url) detail = result;
      if (result?.Notice) toast(result.Notice);
      await loadStatus(area);
      await onrefresh();
    } catch (error) {
      if (account?.URL === url) problem = error.message;
    } finally {
      syncing = false;
    }
  }

  function close() {
    detailRequest?.abort();
    account = null;
  }

  function timestamp(value) {
    return value && !value.startsWith("0001-") ? time.format(new Date(value)) : "";
  }
</script>

{#if status?.Error || status?.Accounts?.length}
  <section class="calendar-sync-list" aria-label="Sync status">
    {#if status.Error}<p class="text-xs text-zinc-400">{status.Error}</p>{/if}
    {#each status.Accounts ?? [] as entry (entry.ID)}
      <button type="button" class="calendar-sync-account" aria-haspopup="dialog" aria-label={"Sync details for " + entry.Name} title={timestamp(entry.LastSynced)} onclick={() => open(entry)}>
        <span class="calendar-sync-dot" data-state={entry.State}></span>
        <span class="min-w-0 flex-1 truncate">{entry.Name}</span><span class="shrink-0 text-zinc-500">{labels[entry.State]}</span>
      </button>
    {/each}
  </section>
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
    </div>
    {#snippet footer()}
      <footer class="calendar-dialog-footer">
        <button type="button" class="calendar-control" onclick={close}>Close</button>
        <button type="button" class="calendar-control calendar-primary" onclick={sync} disabled={syncing || current.State === "syncing" || !current.Collections?.length}><Icon name={syncing ? "loader" : "arrow-path"} class={syncing ? "size-4 animate-spin" : "size-4"} /> {syncing ? "Syncing…" : "Sync now"}</button>
      </footer>
    {/snippet}
  </Modal>
{/if}
