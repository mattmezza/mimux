<script>
  import Icon from "../Icon.svelte";
  let { repeat } = $props();
  let frequency = $state("none");
  let end = $state("never");
  let monthly = $state("date");
  let interval = $state("1");
  const days = [
    ["MO", "Monday"], ["TU", "Tuesday"], ["WE", "Wednesday"], ["TH", "Thursday"],
    ["FR", "Friday"], ["SA", "Saturday"], ["SU", "Sunday"],
  ];
  const frequencies = { none: "Does not repeat", daily: "Daily", weekly: "Weekly", monthly: "Monthly", yearly: "Yearly", custom: "Custom schedule" };
  const units = { daily: "day", weekly: "week", monthly: "month", yearly: "year" };
  $effect(() => {
    frequency = repeat.Frequency;
    end = repeat.EndMode;
    monthly = repeat.MonthMode;
    interval = repeat.Interval;
  });
</script>

<details class="calendar-editor-option calendar-repeat">
  <summary><span class="calendar-text-action">Repeat{frequency !== "none" ? " · " + frequencies[frequency] : ""}</span><Icon name="chevron-down" class="size-3" /></summary>
  <div class="calendar-repeat-panel">
    <div class="calendar-repeat-controls">
      <label class="calendar-field">Frequency
        <select name="repeat_frequency" class="workspace-field" bind:value={frequency}>
          {#each Object.entries(frequencies) as [id, label]}
            {#if id !== "custom" || repeat.CustomAvailable}<option value={id}>{label}</option>{/if}
          {/each}
        </select>
      </label>
      {#if units[frequency]}
        <label class="calendar-field">Every
          <span class="calendar-repeat-interval">
            <input type="number" min="1" max="999" name="repeat_interval" class="workspace-field" bind:value={interval} />
            <span>{units[frequency]}{Number(interval) === 1 ? "" : "s"}</span>
          </span>
        </label>
        <div class="calendar-repeat-ending">
          <label class="calendar-field">Ends
            <select class="workspace-field" name="repeat_end" bind:value={end}>
              <option value="never">Never</option><option value="date">On a date</option><option value="count">After a number</option>
            </select>
          </label>
          {#if end === "date"}
            <label class="calendar-field" data-repeat-end="date">Last date<input type="date" name="repeat_until" value={repeat.Until} class="workspace-field" required /></label>
          {:else if end === "count"}
            <label class="calendar-field" data-repeat-end="count">Events<input type="number" min="1" max="10000" name="repeat_count" value={repeat.Count} class="workspace-field" required /></label>
          {/if}
        </div>
      {/if}
    </div>
    {#if frequency === "custom"}
      <p class="calendar-repeat-hint">The event keeps its imported repeat schedule.</p>
    {:else if frequency === "weekly"}
      <fieldset class="calendar-repeat-weekdays">
        <legend>Repeat on</legend>
        <div class="calendar-repeat-days">
          {#each days as [id, name]}<label class="calendar-repeat-day"><input type="checkbox" name="repeat_weekday" value={id} aria-label={name} checked={repeat.Weekdays?.includes(id)} /><span aria-hidden="true">{name.slice(0, 3)}</span></label>{/each}
        </div>
        <p class="calendar-repeat-hint">Leave blank to use the event’s start weekday.</p>
      </fieldset>
    {:else if frequency === "monthly"}
      <fieldset class="calendar-repeat-month">
        <legend>Repeat on</legend>
        <label class="calendar-field"><span class="sr-only">Monthly repeat pattern</span>
          <select class="workspace-field" name="repeat_month_mode" bind:value={monthly}>
            <option value="date">Day of the month</option><option value="weekday">Weekday of the month</option>
          </select>
        </label>
        {#if monthly === "date"}
          <label class="calendar-field">Day of the month<input type="number" min="1" max="31" name="repeat_month_date" value={repeat.MonthDate} class="workspace-field" /></label>
        {:else}
          <div class="calendar-repeat-row">
            <label class="calendar-field">Week<select class="workspace-field" name="repeat_ordinal" value={repeat.Ordinal}>
              {#each ["First", "Second", "Third", "Fourth", "Fifth", "Last"] as label, i}<option value={i === 5 ? "-1" : String(i+1)}>{label}</option>{/each}
            </select></label>
            <label class="calendar-field">Weekday<select class="workspace-field" name="repeat_month_weekday" value={repeat.MonthWeekday}>
              {#each days as [id, name]}<option value={id}>{name}</option>{/each}
            </select></label>
          </div>
        {/if}
      </fieldset>
    {/if}
  </div>
</details>
