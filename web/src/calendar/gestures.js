// SPDX-License-Identifier: AGPL-3.0-only
export function calendarGestures(root, options) {
  const controller = new AbortController();
  const listen = (type, handler) => root.addEventListener(type, handler, { passive: false, signal: controller.signal });
  let fingers;
  let wheel;
  let preview;
  let timer;
  let disposed = false;

  function relativePosition(area, timeline, y) {
    const grid = timeline.querySelector(".calendar-time-grid").getBoundingClientRect();
    const header = timeline.querySelector(".calendar-timeline-header").getBoundingClientRect();
    const point = Math.max(y, header.bottom);
    return { offset: point - area.getBoundingClientRect().top, fraction: (point - grid.top) / grid.height };
  }

  function applyDensity(area, timeline, density, origin) {
    for (const period of area.querySelectorAll("[data-calendar-timeline]")) {
      period.dataset.calendarDensity = density.Minutes;
      period.style.setProperty("--calendar-hour-height", density.HourPixels + "px");
      period.style.setProperty("--calendar-grid-height", density.HourPixels * 24 + "px");
      period.style.setProperty("--calendar-slot-minutes", density.Minutes);
    }
    const grid = timeline.querySelector(".calendar-time-grid").getBoundingClientRect();
    area.scrollTop += grid.top - area.getBoundingClientRect().top + grid.height * origin.fraction - origin.offset;
  }

  function showDensity(area, timeline, index, origin) {
    const densities = options.densities;
    const density = densities[Math.max(0, Math.min(index, densities.length - 1))];
    const current = densities.find((item) => item.Minutes === Number(timeline.dataset.calendarDensity));
    if (!density || !current || preview?.saving || current === density) return;
    preview ??= { area, timeline, original: current };
    Object.assign(preview, { density, origin });
    options.zoomHint(density.Label);
    applyDensity(area, timeline, density, origin);
  }

  async function saveDensity() {
    const state = preview;
    if (!state || state.saving) return;
    options.zoomHint("");
    if (state.density === state.original) {
      preview = null;
      return;
    }
    state.saving = true;
    const saved = await options.saveDensity(state.density);
    if (!saved && !disposed && state.timeline.isConnected) applyDensity(state.area, state.timeline, state.original, state.origin);
    if (preview === state) preview = null;
  }

  function available() {
    return !options.busy && !preview?.saving && !root.hasAttribute("data-calendar-dragging") && !document.querySelector("dialog:modal");
  }

  function densityIndex(timeline) {
    const density = Number(timeline.dataset.calendarDensity);
    return options.densities.findIndex((entry) => entry.Minutes === density);
  }

  listen("wheel", (event) => {
    const area = event.target.closest("[data-calendar-scroll]");
    const timeline = event.target.closest("[data-calendar-timeline]");
    if (!event.ctrlKey || !area || !timeline) return;
    event.preventDefault();
    if (!available() || fingers?.pinch) return;
    const delta = event.deltaY * (event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? area.clientHeight : 1);
    wheel = Math.sign(wheel) === Math.sign(delta) ? wheel + delta : delta;
    if (Math.abs(wheel) >= 40) {
      showDensity(area, timeline, densityIndex(timeline) + Math.sign(wheel), relativePosition(area, timeline, event.clientY));
      wheel = 0;
    }
    clearTimeout(timer);
    timer = setTimeout(() => { wheel = 0; void saveDensity(); }, 225);
  });

  function distance(first, second) {
    return Math.max(18, Math.hypot(first.clientX - second.clientX, first.clientY - second.clientY));
  }

  listen("touchstart", (event) => {
    const area = event.target.closest("[data-calendar-scroll]");
    if (!area || preview?.saving) return;
    const timeline = event.target.closest("[data-calendar-timeline]");
    if (event.touches.length === 1 && available()) {
      const touch = event.touches[0];
      fingers = { area, firstX: touch.clientX, firstY: touch.clientY, lastX: touch.clientX, excess: 0 };
    } else if (event.touches.length === 2 && timeline) {
      root.dispatchEvent(new Event("calendar:gesturestart"));
      if (!available()) return;
      const [first, second] = event.touches;
      fingers = {
        area, timeline, pinch: true, distance: distance(first, second), index: densityIndex(timeline),
        initialX: (first.clientX + second.clientX) / 2, left: area.scrollLeft,
        origin: relativePosition(area, timeline, (first.clientY + second.clientY) / 2),
      };
      if (event.cancelable) event.preventDefault();
    }
  });

  listen("touchmove", (event) => {
    const state = fingers;
    if (!state || !available()) return;
    const { area, timeline } = state;
    if (state.pinch && event.touches.length === 2) {
      if (event.cancelable) event.preventDefault();
      const [first, second] = event.touches;
      const steps = Math.round(Math.log(distance(first, second) / state.distance) / Math.log(1.42));
      const origin = relativePosition(area, timeline, (first.clientY + second.clientY) / 2);
      showDensity(area, timeline, state.index - steps, { ...origin, fraction: state.origin.fraction });
      if (preview) area.scrollLeft = state.left + state.initialX - (first.clientX + second.clientX) / 2;
      return;
    }
    if (state.pinch || options.timed || !options.mobile || event.touches.length !== 1) return;
    const touch = event.touches[0];
    const x = touch.clientX - state.firstX;
    const y = touch.clientY - state.firstY;
    if (!state.axis && Math.hypot(x, y) >= 10) {
      state.axis = Math.abs(x) > Math.abs(y) * 1.25 ? "x" : "y";
      root.dispatchEvent(new Event("calendar:gesturestart"));
    }
    if (state.axis !== "x") return;
    const delta = touch.clientX - state.lastX;
    state.lastX = touch.clientX;
    const direction = state.excess ? state.direction : delta > 0 ? "previous" : "next";
    const atEdge = direction === "previous" ? area.scrollLeft <= 2 : area.scrollWidth - area.clientWidth - area.scrollLeft <= 2;
    state.excess = atEdge ? Math.max(0, state.excess + (direction === "previous" ? delta : -delta)) : 0;
    state.direction = direction;
    if (event.cancelable && state.excess > 0 && area.scrollWidth <= area.clientWidth + 2) event.preventDefault();
    options.edgeHint(state.excess > 8 ? { direction, ready: state.excess >= 72 } : null);
  });

  function finish(event) {
    if (event.type === "touchend" && fingers?.pinch && event.touches.length) return;
    const state = fingers;
    fingers = null;
    options.edgeHint(null);
    if (state?.pinch) void saveDensity();
    else if (event.type === "touchend" && state?.excess >= 72 && available()) options.step(state.direction);
  }
  listen("touchend", finish);
  listen("touchcancel", finish);

  return {
    update(next) { options = next; },
    destroy() {
      disposed = true;
      controller.abort();
      clearTimeout(timer);
    },
  };
}
