// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  // A history-cache miss can load this script again when htmx restores the body.
  if (window.mimuxContactsInitialized) return;
  window.mimuxContactsInitialized = true;

  const desktop = matchMedia("(min-width: 48rem)");
  const requestState = new WeakMap();
  const indexSelection = new WeakMap();
  const searchScrollTops = new WeakMap();
  let pending = null;
  let editor;
  let searchTimer;
  let historyPosition = history.state?.contactsPosition ?? 0;
  let interruptedHistoryPosition;
  let backdropPressed = false;
  let indexPointer;
  let indexFrame;
  let rowMenu;
  let directoryLoader;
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
  window.addEventListener("resize", () => {
    closeRowMenu(true);
    queueDirectoryChrome(root()?.querySelector("#contacts-results"));
  });

  function markIndex(list, letter) {
    const rail = list.parentElement.querySelector("[data-contacts-index]");
    const next = letter && rail?.querySelector(`[data-contacts-index-letter="${letter}"]`);
    const current = rail?.querySelector("[aria-current]");
    if (current === next) return;
    current?.removeAttribute("aria-current");
    next?.setAttribute("aria-current", "true");
  }

  function searchInset(list) {
    const search = list.querySelector("#contacts-search");
    return Math.max(0, search.getBoundingClientRect().bottom - list.getBoundingClientRect().top);
  }

  function updateSearchRow(list) {
    const top = Math.max(0, Math.min(list.scrollTop, list.scrollHeight - list.clientHeight));
    const previous = searchScrollTops.get(list) ?? top;
    searchScrollTops.set(list, top);
    if (top !== previous) list.toggleAttribute("data-search-revealed", top > 0 && top < previous);
    const inset = searchInset(list);
    list.parentElement.style.setProperty("--contacts-search-inset", `${inset}px`);
    return inset;
  }

  function markVisibleSection(list, inset) {
    const position = list.scrollTop;
    if (indexSelection.get(list) === position) return;
    indexSelection.delete(list);
    let current;
    for (const heading of list.querySelectorAll("[data-contact-section]")) {
      if (current && heading.offsetTop > position + inset + 2) break;
      current = heading;
    }
    markIndex(list, current?.dataset.contactSection);
  }

  function jumpToLetter(list, letter, focus = false, requireStart = false) {
    const start = requireStart ? "[data-contacts-letter-start]" : "";
    const heading = list.querySelector(`[data-contact-section="${letter}"]${start}`);
    if (!heading) return false;
    // Keep a visible search row clear of the jump target, including while dragging the index.
    const keepSearch = searchInset(list) > 0;
    list.toggleAttribute("data-search-revealed", keepSearch);
    list.scrollTop = heading.offsetTop - (keepSearch ? list.querySelector("#contacts-search").offsetHeight : 0);
    searchScrollTops.set(list, list.scrollTop);
    indexSelection.set(list, list.scrollTop);
    markIndex(list, letter);
    if (focus) heading.focus({ preventScroll: true });
    return true;
  }

  function initIndex(workspace) {
    const list = workspace?.querySelector("#contacts-results");
    if (!list) return;
    const jumped = list.dataset.jumpLetter && jumpToLetter(list, list.dataset.jumpLetter);
    const inset = updateSearchRow(list);
    if (!jumped) markVisibleSection(list, inset);
    startDirectoryLoader(list);
  }

  function stopDirectoryLoader() {
    directoryLoader?.observer?.disconnect();
    directoryLoader?.request?.abort();
    directoryLoader = undefined;
  }

  function observeDirectoryEdges(loader) {
    const { list, observer } = loader;
    observer?.disconnect();
    for (const edge of list.querySelectorAll("[data-contacts-edge]:not([data-load-error])")) {
      if (observer) {
        edge.dataset.autoLoad = "";
        observer.observe(edge);
      }
    }
  }

  function startDirectoryLoader(list) {
    if (directoryLoader?.list === list) return;
    stopDirectoryLoader();
    if (!inViewport(list)) return;
    const loader = directoryLoader = { list };
    if (typeof IntersectionObserver === "function") {
      loader.observer = new IntersectionObserver((entries) => {
        const visible = entries.find((entry) => entry.isIntersecting);
        if (directoryLoader === loader && visible) loadDirectoryEdge(visible.target);
      }, { root: list, rootMargin: "360px 0px" });
    }
    observeDirectoryEdges(loader);
  }

  function insertDirectoryChunk(list, edge, chunk) {
    const direction = edge.dataset.contactsEdge;
    const earlier = direction === "previous";
    const sections = [...chunk.querySelectorAll("[data-contacts-list-section]")];
    const rows = [...chunk.querySelectorAll(".contacts-row")];
    const anchor = earlier ? list.querySelector(".contacts-row") : null;
    const anchorTop = anchor?.getBoundingClientRect().top;
    const boundary = list.querySelector(earlier ? "section:first-of-type" : "section:last-of-type");
    const adjacent = earlier ? sections.at(-1) : sections[0];
    const focused = edge.contains(document.activeElement);
    const pinnedLetter = !focused && indexSelection.get(list) === list.scrollTop;
    if (adjacent && adjacent.dataset.contactsListSection === boundary?.dataset.contactsListSection) {
      const items = [...adjacent.querySelector("ul").children];
      const target = boundary.querySelector("ul");
      if (earlier) {
        target.prepend(...items);
        if (adjacent.querySelector("[data-contacts-letter-start]")) {
          boundary.querySelector("[data-contact-section]").dataset.contactsLetterStart = "";
        }
      } else target.append(...items);
      for (const item of items) window.htmx?.process(item);
      if (earlier) sections.pop();
      else sections.shift();
    }
    if (earlier) edge.after(...sections);
    else edge.before(...sections);
    for (const section of sections) window.htmx?.process(section);
    const nextEdge = chunk.querySelector(`[data-contacts-edge="${direction}"]`);
    if (nextEdge) edge.replaceWith(nextEdge);
    else edge.remove();
    const selected = root()?.querySelector("#contacts-reading-pane")?.dataset.selectedContact;
    rows.find(row => row.id === `contact-row-${selected}`)?.setAttribute("aria-current", "page");
    if (anchor) {
      list.scrollTop += anchor.getBoundingClientRect().top - anchorTop;
      searchScrollTops.set(list, list.scrollTop);
    }
    if (focused) (earlier ? rows.at(-1) : rows[0])?.focus();
    const status = list.parentElement.querySelector("[data-contacts-load-announcement]");
    if (rows.length) status.textContent = `${rows.length} more contacts loaded.`;
    if (pinnedLetter) indexSelection.set(list, list.scrollTop);
    else {
      indexSelection.delete(list);
      markVisibleSection(list, updateSearchRow(list));
    }
  }

  async function loadDirectoryEdge(edge) {
    const loader = directoryLoader;
    if (!loader || loader.request || (pending && !pending.pane) || !edge.isConnected || !inViewport(loader.list)) return;
    const { list } = loader;
    const link = edge.querySelector("[data-contacts-load]");
    const message = edge.querySelector("[data-contacts-load-message]");
    const request = loader.request = new AbortController();
    const url = new URL(link.href);
    const show = setTimeout(() => { message.textContent = "Loading contacts…"; }, 160);
    const timeout = setTimeout(() => request.abort(), 30000);
    delete edge.dataset.loadError;
    try {
      const response = await fetch(url, {
        headers: { "X-Mimux-Contacts-Chunk": "true" },
        signal: request.signal,
      });
      if (!response.ok || response.headers.get("X-Mimux-Contacts-Chunk") !== "true") throw new Error("Chunk unavailable");
      const template = document.createElement("template");
      template.innerHTML = await response.text();
      if (directoryLoader !== loader || !list.isConnected) return;
      const chunk = template.content.firstElementChild;
      if (chunk?.dataset.contactsChunk !== (url.searchParams.get("page") || "1")) throw new Error("Unexpected chunk");
      if (chunk.dataset.directoryVersion !== list.dataset.directoryVersion) {
        edge.dataset.loadError = "";
        message.textContent = "Contacts changed while you were browsing.";
        link.textContent = "Refresh contacts";
        link.href = location.href;
        link.dataset.contactsReload = "";
        loader.observer?.disconnect();
        return;
      }
      insertDirectoryChunk(list, edge, chunk);
    } catch {
      if (directoryLoader === loader && list.isConnected) {
        edge.dataset.loadError = "";
        message.textContent = "Couldn't load contacts.";
        link.textContent = "Retry";
      }
    } finally {
      clearTimeout(show);
      clearTimeout(timeout);
      if (!edge.hasAttribute("data-load-error")) message.textContent = "";
      loader.request = undefined;
      if (directoryLoader === loader && !link.hasAttribute("data-contacts-reload")) observeDirectoryEdges(loader);
    }
  }

  document.addEventListener("click", (event) => {
    const link = event.target.closest?.("[data-contacts-load]:not([data-contacts-reload])");
    if (!link || event.defaultPrevented || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const list = link.closest("#contacts-results");
    startDirectoryLoader(list);
    event.preventDefault();
    loadDirectoryEdge(link.parentElement);
  });

  function queueDirectoryChrome(list) {
    if (!list || indexFrame) return;
    indexFrame = requestAnimationFrame(() => {
      indexFrame = undefined;
      if (!list.isConnected) return;
      const inset = updateSearchRow(list);
      if (!indexPointer) markVisibleSection(list, inset);
    });
  }

  document.addEventListener("scroll", (event) => {
    const list = event.target;
    if (list.id !== "contacts-results") return;
    closeRowMenu(true);
    queueDirectoryChrome(list);
  }, { capture: true, passive: true });

  function searchFocusChanged(event) {
    const search = event.target.closest?.("#contacts-search");
    queueDirectoryChrome(search?.parentElement);
  }
  document.addEventListener("focusin", searchFocusChanged);
  document.addEventListener("focusout", searchFocusChanged);

  document.addEventListener("click", (event) => {
    const link = event.target.closest?.("[data-contacts-index-letter]");
    if (!link || event.defaultPrevented || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    if (pending || editorIsDirty()) return;
    const list = link.closest(".contacts-directory").querySelector("#contacts-results");
    if (jumpToLetter(list, link.dataset.contactsIndexLetter, event.detail === 0, true)) {
      event.preventDefault();
      event.stopPropagation();
    }
  }, true);

  function trackIndexPointer(event) {
    const drag = indexPointer;
    if (!drag || drag.id !== event.pointerId) return;
    const slot = drag.slots.find(({ top, bottom }) => event.clientY >= top && event.clientY < bottom);
    if (!slot || drag.link === slot.link) return;
    drag.link = slot.link;
    drag.preview.hidden = false;
    drag.preview.textContent = slot.link.textContent;
    drag.preview.style.setProperty("--contacts-index-preview-top", `${slot.center}px`);
    jumpToLetter(drag.list, slot.link.dataset.contactsIndexLetter, false, true);
  }

  document.addEventListener("pointerdown", (event) => {
    const rail = event.target.closest?.("[data-contacts-index]");
    if (!rail || event.pointerType === "mouse" || indexPointer || !event.isPrimary || pending || editorIsDirty()) return;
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
    if (event.type === "pointerup" && drag.link &&
        !jumpToLetter(drag.list, drag.link.dataset.contactsIndexLetter, false, true)) drag.link.click();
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
  desktop.addEventListener("change", () => {
    const workspace = root();
    showDialog(workspace, false);
    startDirectoryLoader(workspace?.querySelector("#contacts-results"));
  });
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
    stopPaneRequest();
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

  function stopPaneRequest() {
    if (pending?.target.id !== "contacts-reading-pane") return;
    pending.superseded = true;
    pending.xhr.abort();
  }

  document.addEventListener("click", (event) => {
    if (!event.target.closest?.("[data-contacts-cancel-open]")) return;
    const row = pending?.elt;
    stopPaneRequest();
    row?.focus({ preventScroll: true });
  });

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
    if (!["contacts-workspace", "contacts-reading-pane"].includes(target?.id)) return;
    stopPaneRequest();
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
    const pane = target?.id === "contacts-reading-pane";
    if (!pane && target?.id !== "contacts-workspace") return;
    if (pending || (pane && elt.matches('.contacts-row[aria-current="page"]'))) {
      event.preventDefault();
      return;
    }
    clearTimeout(searchTimer);
    if (!pane) stopDirectoryLoader();
    const workspace = root();
    const inDialog = elt.closest("#contacts-dialog");
    const status = (inDialog || workspace)?.querySelector("[data-contacts-status]");
    const progress = status.querySelector("[data-contacts-progress]");
    const progressText = progress.querySelector("[data-contacts-progress-text]");
    const error = status.querySelector("[data-contacts-request-error]");
    const mutation = requestConfig.verb !== "get";
    const message = elt.dataset.contactsPending || "Loading contacts…";
    const state = { target, elt, xhr, error, progress, progressText, mutation, pane, workspace };
    if (elt.id === "contacts-book-filter") state.bookFocus = requestConfig.triggeringEvent?.target?.id;
    pending = state;
    syncPageLeaveGuard();
    requestState.set(xhr, state);
    error.textContent = "";
    if (pane) {
      state.mode = workspace.dataset.mode;
      state.content = target.querySelector("[data-contacts-pane-content]");
      state.wait = target.querySelector("[data-contacts-pane-wait]");
      state.content.setAttribute("aria-busy", "true");
      if (elt.matches(".contacts-row")) {
        elt.dataset.contactPending = "";
        state.show = setTimeout(() => {
          state.content.hidden = true;
          state.wait.hidden = false;
          workspace.dataset.mode = "detail";
        }, 140);
      }
      return;
    }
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
    if (state.pane) return;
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
    if (state.pane) {
      delete state.elt.dataset.contactPending;
      state.content.removeAttribute("aria-busy");
      if (state.target.isConnected) {
        state.workspace.dataset.mode = state.mode;
        state.content.hidden = false;
        state.wait.hidden = true;
      }
    }
    delete state.progress.dataset.visible;
    state.progressText.textContent = "";
    state.elt.removeAttribute("aria-busy");
    if (state.validFragment || !state.target.isConnected) return;
    startDirectoryLoader(state.workspace.querySelector("#contacts-results"));
    if (state.superseded) return;
    if (state.elt.id === "contacts-book-filter") {
      for (const input of state.elt.querySelectorAll('input[type="checkbox"]')) input.checked = input.defaultChecked;
    }
    if (state.pane && xhr.status === 404) {
      state.error.textContent = "This contact is no longer available.";
    } else if (xhr.status === 413) {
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
    if (state.pane) {
      const pane = workspace.querySelector("#contacts-reading-pane");
      const selected = pane.dataset.selectedContact;
      const list = workspace.querySelector("#contacts-results");
      const previous = list.querySelector('.contacts-row[aria-current="page"]');
      previous?.removeAttribute("aria-current");
      list.querySelector(`#contact-row-${selected}`)?.setAttribute("aria-current", "page");
      workspace.dataset.mode = selected === "0" ? "" : "detail";
      for (const link of workspace.querySelectorAll("[data-contacts-new-link], [data-contacts-import-link]")) {
        const url = link.hasAttribute("data-contacts-new-link") ? pane.dataset.contactNewUrl : pane.dataset.contactImportUrl;
        if (link.getAttribute("href") === url) continue;
        link.setAttribute("href", url);
        window.htmx?.process(link);
      }
      const focus = selected === "0" ? previous || workspace.querySelector("#contacts-list h1")
        : pane.querySelector("[data-contacts-focus]");
      focus?.focus({ preventScroll: true });
      startDirectoryLoader(list);
      return;
    }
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
    if (!list.dataset.jumpLetter && state.bookScope === workspace.dataset.bookScope && state.query === query?.value) {
      if (state.scroll != null && state.page === workspace.dataset.page) list.scrollTop = state.scroll;
      const row = list.querySelector(".contacts-row[aria-current]") || document.getElementById(state.selected);
      if (inViewport(row)) row.scrollIntoView({ block: "nearest", inline: "nearest" });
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
