// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  const root = document.querySelector("[data-calendar-workspace]");
  if (!root) return;
  const desktop = matchMedia("(min-width: 768px)");
  const requests = new Map();
  const zoneQueries = new Map();
  const zoneInputs = new WeakMap();
  let lastTrigger;
  let lastScroll;
  let nextZoneListID = 0;
  let showMobileZones = false;
  let editor;
  let historyPosition = history.state?.calendarPosition ?? 0;
  let interruptedHistoryPosition;

  const getBody = () => root.querySelector("#calendar-body");
  const isWorkspaceTarget = (target) => target?.id === "calendar-body" || target?.id === "calendar-overlay";
  const setSidebar = (open) => {
    if (desktop.matches) {
      root.dataset.calendarSidebar = open ? "open" : "closed";
      try { localStorage.setItem("mimux.calendarSidebar", root.dataset.calendarSidebar); } catch {}
    } else {
      root.dataset.calendarMobileSidebar = open ? "open" : "closed";
    }
    syncSidebarToggle();
  };
  function syncSidebarToggle() {
    const open = desktop.matches ? root.dataset.calendarSidebar !== "closed" : root.dataset.calendarMobileSidebar === "open";
    const toggle = root.querySelector("header [data-calendar-sidebar-toggle]");
    toggle?.setAttribute("aria-expanded", String(open));
    toggle?.setAttribute("aria-label", open ? "Hide calendars" : "Show calendars");
    if (toggle) toggle.title = open ? "Hide calendars" : "Show calendars";
  }

  function syncZoneVisibility() {
    const toggle = root.querySelector("[data-calendar-zone-toggle]");
    if (!toggle) return;
    const timeline = toggle.closest("[data-calendar-timeline]");
    const pending = timeline.dataset.calendarZonesPending;
    const pinned = pending === undefined ? timeline.hasAttribute("data-calendar-zones-pinned") : pending === "1";
    timeline.toggleAttribute("data-calendar-zones-mobile", !desktop.matches && showMobileZones);
    toggle.setAttribute("aria-pressed", String(desktop.matches ? pinned : showMobileZones));
    toggle.title = desktop.matches
      ? pinned ? "Unpin additional time zones" : "Pin additional time zones"
      : showMobileZones ? "Hide additional time zones" : "Show additional time zones";
  }

  function setTimedFields(form) {
    const allDay = form.elements.all_day.checked;
    for (const field of form.querySelectorAll("[data-calendar-timed]")) {
      field.hidden = allDay;
      for (const input of field.querySelectorAll("input")) input.disabled = allDay;
    }
    form.querySelector("[data-calendar-end-label]").textContent = allDay ? "Last day" : "End date";
  }

  function captureScroll() {
    const body = getBody();
    const area = body?.querySelector("[data-calendar-scroll]");
    if (area) lastScroll = {
      date: body.dataset.calendarDate, view: body.dataset.calendarView,
      top: area.scrollTop, left: area.scrollLeft, density: body.querySelector("[data-calendar-density]")?.dataset.calendarDensity,
      rowHeight: body.querySelector(".calendar-hour")?.getBoundingClientRect().height,
    };
  }

  function prepareSchedule() {
    const body = getBody();
    const area = body?.querySelector("[data-calendar-scroll]");
    if (!area || area.dataset.calendarReady) return;
    area.dataset.calendarReady = "1";
    const sameRange = lastScroll?.date === body.dataset.calendarDate && lastScroll?.view === body.dataset.calendarView;
    const timeline = area.querySelector("[data-calendar-timeline]");
    const height = timeline?.querySelector(".calendar-hour")?.getBoundingClientRect().height;
    if (sameRange) {
      if (lastScroll.rowHeight && height && lastScroll.density !== timeline.dataset.calendarDensity) {
        area.scrollTop = lastScroll.top / lastScroll.rowHeight * height;
      } else {
        area.scrollTop = lastScroll.top;
      }
      area.scrollLeft = lastScroll.left;
      return;
    }
    if (!timeline) return;
    area.scrollTop = (height || 0) * 8;
    if (!desktop.matches) {
      const headings = [...timeline.querySelectorAll("[data-calendar-day-heading]")];
      const day = headings.find(heading => heading.dataset.calendarDayHeading === body.dataset.calendarDate);
      const gutter = timeline.querySelector(".calendar-corner");
      if (day && gutter) area.scrollLeft = day.offsetLeft - gutter.offsetWidth;
    }
  }

  function editorValues(form) {
    return JSON.stringify([...new FormData(form)]);
  }

  function editorIsDirty() {
    return editor?.form.isConnected && editor.baseline !== editorValues(editor.form);
  }

  function mutationInProgress() {
    return [...requests.values()].some(state => state.mutation);
  }

  function editorNeedsLeaveGuard() {
    return editorIsDirty() || editor?.form.hasAttribute("aria-busy");
  }

  function confirmPageLeave(event) {
    if (!editorNeedsLeaveGuard()) return;
    event.preventDefault();
    event.returnValue = "";
  }

  function syncPageLeaveGuard() {
    if (editorNeedsLeaveGuard()) window.addEventListener("beforeunload", confirmPageLeave);
    else window.removeEventListener("beforeunload", confirmPageLeave);
  }

  function confirmDiscard(leave) {
    if (mutationInProgress()) return;
    if (!editorIsDirty()) {
      leave();
      return;
    }
    const confirm = root.querySelector("[data-calendar-discard-dialog]");
    if (confirm.open) return;
    confirm.returnValue = "";
    confirm.showModal();
    confirm.addEventListener("close", () => {
      if (confirm.returnValue === "discard") leave();
    }, { once: true });
  }

  function prepareDialog(baseline) {
    const dialog = root.querySelector("[data-calendar-dialog]");
    if (!editor?.form.isConnected) editor = null;
    if (!dialog || dialog.dataset.calendarReady) return;
    dialog.dataset.calendarReady = "1";
    const form = dialog.querySelector("[data-calendar-editor]");
    if (form) {
      setTimedFields(form);
      editor = { form, baseline: baseline ?? editorValues(form) };
    }
    if (typeof dialog.showModal === "function") {
      if (dialog.open) dialog.close();
      dialog.showModal();
    }
    dialog.addEventListener("cancel", (event) => {
      event.preventDefault();
      dialog.querySelector("[data-calendar-back]")?.click();
    });
    let backdropPressed = false;
    function onBackdrop(event) {
      if (!desktop.matches || event.target !== dialog) return false;
      const { left, right, top, bottom } = dialog.getBoundingClientRect();
      return event.clientX < left || event.clientX > right || event.clientY < top || event.clientY > bottom;
    }
    dialog.addEventListener("pointerdown", (event) => { backdropPressed = onBackdrop(event); });
    dialog.addEventListener("click", (event) => {
      if (backdropPressed && onBackdrop(event)) dialog.querySelector("[data-calendar-back]")?.click();
      backdropPressed = false;
    });
    const error = dialog.querySelector("[role=alert]");
    if (error) error.focus({ preventScroll: true });
    else if (desktop.matches) form?.querySelector("[data-calendar-autofocus]")?.focus({ preventScroll: true });
    else dialog.querySelector("[data-calendar-back]")?.focus({ preventScroll: true });
  }

  function updateZoneButtons(container) {
    const form = container.closest("[data-calendar-display]");
    if (form) form.querySelector("[data-calendar-add-zone]").disabled = container.children.length >= 3;
  }

  function openCommand(command) {
    const dialog = command.querySelector("dialog");
    if (dialog.open) return;
    command.open = true;
    dialog.showModal();
  }

  function prepareCommands() {
    for (const command of root.querySelectorAll("[data-calendar-command]")) {
      if (command.dataset.calendarReady) continue;
      command.dataset.calendarReady = "1";
      const dialog = command.querySelector("dialog");
      dialog.addEventListener("close", () => { if (!dialog.open) command.open = false; });
      dialog.addEventListener("cancel", (event) => {
        if (mutationInProgress()) event.preventDefault();
      });
      let pressedBackdrop;
      dialog.addEventListener("pointerdown", (event) => { pressedBackdrop = event.target === dialog; });
      dialog.addEventListener("click", (event) => {
        if (pressedBackdrop && event.target === dialog && !mutationInProgress()) dialog.close();
        pressedBackdrop = false;
      });
      if (command.open) openCommand(command);
    }
  }

  function hydrate(editorBaseline) {
    for (const field of root.querySelectorAll("[data-calendar-zone]")) {
      const list = field.querySelector("[role=listbox]");
      if (list.id) continue;
      list.id = "calendar-zones-" + ++nextZoneListID;
      field.querySelector("input").setAttribute("aria-controls", list.id);
    }
    const secondary = root.querySelector("[data-calendar-secondary]");
    if (secondary) updateZoneButtons(secondary);
    syncZoneVisibility();
    prepareSchedule();
    prepareDialog(editorBaseline);
    prepareCommands();
    syncPageLeaveGuard();
    syncSidebarToggle();
  }

  root.dataset.calendarEnhanced = "1";
  try { root.dataset.calendarSidebar = localStorage.getItem("mimux.calendarSidebar") || "open"; }
  catch { root.dataset.calendarSidebar = "open"; }
  desktop.addEventListener("change", () => {
    showMobileZones = false;
    syncZoneVisibility();
    syncSidebarToggle();
  });
  hydrate();
  if (location.hash === "#calendar-display") {
    const display = root.querySelector("#calendar-display");
    if (display) openCommand(display);
  }

  function renderActivity(state, message, error = false) {
    const indicator = state.indicator;
    if (!indicator?.isConnected) return;
    indicator.hidden = false;
    indicator.toggleAttribute("data-error", error);
    indicator.querySelector("[data-calendar-network-message]").textContent = message;
  }

  function finish(info, message) {
    const state = requests.get(info?.xhr);
    if (!state) return;
    requests.delete(info.xhr);
    clearTimeout(state.timer);
    clearTimeout(state.slow);
    if (state.pin) {
      const timeline = state.pin.closest("[data-calendar-timeline]");
      if (info.xhr.status === 204) {
        timeline.toggleAttribute("data-calendar-zones-pinned", state.pin.elements.pinned.value === "1");
        state.pin.elements.pinned.value = timeline.hasAttribute("data-calendar-zones-pinned") ? "0" : "1";
      }
      delete timeline.dataset.calendarZonesPending;
      syncZoneVisibility();
    }
    if (message) resetSources(state.sourceForm);
    for (const button of state.buttons) button.disabled = false;
    if (state.editorFields) state.editorFields.inert = false;
    if (![...requests.values()].some(req => req.busy === state.busy)) state.busy?.removeAttribute("aria-busy");
    syncPageLeaveGuard();
    const active = [...requests.values()].some(req => req.indicator === state.indicator);
    if (!active && state.indicator) {
      if (message) renderActivity(state, message, true);
      else state.indicator.hidden = true;
    }
  }

  function resetSources(form) {
    if (!form) return;
    for (const input of form.querySelectorAll("input[type=checkbox]")) input.checked = input.defaultChecked;
  }

  document.addEventListener("htmx:beforeRequest", (event) => {
    const info = event.detail;
    if (!isWorkspaceTarget(info.target)) return;
    const sourceForm = info.elt?.closest("[data-calendar-source-form]");
    if (mutationInProgress()) {
      resetSources(sourceForm);
      event.preventDefault();
      return;
    }
    const form = info.elt?.closest("[data-calendar-mutation]");
    const mutation = form?.dataset.calendarMutation;
    for (const [xhr, active] of requests) {
      if (active.sourceForm !== sourceForm) resetSources(active.sourceForm);
      xhr.abort();
    }
    const dialog = root.querySelector("dialog[open]:has([data-calendar-modal-network])");
    const indicator = dialog?.querySelector("[data-calendar-modal-network]") || root.querySelector("[data-calendar-network]");
    const busy = form || info.target;
    const buttons = form ? [...form.querySelectorAll("button[type=submit]:enabled")] : [];
    const pin = form?.matches("[data-calendar-zone-pin]") ? form : null;
    const editorFields = form?.querySelector(".calendar-editor-fields");
    const state = { indicator, busy, buttons, mutation, pin, sourceForm, editorFields };
    if (pin) {
      pin.closest("[data-calendar-timeline]").dataset.calendarZonesPending = pin.elements.pinned.value;
      syncZoneVisibility();
    }
    for (const button of buttons) button.disabled = true;
    if (editorFields) editorFields.inert = true;
    busy?.setAttribute("aria-busy", "true");
    requests.set(info.xhr, state);
    syncPageLeaveGuard();
    const action = mutation || (info.target.id === "calendar-overlay" ? "Opening event" : "Loading calendar");
    if (mutation) renderActivity(state, action + "…");
    else state.timer = setTimeout(() => renderActivity(state, action + "…"), 140);
    state.slow = setTimeout(() => renderActivity(state, mutation ? action + "… Waiting for confirmation." : action + "… Still waiting for the server."), 2200);
  });

  document.addEventListener("htmx:beforeSwap", (event) => {
    const info = event.detail;
    if (!isWorkspaceTarget(info.target)) return;
    if (info.xhr.getResponseHeader("X-Workspace-Swap") === "true") {
      info.shouldSwap = true;
      info.isError = false;
    }
    if (info.target.id === "calendar-body" && info.shouldSwap) {
      captureScroll();
      root.querySelector("[data-calendar-command] dialog[open]")?.close();
    }
  });
  document.addEventListener("htmx:afterRequest", (event) => {
    const info = event.detail;
    if (!info.xhr.status) return;
    if (requests.get(info.xhr)?.pin && info.xhr.status !== 204) {
      finish(info, "Couldn’t save time zone display. Try again.");
    } else if (info.failed && info.xhr.getResponseHeader("X-Workspace-Swap") !== "true") {
      finish(info, "Couldn’t load the calendar. Try again.");
    } else finish(info);
  });
  function connectionError(info, message) {
    finish(info, requests.get(info?.xhr)?.mutation
      ? message + " The change couldn’t be confirmed. Check Calendar before trying again."
      : message + " Try again.");
  }
  document.addEventListener("htmx:sendError", (event) => connectionError(event.detail, "Connection lost."));
  document.addEventListener("htmx:timeout", (event) => connectionError(event.detail, "The request timed out."));
  document.addEventListener("htmx:sendAbort", (event) => finish(event.detail));
  document.addEventListener("htmx:afterSwap", (event) => {
    const { target, requestConfig, xhr } = event.detail;
    if (!isWorkspaceTarget(target)) return;
    if (!requestConfig?.elt?.matches("[data-calendar-source-form]")) setSidebarAfterNavigation();
    // An unsuccessful edit returns a new form with the user's input. Keep
    // comparing against the original values until a save succeeds.
    const baseline = xhr.status >= 400 && requestConfig?.elt === editor?.form ? editor?.baseline : undefined;
    hydrate(baseline);
    root.querySelector("[data-calendar-display-error]")?.focus({ preventScroll: true });
  });
  document.addEventListener("htmx:historyRestore", () => {
    lastScroll = null;
    markHistoryPosition();
    hydrate();
  });

  // HTMX writes its own state during a push or replace. Keep an index on each
  // Calendar entry so a browser Back gesture can pause before restoring it.
  function markHistoryPosition() {
    history.replaceState({ ...history.state, calendarPosition: historyPosition }, "");
  }
  markHistoryPosition();
  document.addEventListener("htmx:beforeHistoryUpdate", markHistoryPosition);
  document.addEventListener("htmx:pushedIntoHistory", () => {
    historyPosition++;
    markHistoryPosition();
  });
  document.addEventListener("htmx:replacedInHistory", markHistoryPosition);
  window.addEventListener("popstate", (event) => {
    const position = event.state?.calendarPosition;
    if (position === undefined) return;
    if (interruptedHistoryPosition !== undefined) {
      event.stopImmediatePropagation();
      if (position !== historyPosition) {
        history.go(historyPosition - position);
        return;
      }
      const destination = interruptedHistoryPosition;
      interruptedHistoryPosition = undefined;
      confirmDiscard(() => {
        if (editor) editor.baseline = editorValues(editor.form);
        syncPageLeaveGuard();
        history.go(destination - historyPosition);
      });
    } else if (position !== historyPosition && editorNeedsLeaveGuard()) {
      event.stopImmediatePropagation();
      interruptedHistoryPosition = position;
      history.go(historyPosition - position);
    } else {
      historyPosition = position;
    }
  }, { capture: true });
  function setSidebarAfterNavigation() {
    if (root.dataset.calendarMobileSidebar === "open" && !desktop.matches) setSidebar(false);
  }

  function rememberTrigger(trigger) {
    if (!root.querySelector("[data-calendar-dialog]")) lastTrigger = trigger;
  }
  function closeDialog(link) {
    for (const xhr of requests.keys()) xhr.abort();
    const overlay = link.closest("#calendar-overlay");
    overlay.querySelector("dialog")?.close();
    overlay.replaceChildren();
    editor = null;
    syncPageLeaveGuard();
    history.replaceState(history.state, "", link.href);
    if (lastTrigger?.isConnected) lastTrigger.focus({ preventScroll: true });
    else root.querySelector(".calendar-toolbar a[aria-label]")?.focus({ preventScroll: true });
  }

  root.addEventListener("click", (event) => {
    const command = event.target.closest("[data-calendar-command] > summary")?.parentElement;
    if (command) {
      event.preventDefault();
      openCommand(command);
      return;
    }
    if (event.target.closest("[data-calendar-command-close]")) {
      if (!mutationInProgress()) event.target.closest("dialog").close();
      return;
    }
    const toggle = event.target.closest("[data-calendar-sidebar-toggle]");
    if (toggle) {
      const open = desktop.matches ? root.dataset.calendarSidebar !== "closed" : root.dataset.calendarMobileSidebar === "open";
      setSidebar(!open);
      if (!desktop.matches) {
        const focus = open ? root.querySelector("header [data-calendar-sidebar-toggle]") : root.querySelector(".calendar-source-settings");
        focus?.focus();
      }
      return;
    }
    if (!desktop.matches && event.target.closest("[data-calendar-zone-toggle]")) {
      event.preventDefault();
      showMobileZones = !showMobileZones;
      syncZoneVisibility();
      return;
    }
    const back = event.target.closest("[data-calendar-back]");
    if (back && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey && event.button === 0) {
      event.preventDefault();
      event.stopPropagation();
      confirmDiscard(() => closeDialog(back));
      return;
    }
    const link = event.target.closest("[data-calendar-open]");
    if (link) rememberTrigger(link);

    const add = event.target.closest("[data-calendar-add-zone]");
    if (add) addSecondaryZone(add);
    const remove = event.target.closest("[data-calendar-remove-zone]");
    if (remove) {
      const row = remove.closest("[data-calendar-secondary-field]");
      const container = row.parentElement;
      row.remove();
      updateZoneButtons(container);
      container.closest("form").querySelector("[data-calendar-add-zone]").focus();
    }
    for (const menu of root.querySelectorAll("[data-calendar-menu][open]")) {
      if (!menu.contains(event.target)) menu.open = false;
    }
  }, true);

  root.addEventListener("change", (event) => {
    const form = event.target.closest("form");
    if (event.target.name === "all_day" && form?.matches("[data-calendar-editor]")) setTimedFields(form);
    if (editor?.form === form) syncPageLeaveGuard();
  });
  root.addEventListener("input", (event) => {
    if (editor?.form.contains(event.target)) syncPageLeaveGuard();
  });
  document.addEventListener("htmx:confirm", (event) => {
    const { elt, issueRequest } = event.detail;
    if (!elt.matches("[data-calendar-open]") || !elt.closest("[data-calendar-dialog]") || !editorIsDirty()) return;
    event.preventDefault();
    confirmDiscard(() => issueRequest(true));
  });

  function addSecondaryZone(button) {
    const form = button.closest("form");
    const container = form.querySelector("[data-calendar-secondary]");
    if (container.children.length >= 3) return;
    const template = root.querySelector("[data-calendar-zone-template]");
    container.append(template.content.cloneNode(true));
    hydrate();
    container.lastElementChild.querySelector("input").focus();
  }

  function zoneState(input) {
    if (!zoneInputs.has(input)) zoneInputs.set(input, { position: -1 });
    return zoneInputs.get(input);
  }
  function zoneList(input) { return input.closest("[data-calendar-zone]").querySelector("[role=listbox]"); }
  function hideZones(input) {
    const state = zoneState(input);
    clearTimeout(state.timer);
    state.request?.abort();
    zoneList(input).hidden = true;
    input.setAttribute("aria-expanded", "false");
    input.removeAttribute("aria-activedescendant");
  }
  function highlightZone(input, step) {
    const state = zoneState(input);
    const items = [...zoneList(input).querySelectorAll("[role=option]")];
    if (!items.length) return;
    state.position = (state.position < 0 ? (step > 0 ? 0 : items.length - 1) : (state.position + step + items.length) % items.length);
    items.forEach((item, idx) => item.setAttribute("aria-selected", String(idx === state.position)));
    const selected = items[state.position];
    input.setAttribute("aria-activedescendant", selected.id);
    selected.scrollIntoView({ block: "nearest" });
  }
  function chooseZone(input, value) {
    input.value = value;
    hideZones(input);
    input.dispatchEvent(new Event("change", { bubbles: true }));
  }
  function paintZones(input, choices, message) {
    const list = zoneList(input);
    zoneState(input).position = -1;
    input.removeAttribute("aria-activedescendant");
    const items = choices.map((choice, idx) => {
      const option = document.createElement("span");
      option.id = list.id + "-" + idx;
      option.className = "calendar-zone-option";
      option.setAttribute("role", "option");
      option.setAttribute("aria-selected", "false");
      option.dataset.zoneValue = choice.id;
      option.textContent = choice.label;
      option.addEventListener("pointerdown", (event) => event.preventDefault());
      option.addEventListener("click", () => chooseZone(input, choice.id));
      return option;
    });
    if (!items.length) {
      const status = document.createElement("span");
      status.setAttribute("role", "status");
      status.className = "calendar-zone-message";
      status.textContent = message;
      items.push(status);
    }
    list.replaceChildren(...items);
    list.hidden = false;
    input.setAttribute("aria-expanded", "true");
  }
  function searchZones(input) {
    const state = zoneState(input);
    clearTimeout(state.timer);
    state.request?.abort();
    const query = input.value.trim();
    if (zoneQueries.has(query)) {
      paintZones(input, zoneQueries.get(query), "No matching time zones");
      return;
    }
    state.timer = setTimeout(async () => {
      const controller = new AbortController();
      state.request = controller;
      paintZones(input, [], "Finding time zones…");
      try {
        const url = new URL("/calendar/timezones", location.origin);
        url.searchParams.set("q", query);
        const response = await fetch(url, { signal: controller.signal, headers: { Accept: "application/json" } });
        if (!response.ok) throw new Error("Calendar time zones unavailable");
        const choices = await response.json();
        if (controller.signal.aborted) return;
        if (zoneQueries.size >= 48) zoneQueries.delete(zoneQueries.keys().next().value);
        zoneQueries.set(query, choices);
        paintZones(input, choices, "No matching time zones");
      } catch (error) {
        if (error.name !== "AbortError") paintZones(input, [], "Couldn’t load time zones");
      }
    }, 120);
  }
  root.addEventListener("focusin", (event) => {
    if (event.target.matches("[data-calendar-zone] input")) searchZones(event.target);
  });
  root.addEventListener("focusout", (event) => {
    if (event.target.matches("[data-calendar-zone] input")) hideZones(event.target);
  });
  root.addEventListener("input", (event) => {
    if (event.target.matches("[data-calendar-zone] input")) searchZones(event.target);
  });

  document.addEventListener("keydown", (event) => {
    if (event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey) return;
    const input = event.target.closest?.("[data-calendar-zone] input");
    if (input) {
      const list = zoneList(input);
      if (event.key === "Escape" && !list.hidden) hideZones(input);
      else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
        if (list.hidden) searchZones(input);
        else highlightZone(input, event.key === "ArrowDown" ? 1 : -1);
      } else if (event.key === "Enter" && !list.hidden && zoneState(input).position >= 0) {
        const option = list.querySelector('[aria-selected="true"]');
        if (option) chooseZone(input, option.dataset.zoneValue);
      } else return;
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    const menu = root.querySelector("[data-calendar-menu][open]:not([data-calendar-command])");
    if (menu && event.key === "Escape") {
      menu.open = false;
      menu.querySelector("summary").focus();
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    if (!desktop.matches && root.dataset.calendarMobileSidebar === "open" && event.key === "Escape") {
      setSidebar(false);
      root.querySelector("header [data-calendar-sidebar-toggle]").focus();
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    if (root.querySelector("dialog[open]") || event.target.closest?.("input, textarea, select, [contenteditable], #compose-root")) return;
    if (desktop.matches && !menu && !event.shiftKey && (event.key === "ArrowLeft" || event.key === "ArrowRight")) {
      const link = root.querySelector(event.key === "ArrowLeft" ? "#calendar-previous" : "#calendar-next");
      if (!link) return;
      if (!event.repeat) {
        if (window.htmx) window.htmx.ajax("GET", link.getAttribute("href"), { source: link, target: "#calendar-body" }).catch(() => {});
        else link.click();
      }
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    const keys = window.SM_KEYBINDINGS || {};
    const delta = event.key === (keys.next || "j") ? 1 : event.key === (keys.previous || "k") ? -1 : 0;
    if (!delta) return;
    const items = [...root.querySelectorAll("[data-calendar-event]")].filter(item => item.getClientRects().length);
    if (!items.length) return;
    const current = items.indexOf(document.activeElement);
    items[Math.min(items.length - 1, Math.max(0, current < 0 && delta < 0 ? items.length - 1 : current + delta))].focus();
    event.preventDefault();
    event.stopPropagation();
  }, { capture: true });

  let drag;
  const slotSelector = "[data-calendar-slot][data-calendar-new]";
  const hhmm = (minute) => String(Math.floor(minute / 60)).padStart(2, "0") + ":" + String(minute % 60).padStart(2, "0");
  const nextDay = (date) => {
    const value = new Date(date + "T00:00:00Z");
    value.setUTCDate(value.getUTCDate() + 1);
    return value.toISOString().slice(0, 10);
  };
  function point(slot, y) {
    const timeline = slot.closest("[data-calendar-timeline]");
    const step = Number(timeline?.dataset.calendarDensity) || 30;
    const rect = slot.getBoundingClientRect();
    const minute = Math.max(0, Math.min(1440 - step, Math.floor((y - rect.top) / rect.height * 1440 / step) * step));
    return { slot, type: slot.dataset.calendarSlot, day: slot.dataset.calendarSlotDate, minute, step };
  }
  function bounds(start, end) {
    return start.day < end.day || (start.day === end.day && start.minute <= end.minute) ? [start, end] : [end, start];
  }
  function clearSelection() {
    for (const slot of root.querySelectorAll("[data-calendar-selected]")) slot.removeAttribute("data-calendar-selected");
    for (const block of root.querySelectorAll(".calendar-selection")) block.remove();
  }
  function paintSelection() {
    clearSelection();
    const [start, end] = bounds(drag.start, drag.end);
    const region = start.slot.closest("[data-calendar-scroll]");
    for (const slot of region.querySelectorAll(slotSelector)) {
      if (slot.dataset.calendarSlot !== start.type) continue;
      const day = slot.dataset.calendarSlotDate;
      if (day < start.day || day > end.day) continue;
      if (start.type === "day") {
        slot.setAttribute("data-calendar-selected", "");
        continue;
      }
      const from = day === start.day ? start.minute : 0;
      const until = day === end.day ? end.minute + end.step : 1440;
      const block = document.createElement("div");
      block.className = "calendar-selection";
      block.style.setProperty("--selection-top", from / 14.4 + "%");
      block.style.setProperty("--selection-height", (until - from) / 14.4 + "%");
      block.textContent = hhmm(from) + " – " + hhmm(until);
      slot.append(block);
    }
  }
  function openSelection(selection) {
    const [start, end] = bounds(selection.start, selection.end);
    const url = new URL(start.slot.dataset.calendarNew, location.origin);
    url.searchParams.set("start_date", start.day);
    url.searchParams.set("end_date", end.day);
    if (start.type === "day") url.searchParams.set("all_day", "1");
    else {
      const until = end.minute + end.step;
      url.searchParams.delete("all_day");
      url.searchParams.set("start_time", hhmm(start.minute));
      url.searchParams.set("end_time", hhmm(until % 1440));
      if (until >= 1440) url.searchParams.set("end_date", nextDay(end.day));
    }
    rememberTrigger(document.activeElement);
    if (window.htmx) window.htmx.ajax("GET", url.pathname + url.search, { source: start.slot, target: "#calendar-overlay", swap: "outerHTML" });
    else location.assign(url);
  }
  function endDrag() {
    if (!drag) return;
    clearTimeout(drag.hold);
    drag = null;
    clearSelection();
  }
  root.addEventListener("pointerdown", (event) => {
    if (!event.isPrimary || event.button !== 0 || event.target.closest("a, button, input") || root.querySelector("dialog[open]")) return;
    const slot = event.target.closest(slotSelector);
    if (!slot) return;
    const start = point(slot, event.clientY);
    drag = { id: event.pointerId, start, end: start, x: event.clientX, y: event.clientY, ready: event.pointerType !== "touch" };
    if (drag.ready) {
      event.preventDefault();
      paintSelection();
    } else {
      drag.hold = setTimeout(() => {
        if (drag?.id !== event.pointerId) return;
        drag.ready = true;
        paintSelection();
      }, 350);
    }
  });
  document.addEventListener("pointermove", (event) => {
    if (drag?.id !== event.pointerId) return;
    if (!drag.ready) {
      if (Math.hypot(event.clientX - drag.x, event.clientY - drag.y) > 10) endDrag();
      return;
    }
    const slot = document.elementFromPoint(event.clientX, event.clientY)?.closest(slotSelector);
    if (slot?.dataset.calendarSlot !== drag.start.type) return;
    const target = point(slot, event.clientY);
    if (drag.end.day !== target.day || drag.end.minute !== target.minute) {
      drag.end = target;
      paintSelection();
    }
  });
  root.addEventListener("touchmove", (event) => {
    if (drag?.ready && event.cancelable) event.preventDefault();
  }, { passive: false });
  document.addEventListener("pointerup", (event) => {
    if (drag?.id !== event.pointerId) return;
    const selection = drag;
    endDrag();
    const moved = Math.hypot(event.clientX - selection.x, event.clientY - selection.y) > 10;
    if (selection.ready || !moved) openSelection(selection);
  });
  document.addEventListener("pointercancel", endDrag);
  window.addEventListener("blur", endDrag);
})();
