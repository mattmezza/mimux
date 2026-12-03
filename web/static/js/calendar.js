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
  let eventActionsAnchor;
  let historyPosition = history.state?.calendarPosition ?? 0;
  let interruptedHistoryPosition;

  const getBody = () => root.querySelector("#calendar-body");
  const isReminderTarget = (target) => target?.matches("#calendar-editor-reminder, #calendar-event-reminder");
  const isWorkspaceTarget = (target) => ["calendar-body", "calendar-overlay", "calendar-removal"].includes(target?.id) || isReminderTarget(target);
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

  function setRepeatFields(form) {
    const repeat = form.querySelector("[data-calendar-repeat]");
    if (!repeat) return;
    const fields = form.elements;
    const frequency = fields.repeat_frequency;
    const interval = Number(fields.repeat_interval.value);
    const month = fields.repeat_month_mode.value;
    const end = fields.repeat_end.value;
    let unit;
    for (const node of repeat.querySelectorAll("[data-repeat-show], [data-repeat-month], [data-repeat-end]")) {
      const match = node.dataset.repeatShow?.split(" ").includes(frequency.value)
        ?? (node.dataset.repeatMonth ? node.dataset.repeatMonth === month : node.dataset.repeatEnd === end);
      node.hidden = !match;
      if (match && node.dataset.repeatUnit) {
        unit = node.dataset.repeatUnit;
        node.textContent = interval === 1 ? unit : unit + "s";
      }
    }
    for (const field of repeat.querySelectorAll("input, select")) field.disabled = Boolean(field.closest("[hidden]"));
    const label = unit && interval > 1 ? `Every ${interval} ${unit}s` : frequency.selectedOptions[0].textContent;
    repeat.querySelector("[data-calendar-repeat-label]").textContent = frequency.value === "none" ? "Repeat" : "Repeat · " + label;
  }

  function updateEditorFields(form) {
    const invitees = form.elements.attendees.value;
    form.toggleAttribute("data-calendar-no-invitees", !invitees.split(",").some((item) => item.trim()));
    const zone = form.querySelector("[data-calendar-editor-zone]");
    zone.textContent = form.elements.timezone.value.trim() || zone.dataset.calendarDefaultZone;
  }

  function captureScroll(navigation) {
    const body = getBody();
    const area = body?.querySelector("[data-calendar-scroll]");
    if (area) lastScroll = {
      date: body.dataset.calendarDate, view: body.dataset.calendarView,
      top: area.scrollTop, left: area.scrollLeft, density: body.querySelector("[data-calendar-density]")?.dataset.calendarDensity,
      rowHeight: body.querySelector(".calendar-hour")?.getBoundingClientRect().height,
      ...navigation,
    };
  }

  function prepareSchedule() {
    const body = getBody();
    const area = body?.querySelector("[data-calendar-scroll]");
    if (!area || area.dataset.calendarReady) return;
    area.dataset.calendarReady = "1";
    root.dispatchEvent(new Event("calendar:layout"));
    restoreScheduleScroll(body, area);
    prepareToolbarScroll(body, area);
  }

  function restoreScheduleScroll(body, area) {
    const sameRange = lastScroll?.date === body.dataset.calendarDate && lastScroll?.view === body.dataset.calendarView;
    const timeline = area.querySelector("[data-calendar-timeline]");
    const height = timeline?.querySelector(".calendar-hour")?.getBoundingClientRect().height;
    const today = lastScroll?.today;
    if (sameRange && !today && !lastScroll.edge) {
      if (lastScroll.rowHeight && height && lastScroll.density !== timeline.dataset.calendarDensity) {
        area.scrollTop = lastScroll.top / lastScroll.rowHeight * height;
      } else {
        area.scrollTop = lastScroll.top;
      }
      area.scrollLeft = lastScroll.left;
      return;
    }
    if (!timeline) {
      if (today) {
        const current = area.querySelector(".calendar-month-day:not(.calendar-outside-month) [aria-current=date], [data-calendar-agenda-today]");
        if (current) current.scrollIntoView({ block: "nearest", inline: "nearest" });
      }
      return;
    }
    const now = root.querySelector(".calendar-now");
    const focusedOnToday = now?.parentElement.dataset.calendarSlotDate === body.dataset.calendarDate;
    const hour = focusedOnToday ? Math.max(0, Number(now.dataset.calendarMinute) / 60 - 1) : 8;
    area.scrollTop = (height || 0) * hour;
    if (!desktop.matches) {
      const headings = [...timeline.querySelectorAll("[data-calendar-day-heading]")];
      const day = lastScroll?.edge === "calendar-next" ? headings[0]
        : lastScroll?.edge === "calendar-previous" ? headings.at(-1)
        : headings.find(heading => heading.dataset.calendarDayHeading === body.dataset.calendarDate);
      const gutter = timeline.querySelector(".calendar-corner");
      if (day && gutter) area.scrollLeft += day.getBoundingClientRect().left - area.getBoundingClientRect().left - gutter.offsetWidth;
    }
  }

  function prepareToolbarScroll(body, area) {
    const toolbar = body.querySelector(".calendar-toolbar-container");
    let previousTop = area.scrollTop;
    area.addEventListener("scroll", () => {
      const maxTop = area.scrollHeight - area.clientHeight;
      const top = Math.max(0, Math.min(area.scrollTop, maxTop));
      // The growing scrollport can clamp the old position as the toolbar slides away.
      const delta = top - Math.min(previousTop, maxTop);
      previousTop = top;
      const hide = delta > 0;
      if (desktop.matches || !delta || toolbar.hasAttribute("data-calendar-toolbar-hidden") === hide) return;
      if (body.hasAttribute("aria-busy") || root.hasAttribute("data-calendar-dragging") ||
          area.parentElement.querySelector("[data-calendar-zoom-hint]:not([hidden])")) return;
      // Leave enough scroll room to reveal the toolbar again in short views.
      if (hide && (maxTop <= toolbar.offsetHeight || toolbar.matches(":has(:focus-visible, [open])"))) return;
      toolbar.toggleAttribute("data-calendar-toolbar-hidden", hide);
    }, { passive: true });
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
      setRepeatFields(form);
      updateEditorFields(form);
      editor = { form, baseline: baseline ?? editorValues(form) };
    }
    if (typeof dialog.showModal === "function") {
      if (dialog.open) dialog.close();
      dialog.showModal();
    }
    if (desktop.matches && eventActionsAnchor && dialog.matches(".calendar-event-actions-dialog")) {
      const { width, height } = dialog.getBoundingClientRect();
      const margin = 8;
      dialog.style.setProperty("--calendar-actions-x", Math.max(margin, Math.min(eventActionsAnchor.x, innerWidth - width - margin)) + "px");
      dialog.style.setProperty("--calendar-actions-y", Math.max(margin, Math.min(eventActionsAnchor.y, innerHeight - height - margin)) + "px");
      dialog.setAttribute("data-calendar-actions-positioned", "");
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
    else if (!dialog.matches(".calendar-event-details-dialog")) dialog.querySelector("[data-calendar-back]")?.focus({ preventScroll: true });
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
    document.title = root.querySelector("[data-calendar-invitations-title]") ? "Invitations — mimux" : "Calendar — mimux";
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
    root.querySelector(".calendar-toolbar-container")?.removeAttribute("data-calendar-toolbar-hidden");
    syncZoneVisibility();
    syncSidebarToggle();
  });
  root.addEventListener("calendar:selectstart", () => rememberTrigger(document.activeElement));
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
    if (state.reminderFields) state.reminderFields.inert = false;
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
    const dialog = info.elt?.closest("dialog") || root.querySelector("dialog[open]:has([data-calendar-modal-network])");
    const invitationPage = info.elt?.matches("[data-calendar-invitation-tab], [data-calendar-invitation-page]");
    const inline = invitationPage ? root.querySelector("[data-calendar-invitations-network]") : null;
    const indicator = inline || dialog?.querySelector("[data-calendar-modal-network]") || root.querySelector("[data-calendar-network]");
    const busy = form || (inline && root.querySelector(".calendar-invitations-scroll")) || info.target;
    const buttons = form?.elements
      ? [...form.elements].filter((control) => control.matches("button[type=submit]:enabled"))
      : [...(form?.querySelectorAll("button[type=submit]:enabled") ?? [])];
    const pin = form?.matches("[data-calendar-zone-pin]") ? form : null;
    const editorFields = form?.querySelector(".calendar-editor-fields");
    const reminderFields = isReminderTarget(info.target) ? info.target.querySelector("[data-reminder-list]") : null;
    const navigation = {
      today: info.elt?.hasAttribute("data-calendar-today"),
      edge: info.elt?.hasAttribute("data-calendar-edge-navigation") ? info.elt.id : null,
    };
    const state = { indicator, busy, buttons, mutation, pin, sourceForm, editorFields, reminderFields, navigation };
    if (pin) {
      pin.closest("[data-calendar-timeline]").dataset.calendarZonesPending = pin.elements.pinned.value;
      syncZoneVisibility();
    }
    for (const button of buttons) button.disabled = true;
    if (editorFields) editorFields.inert = true;
    if (reminderFields) reminderFields.inert = true;
    busy?.setAttribute("aria-busy", "true");
    requests.set(info.xhr, state);
    syncPageLeaveGuard();
    const action = mutation || (info.target.id === "calendar-overlay" ? "Opening event"
      : invitationPage || info.elt?.id === "calendar-invitations-link" ? "Loading invitations" : "Loading calendar");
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
      captureScroll(requests.get(info.xhr)?.navigation);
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
    const trigger = requestConfig?.elt;
    if (target?.id === "compose-root" && trigger?.matches("[data-calendar-compose]") && target.firstElementChild) {
      const dialog = trigger.closest("[data-calendar-dialog]");
      if (!dialog?.open) return;
      // A native modal would otherwise sit above the regular compose popup.
      dialog.close();
      const observer = new MutationObserver(() => {
        if (target.firstElementChild) return;
        observer.disconnect();
        if (!dialog.isConnected || root.querySelector("dialog[open]")) return;
        dialog.showModal();
        trigger.focus({ preventScroll: true });
      });
      observer.observe(target, { childList: true });
      return;
    }
    if (!isWorkspaceTarget(target)) return;
    if (target.id === "calendar-removal") {
      const dialog = target.querySelector("dialog");
      if (dialog && !dialog.open) {
        dialog.addEventListener("cancel", (event) => {
          if (mutationInProgress()) event.preventDefault();
        });
        dialog.showModal();
        dialog.querySelector("[role=alert]")?.focus();
      }
      return;
    }
    if (isReminderTarget(target)) {
      const section = document.getElementById(target.id);
      const error = section?.querySelector("[role=alert]");
      const days = trigger?.dataset.reminderFocus;
      if (error) error.focus({ preventScroll: true });
      else if (days === "add") section?.querySelector("[data-reminder-add]")?.focus({ preventScroll: true });
      else if (days) {
        const input = [...(section?.querySelectorAll("[name=reminder_days]") ?? [])].find(field => field.value === days);
        input?.focus({ preventScroll: true });
        input?.select();
      }
      return;
    }
    if (!requestConfig?.elt?.matches("[data-calendar-source-form]")) setSidebarAfterNavigation();
    // An unsuccessful edit returns a new form with the user's input. Keep
    // comparing against the original values until a save succeeds.
    const baseline = xhr.status >= 400 && requestConfig?.elt === editor?.form ? editor?.baseline : undefined;
    hydrate(baseline);
    if (requestConfig?.elt?.id === "calendar-invitations-link") {
      root.querySelector("[data-calendar-invitations-title]")?.focus({ preventScroll: true });
    } else if (requestConfig?.elt?.matches("[data-calendar-invitations-back]")) {
      root.querySelector("#calendar-invitations-link")?.focus({ preventScroll: true });
    } else if (requestConfig?.elt?.matches("[data-calendar-invitation-page]")) {
      const page = root.querySelector("[data-calendar-invitation-page-status]") ?? root.querySelector("[data-calendar-invitation-tab][aria-current]");
      page?.focus({ preventScroll: true });
    } else if (requestConfig?.elt?.matches("[data-calendar-invitation-tab], [data-calendar-invitation-toggle]")) {
      root.querySelector("[data-calendar-invitation-tab][aria-current]")?.focus({ preventScroll: true });
    }
    root.querySelector("[data-calendar-display-error]")?.focus({ preventScroll: true });
  });
  document.addEventListener("htmx:historyRestore", () => {
    lastScroll = null;
    markHistoryPosition();
    hydrate();
  });
  window.addEventListener("pageshow", (event) => {
    // A response may have changed while the invitation activity was open.
    if (event.persisted && ["/calendar", "/calendar/invitations"].includes(location.pathname) && !root.querySelector("[data-calendar-dialog]")) {
      window.htmx?.ajax("GET", location.pathname + location.search, { target: "#calendar-body", swap: "outerHTML show:none" });
    }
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
    else root.querySelector("[data-calendar-invitations-title], .calendar-toolbar a[aria-label]")?.focus({ preventScroll: true });
  }

  function saveReminderSection(section, focus = "") {
    const form = document.getElementById(section.dataset.reminderForm);
    if (!form || mutationInProgress()) return;
    form.dataset.reminderFocus = focus;
    form.requestSubmit();
  }

  function reminderControls(event) {
    const button = event.target.closest("[data-reminder-add], [data-reminder-remove]");
    if (!button) return false;
    const list = button.closest("[data-reminder-list]");
    const rows = list.querySelector("[data-reminder-rows]");
    const add = list.querySelector("[data-reminder-add]");
    const max = Number(list.dataset.maxRows);
    const section = list.closest("[data-calendar-email-reminder]");
    if (section.dataset.reminderForm && mutationInProgress()) return true;
    let focus = "add";
    if (button === add && rows.children.length < max) {
      rows.append(list.querySelector("[data-reminder-template]").content.cloneNode(true));
      const input = rows.lastElementChild.querySelector("input");
      const used = new Set([...rows.querySelectorAll("input")].filter((field) => field !== input).map((field) => field.value));
      while (used.has(input.value) && Number(input.value) < Number(input.max)) input.value = String(Number(input.value) + 1);
      input.focus();
      input.select();
      focus = input.value;
    } else if (button.hasAttribute("data-reminder-remove")) {
      const row = button.closest("[data-reminder-row]");
      const adjacent = row.nextElementSibling ?? row.previousElementSibling;
      row.remove();
      if (add) add.disabled = false;
      (adjacent?.querySelector("[data-reminder-remove]") ?? add ?? list.querySelector("[name=reminder_inherit]"))?.focus();
    }
    if (add) add.disabled = rows.children.length >= max;
    if (section.dataset.reminderForm) saveReminderSection(section, focus);
    else section.querySelector("[data-reminder-count]").textContent = rows.children.length + " set";
    syncPageLeaveGuard();
    return true;
  }

  root.addEventListener("click", (event) => {
    if (reminderControls(event)) return;
    const dismissRemoval = event.target.closest("[data-calendar-dismiss-removal]");
    if (dismissRemoval) {
      if (!mutationInProgress()) dismissRemoval.closest("dialog").close();
      return;
    }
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
    if (link?.hasAttribute("data-calendar-event-actions") && (event.detail || eventActionsAnchor?.link !== link)) {
      const rect = link.getBoundingClientRect();
      eventActionsAnchor = { link, x: rect.left, y: rect.bottom };
    }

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
    const path = event.composedPath();
    for (const menu of root.querySelectorAll("[data-calendar-menu][open]")) {
      if (!path.includes(menu)) menu.open = false;
    }
  }, true);

  root.addEventListener("change", (event) => {
    const form = event.target.closest("form");
    const reminder = event.target.closest("[data-reminder-form]");
    if (reminder) saveReminderSection(reminder);
    if (event.target.name === "reply_from") {
      const identity = form?.querySelector("[data-calendar-reply-identity]");
      if (identity) {
        identity.textContent = event.target.value;
        identity.title = event.target.value;
        const picker = identity.closest("details");
        picker.open = false;
        picker.querySelector("summary").focus();
      }
    }
    if (event.target.name === "all_day" && form?.matches("[data-calendar-editor]")) setTimedFields(form);
    if (editor?.form === form) {
      if (event.target.closest("[data-calendar-repeat]")) setRepeatFields(form);
      updateEditorFields(form);
      syncPageLeaveGuard();
    }
  });
  root.addEventListener("input", (event) => {
    if (editor?.form.contains(event.target)) {
      updateEditorFields(editor.form);
      syncPageLeaveGuard();
    }
  });
  document.addEventListener("htmx:confirm", (event) => {
    const { elt, issueRequest } = event.detail;
    if (!elt.matches("[data-calendar-open]") || !elt.closest("[data-calendar-dialog]") || !editorIsDirty()) return;
    event.preventDefault();
    confirmDiscard(() => issueRequest(true));
  });

  function openEventActions(event) {
    const link = event.target.closest("[data-calendar-action-row]")?.querySelector("[data-calendar-event-actions]");
    if (event.defaultPrevented || !link || event.target.closest("[data-calendar-location-link]")) return;
    event.preventDefault();
    const rect = link.getBoundingClientRect();
    eventActionsAnchor = event.type === "contextmenu" && (event.clientX || event.clientY)
      ? { link, x: event.clientX, y: event.clientY } : { link, x: rect.left, y: rect.bottom };
    link.click();
  }

  root.addEventListener("contextmenu", openEventActions);
  root.addEventListener("keydown", (event) => {
    if (event.key === "ContextMenu" || event.shiftKey && event.key === "F10") openEventActions(event);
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
    if (event.target.closest?.("#calendar-removal dialog[open]")) {
      // Let the native dialog handle Escape before the underlying menus.
      event.stopPropagation();
      return;
    }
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
    if (hasPendingKeySequence()) return;
    const delta = event.key === (keys.next || "j") ? 1 : event.key === (keys.previous || "k") ? -1 : 0;
    if (!delta) return;
    const items = [...root.querySelectorAll("[data-calendar-event]")].filter(item => item.getClientRects().length);
    if (!items.length) return;
    const current = items.indexOf(document.activeElement);
    items[Math.min(items.length - 1, Math.max(0, current < 0 && delta < 0 ? items.length - 1 : current + delta))].focus();
    event.preventDefault();
    event.stopPropagation();
  }, { capture: true });

})();
