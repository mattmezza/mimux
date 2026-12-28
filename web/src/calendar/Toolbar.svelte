<script>
  import { navigate } from "../api.js";
  import Icon from "../Icon.svelte";
  import Modal from "./Modal.svelte";
  import SuggestField from "./SuggestField.svelte";
  import { calendarPath, dateKey, formValues } from "./calendar.js";

  let { view, busy, submit, toggleSidebar, resetScroll } = $props();
  let panel = $state("");
  let primary = $state("");
  let zones = $state([]);
  let nextZone = 0;
  let viewsMenu = $state(null);

  function showDisplay() {
    primary = view.Display.timezone;
    zones = (view.Display.secondary_timezones ?? []).map((value) => ({ id: ++nextZone, value }));
    panel = "display";
  }

  async function saveDisplay(event) {
    if (await submit(view.DisplayURL, formValues(event))) panel = "";
  }

  function jump(event) {
    const data = formValues(event);
    panel = "";
    navigate(calendarPath(view.BackURL, { date: data.get("date") }));
  }

  async function layout(event) {
    const values = formValues(event);
    await submit(view.LayoutURL, values);
    if (viewsMenu) viewsMenu.open = false;
  }
</script>

<div class="calendar-toolbar">
  <button type="button" class="calendar-control calendar-icon workspace-field" onclick={toggleSidebar} aria-label="Toggle calendar list" title="Toggle calendar list"><Icon name="bars-3" class="size-4" /></button>
  <div class="calendar-period">
    <button type="button" class="calendar-period-title workspace-field" aria-label={"Jump to date, " + view.Title} onclick={() => panel = "date"}>
      <span class="calendar-desktop-only">{view.Title}</span><span class="calendar-mobile-only">{view.CompactTitle}</span>
      {#if view.TimedGrid && view.WeekNumber}<span class="calendar-week-number" title={"Week " + view.WeekNumber}>W{view.WeekNumber}{view.WeekNumber === view.EndWeekNumber ? "" : "–" + view.EndWeekNumber}</span>{/if}
      <Icon name="chevron-down" class="size-3 shrink-0" />
    </button>
    <div class="calendar-step" role="group" aria-label="Calendar navigation">
      <a class="calendar-control calendar-icon workspace-field" href={view.PreviousURL} aria-label={view.PreviousLabel} aria-keyshortcuts="ArrowLeft" title={view.PreviousLabel}><Icon name="chevron-left" class="size-4" /></a>
      <a class="calendar-control calendar-icon workspace-field" href={view.NextURL} aria-label={view.NextLabel} aria-keyshortcuts="ArrowRight" title={view.NextLabel}><Icon name="chevron-right" class="size-4" /></a>
    </div>
  </div>
  <a class="calendar-control calendar-today workspace-field" href={view.TodayURL} onclick={resetScroll}>Today</a>
  <div class="calendar-tools">
    <details class="calendar-popover" bind:this={viewsMenu}>
      <summary class="calendar-control workspace-field" aria-label="Calendar view">{view.ViewOptions?.find((option) => option.Selected)?.Label} <Icon name="chevron-down" class="size-3" /></summary>
      <form class="calendar-popover-menu calendar-view-menu" aria-label="Calendar views" onsubmit={layout}>
        {#each view.ViewOptions ?? [] as option}
          <button type="submit" name="layout" value={option.ID} disabled={busy} aria-current={option.Selected ? "true" : undefined}>{option.Label}</button>
        {/each}
      </form>
    </details>
    <button type="button" class="calendar-control calendar-display-control workspace-field" aria-label="Calendar display" title="Calendar display" onclick={showDisplay}><Icon name="adjustments-horizontal" class="size-4 shrink-0" /><span class="calendar-display-word">Display</span></button>
    {#if view.CanCreate}<a class="calendar-control calendar-primary calendar-new" href={view.NewURL}><Icon name="plus" class="size-4 shrink-0" /> New event</a>{/if}
  </div>
</div>

{#if panel === "date"}
  <Modal title="Jump to date" close={() => panel = ""} class="calendar-command-panel">
    <form onsubmit={jump}>
      <div class="calendar-command-fields"><label class="calendar-field">Date<input class="workspace-field" type="date" name="date" required value={dateKey(view.Query.Date)} /></label></div>
      <footer class="calendar-dialog-footer"><button type="submit" class="calendar-control calendar-primary">Go to date</button></footer>
    </form>
  </Modal>
{:else if panel === "display"}
  <Modal title={"Calendar display · " + (view.Query.Viewport === "mobile" ? "Mobile" : "Desktop")} close={() => panel = ""} class="calendar-command-panel">
    <form onsubmit={saveDisplay}>
      <div class="calendar-command-fields">
        {#if view.DisplayError}<p class="calendar-error" role="alert">{view.Error}</p>{/if}
        <label class="calendar-field">Time grid density
          <select class="workspace-field" name="density" value={view.Display.density}>
            {#each view.DensityOptions ?? [] as density}<option value={density.Minutes}>{density.Label}</option>{/each}
          </select>
        </label>
        <div class="calendar-form-row">
          <label class="calendar-field">Start week on
            <select class="workspace-field" name="week_start" value={view.Display.week_start}>
              <option value="monday">Monday</option><option value="sunday">Sunday</option>
            </select>
          </label>
          <label class="calendar-field">Week numbers
            <select class="workspace-field" name="week_numbers" value={view.Display.week_numbers ? "1" : "0"}>
              <option value="0">Hide</option><option value="1">Show</option>
            </select>
          </label>
        </div>
        <SuggestField name="timezone" label="Primary time zone" bind:value={primary} placeholder="Server time zone" />
        <fieldset class="calendar-zone-fields">
          <legend>Additional time zones</legend>
          <div data-calendar-secondary>
            {#each zones as zone (zone.id)}
              <div class="calendar-secondary-field">
                <SuggestField name="secondary_timezone" label="Additional time zone" bind:value={zone.value} placeholder="e.g. New York" />
                <button type="button" class="calendar-control calendar-icon" aria-label="Remove time zone" title="Remove time zone" onclick={() => zones = zones.filter((item) => item.id !== zone.id)}><Icon name="x-mark" class="size-4" /></button>
              </div>
            {/each}
          </div>
          {#if zones.length < 3}<button type="button" class="calendar-control" onclick={() => zones = [...zones, { id: ++nextZone, value: "" }]}>Add time zone</button>{/if}
        </fieldset>
      </div>
      <footer class="calendar-dialog-footer"><button type="submit" class="calendar-control calendar-primary" disabled={busy}>Apply display</button></footer>
    </form>
  </Modal>
{/if}
