// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  const toolbar = () => document.querySelector("#message-list [data-bulk-toolbar]");
  const moveDialog = () => document.getElementById("mail-bulk-move-dialog");
  const checkboxSelector = "[data-bulk-check] input";
  const modeSelector = "[data-bulk-mode-button]";
  const controlSelector = `${checkboxSelector}, ${modeSelector}`;
  const rowSelector = "[data-bulk-targets], [data-bulk-account]";
  const labels = {
    delete: "Deleted", archive: "Archived", spam: "Marked as spam",
    move: "Moved", read: "Marked read", unread: "Marked unread",
  };

  const selected = new Map();
  const rowTargets = new WeakMap();
  const refreshFocus = new WeakMap();
  let manualMode = false;
  let anchor = "";
  let range = new Set();
  let spaceSelectedRange = false;
  let view = 0;
  let busy = false;
  let syncFrame;
  let folderRequest;
  let refreshPending = false;
  const listRequests = new Set();

  function targets(row) {
    if (!rowTargets.has(row)) {
      rowTargets.set(row, row.dataset.bulkTargets
        ? JSON.parse(row.dataset.bulkTargets)
        : [{ id: row.dataset.mid, folder: row.dataset.folder, account: row.dataset.bulkAccount, key: row.dataset.bulkKey }]);
    }
    return rowTargets.get(row);
  }

  function visibleRows() {
    return toolbar() ? listRows().filter((row) => row.matches(rowSelector)) : [];
  }

  function groupedTargets(rows) {
    const groups = new Map();
    for (const row of rows) {
      // The date headings group list conversations. Their expanded rows can
      // include messages from other dates and folders.
      if (!row.hasAttribute("data-bulk-targets")) continue;
      // Older unread conversations can put the same date in separate sections
      // as the list loads more pages. Both headings cover the same date.
      const day = row.closest("[data-day-group]")?.dataset.dayGroup;
      if (day === undefined) continue;
      if (!groups.has(day)) groups.set(day, []);
      const members = groups.get(day);
      for (const item of targets(row)) members.push(item);
    }
    return groups;
  }

  function syncCheckbox(box, represented) {
    const count = represented.filter(isSelected).length;
    box.checked = count > 0 && count === represented.length;
    box.indeterminate = count > 0 && !box.checked;
    box.disabled = busy || !represented.length;
    return count > 0;
  }

  function inMode() {
    return manualMode || selected.size > 0;
  }

  function sync() {
    const bar = toolbar();
    if (!bar) return;
    const list = bar.closest("#message-list");
    const rows = [...list.querySelectorAll("[data-message-row]")].filter((row) => row.matches(rowSelector));
    const shownRows = visibleRows();
    const visible = new Set(shownRows.flatMap((row) => targets(row).map(messageValue)));
    const rendered = new Set(rows.flatMap((row) => targets(row).map((item) => item.id)));
    for (const [id, target] of selected) {
      // A same-scope refresh reloads the newest page. Older selected rows
      // remain selected until they are rendered again or the server rejects
      // their location. Hidden rows and reused ids never inherit selection.
      if (rendered.has(id) && !visible.has(messageValue(target))) selected.delete(id);
    }
    const focused = document.activeElement;
    const engaged = inMode();
    const modeChanged = list.hasAttribute("data-bulk-mode") !== engaged;
    list.toggleAttribute("data-bulk-mode", engaged);
    const modeButton = list.querySelector(modeSelector);
    if (modeButton) {
      modeButton.setAttribute("aria-pressed", String(engaged));
      modeButton.disabled = busy || (!engaged && !rows.length);
    }
    for (const row of rows) {
      const box = row.querySelector(checkboxSelector);
      if (!box) continue;
      row.toggleAttribute("data-bulk-selected", syncCheckbox(box, targets(row)));
    }
    const groups = engaged ? groupedTargets(shownRows) : new Map();
    for (const box of list.querySelectorAll("[data-bulk-day]")) {
      syncCheckbox(box, groups.get(box.closest("[data-day-group]")?.dataset.dayGroup) || []);
    }
    if (!engaged && focused?.matches(checkboxSelector) && !focused.getClientRects().length) {
      const row = focused.closest("[data-message-row]");
      (row && shownRows.includes(row) ? row : modeButton)?.focus({ preventScroll: true });
    }
    const hideToolbar = !engaged;
    if (bar.hidden !== hideToolbar || modeChanged) {
      bar.hidden = hideToolbar;
      document.dispatchEvent(new Event("mimux:bulk-selection"));
    }
    const count = bar.querySelector("[data-bulk-count]");
    const text = `${selected.size} selected`;
    if (count.textContent !== text) count.textContent = text;
    bar.setAttribute("aria-busy", String(busy));
    const actionsDisabled = busy || !selected.size;
    bar.querySelectorAll("button").forEach((button) => { button.disabled = actionsDisabled; });
    const move = bar.querySelector('[data-bulk-action="move"]');
    const mixed = new Set([...selected.values()].map((item) => item.account)).size > 1;
    move.disabled = actionsDisabled || mixed;
    move.title = mixed ? "Select messages from one account to move to a folder" : "Move to folder";
  }

  function queueSync() {
    if (!inMode() || syncFrame) return;
    syncFrame = requestAnimationFrame(() => {
      syncFrame = undefined;
      sync();
    });
  }

  function clearSelection() {
    selected.clear();
    anchor = "";
    range.clear();
    sync();
  }

  function clear() {
    const wasEngaged = inMode();
    if (wasEngaged) {
      manualMode = false;
      clearSelection();
    }
    return wasEngaged;
  }

  function reset() {
    view++;
    moveDialog()?.close();
    manualMode = false;
    clearSelection();
  }

  function toggleTargets(represented, row) {
    if (busy || !represented.length) return;
    const allSelected = represented.every(isSelected);
    for (const item of represented) {
      if (allSelected) selected.delete(item.id);
      else selected.set(item.id, item);
    }
    anchor = row?.id || "";
    range.clear();
    sync();
  }

  function selectRange(rows, start, end) {
    if (busy) return;
    const first = rows.findIndex((row) => row.id === anchor);
    const from = first < 0 ? start : first;
    anchor = rows[from].id;
    if (first >= 0) for (const id of range) selected.delete(id);
    range = new Set();
    for (const row of rows.slice(Math.min(from, end), Math.max(from, end) + 1)) {
      for (const item of targets(row)) {
        if (!selected.has(item.id)) {
          selected.set(item.id, item);
          range.add(item.id);
        }
      }
    }
    sync();
  }

  function rowForKeys(rows) {
    if (document.querySelector('dialog[open], #help-overlay:not([hidden]), #about-overlay:not([hidden]), #accounts-overlay:not([hidden]), #row-ctx-menu[open]') ||
        document.activeElement?.closest("#reading-pane")) return null;
    const focused = document.activeElement?.closest("[data-message-row]");
    return [focused, selectedRow(), rows[0]].find((row) => rows.includes(row));
  }

  function toggleFocused() {
    const row = rowForKeys(visibleRows());
    if (!row) return false;
    toggleTargets(targets(row), row);
    selectRow(row);
    return true;
  }

  function extend(delta) {
    const rows = visibleRows();
    const row = rowForKeys(rows);
    if (!row) return false;
    const start = rows.indexOf(row);
    if (!selected.size) anchor = row.id;
    const end = Math.max(0, Math.min(rows.length - 1, start + delta));
    selectRange(rows, start, end);
    selectRow(rows[end]);
    rows[end].focus({ preventScroll: true });
    return true;
  }

  function useListKeys() {
    if (document.querySelector("#reading-pane[data-section-focus]")) focusSection(-1, { moveFocus: false });
  }

  function selectThrough(row) {
    const rows = visibleRows();
    const end = rows.indexOf(row);
    if (end === -1) return;
    const start = rows.indexOf(selectedRow());
    selectRange(rows, start < 0 ? end : start, end);
    selectRow(row);
  }

  document.addEventListener("focusin", (event) => {
    if (event.target.matches(controlSelector) && event.target.closest("#message-list")) useListKeys();
  });

  document.addEventListener("keydown", (event) => {
    if (event.key !== " ") return;
    // Ignore repeats from a range selection even if Shift is released first.
    if (event.repeat) {
      if (spaceSelectedRange) event.preventDefault();
      return;
    }
    spaceSelectedRange = false;
    if (!event.shiftKey || event.altKey || event.ctrlKey || event.metaKey) return;
    const box = event.target;
    if (!box.matches?.(checkboxSelector) || box.disabled || !toolbar()) return;
    const row = box.closest("#message-list [data-message-row]");
    if (!row?.matches(rowSelector)) return;
    spaceSelectedRange = true;
    event.preventDefault();
    useListKeys();
    selectThrough(row);
  });

  document.addEventListener("click", (event) => {
    if (!toolbar()) return;
    const row = event.target.closest?.("#message-list [data-message-row]");
    if (!row?.matches(rowSelector)) return;
    // Row clicks normally run an htmx GET at the target. Stop selection
    // clicks at capture time, leaving an ordinary checkbox change intact.
    const checkbox = event.target.closest("[data-bulk-check]");
    if (checkbox) {
      event.stopPropagation();
      if (!event.shiftKey || event.detail === 0) return;
    } else if (event.target.closest("a, button, input, label")) {
      if (event.target.closest(".thread-toggle")) queueSync();
      return;
    }
    if (event.button !== 0) return;
    if (event.shiftKey || event.ctrlKey || event.metaKey) {
      useListKeys();
      event.preventDefault();
      event.stopPropagation();
      if (event.shiftKey) {
        selectThrough(row);
        // Canceling a direct input click restores its pre-click checkbox state
        // after dispatch. Repaint from the range once that rollback completes.
        if (event.target.matches(checkboxSelector)) queueSync();
      } else {
        toggleTargets(targets(row), row);
        selectRow(row);
      }
      if (!checkbox?.contains(document.activeElement)) row.focus({ preventScroll: true });
      return;
    }
    if (selected.size) clearSelection();
    anchor = row.id;
    range.clear();
  }, true);

  document.addEventListener("dblclick", (event) => {
    if (toolbar() && (event.shiftKey || event.ctrlKey || event.metaKey) &&
        event.target.closest?.("#message-list [data-message-row]")) event.stopPropagation();
  }, true);

  document.addEventListener("change", (event) => {
    const box = event.target;
    if (!toolbar() || !box.matches(checkboxSelector) || !box.closest("#message-list")) return;
    useListKeys();
    if (box.hasAttribute("data-bulk-day")) {
      const day = box.closest("[data-day-group]")?.dataset.dayGroup;
      toggleTargets(groupedTargets(visibleRows()).get(day) || []);
      return;
    }
    const row = box.closest("[data-message-row]");
    if (!row?.matches(rowSelector)) return;
    toggleTargets(targets(row), row);
    selectRow(row);
  });

  function messageValue(target) {
    return `${target.id}:${target.folder}:${target.key}`;
  }

  function isSelected(target) {
    const item = selected.get(target.id);
    return !!item && item.folder === target.folder && item.key === target.key;
  }

  function flushRefresh() {
    if (!refreshPending || listRequests.size) return;
    refreshPending = false;
    document.body.dispatchEvent(new Event("mimux:refresh"));
  }

  function refreshList() {
    refreshPending = true;
    flushRefresh();
  }

  function description(number) {
    return `${number} message${number === 1 ? "" : "s"}`;
  }

  async function errorText(error, fallback) {
    return [400, 409].includes(error.response?.status) ? (await error.response.text()).trim() || fallback : fallback;
  }

  async function undoBatch(result, readAction) {
    const body = new URLSearchParams({ undo_token: result.undo_token });
    const path = readAction ? "/messages/bulk/undo-read" : "/messages/undo-moves";
    if (!readAction) result.ids.forEach((id) => body.append("id", id));
    const watched = readAction && watchBulkRead(result.ids);
    try {
      const response = await postAction(path, { body });
      if (readAction) {
        const restored = await response.json();
        updateBatchRead(restored.ids, restored.read, watched.pending, restored.versions);
        if (restored.ids.length !== result.ids.length) {
          toast(`Restored ${restored.ids.length} of ${description(result.ids.length)}. The others changed after this action.`);
        }
      } else {
        refreshUnreadCounts();
      }
      refreshList();
    } catch (error) {
      toast(await errorText(error, "Couldn't undo the batch."));
    } finally {
      if (watched) watched.done();
    }
  }

  async function applyBatch(action, folder) {
    sync();
    if (busy || selected.size === 0) return;
    const currentView = view;
    const body = new URLSearchParams({ action });
    if (folder) body.set("folder", folder);
    for (const target of selected.values()) body.append("message", messageValue(target));
    const ids = [...selected.keys()];
    const readAction = action === "read" || action === "unread";
    const watched = readAction && watchBulkRead(ids);

    closeRowMenu();
    busy = true;
    sync();
    try {
      const response = await postAction("/messages/bulk", { body });
      const result = await response.json();
      if (view === currentView) clearSelection();
      if (result.ids.length === 0) {
        toast("The selected messages are already up to date.");
        return;
      }
      if (readAction) {
        updateBatchRead(result.ids, result.read, watched.pending, result.versions);
      } else {
        const detail = document.getElementById("message-detail");
        const moved = new Set(result.ids);
        if (moved.has(detail?.dataset.messageId) || moved.has(detail?.dataset.threadSeedId) ||
            [...(detail?.querySelectorAll("[data-thread-msg]") || [])].some((block) => moved.has(block.dataset.msgId))) {
          closeReadingPane();
        }
        refreshUnreadCounts();
      }
      refreshList();
      toast(`${labels[action]} ${description(result.ids.length)}`, {
        onUndo: () => undoBatch(result, readAction),
      });
    } catch (error) {
      toast(await errorText(error, "Couldn't update the selected messages."));
      if (error.response?.status === 409) {
        if (view === currentView) clearSelection();
        refreshList();
      }
    } finally {
      if (watched) watched.done();
      busy = false;
      sync();
    }
  }

  async function openMoveDialog() {
    sync();
    const accounts = new Set([...selected.values()].map((item) => item.account));
    const dialog = moveDialog();
    if (busy || accounts.size !== 1 || !dialog || dialog.open) return;
    const [account] = accounts;
    const select = dialog.querySelector("select");
    const status = dialog.querySelector("[data-bulk-folder-status]");
    const submit = dialog.querySelector('button[type="submit"]');
    select.replaceChildren(new Option("Choose a folder", ""));
    submit.disabled = true;
    select.disabled = true;
    status.textContent = "Loading folders…";
    const request = new AbortController();
    folderRequest = request;
    dialog.showModal();
    try {
      const response = await fetch("/messages/bulk/folders?" + new URLSearchParams({ account }),
        { signal: request.signal });
      if (!response.ok) throw new Error();
      const folders = await response.json();
      if (folderRequest !== request || !dialog.open) return;
      const sources = new Set([...selected.values()].map((item) => item.folder));
      const options = folders.filter((item) => sources.size !== 1 || !sources.has(item.id));
      for (const item of options) select.append(new Option(item.label, item.id));
      status.textContent = options.length ? "" : "No other folders are available.";
      if (options.length) {
        select.disabled = false;
        select.focus();
      }
    } catch (error) {
      if (!request.signal.aborted && dialog.open) status.textContent = "Couldn't load folders.";
    }
  }

  function runAction(action) {
    if (!inMode() && !busy) return false;
    if (selected.size && !busy && !moveDialog()?.open) {
      if (action === "move") openMoveDialog();
      else applyBatch(action);
    }
    return true;
  }

  document.addEventListener("click", (event) => {
    if (event.target.closest?.(`#message-list ${modeSelector}`)) {
      useListKeys();
      if (!busy && !clear()) {
        manualMode = true;
        sync();
      }
      return;
    }
    const button = event.target.closest?.("[data-bulk-action]");
    if (button) runAction(button.dataset.bulkAction);
    if (event.target.closest?.("[data-bulk-clear]")) {
      clearSelection();
      document.getElementById("mail-list-scroll")?.focus({ preventScroll: true });
    }
    if (event.target.closest?.("[data-bulk-move-cancel]")) moveDialog()?.close();
  });

  document.addEventListener("change", (event) => {
    const dialog = event.target.closest?.("#mail-bulk-move-dialog");
    if (dialog) dialog.querySelector('button[type="submit"]').disabled = !event.target.value;
  });

  document.addEventListener("submit", (event) => {
    const dialog = event.target.closest?.("#mail-bulk-move-dialog");
    if (!dialog) return;
    event.preventDefault();
    const folder = event.target.elements.folder.value;
    if (folder) {
      dialog.close();
      applyBatch("move", folder);
    }
  });

  document.addEventListener("close", (event) => {
    if (event.target.id === "mail-bulk-move-dialog" && !event.target.open) {
      folderRequest?.abort();
      folderRequest = undefined;
    }
  }, true);

  document.addEventListener("htmx:beforeSend", (event) => {
    if (event.detail.target?.id === "message-list" || event.detail.target?.id === "list-more") {
      listRequests.add(event.detail.xhr);
    }
  });
  document.addEventListener("htmx:afterRequest", (event) => {
    if (listRequests.delete(event.detail.xhr) && refreshPending) requestAnimationFrame(flushRefresh);
  });
  document.addEventListener("htmx:beforeSwap", (event) => {
    const { target, requestConfig, shouldSwap, xhr } = event.detail;
    if (!shouldSwap || target?.id !== "message-list" || requestConfig?.elt?.id !== "message-list") return;
    const focused = document.activeElement;
    if (!focused?.matches(controlSelector) || !target.contains(focused)) return;
    const row = focused.closest("[data-message-row]");
    const day = focused.closest("[data-day-group]")?.dataset.dayGroup;
    if (row) refreshFocus.set(xhr, `#${CSS.escape(row.id)} ${checkboxSelector}`);
    else if (day !== undefined) refreshFocus.set(xhr, `[data-day-group="${CSS.escape(day)}"] [data-bulk-day]`);
    else refreshFocus.set(xhr, modeSelector);
  });
  document.addEventListener("htmx:afterSwap", (event) => {
    if (event.target?.id === "message-list" && event.detail?.requestConfig?.elt?.id !== "message-list") reset();
  });
  document.addEventListener("htmx:afterSettle", (event) => {
    const list = event.target?.closest?.("#message-list");
    if (!list) return;
    sync();
    if (event.target !== list) return;
    const previous = refreshFocus.get(event.detail?.xhr);
    if (!previous || document.activeElement !== document.body) return;
    const control = list.querySelector(previous);
    const target = control && !control.disabled && control.getClientRects().length
      ? control : list.querySelector(`${modeSelector}:enabled`) || list.closest("#mail-list-scroll");
    target?.focus({ preventScroll: true });
  });
  document.addEventListener("htmx:historyRestore", reset);
  window.addEventListener("pageshow", sync);

  function represents(row, id, key) {
    return targets(row).some((item) => item.id === id && item.key === key);
  }

  window.mailBulk = { clear, reset, toggleFocused, extend, queueSync, runAction, represents };
})();
