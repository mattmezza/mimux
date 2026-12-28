<script>
  import { untrack } from "svelte";
  import "../../static/css/calendar.css";
  import "../../static/css/calendar_picker.css";
  import "../../static/css/mail_invitation.css";
  import { api, navigate, toast } from "../api.js";
  import Icon from "../Icon.svelte";
  import Editor from "./Editor.svelte";
  import Event from "./Event.svelte";
  import Invitation from "./Invitation.svelte";
  import Invitations from "./Invitations.svelte";
  import Removal from "./Removal.svelte";
  import Schedule from "./Schedule.svelte";
  import Toolbar from "./Toolbar.svelte";
  import WorkspaceSync from "./WorkspaceSync.svelte";
  import { asPath, calendarPath, viewportHeaders, viewportQuery } from "./calendar.js";

  let { url, app, workspaceSyncTarget } = $props();
  let base = $state.raw(null);
  let overlay = $state.raw(null);
  let removal = $state.raw(null);
  let pending = $state(false);
  let updating = $state(false);
  let error = $state("");
  let generation = $state(0);
  let viewport = $state(matchMedia(viewportQuery).matches ? "mobile" : "desktop");
  let toolbarHidden = $state(false);
  let scrollReset = $state(0);
  let selectedSources = $state(null);
  let desktopSidebar = $state(readSidebar());
  let mobileSidebar = $state(false);
  let mobileSyncTarget = $state();
  let pinOverride = $state(null);
  let densityOverride = $state.raw(null);
  let replacedRoute = "";
  let noticeKey = "";
  let removalRequest;
  let visible = $derived(base?.Calendar);
  let detail = $derived(overlay?.Calendar);
  let csrf = $derived(base?.CSRF || app?.CSRF || "");
  let isMobile = $derived(viewport === "mobile");
  let busy = $derived(pending || updating);
  let schedule = $derived(densityOverride && visible ? {
    ...visible, SlotMinutes: densityOverride.Minutes, HourPixels: densityOverride.HourPixels,
    WeekHeight: densityOverride.HourPixels * 24,
  } : visible);

  function readSidebar() {
    try { return localStorage.getItem("mimux.calendarSidebar") !== "closed"; }
    catch { return true; }
  }

  function toggleSidebar() {
    if (isMobile) mobileSidebar = !mobileSidebar;
    else {
      desktopSidebar = !desktopSidebar;
      try { localStorage.setItem("mimux.calendarSidebar", desktopSidebar ? "open" : "closed"); } catch { /* The preference remains active in this tab. */ }
    }
  }

  function scheduleKey(path) {
    const locationURL = new URL(path, location.origin);
    const params = new URLSearchParams();
    for (const key of ["date", "view", "timezone", "secondary_timezone", "density", "filter", "source", "tab", "page"]) {
      for (const value of locationURL.searchParams.getAll(key)) params.append(key, value);
    }
    const invitations = locationURL.pathname === "/calendar/invitations" || locationURL.searchParams.get("from") === "calendar-invitations";
    return (invitations ? "/calendar/invitations?" : "/calendar?") + params;
  }

  function isOverlay(path) {
    return path.startsWith("/calendar/events/") || path.startsWith("/messages/");
  }

  $effect(() => {
    const media = matchMedia(viewportQuery);
    function changed() {
      viewport = media.matches ? "mobile" : "desktop";
      mobileSidebar = false;
      toolbarHidden = false;
    }
    media.addEventListener("change", changed);
    return () => { media.removeEventListener("change", changed); removalRequest?.abort(); };
  });

  function canonical(path, next) {
    if (!next || next === path) return;
    replacedRoute = next;
    navigate(next, true);
  }

  $effect(() => {
    const path = url;
    const profile = viewport;
    const revision = generation;
    if (!revision && !path) return;
    if (replacedRoute === path) {
      replacedRoute = "";
      return;
    }
    replacedRoute = "";
    const controller = new AbortController();
    const open = isOverlay(path);
    const previous = untrack(() => visible);
    if (path === "/calendar/events/new" && previous?.NewURL && !previous.Invitations) {
      // The global New Event shortcut inherits the visible date, view and source filters.
      navigate(previous.NewURL, true);
      return;
    }
    const lightweight = open && previous?.Query.Viewport === profile && scheduleKey(path) === scheduleKey(previous.BackURL);
    pending = true;
    error = "";
    removal = null;
    removalRequest?.abort();
    if (!open) overlay = null;
    const headers = viewportHeaders(profile);
    if (lightweight) headers["X-Mimux-Calendar-Overlay"] = "1";
    void api(path, { headers, signal: controller.signal }).then((result) => {
      if (controller.signal.aborted) return;
      if (!lightweight) {
        base = result;
        pinOverride = null;
        densityOverride = null;
        selectedSources = null;
      }
      overlay = open ? result : null;
      if (result.Calendar?.Notice && noticeKey !== path + result.Calendar.Notice) {
        noticeKey = path + result.Calendar.Notice;
        toast(result.Calendar.Notice);
      }
      if (!open) canonical(path, result.URL);
    }).catch((problem) => {
      if (controller.signal.aborted) return;
      if (problem.data?.Calendar) {
        if (!lightweight) base = problem.data;
        overlay = open ? problem.data : null;
      } else error = problem.message;
    }).finally(() => { if (!controller.signal.aborted) pending = false; });
    return () => controller.abort();
  });

  function close() {
    if (updating) return;
    const destination = detail?.Invitation?.BackURL || detail?.BackURL || visible?.BackURL || "/calendar";
    navigate(destination, true);
  }

  async function openRemoval(path) {
    removalRequest?.abort();
    const controller = new AbortController();
    removalRequest = controller;
    error = "";
    try {
      const result = await api(path, { signal: controller.signal, headers: { ...viewportHeaders(viewport), "X-Mimux-Calendar-Overlay": "1" } });
      if (!controller.signal.aborted) removal = result;
    } catch (problem) {
      if (!controller.signal.aborted) {
        if (problem.data?.Calendar) removal = problem.data;
        else error = problem.message;
      }
    }
  }

  async function submit(action, fields, { background = false } = {}) {
    if (!action || updating) return false;
    const from = asPath(new URL(location.href));
    updating = true;
    error = "";
    const body = new URLSearchParams(fields);
    body.set("csrf_token", csrf);
    try {
      const result = await api(action, { method: "POST", body, headers: viewportHeaders(viewport) });
      if (asPath(new URL(location.href)) !== from) return true;
      if (result?.Calendar) {
        base = result;
        overlay = result.Calendar.Event || result.Calendar.Editor ? result : null;
        canonical(from, result.URL);
      } else if (result?.URL) {
        removal = null;
        if (result.URL === from) generation++;
        else navigate(result.URL, true);
      } else if (!background) generation++;
      if (result?.Notice) toast(result.Notice);
      return true;
    } catch (problem) {
      if (asPath(new URL(location.href)) !== from) return false;
      if (!background && problem.data?.Calendar) {
        if (removal) removal = problem.data;
        else if (isOverlay(url)) overlay = problem.data;
        else base = problem.data;
      } else {
        const message = problem.data?.Calendar?.Error || problem.message;
        if (background) toast(message);
        else error = message;
      }
      return false;
    } finally {
      updating = false;
    }
  }

  async function saveDensity(density) {
    const old = densityOverride;
    densityOverride = density;
    const saved = await submit(visible.DensityURL, { density: density.Minutes }, { background: true });
    if (!saved) densityOverride = old;
    return saved;
  }

  async function toggleZones() {
    const old = pinOverride;
    pinOverride = !(pinOverride ?? visible.Query.SecondaryZonesPinned);
    const saved = await submit(visible.ZoneVisibilityURL, { pinned: pinOverride ? "1" : "0" }, { background: true });
    if (!saved) pinOverride = old;
  }

  function filter(source, event) {
    const selected = new Set(selectedSources ?? (visible.Sources ?? []).filter((item) => item.Checked).map((item) => item.id));
    if (event.currentTarget.checked) selected.add(source.id);
    else selected.delete(source.id);
    selectedSources = [...selected].sort((a, b) => a - b);
    navigate(calendarPath(visible.BackURL, { filter: "1", source: selectedSources.join(",") || null, page: null }));
  }

  async function invitationUpdated(value) {
    if (value.ActivityURL !== url) {
      canonical(url, value.ActivityURL);
    }
    if (!visible?.BackURL) return;
    try {
      const result = await api(visible.BackURL, { headers: viewportHeaders(viewport) });
      if (visible?.BackURL === result?.Calendar?.BackURL) base = result;
    } catch { /* The invitation response is already saved. */ }
  }

  function keys(event) {
    if (!visible || event.defaultPrevented || event.ctrlKey || event.altKey || event.metaKey || event.shiftKey
      || overlay || document.querySelector("dialog:modal") || event.target.closest?.("input, textarea, select, [contenteditable], dialog")) return;
    if (event.key === "Escape" && mobileSidebar) mobileSidebar = false;
    if (visible.Invitations) return;
    if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
      event.preventDefault();
      navigate(event.key === "ArrowLeft" ? visible.PreviousURL : visible.NextURL);
    }
  }
</script>

<svelte:window onkeydown={keys} />
<div class="calendar-shell" data-calendar-enhanced data-calendar-gestures
  data-calendar-sidebar={desktopSidebar ? "open" : "closed"} data-calendar-mobile-sidebar={mobileSidebar ? "open" : "closed"}>
  {#if visible}
    <div class="calendar-body" aria-busy={busy}>
      <aside class="calendar-sources" aria-label="Calendars">
        <div class="calendar-source-list">
          <div class="calendar-source-heading">
            <h2 class="font-semibold text-zinc-100">Calendars</h2>
            <a href="/settings/calendar" class="calendar-source-settings" aria-label="Manage calendars" title="Manage calendars"><Icon name="cog-6-tooth" class="size-5" /></a>
          </div>
          {#each visible.SourceGroups ?? [] as group}
            <fieldset class="calendar-source-group">
              <legend class={group.HideLabel ? "sr-only" : "calendar-source-group-title"}>
                {#if group.Origin.Account}<span class="calendar-origin" style:--origin-color={group.Origin.Color}>{group.Origin.Label}</span>{:else}{group.Label}{/if}
              </legend>
              {#if group.Detail}<p class="calendar-source-group-detail">{group.Detail}</p>{/if}
              {#each group.Sources ?? [] as source (source.id)}
                <label class="calendar-source">
                  <input type="checkbox" name="source" value={source.id} checked={selectedSources?.includes(source.id) ?? source.Checked} onchange={(event) => filter(source, event)} />
                  <span class="calendar-source-dot" data-calendar-color={source.Color}></span>
                  <span class="min-w-0 wrap-anywhere">
                    {source.name}
                    {#if !source.writable}<span class="block text-xs text-zinc-500">Read-only</span>{/if}
                    {#if source.sync_error}<span class="block text-xs text-amber-300">Sync unavailable</span>{/if}
                  </span>
                </label>
              {/each}
            </fieldset>
          {/each}
        </div>
        <div class="md:hidden" bind:this={mobileSyncTarget}></div>
      </aside>
      {#if mobileSidebar}<button type="button" class="calendar-sidebar-backdrop" aria-label="Close calendar list" onclick={() => mobileSidebar = false}></button>{/if}
      <div class="calendar-main">
        {#if error || visible.Error && !detail && !visible.DisplayError}<p class="calendar-feedback calendar-error" role="alert">{error || visible.Error}</p>{/if}
        {#if visible.DeliveryNotice}<p class="calendar-feedback" role="status">{visible.DeliveryNotice}</p>{/if}
        {#if visible.Invitations}
          <Invitations view={visible} {busy} {submit} {toggleSidebar} />
        {:else}
          <h1 class="sr-only">Calendar</h1>
          <div class="calendar-toolbar-container" data-calendar-toolbar-hidden={toolbarHidden ? "" : undefined}><Toolbar view={visible} {busy} {submit} {toggleSidebar} resetScroll={() => scrollReset++} /></div>
          <div class="calendar-invitation-banner" data-calendar-invitation-attention={visible.PendingInvitationCount ? "" : undefined}>
            <span class="calendar-invitation-banner-title"><Icon name="envelope" class="size-4 shrink-0" /> <span>Invitations</span>
              {#if visible.PendingInvitationCount}<span class="calendar-count">{visible.PendingInvitationCount}<span class="sr-only"> to respond to</span></span>{/if}
            </span>
            <a class="calendar-invitations-link" href={visible.InvitationsURL}>{visible.PendingInvitationCount ? "Review invitations" : "View invitations"} <Icon name="chevron-right" class="size-4 shrink-0" /></a>
          </div>
          {#if !visible.CanCreate}
            <div class="calendar-feedback flex flex-wrap items-center gap-x-3"><span>Connect a writable calendar to add events.</span><a href="/settings/calendar?connect=1" class="calendar-control calendar-primary">Connect calendar</a></div>
          {/if}
          {#if schedule}
            <Schedule view={schedule} {busy} {submit} {saveDensity} {toggleZones} {scrollReset}
              pinned={pinOverride ?? visible.Query.SecondaryZonesPinned} setToolbarHidden={(hidden) => toolbarHidden = hidden} />
          {/if}
        {/if}
      </div>
      {#if visible.CanCreate && !visible.Invitations}<a class="workspace-fab calendar-fab" href={visible.NewURL} aria-label="New event" title="New event"><Icon name="plus" class="size-6" /></a>{/if}
    </div>
    <WorkspaceSync area="calendar" {csrf} desktopTarget={workspaceSyncTarget} mobileTarget={mobileSyncTarget} onrefresh={() => generation++} />
  {:else}
    <p class="calendar-feedback" role={error ? "alert" : "status"}>{error || "Loading calendar…"}</p>
  {/if}

  {#if detail?.Invitation}
    <Invitation invitation={detail.Invitation} onupdate={invitationUpdated} onclose={close} />
  {:else if detail?.Editor}
    {#key detail.Editor.Action}<Editor view={detail} {csrf} {submit} {close} remove={openRemoval} busy={updating} />{/key}
  {:else if detail?.Event?.ConfirmRemove || detail && new URL(url, location.origin).pathname.endsWith("/remove")}
    <Removal view={detail} {close} {submit} busy={updating} />
  {:else if detail?.Event || detail?.OverlayError || detail?.Error}
    <Event view={detail} {csrf} {close} {submit} remove={openRemoval} busy={updating} />
  {/if}
  {#if removal}<Removal view={removal.Calendar} close={() => removal = null} {submit} busy={updating} />{/if}
</div>
