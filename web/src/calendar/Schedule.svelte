<script>
  import { tick, untrack } from "svelte";
  import { navigate } from "../api.js";
  import Modal from "./Modal.svelte";
  import Period from "./Period.svelte";
  import { dateKey } from "./calendar.js";
  import { calendarGrid } from "./grid.js";
  import { calendarGestures } from "./gestures.js";

  let { view, periods, alignment, onperiod, busy, submit, pinned, toggleZones, density, saveDensity, setToolbarHidden } = $props();
  let area = $state(null);
  let edge = $state(null);
  let zoom = $state("");
  let confirmation = $state(null);
  let mobile = $derived(view.Query.Viewport === "mobile");
  let allDayRows = $derived(Math.min(5, Math.max(0, ...(view.Days ?? []).map((day) => day.AllDay?.length || 0))
    + (view.CanCreate ? 1 : 0)));
  let previousTop = 0;
  let aligning = false;
  let settleTimer;
  let alignedRequest;
  let laidOutAxis;
  let laidOutAllDayRows;
  let laidOutPeriod;
  let movingTo;

  function confirm() {
    return new Promise((resolve) => confirmation = resolve);
  }

  function settle(result) {
    const resolve = confirmation;
    confirmation = null;
    resolve?.(result);
  }

  $effect(() => () => { settle(false); clearTimeout(settleTimer); });

  function panels(scroller) {
    return [...scroller.querySelectorAll("[data-calendar-period]")];
  }

  function panelFor(scroller, key) {
    return panels(scroller).find((panel) => panel.dataset.calendarPeriod === key);
  }

  function offset(scroller, node, axis) {
    const box = node.getBoundingClientRect();
    const viewport = scroller.getBoundingClientRect();
    return axis === "x" ? box.left - viewport.left : box.top - viewport.top;
  }

  function position(scroller, panel, axis, inset = 0) {
    return (axis === "x" ? scroller.scrollLeft : scroller.scrollTop) + offset(scroller, panel, axis) - inset;
  }

  $effect.pre(() => {
    const scroller = area;
    const axis = view.TimedGrid ? "x" : "y";
    const key = view.BackURL;
    const request = alignment;
    const windowSize = periods.length;
    const zonesPinned = pinned;
    if (!scroller || !windowSize) return;
    // An all-day row may change height when a busier week becomes current.
    const allDayHeight = allDayRows;
    let active = true;
    const target = panelFor(scroller, key);
    const previous = panelFor(scroller, laidOutPeriod);
    const anchor = target || previous;
    const inset = anchor ? offset(scroller, anchor, axis) : 0;
    const shouldAlign = request !== alignedRequest || !anchor || axis !== laidOutAxis;
    const animate = target && previous && axis === laidOutAxis
      && ((shouldAlign && request?.animate) || movingTo === key)
      && !matchMedia("(prefers-reduced-motion: reduce)").matches;
    const timeInset = anchor?.querySelector(".calendar-time-grid")?.getBoundingClientRect().top;
    const hadPinnedZones = target?.hasAttribute("data-calendar-zones-pinned");
    aligning = true;
    clearTimeout(settleTimer);
    scroller.dataset.calendarAligning = "";

    void tick().then(() => {
      if (!active) return;
      const panel = panelFor(scroller, key);
      if (!panel) {
        delete scroller.dataset.calendarAligning;
        aligning = false;
        return;
      }
      movingTo = animate ? key : null;
      const selectedDate = dateKey(untrack(() => view.Query.Date));
      if (axis === "x") {
        const heading = panel.querySelector(`[data-calendar-day-heading="${selectedDate}"]`);
        const gutter = panel.querySelector(".calendar-corner").offsetWidth;
        const dayOffset = untrack(() => mobile) && heading ? heading.offsetLeft - gutter : 0;
        const left = position(scroller, panel, axis) + dayOffset;
        if (shouldAlign && (request?.resetTime || axis !== laidOutAxis)) {
          const hour = panel.querySelector(".calendar-hour");
          const now = panel.querySelector(`[data-calendar-slot-date="${selectedDate}"] .calendar-now`);
          const minute = now ? Math.max(0, Number(now.dataset.calendarMinute) - 60) : 480;
          scroller.scrollTop = hour.offsetHeight * minute / 60;
        } else if (timeInset !== undefined && allDayHeight !== laidOutAllDayRows) {
          scroller.scrollTop += panel.querySelector(".calendar-time-grid").getBoundingClientRect().top - timeInset;
        }
        if (!shouldAlign || animate) {
          const oldGutter = untrack(() => view.SecondaryZones?.length ?? 0);
          const change = zonesPinned === hadPinnedZones || !oldGutter ? 0
            : gutter / (zonesPinned ? oldGutter + 1 : 1) * oldGutter * (zonesPinned ? 1 : -1);
          const keepLeft = position(scroller, panel, axis, inset) + (inset < -1 ? change : 0);
          if (Math.abs(scroller.scrollLeft - keepLeft) > .5) scroller.scrollLeft = keepLeft;
        }
        if (shouldAlign || animate) scroller.scrollTo({ left, behavior: animate ? "smooth" : "instant" });
      } else {
        const today = shouldAlign && untrack(() => view.AgendaView) && panel.querySelector("[data-calendar-agenda-today]");
        const top = position(scroller, today || panel, axis);
        if (!shouldAlign || animate) {
          const keepTop = position(scroller, panel, axis, inset);
          if (Math.abs(scroller.scrollTop - keepTop) > .5) scroller.scrollTop = keepTop;
        }
        if (shouldAlign || animate) scroller.scrollTo({ top, behavior: animate ? "smooth" : "instant" });
      }
      laidOutAxis = axis;
      laidOutAllDayRows = allDayHeight;
      laidOutPeriod = key;
      alignedRequest = request;
      previousTop = scroller.scrollTop;
      if (shouldAlign) setToolbarHidden(false);
      requestAnimationFrame(() => {
        if (!active) return;
        delete scroller.dataset.calendarAligning;
        aligning = false;
      });
    });
    return () => { active = false; };
  });

  // Keep the prefetched dates available visually without adding offscreen
  // controls to the tab order. Visible neighboring cards remain interactive.
  $effect(() => {
    const scroller = area;
    const active = view.BackURL;
    if (!scroller || !periods.length) return;
    const observer = new IntersectionObserver((entries) => {
      for (const { target, intersectionRect } of entries) {
        target.inert = target.dataset.calendarPeriod !== active
          && (intersectionRect.width < 1 || intersectionRect.height < 1)
          && !target.contains(document.activeElement);
      }
    }, { root: scroller, threshold: [0, 0.001] });
    for (const panel of panels(scroller)) {
      if (panel.dataset.calendarPeriod === active) panel.inert = false;
      observer.observe(panel);
    }
    return () => observer.disconnect();
  });

  let gridOptions = $derived({ open: navigate, change: submit, confirm, busy, zone: view.Query.TimeZone });
  let gestureOptions = $derived({
    busy, mobile, timed: view.TimedGrid, densities: view.DensityOptions, saveDensity,
    zoomHint: (text) => zoom = text, edgeHint: (state) => edge = state,
    step: (direction) => navigate(direction === "previous" ? view.PreviousURL : view.NextURL),
  });

  function gridAttachment(element) {
    const interaction = calendarGrid(element, untrack(() => gridOptions));
    $effect(() => {
      periods;
      interaction.update(gridOptions);
    });
    return interaction.destroy;
  }

  function gesturesAttachment(element) {
    const interaction = calendarGestures(element, untrack(() => gestureOptions));
    $effect(() => interaction.update(gestureOptions));
    return interaction.destroy;
  }

  function scrollSettled() {
    clearTimeout(settleTimer);
    movingTo = null;
    const scroller = area;
    if (!scroller || aligning || busy || zoom || scroller.closest("[data-calendar-dragging]") || document.querySelector("dialog:modal")) return;
    const axis = view.TimedGrid ? "x" : "y";
    const edge = axis === "x" ? Math.min(scroller.clientWidth / 8, 48) : 8;
    const panel = panels(scroller).find((panel) => {
      const start = offset(scroller, panel, axis);
      return start <= edge && start + (axis === "x" ? panel.offsetWidth : panel.offsetHeight) > edge;
    });
    if (panel) onperiod(panel.dataset.calendarPeriod);
  }

  function scrolled(event) {
    const scroller = event.currentTarget;
    const top = Math.max(0, Math.min(scroller.scrollTop, scroller.scrollHeight - scroller.clientHeight));
    const delta = top - previousTop;
    previousTop = top;
    if (aligning || busy || zoom) return;
    if (!movingTo && mobile && delta && scroller.scrollHeight > scroller.clientHeight + 80) setToolbarHidden(delta > 0);
    // Fallback for WebKit versions without scrollend.
    if (!("onscrollend" in scroller)) {
      clearTimeout(settleTimer);
      settleTimer = setTimeout(scrollSettled, 180);
    }
  }
</script>

<section class="calendar-schedule" aria-label="Schedule" {@attach gridAttachment} {@attach gesturesAttachment}>
  {#if edge}<span class="calendar-gesture-hint calendar-edge-hint" data-direction={edge.direction} data-ready={edge.ready ? "" : undefined} aria-hidden="true">{edge.direction === "previous" ? "← " + view.PreviousLabel : "→ " + view.NextLabel}</span>{/if}
  {#if zoom}<output class="calendar-gesture-hint calendar-zoom-hint">{zoom}</output>{/if}
  <div class="calendar-scroll" bind:this={area} onscroll={scrolled} onscrollend={scrollSettled} data-calendar-scroll
    data-calendar-axis={view.TimedGrid ? "x" : "y"} data-calendar-layout={view.Query.Layout} data-calendar-columns={view.TimedGrid ? view.ColumnCount : undefined}
    data-calendar-zooming={zoom ? "" : undefined} style:--calendar-all-day-rows={allDayRows}>
    <div class="calendar-period-strip">
      {#each periods as period (period.BackURL)}
        <Period view={period} {pinned} {toggleZones} {density} />
      {/each}
    </div>
  </div>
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
