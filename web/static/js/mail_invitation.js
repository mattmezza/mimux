// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  const desktop = matchMedia("(min-width: 768px)");
  const root = () => document.getElementById("mail-invite-root");
  const pageURL = () => location.pathname + location.search + location.hash;
  let opening;
  let active;
  let forwarding;
  let backingOut;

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
    mount?.querySelector("dialog")?.close();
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
    });
    dialog.addEventListener("cancel", (event) => {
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
  }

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
      forwarding = xhr;
      clearError(elt.closest("[data-mail-invite-content]"));
    } else if (target?.matches?.("[data-mail-invite-content]")) {
      clearError(target);
      target.setAttribute("aria-busy", "true");
    }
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
    } else if (target?.id === "compose-root" && xhr === forwarding) {
      forwarding = undefined;
      if (target.firstElementChild) goBack(false);
    } else if (target?.matches?.("[data-mail-invite-content]")) {
      const feedback = target.querySelector(".mail-invite-feedback:not([hidden])");
      feedback?.focus();
    }
  });

  document.addEventListener("htmx:afterRequest", (event) => {
    const { elt, target, xhr } = event.detail;
    elt?.closest?.("[data-mail-invite-open]")?.removeAttribute("aria-busy");
    if (target?.matches?.("[data-mail-invite-content]")) target.removeAttribute("aria-busy");
    if (forwarding === xhr) forwarding = undefined;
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
    showError(elt?.closest?.("[data-mail-invite-content]"), "Couldn’t complete the action. Check your connection and try again.");
  }

  for (const name of ["htmx:sendError", "htmx:responseError", "htmx:timeout"]) {
    document.addEventListener(name, requestFailed);
  }

  window.addEventListener("popstate", (event) => {
    const now = pageURL();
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
    const state = event.state;
    const mount = root();
    if (!mount || !document.getElementById("reading-pane") || state?.mimuxInvite !== now) return;
    event.stopImmediatePropagation();
    opening = { href: now, returnURL: state.mimuxInviteReturn, restored: true };
    window.htmx.ajax("GET", now, { source: mount, target: mount, swap: "innerHTML show:none" }).catch(() => {});
  }, true);
})();
