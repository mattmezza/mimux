// SPDX-License-Identifier: AGPL-3.0-only
const minutesPerDay = 1440;
const slotSelector = "[data-calendar-slot]";
const slotDate = (slot) => Date.parse(slot.dataset.calendarSlotDate + "T00:00Z") / 60000;
const wallMinute = (value) => Date.parse(value + "Z") / 60000;
const wallTime = (minute) => new Date(minute * 60000).toISOString().slice(0, 16);
const clockTime = (minute) => wallTime(minute).slice(11);
const floorDay = (minute) => Math.floor(minute / minutesPerDay) * minutesPerDay;

export function gridRange(gesture, position) {
  const { card, step, kind, origin, start, end, operation } = gesture;
  if (!card) {
    const slotStart = (value) => Math.floor(value / step) * step;
    return { start: slotStart(Math.min(origin, position)), end: slotStart(Math.max(origin, position)) + step };
  }
  const offset = position - origin;
  if (operation === "move") {
    const shift = Math.round(offset / step) * step;
    if (!shift) return null;
    const dayOnly = kind === "day";
    const previewStart = dayOnly ? floorDay(start) : start;
    const previewEnd = dayOnly ? floorDay(end - 1) + minutesPerDay : end;
    return { start: previewStart + shift, end: previewEnd + shift, value: String(shift) };
  }
  const edge = operation === "start" ? start : end;
  const target = kind === "time" ? Math.round((edge + offset) / step) * step : edge + offset;
  const newStart = operation === "start" ? target : start;
  const newEnd = operation === "end" ? target : end;
  if (newEnd <= newStart || target === edge) return null;
  return { start: newStart, end: newEnd, value: wallTime(target) };
}

export function calendarGrid(root, options) {
  const events = new AbortController();
  const listen = (target, type, listener, options = {}) => {
    target.addEventListener(type, listener, { ...options, signal: events.signal });
  };
  let saving = false;

  let drag;
  let droppedCard;

  function updateClock() {
    const nowMillis = Date.now();
    const now = new Date(nowMillis);
    for (const card of root.querySelectorAll("[data-calendar-ends-at]")) {
      card.toggleAttribute("data-calendar-past", Number(card.dataset.calendarEndsAt) <= nowMillis);
    }
    const timelines = root.querySelectorAll("[data-calendar-timeline]");
    if (!timelines.length) return;
    const { calendarClockZone, calendarClockOffset } = timelines[0].dataset;
    let date, minute;
    if (calendarClockZone) {
      try {
        const formatter = new Intl.DateTimeFormat("en-CA", {
          timeZone: calendarClockZone, hourCycle: "h23", year: "numeric", month: "2-digit", day: "2-digit",
          hour: "2-digit", minute: "2-digit",
        });
        const parts = Object.fromEntries(formatter.formatToParts(now).map(part => [part.type, part.value]));
        date = `${parts.year}-${parts.month}-${parts.day}`;
        minute = Number(parts.hour) * 60 + Number(parts.minute);
      } catch { /* The server's offset also covers zones unavailable in the browser. */ }
    }
    if (date === undefined) {
      const local = new Date(now.getTime() + Number(calendarClockOffset) * 1000);
      date = local.toISOString().slice(0, 10);
      minute = local.getUTCHours() * 60 + local.getUTCMinutes();
    }
    for (const timeline of timelines) {
      const today = timeline.querySelector(`[data-calendar-slot="time"][data-calendar-slot-date="${date}"]`);
      let line = timeline.querySelector(".calendar-now");
      if (!today) {
        line?.remove();
        continue;
      }
      if (!line) {
        line = document.createElement("span");
        line.className = "calendar-now";
        line.setAttribute("role", "img");
      }
      if (line.parentElement !== today) today.append(line);
      line.dataset.calendarMinute = minute;
      line.style.setProperty("--calendar-now-top", (minute / minutesPerDay * 100) + "%");
      line.setAttribute("aria-label", `Current time ${clockTime(minute)}`);
    }
  }
  listen(root, "calendar:gesturestart", stopDrag);
  const clock = setInterval(updateClock, 15000);
  listen(document, "visibilitychange", () => { if (!document.hidden) updateClock(); });
  queueMicrotask(updateClock);

  function gridPoint(slot, y) {
    const day = slotDate(slot);
    if (slot.dataset.calendarSlot !== "time") return day;
    const rect = slot.getBoundingClientRect();
    return day + Math.max(0, Math.min(minutesPerDay - 0.01, (y - rect.top) / rect.height * minutesPerDay));
  }

  function clearPreview(area) {
    for (const item of area.querySelectorAll("[data-calendar-selected], [data-calendar-drag-source]")) {
      item.removeAttribute("data-calendar-selected");
      item.removeAttribute("data-calendar-drag-source");
    }
    for (const block of area.querySelectorAll(".calendar-selection")) block.remove();
  }

  function paint(gesture, change, pending = false) {
    clearPreview(gesture.area);
    const { start, end } = change;
    const { card, kind, area } = gesture;
    if (card) card.setAttribute("data-calendar-drag-source", "");
    const time = kind === "time";
    const label = card?.querySelector("strong").textContent;
    for (const slot of area.querySelectorAll(`[data-calendar-slot="${kind}"]`)) {
      const day = slotDate(slot);
      const from = Math.max(0, start - day);
      const until = Math.min(minutesPerDay, end - day);
      if (until <= from) continue;
      if (!time && !card) {
        slot.setAttribute("data-calendar-selected", "");
        continue;
      }
      const block = document.createElement("div");
      block.className = time ? "calendar-selection" : "calendar-selection calendar-day-preview";
      block.setAttribute("aria-hidden", "true");
      if (card) {
        block.dataset.calendarPreview = pending ? "pending" : "drag";
        block.dataset.calendarColor = card.dataset.calendarColor;
      }
      if (time) {
        block.style.setProperty("--selection-top", (from / minutesPerDay * 100) + "%");
        block.style.setProperty("--selection-height", ((until - from) / minutesPerDay * 100) + "%");
        block.textContent = `${clockTime(from)}–${until === minutesPerDay ? "24:00" : clockTime(until)}${label ? " · " + label : ""}`;
      } else block.textContent = label;
      slot.append(block);
    }
  }


  function updateDrag(gesture) {
    const slot = document.elementFromPoint(gesture.x, gesture.y)?.closest(slotSelector);
    gesture.overSlot = slot?.dataset.calendarSlot === gesture.kind && gesture.area.contains(slot);
    if (!gesture.overSlot) return;
    gesture.period = slot.closest("[data-calendar-period]")?.dataset.calendarPeriod;
    const change = gridRange(gesture, gridPoint(slot, gesture.y));
    if (gesture.change?.start === change?.start && gesture.change?.end === change?.end) return;
    gesture.change = change;
    if (change) paint(gesture, change);
    else clearPreview(gesture.area);
  }

  function autoScroll(gesture) {
    if (drag !== gesture) return;
    const rect = gesture.area.getBoundingClientRect();
    const timeline = gesture.slot.closest("[data-calendar-timeline]");
    const horizontal = timeline?.querySelector(".calendar-corner").offsetWidth || 0;
    const header = timeline?.querySelector(".calendar-timeline-header").offsetHeight || 0;
    const speed = (point, start, end) => {
      const margin = 36;
      if (point < start + margin) return Math.max(-12, (point - start - margin) / 3);
      if (point > end - margin) return Math.min(12, (point - end + margin) / 3);
      return 0;
    };
    if (gesture.x >= rect.left && gesture.x <= rect.right && gesture.y >= rect.top && gesture.y <= rect.bottom) {
      const left = speed(gesture.x, rect.left + horizontal, rect.right);
      const top = gesture.slot.matches(".calendar-all-day-cell") ? 0 : speed(gesture.y, rect.top + header, rect.bottom);
      const before = [gesture.area.scrollLeft, gesture.area.scrollTop];
      if (left || top) gesture.area.scrollBy(left, top);
      if (before[0] !== gesture.area.scrollLeft || before[1] !== gesture.area.scrollTop) updateDrag(gesture);
    }
    gesture.frame = requestAnimationFrame(() => autoScroll(gesture));
  }

  function openSelection(gesture, change) {
    const url = new URL(gesture.slot.dataset.calendarNew, location.origin);
    const start = wallTime(change.start);
    const end = wallTime(gesture.kind === "day" ? change.end - minutesPerDay : change.end);
    url.searchParams.set("start_date", start.slice(0, 10));
    url.searchParams.set("end_date", end.slice(0, 10));
    if (gesture.kind === "time") {
      url.searchParams.delete("all_day");
      url.searchParams.set("start_time", start.slice(11));
      url.searchParams.set("end_time", end.slice(11));
    }
    options.open(url.pathname + url.search);
  }

  async function confirmChange(gesture, change) {
    if (!gesture.card.isConnected || saving) return;
    saving = true;
    try {
      const notify = gesture.card.hasAttribute("data-calendar-notifies-guests");
      if (notify) {
        paint(gesture, change);
        if (!await options.confirm()) return;
      }
      paint(gesture, change, true);
      await options.change(gesture.card.dataset.calendarGridEdit, {
        operation: gesture.operation,
        value: change.value,
        revision: gesture.card.dataset.calendarRevision,
        notify: notify ? "1" : "0",
        zone: options.zone || "Local",
      }, { focusPeriod: gesture.period });
    } finally {
      clearPreview(gesture.area);
      saving = false;
    }
  }

  function stopDrag() {
    if (!drag) return;
    clearTimeout(drag.hold);
    cancelAnimationFrame(drag.frame);
    clearPreview(drag.area);
    delete root.dataset.calendarDragging;
    drag = null;
  }

  listen(root, "pointerdown", (event) => {
    if (!event.isPrimary || event.button !== 0 || drag || event.target.closest("[data-calendar-location-link], [data-calendar-event-actions]") || saving || options.busy || document.querySelector("dialog:modal")) return;
    const slot = event.target.closest(slotSelector);
    if (!slot) return;
    const card = event.target.closest("[data-calendar-grid-edit]");
    if (!card && (!slot.dataset.calendarNew || event.target.closest("a, button, input"))) return;
    const kind = slot.dataset.calendarSlot;
    const step = kind === "time" ? Number(slot.closest("[data-calendar-timeline]").dataset.calendarDensity) : minutesPerDay;
    const origin = gridPoint(slot, event.clientY);
    const operation = event.target.closest("[data-calendar-resize]")?.dataset.calendarResize || "move";
    const touch = event.pointerType === "touch";
    const gesture = { id: event.pointerId, card, slot, kind, step, origin, operation, touch, area: slot.closest("[data-calendar-scroll]"),
      initialX: event.clientX, initialY: event.clientY, x: event.clientX, y: event.clientY, overSlot: true,
      start: card ? wallMinute(card.dataset.calendarStart) : undefined,
      end: card ? wallMinute(card.dataset.calendarEnd) : undefined,
    };
    drag = gesture;
    if (!touch && !card) {
      event.preventDefault();
      gesture.change = gridRange(gesture, origin);
      paint(gesture, gesture.change);
    }
    if (touch) gesture.hold = setTimeout(() => {
      if (drag !== gesture) return;
      gesture.active = true;
      root.dataset.calendarDragging = "1";
      updateDrag(gesture);
    }, 350);
  });

  listen(document, "pointermove", (event) => {
    const gesture = drag;
    if (gesture?.id !== event.pointerId) return;
    const distance = Math.hypot(event.clientX - gesture.initialX, event.clientY - gesture.initialY);
    if (!gesture.active && distance < (gesture.touch ? 10 : 4)) return;
    if (!gesture.active && gesture.touch) {
      stopDrag(); // A swipe before the hold threshold scrolls the calendar.
      return;
    }
    gesture.active = true;
    gesture.x = event.clientX;
    gesture.y = event.clientY;
    root.dataset.calendarDragging = "1";
    updateDrag(gesture);
    if (!gesture.frame) autoScroll(gesture);
  });

  listen(root, "touchmove", (event) => {
    if (drag?.active && event.cancelable) event.preventDefault();
  }, { passive: false });
  listen(root, "contextmenu", (event) => {
    if (drag?.touch && event.target.closest(slotSelector)) event.preventDefault();
  });
  listen(root, "click", (event) => {
    if (event.detail && droppedCard?.element.contains(event.target) && performance.now() < droppedCard.until) {
      droppedCard = null;
      event.preventDefault();
      event.stopImmediatePropagation();
    }
  }, { capture: true });

  listen(document, "pointerup", (event) => {
    const gesture = drag;
    if (gesture?.id !== event.pointerId) return;
    if (gesture.active) {
      gesture.x = event.clientX;
      gesture.y = event.clientY;
      updateDrag(gesture);
    }
    stopDrag();
    if (gesture.card) {
      if (!gesture.active) return;
      droppedCard = { element: gesture.card, until: performance.now() + 450 };
      if (gesture.overSlot && gesture.change) confirmChange(gesture, gesture.change);
      return;
    }
    if (gesture.overSlot) openSelection(gesture, gesture.change || gridRange(gesture, gesture.origin));
  });
  listen(document, "pointercancel", (event) => { if (drag?.id === event.pointerId) stopDrag(); });
  listen(document, "keydown", (event) => { if (event.key === "Escape") stopDrag(); });
  listen(window, "blur", stopDrag);
  return {
    update(next) {
      options = next;
      queueMicrotask(updateClock);
    },
    destroy() {
      stopDrag();
      clearInterval(clock);
      events.abort();
    },
  };
}
