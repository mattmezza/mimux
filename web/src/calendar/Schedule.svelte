<script>
  import { tick, untrack } from "svelte";
  import EmptyState from "../EmptyState.svelte";
  import Icon from "../Icon.svelte";
  import { navigate } from "../api.js";
  import Card from "./Card.svelte";
  import Location from "./Location.svelte";
  import Modal from "./Modal.svelte";
  import Status from "./Status.svelte";
  import { calendarPath, dateKey } from "./calendar.js";
  import { calendarGrid } from "./grid.js";
  import { calendarGestures } from "./gestures.js";

  let { view, busy, submit, pinned, toggleZones, saveDensity, setToolbarHidden, scrollReset } = $props();
  let area = $state(null);
  let edge = $state(null);
  let zoom = $state("");
  let confirmation = $state(null);
  let previousTop = 0;
  let initialized = false;
  let mobile = $derived(view.Query.Viewport === "mobile");
  let range = $derived(view.Query.Layout + ":" + dateKey(view.Query.Date));
  let days = $derived(view.Days ?? []);
  let months = $derived(view.Months ?? []);
  let zones = $derived(view.SecondaryZones ?? []);
  let confirmed = $derived(view.SlotMinutes);
  let first = true;

  function confirm() {
    return new Promise((resolve) => confirmation = resolve);
  }

  function settle(result) {
    const resolve = confirmation;
    confirmation = null;
    resolve?.(result);
  }

  $effect(() => () => settle(false));

  $effect(() => {
    const currentRange = range;
    const reset = scrollReset;
    const scroller = area;
    if (!scroller) return;
    let active = true;
    initialized = false;
    setToolbarHidden(false);
    void tick().then(() => {
      if (!active) return;
      if (currentRange.startsWith("agenda:")) {
        scroller.querySelector("[data-calendar-agenda-today]")?.scrollIntoView({ block: "start" });
      } else {
        const timeline = scroller.querySelector("[data-calendar-timeline]");
        if (timeline) {
          const now = timeline.querySelector(".calendar-now");
          const selectedDate = currentRange.split(":")[1];
          const hour = now?.parentElement.dataset.calendarSlotDate === selectedDate ? Math.max(0, Number(now.dataset.calendarMinute) / 60 - 1) : 8;
          scroller.scrollTop = timeline.querySelector(".calendar-hour").offsetHeight * hour;
          if (matchMedia("(max-width: 767px)").matches) {
            const heading = timeline.querySelector(`[data-calendar-day-heading="${selectedDate}"]`);
            const corner = timeline.querySelector(".calendar-corner");
            if (heading) scroller.scrollLeft = heading.offsetLeft - corner.offsetWidth;
          }
        } else if (!first || reset) {
          scroller.scrollTop = 0;
        }
      }
      first = false;
      previousTop = scroller.scrollTop;
      requestAnimationFrame(() => { if (active) initialized = true; });
    });
    return () => { active = false; };
  });

  let gridOptions = $derived({ open: navigate, change: submit, confirm, busy, zone: view.Query.TimeZone });
  let gestureOptions = $derived({
    busy, mobile, densities: view.DensityOptions, saveDensity,
    zoomHint: (text) => zoom = text, edgeHint: (state) => edge = state,
    step: (direction) => navigate(direction === "previous" ? view.PreviousURL : view.NextURL),
  });

  function gridAttachment(element) {
    const interaction = calendarGrid(element, untrack(() => gridOptions));
    $effect(() => interaction.update(gridOptions));
    return interaction.destroy;
  }

  function gesturesAttachment(element) {
    const interaction = calendarGestures(element, untrack(() => gestureOptions));
    $effect(() => interaction.update(gestureOptions));
    return interaction.destroy;
  }

  function scrolled(event) {
    const scroller = event.currentTarget;
    const top = Math.max(0, Math.min(scroller.scrollTop, scroller.scrollHeight - scroller.clientHeight));
    const delta = top - previousTop;
    previousTop = top;
    if (initialized && mobile && !busy && !zoom && delta && scroller.scrollHeight > scroller.clientHeight + 80) setToolbarHidden(delta > 0);
  }
</script>

<section class="calendar-schedule" aria-label="Schedule" {@attach gridAttachment} {@attach gesturesAttachment}>
  {#if edge}<span class="calendar-gesture-hint calendar-edge-hint" data-direction={edge.direction} data-ready={edge.ready ? "" : undefined} aria-hidden="true">{edge.direction === "previous" ? "← " + view.PreviousLabel : "→ " + view.NextLabel}</span>{/if}
  {#if zoom}<output class="calendar-gesture-hint calendar-zoom-hint">{zoom}</output>{/if}
  {#if view.TimedGrid}
    <div class="calendar-scroll" bind:this={area} onscroll={scrolled} data-calendar-scroll data-calendar-columns={view.ColumnCount}>
      <div class="calendar-timeline" style:--calendar-columns={view.ColumnCount} style:--calendar-secondary-count={zones.length}
        style:--calendar-grid-height={view.WeekHeight + "px"} style:--calendar-hour-height={view.HourPixels + "px"}
        style:--calendar-slot-minutes={confirmed} data-calendar-zones-pinned={pinned ? "" : undefined}
        data-calendar-timeline data-calendar-density={confirmed} data-calendar-clock-zone={view.ClockZone} data-calendar-clock-offset={view.ClockOffset}>
        <div class="calendar-timeline-header">
          <div class="calendar-timeline-row calendar-week-head">
            <div class="calendar-corner calendar-time-zone-columns">
              {#if zones.length}
                <button type="button" class="calendar-zone-toggle" aria-pressed={pinned} aria-label={"Additional time zones (primary: " + view.TimeZone + ")"} title="Pin additional time zones" onclick={toggleZones}>
                  <span>{view.PrimaryZoneLabel}</span><Icon name="chevron-down" class="size-3" />
                </button>
              {:else}<span title={view.TimeZone}>{view.PrimaryZoneLabel}</span>{/if}
              {#each zones as zone}<span class="calendar-secondary-time" title={zone.id} aria-label={zone.label}>{zone.short_label}</span>{/each}
            </div>
            {#each days as day (day.DateKey)}
              <a class="calendar-day-heading" href={day.DayURL} data-calendar-day-heading={day.DateKey} title={day.Label} aria-current={day.Today ? "date" : undefined}>
                <span>{day.CompactLabel.split(",")[0]}</span><strong>{Number(day.DateKey.slice(-2))}</strong>
              </a>
            {/each}
          </div>
          <div class="calendar-timeline-row calendar-all-day">
            <span class="calendar-corner">All day</span>
            {#each days as day (day.DateKey)}
              <div class="calendar-all-day-cell" data-calendar-slot="day" data-calendar-slot-date={day.DateKey} data-calendar-new={view.CanCreate ? day.NewURL : undefined}>
                {#each day.AllDay ?? [] as card}<Card {card} kind="all-day" />{/each}
                {#if view.CanCreate}<a class="calendar-empty-day" href={day.NewURL} aria-label={"New all-day event on " + day.Label}>+</a>{/if}
              </div>
            {/each}
          </div>
        </div>
        <div class="calendar-timeline-row calendar-time-grid">
          <div class="calendar-hours calendar-corner" aria-label="Time scales">
            {#each view.HourRows ?? [] as hour}
              <div class="calendar-hour calendar-time-zone-columns"><span>{hour.Label}</span>{#each hour.Secondary ?? [] as value}<span class="calendar-secondary-time">{value}</span>{/each}</div>
            {/each}
          </div>
          {#each days as day (day.DateKey)}
            <div class="calendar-time-column" aria-label={day.Label} data-calendar-slot="time" data-calendar-slot-date={day.DateKey} data-calendar-new={view.CanCreate ? day.NewURL : undefined}>
              {#each day.Timed ?? [] as card}<Card {card} kind="time" />{/each}
            </div>
          {/each}
        </div>
      </div>
    </div>
  {:else if view.MonthGrid || view.YearGrid}
    <div class="calendar-scroll calendar-month-scroll" bind:this={area} onscroll={scrolled} data-calendar-scroll>
      <div class={view.YearGrid ? "calendar-year" : "calendar-months"}>
        {#each months as month (month.Date)}
          <section class={["calendar-month", view.Display.week_numbers && "calendar-numbered-weeks"]} aria-label={month.Title}>
            {#if view.YearGrid}<h2><a href={month.URL} aria-label={month.Title}><span class="calendar-desktop-only">{month.Title}</span><span class="calendar-mobile-only">{month.CompactTitle}</span></a></h2>{/if}
            <div class="calendar-month-week calendar-month-days" aria-hidden="true">
              {#if view.Display.week_numbers}<span>#</span>{/if}{#each view.Weekdays ?? [] as weekday}<span>{weekday}</span>{/each}
            </div>
            {#each month.Weeks ?? [] as week}
              <div class="calendar-month-week">
                {#if view.Display.week_numbers}<span class="calendar-month-week-number" title={"Week " + week[0].WeekNumber}>{week[0].WeekNumber}</span>{/if}
                {#each week as day (day.DateKey)}
                  <div class={["calendar-month-day", day.OutsideMonth && "calendar-outside-month"]}
                    data-calendar-slot={view.YearGrid ? undefined : "day"} data-calendar-slot-date={day.DateKey} data-calendar-new={view.CanCreate && !view.YearGrid ? day.NewURL : undefined}>
                    <div class="calendar-month-day-nav">
                      <a class="calendar-month-date" href={day.DayURL} title={day.Label} aria-label={day.Label + (day.EventCount ? `, ${day.EventCount} events` : "") + (day.InvitationNeedsResponse ? ", invitation needs a response" : "")}
                        aria-current={day.Today ? "date" : undefined}>{Number(day.DateKey.slice(-2))}</a>
                      {#if view.CanCreate && !view.YearGrid}<a class="calendar-empty-day" href={day.NewURL} aria-label={"New all-day event on " + day.Label}>+</a>{/if}
                    </div>
                    {#if view.YearGrid}
                      {#if day.EventCount && !day.OutsideMonth}<span class="calendar-year-dot" data-calendar-ends-at={Date.parse(day.LatestEnd.At)} data-calendar-past={day.LatestEnd.Past ? "" : undefined} data-calendar-rsvp={day.InvitationNeedsResponse ? "needs-action" : undefined} aria-hidden="true"></span>{/if}
                    {:else}
                      {#each day.Preview ?? [] as card}<Card {card} kind="month" />{/each}
                      {#if day.More}<a class="calendar-day-more" href={day.DayURL}>+{day.More} more</a>{/if}
                    {/if}
                  </div>
                {/each}
              </div>
            {/each}
          </section>
        {/each}
      </div>
    </div>
  {:else}
    <div class="calendar-scroll calendar-agenda" bind:this={area} onscroll={scrolled} data-calendar-scroll>
      {#if !view.HasEvents}
        <div class="flex min-h-full">
          <EmptyState icon="calendar-days" title={view.EmptyMessage}
            description={view.WeekNumber ? (view.WeekNumber === view.EndWeekNumber ? `Week ${view.WeekNumber}` : `Weeks ${view.WeekNumber}–${view.EndWeekNumber}`) : undefined}>
            {#if view.Query.Filtered}<a class="calendar-control" href={calendarPath(view.BackURL, { filter: null, source: null })}>Show all calendars</a>{/if}
            {#if view.CanCreate}<a class="calendar-control calendar-primary calendar-new" href={view.NewURL}>New event</a>{/if}
          </EmptyState>
        </div>
      {:else}
        {#each days.filter((day) => day.Agenda?.length) as day (day.DateKey)}
          <section class="calendar-agenda-group">
            <h2 class="calendar-agenda-day" data-calendar-agenda-today={day.Today ? "" : undefined}>{day.Today ? "Today · " : ""}
              <span class="calendar-desktop-only">{day.Label}</span><span class="calendar-mobile-only">{day.CompactLabel}</span>
              {#if view.Display.week_numbers}<span class="calendar-week-number" title={"Week " + day.WeekNumber}>W{day.WeekNumber}</span>{/if}
            </h2>
            <ul>
              {#each day.Agenda as card}
                <li class="calendar-agenda-item" data-calendar-color={card.Color} data-calendar-ends-at={Date.parse(card.EndTiming.At)} data-calendar-past={card.EndTiming.Past ? "" : undefined}>
                  <details class="calendar-agenda-event">
                    <summary>
                      <span class="calendar-event-time">{card.Time}</span>
                      <span class="min-w-0">
                        <strong class="block font-medium text-zinc-100 wrap-anywhere">{card.title}</strong>
                        <small class="text-zinc-400">{card.CalendarName}</small>
                        {#if card.Status}<Status class="calendar-agenda-status" status={card.StatusKey} label={card.Status} />{/if}
                      </span>
                      <Icon name="chevron-down" class="size-3" />
                    </summary>
                    <div class="calendar-agenda-details">
                      {#if card.location}<p class="text-xs text-zinc-400 wrap-anywhere"><Location value={card.location} /></p>{/if}
                      {#if card.description}<p class="line-clamp-3 whitespace-pre-wrap wrap-anywhere">{card.description}</p>{/if}
                      <a class="calendar-action-button workspace-field" href={card.DetailURL}>{card.MailActivity ? "Review invitation" : "Event details"} <Icon name="chevron-right" class="size-4" /></a>
                    </div>
                  </details>
                  <a class="calendar-agenda-edit" href={card.EditURL || card.DetailURL} aria-label={(card.can_edit ? "Edit " : "Open ") + card.title}><Icon name={card.can_edit ? "pencil-square" : "chevron-right"} class="size-4" /></a>
                  {#if card.ActionURL}<a class="calendar-card-action calendar-agenda-action" href={card.ActionURL} aria-label={"Actions for " + card.title}><Icon name="ellipsis-horizontal" class="size-4" /></a>{/if}
                </li>
              {/each}
            </ul>
          </section>
        {/each}
      {/if}
    </div>
  {/if}
</section>

{#if confirmation}
  <Modal title="Update meeting time?" close={() => settle(false)} class="calendar-removal-dialog">
    <p class="calendar-dialog-content">Your calendar provider will notify guests about the new time.</p>
    {#snippet footer()}
      <footer class="calendar-dialog-footer">
        <button type="button" class="calendar-control" onclick={() => settle(false)}>Cancel</button>
        <button type="button" class="calendar-control calendar-primary" onclick={() => settle(true)}>Update and notify</button>
      </footer>
    {/snippet}
  </Modal>
{/if}
