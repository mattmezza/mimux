// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  const root = document.querySelector("[data-calendar-workspace]");
  if (!root || !window.htmx) return;
  root.dataset.calendarGestures = "";

  const mobile = matchMedia("(max-width: 767px)");
  const areaSelector = "[data-calendar-scroll]";
  const timelineSelector = "[data-calendar-timeline]";
  const edgeThreshold = 72;
  let touch;
  let zoom;
  let wheel;
  const densityOptions = () => [...root.querySelectorAll("[data-calendar-display] [name=density] option")];

  function canNavigate() {
    return !root.querySelector("dialog[open], #calendar-body[aria-busy], [data-calendar-mutation][aria-busy]")
      && !root.hasAttribute("data-calendar-dragging");
  }

  function timeCoordinate(area, y) {
    const grid = area.querySelector(".calendar-time-grid").getBoundingClientRect();
    const header = area.querySelector(".calendar-timeline-header").getBoundingClientRect();
    const origin = Math.max(y, header.bottom);
    return { offset: origin - area.getBoundingClientRect().top, fraction: (origin - grid.top) / grid.height };
  }

  function setDensity(area, timeline, density, origin) {
    timeline.dataset.calendarDensity = density.value;
    const height = Number(density.dataset.calendarHourPixels);
    timeline.style.setProperty("--calendar-hour-height", `${height}px`);
    timeline.style.setProperty("--calendar-grid-height", `${height * 24}px`);
    timeline.style.setProperty("--calendar-slot-minutes", density.value);
    const grid = area.querySelector(".calendar-time-grid").getBoundingClientRect();
    area.scrollTop += grid.top - area.getBoundingClientRect().top + grid.height * origin.fraction - origin.offset;
  }

  function showZoom(area, index, origin) {
    const timeline = area.querySelector(timelineSelector);
    const form = root.querySelector("[data-calendar-density-form]");
    const options = densityOptions();
    const density = options[Math.min(options.length - 1, Math.max(0, index))];
    const current = options.find(option => option.value === timeline.dataset.calendarDensity);
    if (!form || !density || !current || zoom?.saving) return;
    if (density === current && !zoom) return;
    zoom ||= { area, timeline, form, settled: current };
    const hint = area.parentElement.querySelector("[data-calendar-zoom-hint]");
    hint.hidden = false;
    hint.textContent = density.textContent.trim();
    zoom.density = density;
    zoom.origin = origin;
    setDensity(area, timeline, density, origin);
  }

  function finishZoom() {
    if (!zoom || zoom.saving) return;
    const state = zoom;
    const { area, timeline, form, settled, density } = state;
    const hint = area.parentElement?.querySelector("[data-calendar-zoom-hint]");
    if (!hint) return;
    hint.hidden = true;
    if (settled === density) {
      zoom = null;
      return;
    }
    state.saving = true;
    const restore = () => {
      // A successful or rejected request replaces the schedule. A connection
      // failure leaves this preview attached and restores the confirmed density.
      if (area.isConnected) setDensity(area, timeline, settled, state.origin);
      if (zoom === state) zoom = null;
    };
    window.htmx.ajax("POST", form.action, {
      source: form, target: "#calendar-body", swap: "outerHTML show:none", values: { density: density.value },
    }).then(restore, restore);
  }

  function densityIndex(area) {
    const density = area.querySelector(timelineSelector).dataset.calendarDensity;
    return densityOptions().findIndex(option => option.value === density);
  }

  root.addEventListener("wheel", (event) => {
    const area = event.target.closest(areaSelector);
    if (!event.ctrlKey || !area?.querySelector(timelineSelector)) return;
    event.preventDefault();
    if (!canNavigate() || zoom?.saving || touch?.pinch) return;
    const previous = wheel?.delta || 0;
    clearTimeout(wheel?.timer);
    const pixels = event.deltaY * (event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? area.clientHeight : 1);
    const delta = Math.sign(previous) === Math.sign(pixels) ? previous + pixels : pixels;
    const step = Math.abs(delta) >= 40 ? Math.sign(delta) : 0;
    if (step) showZoom(area, densityIndex(area) + step, timeCoordinate(area, event.clientY));
    wheel = { delta: step ? 0 : delta, timer: setTimeout(() => { wheel = null; finishZoom(); }, 225) };
  }, { passive: false });

  function midpoint(first, second) {
    return {
      x: (first.clientX + second.clientX) / 2,
      y: (first.clientY + second.clientY) / 2,
      distance: Math.hypot(first.clientX - second.clientX, first.clientY - second.clientY),
    };
  }

  function showEdge(state, direction, distance) {
    const hint = state.area.parentElement.querySelector("[data-calendar-edge-hint]");
    const progress = Math.min(distance / edgeThreshold, 1);
    const ready = progress === 1;
    state.edge = { direction, distance, ready };
    hint.hidden = distance < 8;
    if (hint.dataset.direction !== direction) {
      hint.dataset.direction = direction;
      const label = root.querySelector(`#calendar-${direction}`).getAttribute("aria-label");
      hint.textContent = `${direction === "previous" ? "←" : "→"} ${label}`;
    }
    hint.toggleAttribute("data-ready", ready);
    hint.style.setProperty("--calendar-edge-accent", `${progress * 100}%`);
    hint.style.setProperty("--calendar-edge-scale", String(.82 + .25 * progress));
  }

  function clearEdge(state) {
    const hint = state.area.parentElement?.querySelector("[data-calendar-edge-hint]");
    if (hint) hint.hidden = true;
    state.edge = null;
  }

  root.addEventListener("touchstart", (event) => {
    const area = event.target.closest(areaSelector);
    if (!area || zoom?.saving) return;
    if (event.touches.length === 1) {
      if (!canNavigate()) return;
      const finger = event.touches[0];
      touch = { area, id: finger.identifier, x: finger.clientX, y: finger.clientY, lastX: finger.clientX };
      return;
    }
    if ((touch && touch.area !== area) || event.touches.length !== 2) return;
    if (touch) clearEdge(touch);
    if (!area.querySelector(timelineSelector)) return;
    root.dispatchEvent(new Event("calendar:gesturestart"));
    if (!canNavigate()) return;
    const [first, second] = event.touches;
    const { x, y, distance } = midpoint(first, second);
    touch = { area, pinch: {
      ids: [first.identifier, second.identifier], distance: Math.max(distance, 18),
      x, left: area.scrollLeft, index: densityIndex(area), origin: timeCoordinate(area, y),
    } };
    clearTimeout(wheel?.timer);
    wheel = null;
    if (event.cancelable) event.preventDefault();
  }, { passive: false });

  root.addEventListener("touchmove", (event) => {
    if (!touch?.area.isConnected) return;
    const { area, pinch } = touch;
    if (pinch) {
      if (event.cancelable) event.preventDefault();
      const fingers = pinch.ids.map(id => Array.from(event.touches).find(finger => finger.identifier === id));
      if (fingers.some(finger => !finger)) return;
      const { x, y, distance } = midpoint(...fingers);
      const steps = Math.round(Math.log(Math.max(18, distance) / pinch.distance) / Math.log(1.42));
      const origin = { ...pinch.origin, offset: Math.max(y, area.querySelector(".calendar-timeline-header").getBoundingClientRect().bottom) - area.getBoundingClientRect().top };
      showZoom(area, pinch.index - steps, origin);
      if (zoom) area.scrollLeft = pinch.left + pinch.x - x;
      return;
    }
    if (!mobile.matches || !canNavigate() || event.touches.length !== 1) return;
    const finger = event.touches[0];
    if (finger.identifier !== touch.id) return;
    const x = finger.clientX;
    const dx = x - touch.x;
    const dy = finger.clientY - touch.y;
    if (!touch.axis && Math.hypot(dx, dy) >= 10) {
      touch.axis = Math.abs(dx) > Math.abs(dy) * 1.25 ? "x" : "y";
      root.dispatchEvent(new Event("calendar:gesturestart"));
    }
    if (touch.axis !== "x") return;
    const moved = x - touch.lastX;
    touch.lastX = x;
    const remaining = area.scrollWidth - area.clientWidth - area.scrollLeft;
    const direction = touch.edge?.direction || (moved > 0 ? "previous" : "next");
    const atEdge = direction === "previous" ? area.scrollLeft <= 2 : remaining <= 2;
    const extra = direction === "previous" ? moved : -moved;
    const distance = atEdge ? (touch.edge?.distance || 0) + extra : 0;
    if (distance <= 0) {
      clearEdge(touch);
      return;
    }
    if (event.cancelable && area.scrollWidth <= area.clientWidth + 2) event.preventDefault();
    showEdge(touch, direction, distance);
  }, { passive: false });

  function finishTouch(event) {
    if (!touch || (touch.pinch && event.touches.length > 0 && event.type !== "touchcancel")) return;
    const state = touch;
    touch = null;
    if (state.pinch) {
      finishZoom();
      return;
    }
    const edge = state.edge;
    if (event.type === "touchend" && state.area.isConnected && edge?.ready && canNavigate()) {
      const link = root.querySelector(`#calendar-${edge.direction}`);
      state.area.parentElement.querySelector("[data-calendar-edge-hint]").setAttribute("data-released", "");
      link.setAttribute("data-calendar-edge-navigation", "");
      link.click();
      link.removeAttribute("data-calendar-edge-navigation");
    } else clearEdge(state);
  }

  root.addEventListener("touchend", finishTouch);
  root.addEventListener("touchcancel", finishTouch);
  function clearReleasedEdge(event) {
    if (!event.detail.requestConfig?.elt?.matches("#calendar-next, #calendar-previous")) return;
    const hint = root.querySelector("[data-calendar-edge-hint][data-released]");
    if (!hint) return;
    hint.hidden = true;
    hint.removeAttribute("data-released");
  }
  for (const name of ["htmx:afterRequest", "htmx:sendError", "htmx:timeout", "htmx:sendAbort"]) {
    document.addEventListener(name, clearReleasedEdge);
  }
  root.addEventListener("htmx:beforeSwap", (event) => {
    if (zoom?.saving && event.detail.requestConfig?.elt === zoom.form && event.detail.xhr.status >= 400) {
      setDensity(zoom.area, zoom.timeline, zoom.settled, zoom.origin);
    }
  });
  root.addEventListener("calendar:layout", () => {
    touch = null;
    zoom = null;
    clearTimeout(wheel?.timer);
    wheel = null;
  });
})();
