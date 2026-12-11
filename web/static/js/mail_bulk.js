// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  const toolbar = () => document.querySelector("#message-list [data-bulk-toolbar]");
  const moveDialog = () => document.getElementById("mail-bulk-move-dialog");
  const checkboxSelector = "[data-bulk-check] input";
  const rowSelector = "[data-bulk-targets], [data-bulk-account]";
  const labels = {
    delete: "Deleted", archive: "Archived", spam: "Marked as spam",
    move: "Moved", read: "Marked read", unread: "Marked unread",
  };

  const selected = new Map();
  const rowTargets = new WeakMap();
  let anchor = "";
  let range = new Set();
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

  function sync() {
    const bar = toolbar();
    if (!bar) return;
    const rows = [...document.querySelectorAll("#message-list [data-message-row]")].filter((row) => row.matches(rowSelector));
    const visible = new Set(visibleRows().flatMap((row) => targets(row).map(messageValue)));
    const rendered = new Set(rows.flatMap((row) => targets(row).map((item) => item.id)));
    for (const [id, target] of selected) {
      // A same-scope refresh reloads the newest page. Older selected rows
      // remain selected until they are rendered again or the server rejects
      // their location. Hidden rows and reused ids never inherit selection.
      if (rendered.has(id) && !visible.has(messageValue(target))) selected.delete(id);
    }
    for (const row of rows) {
      const box = row.querySelector(checkboxSelector);
      if (!box) continue;
      const represented = targets(row);
      const count = represented.filter((item) => isSelected(item)).length;
      box.checked = count > 0 && count === represented.length;
      box.indeterminate = count > 0 && !box.checked;
      box.disabled = busy;
      row.toggleAttribute("data-bulk-selected", count > 0);
    }
    if (bar.hidden !== (selected.size === 0)) {
      bar.hidden = selected.size === 0;
      document.dispatchEvent(new Event("mimux:bulk-selection"));
    }
    const count = bar.querySelector("[data-bulk-count]");
    const text = `${selected.size} selected`;
    if (count.textContent !== text) count.textContent = text;
    bar.setAttribute("aria-busy", String(busy));
    bar.querySelectorAll("button").forEach((button) => { button.disabled = busy; });
    const move = bar.querySelector('[data-bulk-action="move"]');
    const mixed = new Set([...selected.values()].map((item) => item.account)).size > 1;
    move.disabled = busy || mixed;
    move.title = mixed ? "Select messages from one account to move to a folder" : "Move to folder";
  }

  function queueSync() {
    if (!selected.size || syncFrame) return;
    syncFrame = requestAnimationFrame(() => {
      syncFrame = undefined;
      sync();
    });
  }

  function clear() {
    const hadSelection = selected.size > 0;
    selected.clear();
    anchor = "";
    range.clear();
    sync();
    return hadSelection;
  }

  function reset() {
    view++;
    moveDialog()?.close();
    clear();
  }

  function toggle(row) {
    if (busy) return;
    const represented = targets(row);
    const allSelected = represented.every((item) => isSelected(item));
    for (const item of represented) {
      if (allSelected) selected.delete(item.id);
      else selected.set(item.id, item);
    }
    anchor = row.id;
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
    toggle(row);
    selectRow(row);
    return true;
  }

  function extend(delta) {
    const rows = visibleRows();
    const row = rowForKeys(rows);
    if (!row) return false;
    const start = rows.indexOf(row);
    const end = Math.max(0, Math.min(rows.length - 1, start + delta));
    selectRange(rows, start, end);
    selectRow(rows[end]);
    rows[end].focus({ preventScroll: true });
    return true;
  }

  document.addEventListener("click", (event) => {
    if (!toolbar()) return;
    const row = event.target.closest?.("#message-list [data-message-row]");
    if (!row?.matches(rowSelector)) return;
    // Row clicks normally run an htmx GET at the target. Stop selection
    // clicks at capture time, leaving the checkbox's native change intact.
    if (event.target.closest("[data-bulk-check]")) {
      event.stopPropagation();
      return;
    }
    if (event.target.closest("a, button, input, label")) {
      if (event.target.closest(".thread-toggle")) queueSync();
      return;
    }
    if (event.button !== 0) return;
    if (event.shiftKey || event.ctrlKey || event.metaKey) {
      event.preventDefault();
      event.stopPropagation();
      if (event.shiftKey) {
        const rows = visibleRows();
        const end = rows.indexOf(row);
        const start = rows.indexOf(selectedRow());
        if (end !== -1) selectRange(rows, start < 0 ? end : start, end);
      } else {
        toggle(row);
      }
      selectRow(row);
      row.focus({ preventScroll: true });
      return;
    }
    if (selected.size) clear();
    anchor = row.id;
    range.clear();
  }, true);

  document.addEventListener("dblclick", (event) => {
    if (toolbar() && (event.shiftKey || event.ctrlKey || event.metaKey) &&
        event.target.closest?.("#message-list [data-message-row]")) event.stopPropagation();
  }, true);

  document.addEventListener("change", (event) => {
    if (!toolbar() || !event.target.matches(checkboxSelector)) return;
    const row = event.target.closest("[data-message-row]");
    if (!row?.matches(rowSelector)) return;
    toggle(row);
    selectRow(row);
  });

  function messageValue(target) {
    return `${target.id}:${target.folder}:${target.key}`;
  }

  function isSelected(target) {
    const item = selected.get(target.id);
    return !!item && item.folder === target.folder && item.key === target.key;
  }

  function invalidateThreadRows(ids) {
    const affected = new Set(ids);
    for (const row of document.querySelectorAll("#message-list [data-mid]")) {
      if (affected.has(row.dataset.mid)) {
        row.closest('li[id^="sub-"]')?.setAttribute("data-thread-rows-stale", "");
      }
    }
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
        updateBatchRead(restored.ids, restored.read, watched.pending);
        if (restored.ids.length !== result.ids.length) {
          toast(`Restored ${restored.ids.length} of ${description(result.ids.length)}. The others changed after this action.`);
        }
      } else {
        invalidateThreadRows(result.ids);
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
      if (view === currentView) clear();
      if (result.ids.length === 0) {
        toast("The selected messages are already up to date.");
        return;
      }
      if (readAction) {
        updateBatchRead(result.ids, result.read, watched.pending);
      } else {
        invalidateThreadRows(result.ids);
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
        invalidateThreadRows(ids);
        if (view === currentView) clear();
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
    if (!selected.size && !busy) return false;
    if (!busy && !moveDialog()?.open) {
      if (action === "move") openMoveDialog();
      else applyBatch(action);
    }
    return true;
  }

  document.addEventListener("click", (event) => {
    const button = event.target.closest?.("[data-bulk-action]");
    if (button) runAction(button.dataset.bulkAction);
    if (event.target.closest?.("[data-bulk-clear]")) {
      clear();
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
  document.addEventListener("htmx:afterSwap", (event) => {
    if (event.target?.id === "message-list" && event.detail?.requestConfig?.elt?.id !== "message-list") reset();
  });
  document.addEventListener("htmx:afterSettle", (event) => {
    if (event.target?.closest?.("#message-list")) sync();
  });
  document.addEventListener("htmx:historyRestore", reset);
  window.addEventListener("pageshow", sync);

  window.mailBulk = { clear, reset, toggleFocused, extend, queueSync, runAction };
})();
