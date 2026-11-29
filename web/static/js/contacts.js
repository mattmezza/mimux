// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  // A history-cache miss can load this script again when htmx restores the body.
  if (window.mimuxContactsInitialized) return;
  window.mimuxContactsInitialized = true;

  const desktop = matchMedia("(min-width: 48rem)");
  const requestState = new WeakMap();
  const indexSelection = new WeakMap();
  let pending = null;
  let editor;
  let searchTimer;
  let historyPosition = history.state?.contactsPosition ?? 0;
  let interruptedHistoryPosition;
  let backdropPressed = false;
  let indexPointer;
  let indexFrame;
  let rowMenu;
  const root = () => document.getElementById("contacts-workspace");

  function inViewport(element) {
    return element && element.getClientRects().length !== 0;
  }

  function showNotice(workspace) {
    const notice = workspace?.querySelector("[data-contacts-notice]");
    if (!notice || typeof window.toast !== "function") return;
    window.toast(notice.dataset.contactsNotice);
    notice.remove();
    // Full-page form redirects carry the result in the URL. Once announced,
    // keep only the contact and list state so a refresh won't repeat it.
    const url = new URL(location.href);
    const result = url.searchParams.get("result");
    if (!result) return;
    url.searchParams.delete("result");
    if (result === "imported") {
      url.searchParams.delete("count");
      url.searchParams.delete("skipped");
    }
    history.replaceState(history.state, "", url);
  }

  function closeRowMenu(restoreFocus = false) {
    if (!rowMenu) return;
    const { menu, row } = rowMenu;
    rowMenu = null;
    menu.hidden = true;
    if (restoreFocus && row.isConnected) row.focus({ preventScroll: true });
  }

  function openRowMenu(event) {
    const row = event.target.closest?.("[data-contacts-export-url]");
    const menu = row?.closest("#contacts-workspace")?.querySelector("#contacts-row-menu");
    if (!menu || event.defaultPrevented || pending?.mutation) return;
    event.preventDefault();
    closeRowMenu();
    const items = [];
    for (const item of menu.querySelectorAll("[data-contacts-action]")) {
      const href = row.dataset[item.dataset.contactsAction];
      item.hidden = !href;
      if (href) {
        item.setAttribute("href", href);
        items.push(item);
      } else item.removeAttribute("href");
    }
    menu.setAttribute("aria-label", `Actions for ${row.querySelector("[data-contacts-row-name]").textContent}`);
    window.htmx?.process(menu);
    menu.hidden = false;
    const rect = row.getBoundingClientRect();
    const pointer = event.type === "contextmenu" && (event.clientX || event.clientY);
    const x = pointer ? event.clientX : rect.left;
    const y = pointer ? event.clientY : rect.bottom;
    menu.style.left = `${Math.max(8, Math.min(x, innerWidth - menu.offsetWidth - 8))}px`;
    menu.style.top = `${Math.max(8, Math.min(y, innerHeight - menu.offsetHeight - 8))}px`;
    rowMenu = { menu, row, items };
    items[0].focus({ preventScroll: true });
  }

  document.addEventListener("contextmenu", openRowMenu);
  document.addEventListener("keydown", (event) => {
    if (!rowMenu?.menu.contains(event.target)) {
      if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) openRowMenu(event);
      return;
    }
    if (event.key === "Tab") {
      closeRowMenu(true);
      return;
    }
    const { items } = rowMenu;
    const index = items.indexOf(document.activeElement);
    let next;
    switch (event.key) {
      case "Escape": closeRowMenu(true); break;
      case " ": document.activeElement.click(); break;
      case "ArrowDown": next = (index + 1) % items.length; break;
      case "ArrowUp": next = (index + items.length - 1) % items.length; break;
      case "Home": next = 0; break;
      case "End": next = items.length - 1; break;
      default: return;
    }
    event.preventDefault();
    event.stopPropagation();
    items[next]?.focus({ preventScroll: true });
  }, true);

  function dismissOutsideMenu(event) {
    if (rowMenu && !rowMenu.menu.contains(event.target)) closeRowMenu();
  }

  document.addEventListener("pointerdown", dismissOutsideMenu, true);
  document.addEventListener("focusin", dismissOutsideMenu);
  document.addEventListener("click", (event) => {
    if (rowMenu?.menu.contains(event.target) && event.target.closest?.("[data-contacts-action]")) closeRowMenu(true);
  });
  window.addEventListener("resize", () => closeRowMenu(true));

  function markIndex(list, letter) {
    const rail = list.parentElement.querySelector("[data-contacts-index]");
    const next = letter && rail?.querySelector(`[data-contacts-index-letter="${letter}"]`);
    const current = rail?.querySelector("[aria-current]");
    if (current === next) return;
    current?.removeAttribute("aria-current");
    next?.setAttribute("aria-current", "true");
  }

  function markVisibleSection(list) {
    const position = list.scrollTop;
    if (indexSelection.get(list) === position) return;
    indexSelection.delete(list);
    let current;
    for (const heading of list.querySelectorAll("[data-contact-section]")) {
      if (current && heading.offsetTop > position + 2) break;
      current = heading;
    }
    markIndex(list, current?.dataset.contactSection);
  }

  function jumpToLetter(list, letter, focus = false) {
    const heading = list.querySelector(`[data-contact-section="${letter}"]`);
    if (!heading) return false;
    list.scrollTop = heading.offsetTop;
    indexSelection.set(list, list.scrollTop);
    markIndex(list, letter);
    if (focus) heading.focus({ preventScroll: true });
    return true;
  }

  function initIndex(workspace) {
    const list = workspace?.querySelector("#contacts-results");
    if (!list) return;
    if (!list.dataset.jumpLetter || !jumpToLetter(list, list.dataset.jumpLetter)) markVisibleSection(list);
  }

  document.addEventListener("scroll", (event) => {
    const list = event.target;
    if (list.id !== "contacts-results") return;
    closeRowMenu(true);
    if (indexFrame) return;
    indexFrame = requestAnimationFrame(() => {
      indexFrame = undefined;
      if (list.isConnected && !indexPointer) markVisibleSection(list);
    });
  }, { capture: true, passive: true });

  document.addEventListener("click", (event) => {
    const link = event.target.closest?.('[data-contacts-index-letter][hx-boost="false"]');
    if (!link || event.defaultPrevented || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const list = link.closest(".contacts-directory").querySelector("#contacts-results");
    if (jumpToLetter(list, link.dataset.contactsIndexLetter, event.detail === 0)) event.preventDefault();
  });

  function trackIndexPointer(event) {
    const drag = indexPointer;
    if (!drag || drag.id !== event.pointerId) return;
    const slot = drag.slots.find(({ top, bottom }) => event.clientY >= top && event.clientY < bottom);
    if (!slot || drag.link === slot.link) return;
    drag.link = slot.link;
    drag.preview.hidden = false;
    drag.preview.textContent = slot.link.textContent;
    drag.preview.style.setProperty("--contacts-index-preview-top", `${slot.center}px`);
    if (slot.link.getAttribute("hx-boost") === "false") jumpToLetter(drag.list, slot.link.dataset.contactsIndexLetter);
  }

  document.addEventListener("pointerdown", (event) => {
    const rail = event.target.closest?.("[data-contacts-index]");
    if (!rail || event.pointerType === "mouse" || indexPointer || !event.isPrimary) return;
    event.preventDefault();
    const railTop = rail.getBoundingClientRect().top;
    indexPointer = {
      id: event.pointerId,
      list: rail.parentElement.querySelector("#contacts-results"),
      preview: rail.querySelector("[data-contacts-index-preview]"),
      slots: [...rail.querySelectorAll("[data-contacts-index-letter]")].map((link) => {
        const { top, bottom } = link.getBoundingClientRect();
        return { link, top, bottom, center: (top + bottom) / 2 - railTop };
      }),
    };
    rail.setPointerCapture(event.pointerId);
    trackIndexPointer(event);
  });
  document.addEventListener("pointermove", trackIndexPointer, { passive: true });

  function finishIndexPointer(event) {
    const drag = indexPointer;
    if (!drag || drag.id !== event.pointerId) return;
    indexPointer = null;
    drag.preview.hidden = true;
    if (event.type === "pointerup" && drag.link && drag.link.getAttribute("hx-boost") !== "false") drag.link.click();
  }
  document.addEventListener("pointerup", finishIndexPointer);
  document.addEventListener("pointercancel", finishIndexPointer);
  document.addEventListener("lostpointercapture", finishIndexPointer);

  function editorValues(form) {
    return JSON.stringify([...new FormData(form)]);
  }

  function editorIsDirty() {
    return editor?.form.isConnected && editor.baseline !== editorValues(editor.form);
  }

  function confirmPageLeave(event) {
    if (!editorIsDirty() && !pending?.mutation) return;
    event.preventDefault();
    event.returnValue = "";
  }

  function syncPageLeaveGuard() {
    if (editorIsDirty() || pending?.mutation) window.addEventListener("beforeunload", confirmPageLeave);
    else window.removeEventListener("beforeunload", confirmPageLeave);
  }

  function confirmDiscard(leave) {
    if (pending?.mutation) return;
    if (!editorIsDirty()) {
      leave();
      return;
    }
    const confirm = root()?.querySelector("[data-contacts-discard-dialog]");
    if (!confirm || confirm.open) return;
    confirm.returnValue = "";
    confirm.showModal();
    confirm.addEventListener("close", () => {
      showDialog(root(), false);
      if (confirm.returnValue === "discard") leave();
    }, { once: true });
  }

  function showDialog(workspace, focus, baseline) {
    const dialog = workspace?.querySelector("#contacts-dialog");
    const form = dialog?.querySelector("#contacts-editor");
    if (!form) editor = null;
    else if (editor?.form !== form) editor = { form, baseline: baseline ?? editorValues(form) };
    syncPageLeaveGuard();
    if (!dialog || workspace.querySelector("[data-contacts-discard-dialog][open]")) return;
    if (desktop.matches && typeof dialog.showModal === "function" && !dialog.matches(":modal")) {
      if (dialog.open) dialog.close();
      dialog.showModal();
    } else if (!desktop.matches && dialog.matches(":modal")) {
      dialog.close();
      dialog.show();
    }
    if (focus) {
      const primary = dialog.querySelector("[data-contacts-error]") ||
        (desktop.matches && dialog.querySelector("[data-contacts-editor-focus]")) ||
        dialog.querySelector("[data-contacts-focus]");
      primary?.focus({ preventScroll: true });
    }
  }

  window.addEventListener("DOMContentLoaded", () => {
    showDialog(root(), true);
    initIndex(root());
    showNotice(root());
  }, { once: true });
  desktop.addEventListener("change", () => showDialog(root(), false));
  document.addEventListener("htmx:historyRestore", () => {
    closeRowMenu();
    markHistoryPosition();
    showDialog(root(), true);
    initIndex(root());
  });

  function dismiss(dialog) {
    if (!pending?.mutation) {
      [...dialog.querySelectorAll("[data-contacts-close]")].find(inViewport)?.click();
    }
  }

  document.addEventListener("cancel", (event) => {
    if (event.target.id !== "contacts-dialog") return;
    event.preventDefault();
    dismiss(event.target);
  }, true);

  function onBackdrop(event) {
    if (!desktop.matches || event.target.id !== "contacts-dialog") return false;
    const { left, right, top, bottom } = event.target.getBoundingClientRect();
    return event.clientX < left || event.clientX > right || event.clientY < top || event.clientY > bottom;
  }

  document.addEventListener("pointerdown", (event) => { backdropPressed = onBackdrop(event); });
  document.addEventListener("click", (event) => {
    if (backdropPressed && onBackdrop(event)) dismiss(event.target);
    backdropPressed = false;
  });

  function editorChanged(event) {
    if (editor && event.target.form === editor.form) syncPageLeaveGuard();
  }

  document.addEventListener("input", editorChanged);
  document.addEventListener("change", editorChanged);

  // Keep a position on each HTMX entry so Back can restore the editor before
  // asking whether to discard, then continue to the original destination.
  function markHistoryPosition() {
    if (root()) history.replaceState({ ...history.state, contactsPosition: historyPosition }, "");
  }
  markHistoryPosition();
  document.addEventListener("htmx:beforeHistoryUpdate", markHistoryPosition);
  document.addEventListener("htmx:pushedIntoHistory", () => {
    if (!root()) return;
    historyPosition++;
    markHistoryPosition();
  });
  document.addEventListener("htmx:replacedInHistory", markHistoryPosition);
  window.addEventListener("popstate", (event) => {
    const position = event.state?.contactsPosition;
    if (!root() || position === undefined) return;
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
    } else if (position !== historyPosition && (editorIsDirty() || pending?.mutation)) {
      event.stopImmediatePropagation();
      interruptedHistoryPosition = position;
      history.go(historyPosition - position);
    } else {
      historyPosition = position;
    }
  }, true);

  function stopListRequest(id) {
    if (pending?.elt.id !== id || pending.mutation) return;
    pending.superseded = true;
    pending.xhr.abort();
  }

  function queueSearch(event) {
    const input = event.target;
    if (input.id !== "contacts-query") return;
    clearTimeout(searchTimer);
    stopListRequest("contacts-search");
    if (pending || event.isComposing || event.type === "compositionstart") return;

    searchTimer = setTimeout(() => {
      if (!pending && input.isConnected && input.value.trim() !== input.defaultValue) {
        window.htmx?.trigger(input.form, "contacts:search");
      }
    }, 300);
  }

  document.addEventListener("input", queueSearch);
  document.addEventListener("compositionstart", queueSearch);
  document.addEventListener("compositionend", queueSearch);

  // Explicit navigation can supersede a search GET. Repeated book changes
  // apply the newest checkbox state before htmx takes its workspace lock.
  document.addEventListener("htmx:confirm", (event) => {
    const { elt, target, triggeringEvent, verb, issueRequest } = event.detail;
    if (target?.id !== "contacts-workspace") return;
    if (triggeringEvent?.type !== "contacts:search") {
      stopListRequest("contacts-search");
    }
    if (elt?.id === "contacts-book-filter") stopListRequest("contacts-book-filter");
    if (verb !== "get" || (!editorIsDirty() && !pending?.mutation)) return;
    event.preventDefault();
    confirmDiscard(() => issueRequest(true));
  });

  document.addEventListener("htmx:configRequest", (event) => {
    const { elt, triggeringEvent, headers, parameters } = event.detail;
    if (elt.id === "contacts-book-filter") {
      parameters.q = root()?.querySelector("#contacts-query")?.value ?? "";
    }
    if (elt.id === "contacts-search" && triggeringEvent?.type === "contacts:search" &&
        new URLSearchParams(location.search).get("q")) {
      headers["X-Mimux-Contacts-Search"] = "replace";
    }
  });

  document.addEventListener("htmx:beforeRequest", (event) => {
    const { elt, target, xhr, requestConfig } = event.detail;
    if (target?.id !== "contacts-workspace") return;
    if (pending) {
      event.preventDefault();
      return;
    }
    clearTimeout(searchTimer);
    const inDialog = elt.closest("#contacts-dialog");
    const status = (inDialog || target)?.querySelector("[data-contacts-status]");
    const progress = status.querySelector("[data-contacts-progress]");
    const progressText = progress.querySelector("[data-contacts-progress-text]");
    const error = status.querySelector("[data-contacts-request-error]");
    const mutation = requestConfig.verb !== "get";
    const message = elt.dataset.contactsPending || "Loading contacts…";
    const state = { target, elt, xhr, error, progress, progressText, mutation };
    if (elt.id === "contacts-book-filter") state.bookFocus = requestConfig.triggeringEvent?.target?.id;
    pending = state;
    syncPageLeaveGuard();
    requestState.set(xhr, state);
    error.textContent = "";
    progressText.textContent = message;
    if (mutation) progress.dataset.visible = "";
    else state.show = setTimeout(() => { progress.dataset.visible = ""; }, 140);
    if (elt.tagName === "FORM") elt.setAttribute("aria-busy", "true");

    state.timer = setTimeout(() => {
      progressText.textContent = mutation
        ? "Still waiting for confirmation…"
        : "This is taking longer than expected…";
    }, 1800);
  });

  document.addEventListener("htmx:beforeSwap", (event) => {
    const { xhr } = event.detail;
    const state = requestState.get(xhr);
    if (!state) return;
    if (xhr.getResponseHeader("X-Mimux-Contacts-Fragment") !== "true") {
      event.detail.shouldSwap = false;
      return;
    }
    // A rejected edit is a complete workspace fragment with the submitted
    // values and a visible explanation. Keep transport errors outside swaps.
    event.detail.shouldSwap = true;
    event.detail.isError = false;
    closeRowMenu();
    state.validFragment = true;
    if (xhr.status >= 400 && state.elt === editor?.form) state.editorBaseline = editor.baseline;
    const list = state.target.querySelector("#contacts-results");
    state.scroll = list?.scrollTop;
    state.selected = list?.querySelector('[aria-current="page"]')?.id;
    if (state.elt.id === "contacts-search") {
      const control = document.activeElement;
      state.searchFocus = control?.id;
      if (state.searchFocus === "contacts-query") {
        state.selection = {
          value: control.value, start: control.selectionStart, end: control.selectionEnd, direction: control.selectionDirection,
        };
      }
    }
    state.bookScope = state.target.dataset.bookScope;
    state.query = state.target.querySelector("#contacts-query")?.defaultValue;
    state.page = state.target.dataset.page;
  });

  document.addEventListener("htmx:afterRequest", (event) => {
    const { xhr } = event.detail;
    const state = requestState.get(xhr);
    if (!state) return;
    clearTimeout(state.show);
    clearTimeout(state.timer);
    if (pending === state) pending = null;
    syncPageLeaveGuard();
    delete state.progress.dataset.visible;
    state.progressText.textContent = "";
    state.elt.removeAttribute("aria-busy");
    if (state.superseded || state.validFragment || !state.target.isConnected) return;
    if (state.elt.id === "contacts-book-filter") {
      for (const input of state.elt.querySelectorAll('input[type="checkbox"]')) input.checked = input.defaultChecked;
    }
    if (xhr.status === 413) {
      state.error.textContent = "Choose a vCard file up to 4 MB.";
    } else if (xhr.status === 401 || xhr.status === 403 || /\/login(?:\?|$)/.test(xhr.responseURL)) {
      state.error.textContent = "Your session could not be verified. Sign in again to continue.";
    } else {
      state.error.textContent = state.mutation
        ? "Couldn't confirm this change. Check People before trying again."
        : "Couldn't load People. Check your connection and try again.";
    }
  });

  document.addEventListener("htmx:afterSwap", (event) => {
    const state = requestState.get(event.detail.xhr);
    if (!state?.validFragment) return;
    const workspace = root();
    showDialog(workspace, true, state.editorBaseline);
    showNotice(workspace);
    if (workspace?.querySelector("#contacts-results")?.dataset.jumpLetter) initIndex(workspace);
  });

  document.addEventListener("htmx:afterSettle", (event) => {
    const state = requestState.get(event.detail.xhr);
    const workspace = root();
    if (!state?.validFragment || !workspace || event.detail.target?.id !== "contacts-workspace") return;

    const query = workspace.querySelector("#contacts-query");
    const list = workspace.querySelector("#contacts-results");
    if (!list.dataset.jumpLetter && state.scroll != null && state.bookScope === workspace.dataset.bookScope && state.query === query?.value && state.page === workspace.dataset.page) {
      list.scrollTop = state.scroll;
    }
    initIndex(workspace);
    if (list.dataset.jumpLetter) {
      list.querySelector(`[data-contact-section="${list.dataset.jumpLetter}"]`)?.focus({ preventScroll: true });
      return;
    }
    if (workspace.querySelector("#contacts-dialog")) return;
    if (state.bookFocus) {
      const book = document.getElementById(state.bookFocus);
      if (inViewport(book)) {
        book.focus({ preventScroll: true });
        return;
      }
    }
    if (state.searchFocus) {
      const control = document.getElementById(state.searchFocus);
      if (inViewport(control)) {
        control.focus({ preventScroll: true });
        if (control === query && state.selection && query.value === query.defaultValue) {
          const { value, start, end, direction } = state.selection;
          query.value = value;
          query.setSelectionRange(start, end, direction);
        }
        return;
      }
    }
    if (workspace.dataset.mode === "detail") {
      workspace.querySelector("#contacts-reading-pane [data-contacts-focus]")?.focus({ preventScroll: true });
      return;
    }
    if (state.selected) {
      const row = document.getElementById(state.selected);
      if (inViewport(row)) {
        row.focus({ preventScroll: true });
        return;
      }
    }
    [...workspace.querySelectorAll("[data-contacts-focus]")].find(inViewport)?.focus({ preventScroll: true });
  });
})();
