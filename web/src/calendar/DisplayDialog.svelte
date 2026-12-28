<script>
  import { tick, untrack } from "svelte";
  import Icon from "../Icon.svelte";
  import Modal from "./Modal.svelte";
  import SuggestField from "./SuggestField.svelte";
  import { formValues, viewportQuery } from "./calendar.js";

  let { view, viewport, busy, submit, close } = $props();
  const formId = $props.id();
  const maxZones = 3;
  // Query contains the applied settings even when a failed save echoes invalid form values.
  const initial = untrack(() => view.Query);
  const scope = initial.Viewport;
  const initialZones = (initial.SecondaryZones ?? []).slice(0, maxZones);
  let density = $state(initial.Density);
  let weekStart = $state(initial.WeekStart === 0 ? "sunday" : "monday");
  let weekNumbers = $state(initial.WeekNumbers);
  let primary = $state(initial.TimeZone ?? "");
  let zones = $state(initialZones.map((value, id) => ({ id, value })));
  let nextZone = initialZones.length;
  let addButton = $state(null);
  let feedback = $state(null);
  let error = $state("");
  let saving = $state(false);
  let scopeChanged = $derived(viewport !== scope || view.Query.Viewport !== scope);

  function zoneId(id) {
    return `${formId}-zone-${id}`;
  }

  async function addZone() {
    if (zones.length >= maxZones) return;
    const id = nextZone++;
    zones = [...zones, { id, value: "" }];
    await tick();
    document.getElementById(zoneId(id))?.focus();
  }

  async function removeZone(index) {
    zones = zones.filter((_, position) => position !== index);
    await tick();
    const adjacent = zones[index] ?? zones.at(-1);
    if (adjacent) document.getElementById(`${zoneId(adjacent.id)}-remove`)?.focus();
    else addButton?.focus();
  }

  function cancel() {
    if (!saving) close();
  }

  async function save(event) {
    const data = formValues(event);
    const currentScope = matchMedia(viewportQuery).matches ? "mobile" : "desktop";
    if (busy || saving || scopeChanged || currentScope !== scope) return;
    if (!data.has("secondary_timezone")) data.set("secondary_timezone", "");
    error = "";
    saving = true;
    try {
      if (await submit(view.DisplayURL, data)) close();
      else {
        error = view.DisplayError ? view.Error : "Couldn’t apply display settings. Try again.";
        await tick();
        feedback?.focus();
      }
    } finally {
      saving = false;
    }
  }
</script>

<Modal title="Calendar display" close={cancel} closeButton={false} class="calendar-display-dialog">
  {#snippet headingAside()}
    <span class="calendar-display-scope">
      <Icon name={scope === "mobile" ? "device-phone-mobile" : "window"} class="size-3.5" />
      {scope === "mobile" ? "Mobile" : "Desktop"}
    </span>
  {/snippet}

  <form id={formId} class="calendar-display-scroll" onsubmit={save} aria-busy={saving}>
    {#if scopeChanged}
      <p class="calendar-display-feedback" role="status">Reopen Display to edit settings for this screen size.</p>
    {:else if error}
      <p class="calendar-display-feedback calendar-error" bind:this={feedback} role="alert" tabindex="-1">{error}</p>
    {/if}

    <div class="calendar-display-options" role="group" aria-label="Calendar layout">
      <label class="calendar-field">Time grid density
        <select class="workspace-field" name="density" bind:value={density}>
          {#each view.DensityOptions ?? [] as option (option.Minutes)}<option value={option.Minutes}>{option.Label}</option>{/each}
        </select>
      </label>
      <label class="calendar-field">Start week on
        <select class="workspace-field" name="week_start" bind:value={weekStart}>
          <option value="monday">Monday</option><option value="sunday">Sunday</option>
        </select>
      </label>
      <label class="calendar-field calendar-display-week-setting">
        <span>Week numbers</span>
        <span class="calendar-display-week-control">
          <input type="checkbox" role="switch" bind:checked={weekNumbers} />
          <span class="calendar-display-switch" aria-hidden="true"></span>
          <span class="calendar-display-switch-state" aria-hidden="true">{weekNumbers ? "Shown" : "Hidden"}</span>
        </span>
      </label>
      <input type="hidden" name="week_numbers" value={weekNumbers ? "1" : "0"} />
    </div>

    <section class="calendar-display-zones" aria-labelledby={formId + "-zones"}>
      <div class="calendar-display-zones-header">
        <h3 id={formId + "-zones"}><Icon name="clock" class="size-4" /> Time zones</h3>
        {#if zones.length < maxZones}
          <button type="button" class="calendar-display-add" bind:this={addButton} onclick={addZone}><Icon name="plus" class="size-4" /> Add time zone</button>
        {/if}
      </div>
      <div class="calendar-display-zone-row calendar-display-primary-zone">
        <SuggestField name="timezone" label="Primary time zone" bind:value={primary} placeholder="Server time zone" compact />
        <span class="calendar-display-primary-tag" aria-hidden="true">Primary</span>
      </div>
      {#each zones as zone, index (zone.id)}
        <div class="calendar-display-zone-row">
          <SuggestField fieldId={zoneId(zone.id)} name="secondary_timezone" label="Additional time zone" bind:value={zone.value}
            placeholder="Search time zones" compact />
          <button type="button" class="calendar-display-remove" id={zoneId(zone.id) + "-remove"}
            aria-label={zone.value ? "Remove time zone " + zone.value : "Remove time zone"}
            title={zone.value ? "Remove " + zone.value : "Remove time zone"} onclick={() => removeZone(index)}><Icon name="x-mark" class="size-4" /></button>
        </div>
      {/each}
    </section>
  </form>

  {#snippet footer()}
    <footer class="calendar-dialog-footer calendar-display-footer">
      <button type="button" class="calendar-control" disabled={saving} onclick={cancel}>Cancel</button>
      <button type="submit" form={formId} class="calendar-control calendar-primary" disabled={busy || saving || scopeChanged}>{saving ? "Applying…" : "Apply display"}</button>
    </footer>
  {/snippet}
</Modal>
