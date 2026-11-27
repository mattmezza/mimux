// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  // A history-cache miss can load this script again when htmx restores the body.
  if (window.mimuxContactsInitialized) return;
  window.mimuxContactsInitialized = true;

  const desktop = matchMedia("(min-width: 48rem)");
  const requestState = new WeakMap();
  let pending = null;
  let searchTimer;
  const root = () => document.getElementById("contacts-workspace");

  function inViewport(element) {
    return element && element.getClientRects().length !== 0;
  }

  function showDialog(workspace, focus) {
    const dialog = workspace?.querySelector("#contacts-dialog");
    if (!dialog) return;
    if (desktop.matches && typeof dialog.showModal === "function" && !dialog.matches(":modal")) {
      dialog.removeAttribute("open");
      dialog.showModal();
    } else if (!desktop.matches && dialog.matches(":modal")) {
      dialog.close();
      dialog.setAttribute("open", "");
    }
    if (focus) {
      const primary = dialog.querySelector("[data-contacts-error]") ||
        (desktop.matches && dialog.querySelector("[data-contacts-editor-focus]")) ||
        dialog.querySelector("[data-contacts-focus]");
      primary?.focus({ preventScroll: true });
    }
  }

  window.addEventListener("DOMContentLoaded", () => {
    document.title = "Contacts — mimux";
    showDialog(root(), true);
  }, { once: true });
  desktop.addEventListener("change", () => showDialog(root(), false));
  document.addEventListener("htmx:historyRestore", () => showDialog(root(), true));

  document.addEventListener("cancel", (event) => {
    if (event.target.id !== "contacts-dialog") return;
    event.preventDefault();
    if (!pending) {
      [...event.target.querySelectorAll("[data-contacts-close]")].find(inViewport)?.click();
    }
  }, true);

  function stopSearchRequest() {
    if (pending?.elt.id !== "contacts-search" || pending.mutation) return;
    pending.superseded = true;
    pending.xhr.abort();
  }

  function queueSearch(event) {
    const input = event.target;
    if (input.id !== "contacts-query") return;
    clearTimeout(searchTimer);
    stopSearchRequest();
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

  // An explicit click can supersede a search GET before htmx takes its
  // workspace lock. Neither a search nor navigation can abort a mutation.
  document.addEventListener("htmx:confirm", (event) => {
    const { target, triggeringEvent } = event.detail;
    if (target?.id === "contacts-workspace" && triggeringEvent?.type !== "contacts:search") {
      stopSearchRequest();
    }
  });

  document.addEventListener("htmx:configRequest", (event) => {
    const { elt, triggeringEvent, headers } = event.detail;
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
    pending = state;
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
    state.validFragment = true;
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
    state.book = state.target.querySelector("#contacts-book-filter")?.value;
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
    delete state.progress.dataset.visible;
    state.progressText.textContent = "";
    state.elt.removeAttribute("aria-busy");
    if (state.superseded || state.validFragment || !state.target.isConnected) return;
    if (xhr.status === 413) {
      state.error.textContent = "Choose a vCard file up to 4 MB.";
    } else if (xhr.status === 401 || xhr.status === 403 || /\/login(?:\?|$)/.test(xhr.responseURL)) {
      state.error.textContent = "Your session could not be verified. Sign in again to continue.";
    } else {
      state.error.textContent = state.mutation
        ? "Couldn't confirm this change. Check Contacts before trying again."
        : "Couldn't load Contacts. Check your connection and try again.";
    }
  });

  document.addEventListener("htmx:afterSettle", (event) => {
    const state = requestState.get(event.detail.xhr);
    const workspace = root();
    if (!state?.validFragment || !workspace || event.detail.target?.id !== "contacts-workspace") return;

    const query = workspace.querySelector("#contacts-query");
    const book = workspace.querySelector("#contacts-book-filter");
    if (state.scroll != null && state.book === book?.value && state.query === query?.value && state.page === workspace.dataset.page) {
      workspace.querySelector("#contacts-results").scrollTop = state.scroll;
    }
    if (workspace.querySelector("#contacts-dialog")) {
      showDialog(workspace, true);
      return;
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
