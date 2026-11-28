// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  const desktop = matchMedia("(min-width: 768px)");
  const root = () => document.getElementById("mail-invite-root");
  const pageURL = () => location.pathname + location.search + location.hash;
  let opening;
  let active;
  let emailingOrganizer;
  let backingOut;
  let sheet;

  function sheetWithin(content, kind) {
    return content?.querySelector(`[data-mail-invite-sheet="${CSS.escape(kind)}"]`);
  }

  function showSheet(dialog, trigger, remember = false) {
    if (!dialog || dialog.open) return;
    const kind = dialog.dataset.mailInviteSheet;
    if (remember) history.pushState({ ...history.state, mimuxInviteSheet: kind }, "", pageURL());
    sheet = { kind, url: pageURL(), dialog, trigger };
    dialog.showModal();
    dialog.querySelector(".mail-invite-feedback:not([hidden])")?.focus();
  }

  function hideSheet(restoreFocus = true) {
    if (!sheet) return;
    const { dialog, trigger, onClose } = sheet;
    dialog.close();
    sheet = undefined;
    if (restoreFocus) trigger?.focus({ preventScroll: true });
    onClose?.();
  }

  function closeSheet(restoreFocus = true) {
    if (!sheet || sheet.closing) return;
    if (!restoreFocus) sheet.trigger = undefined;
    if (history.state?.mimuxInviteSheet === sheet.kind) {
      sheet.closing = true;
      history.back();
    } else {
      hideSheet(restoreFocus);
    }
  }

  function restoreSheet(content) {
    const kind = history.state?.mimuxInviteSheet;
    if (!kind) return;
    const trigger = content?.querySelector(`[data-mail-invite-sheet-open="${CSS.escape(kind)}"]`);
    showSheet(sheetWithin(content, kind), trigger?.closest("details")?.querySelector("summary") ?? trigger);
  }

  function showOverlap(dialog, index) {
    const list = dialog.querySelector("[data-mail-invite-overlap-list]");
    const selected = list.querySelector(`[data-mail-invite-overlap="${CSS.escape(index ?? "")}"]`);
    const previous = dialog.querySelector("[data-mail-invite-overlap-detail]:not([hidden])");
    list.hidden = Boolean(selected);
    for (const detail of dialog.querySelectorAll("[data-mail-invite-overlap-detail]")) {
      detail.hidden = detail.dataset.mailInviteOverlapDetail !== index;
    }
    const heading = dialog.querySelector("[data-mail-invite-overlap-heading]");
    heading.textContent = selected ? "Event details" : "Overlapping events";
    dialog.querySelector(".mail-invite-sheet-body").scrollTop = 0;
    const focus = previous && !selected
      ? list.querySelector(`[data-mail-invite-overlap="${previous.dataset.mailInviteOverlapDetail}"]`)
      : heading;
    focus?.focus({ preventScroll: true });
  }

  function showError(container, message) {
    const error = container?.querySelector("[data-mail-invite-error]");
    if (!error) return;
    error.textContent = message;
    error.hidden = false;
    if (error.tabIndex === -1 && error.closest("[data-mail-invite-content]")) error.focus();
  }

  function clearError(container) {
    const error = container?.querySelector("[data-mail-invite-error]");
    if (error) error.hidden = true;
  }

  function hideActivity(restoreFocus) {
    const mount = root();
    const previous = active;
    hideSheet(false);
    mount?.querySelector("[data-mail-invite-dialog]")?.close();
    mount?.replaceChildren();
    active = undefined;
    if (!restoreFocus || !previous?.href) return;
    const anchor = previous.trigger?.isConnected ? previous.trigger : document.querySelector(
      `[data-mail-invite-open][href="${CSS.escape(previous.href)}"]`,
    );
    anchor?.focus({ preventScroll: true });
  }

  function goBack(restoreFocus = true) {
    if (!active || backingOut) return;
    backingOut = { url: active.returnURL, restoreFocus };
    history.back();
  }

  function mountActivity(mount, request) {
    const dialog = mount.querySelector("[data-mail-invite-dialog]");
    if (!dialog) {
      mount.replaceChildren();
      showError(request.trigger?.closest("[data-mail-invite-preview]"), "Couldn’t open the invitation. Try again.");
      return;
    }
    if (!request.restored) {
      history.pushState({ mimuxInvite: request.href, mimuxInviteReturn: request.returnURL }, "", request.href);
    }
    active = request;
    dialog.addEventListener("keydown", (event) => {
      // The Mail reading pane owns its own shortcut set, including Escape.
      // Native dialog cancellation still runs unless a control consumes it.
      event.stopPropagation();
      const summary = !sheet && event.key === "Escape" && dialog.querySelector("[data-mail-invite-more][open] > summary");
      if (summary) {
        event.preventDefault();
        summary.parentElement.open = false;
        summary.focus();
      }
    });
    dialog.addEventListener("cancel", (event) => {
      if (event.target !== dialog) return;
      event.preventDefault();
      goBack();
    });
    let backdropPressed = false;
    function onBackdrop(event) {
      if (!desktop.matches || event.target !== dialog) return false;
      const { left, right, top, bottom } = dialog.getBoundingClientRect();
      return event.clientX < left || event.clientX > right || event.clientY < top || event.clientY > bottom;
    }
    dialog.addEventListener("pointerdown", (event) => { backdropPressed = onBackdrop(event); });
    dialog.addEventListener("click", (event) => {
      const back = event.target.closest("[data-mail-invite-close]");
      if (back && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey) {
        event.preventDefault();
        goBack();
      } else if (backdropPressed && onBackdrop(event)) {
        goBack();
      }
      backdropPressed = false;
    });
    dialog.showModal();
    dialog.querySelector("[data-mail-invite-close]")?.focus({ preventScroll: true });
    restoreSheet(dialog.querySelector("[data-mail-invite-content]"));
  }

  function isSheetBackdrop(event) {
    if (event.target !== sheet?.dialog) return false;
    const { left, right, top, bottom } = sheet.dialog.getBoundingClientRect();
    return event.clientX < left || event.clientX > right || event.clientY < top || event.clientY > bottom;
  }

  let sheetBackdropPressed = false;
  document.addEventListener("pointerdown", (event) => { sheetBackdropPressed = isSheetBackdrop(event); });
  document.addEventListener("cancel", (event) => {
    if (event.target !== sheet?.dialog) return;
    event.preventDefault();
    closeSheet();
  }, true);

  document.addEventListener("click", (event) => {
    const content = event.target.closest("[data-mail-invite-content]");
    if (!content) return;
    const opener = event.target.closest("[data-mail-invite-sheet-open]");
    const close = event.target.closest("[data-mail-invite-sheet-close]");
    const overlap = event.target.closest("[data-mail-invite-overlap]");
    const overlapsBack = event.target.closest("[data-mail-invite-overlap-back]");
    const guests = event.target.closest("[data-mail-invite-guests]");
    if (opener) {
      const kind = opener.dataset.mailInviteSheetOpen;
      const dialog = sheetWithin(content, kind);
      if (kind === "overlaps") showOverlap(dialog);
      const more = opener.closest("[data-mail-invite-more]");
      more?.removeAttribute("open");
      showSheet(dialog, more?.querySelector("summary") ?? opener, true);
    } else if (close || (sheetBackdropPressed && isSheetBackdrop(event))) {
      closeSheet();
    } else if (sheet && (overlap || overlapsBack)) {
      showOverlap(sheet.dialog, overlap?.dataset.mailInviteOverlap);
    } else if (guests) {
      const expanded = guests.getAttribute("aria-expanded") === "true";
      guests.setAttribute("aria-expanded", String(!expanded));
      document.getElementById(guests.getAttribute("aria-controls")).hidden = expanded;
      guests.querySelector("[data-mail-invite-guests-more]").hidden = !expanded;
      guests.querySelector("[data-mail-invite-guests-less]").hidden = expanded;
    }
    sheetBackdropPressed = false;
  });

  document.addEventListener("htmx:beforeRequest", (event) => {
    const { elt, target, xhr } = event.detail;
    const preview = elt.closest?.("[data-mail-invite-open]");
    if (preview) {
      clearError(preview.closest("[data-mail-invite-preview]"));
      preview.setAttribute("aria-busy", "true");
      opening = { href: preview.getAttribute("href"), returnURL: pageURL(), trigger: preview, xhr };
    } else if (target?.id === "mail-invite-root" && opening?.restored) {
      opening.xhr = xhr;
    } else if (elt.closest?.("[data-mail-invite-compose]")) {
      emailingOrganizer = xhr;
      clearError(elt.closest("[data-mail-invite-content]"));
    } else if (elt.matches?.("[data-mail-invite-forward]")) {
      clearError(elt);
    } else if (target?.matches?.("[data-mail-invite-content]")) {
      clearError(target);
      clearError(elt.closest("[data-mail-invite-sheet]"));
      target.setAttribute("aria-busy", "true");
    }
  });

  document.addEventListener("htmx:beforeSwap", (event) => {
    const { target, shouldSwap } = event.detail;
    if (shouldSwap && target?.contains(sheet?.dialog)) sheet.dialog.close();
  });

  document.addEventListener("htmx:afterSwap", (event) => {
    const { target, xhr } = event.detail;
    if (target?.id === "mail-invite-root" && xhr === opening?.xhr) {
      const request = opening;
      opening = undefined;
      if (!request.restored && (!request.trigger.isConnected || pageURL() !== request.returnURL)) {
        target.replaceChildren();
        return;
      }
      mountActivity(target, request);
    } else if (target?.id === "compose-root" && xhr === emailingOrganizer) {
      emailingOrganizer = undefined;
      if (target.firstElementChild) goBack(false);
    } else if (target?.matches?.("[data-mail-invite-content]")) {
      const retry = target.querySelector("[data-mail-invite-sheet-reopen]");
      if (sheet?.kind === "save-copy" && retry) {
        restoreSheet(target);
        return;
      }
      if (sheet?.kind === "overlaps" && sheetWithin(target, sheet.kind)) {
        restoreSheet(target);
        return;
      }
      if (sheet && !sheet.dialog.open) closeSheet(false);
      if (retry) showError(target, retry.querySelector("[role=alert]").textContent);
      const feedback = target.querySelector(".mail-invite-feedback:not([hidden])");
      feedback?.focus();
    }
  });

  document.addEventListener("htmx:afterRequest", (event) => {
    const { elt, target, xhr } = event.detail;
    elt?.closest?.("[data-mail-invite-open]")?.removeAttribute("aria-busy");
    if (target?.matches?.("[data-mail-invite-content]")) target.removeAttribute("aria-busy");
    if (emailingOrganizer === xhr) emailingOrganizer = undefined;
    if (!elt?.matches?.("[data-mail-invite-forward]")) return;
    if (xhr.status !== 204) {
      elt.querySelector("[data-mail-invite-error]:not([hidden])")?.focus();
      return;
    }
    for (const input of elt.querySelectorAll('[name="recipients"], [name="note"]')) {
      input.defaultValue = "";
      input.value = "";
      input.dispatchEvent(new Event("input", { bubbles: true }));
    }
    const showQueued = () => {
      const status = elt.closest("[data-mail-invite-content]")?.querySelector("[data-mail-invite-forward-status]");
      if (status) {
        status.hidden = false;
        status.textContent = "Invitation forward queued.";
        status.focus({ preventScroll: true });
      } else {
        window.toast?.("Invitation forward queued.");
      }
    };
    if (sheet?.dialog.contains(elt)) {
      sheet.onClose = showQueued;
      closeSheet(false);
    } else {
      showQueued();
    }
  });

  function requestFailed(event) {
    const { elt, xhr } = event.detail;
    if (xhr === opening?.xhr) {
      const request = opening;
      opening = undefined;
      request.trigger?.removeAttribute("aria-busy");
      if (request.restored) {
        backingOut = { url: request.returnURL, restoreFocus: true };
        history.back();
        window.toast?.("Couldn’t open the invitation. Try again.");
      } else {
        showError(request.trigger?.closest("[data-mail-invite-preview]"), "Couldn’t open the invitation. Try again.");
      }
      return;
    }
    const content = elt?.closest?.("[data-mail-invite-content]");
    const dialog = elt?.closest?.("[data-mail-invite-sheet][open]");
    showError(dialog ?? content, "Couldn’t complete the action. Check your connection and try again.");
  }

  for (const name of ["htmx:sendError", "htmx:responseError", "htmx:timeout"]) {
    document.addEventListener(name, requestFailed);
  }

  window.addEventListener("popstate", (event) => {
    const now = pageURL();
    const state = event.state;
    if (sheet && now === sheet.url) {
      event.stopImmediatePropagation();
      if (state?.mimuxInviteSheet !== sheet.kind) hideSheet();
      return;
    }
    if (sheet) hideSheet(false);
    if (active?.href === now) {
      event.stopImmediatePropagation();
      if (backingOut) history.back();
      else restoreSheet(root()?.querySelector("[data-mail-invite-content]"));
      return;
    }
    if (state?.mimuxInviteSheet) {
      const content = document.querySelector("[data-mail-invite-content]");
      if (content?.closest(".mail-invite-page")) {
        event.stopImmediatePropagation();
        restoreSheet(content);
        return;
      }
    }
    if (now === backingOut?.url || now === active?.returnURL) {
      event.stopImmediatePropagation();
      hideActivity(backingOut?.restoreFocus ?? true);
      backingOut = undefined;
      return;
    }
    if (active) hideActivity(false);
    backingOut = undefined;
    if (opening) {
      opening.trigger?.removeAttribute("aria-busy");
      opening.xhr?.abort();
      opening = undefined;
    }
    const mount = root();
    if (!mount || !document.getElementById("reading-pane") || state?.mimuxInvite !== now) return;
    event.stopImmediatePropagation();
    opening = { href: now, returnURL: state.mimuxInviteReturn, restored: true };
    window.htmx.ajax("GET", now, { source: mount, target: mount, swap: "innerHTML show:none" }).catch(() => {});
  }, true);

  const standalone = document.querySelector(".mail-invite-page [data-mail-invite-content]");
  if (standalone) {
    if (history.state?.mimuxInviteSheet) restoreSheet(standalone);
    else showSheet(standalone.querySelector("[data-mail-invite-sheet-reopen]"));
  }
})();
