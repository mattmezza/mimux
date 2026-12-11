// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  const scroller = () => document.getElementById("mail-list-scroll");
  const searchRow = () => document.getElementById("mail-search-row");
  const dateDialog = () => document.getElementById("mail-date-dialog");
  const reducedMotion = matchMedia("(prefers-reduced-motion: reduce)");
  let frame;

  function updateChrome() {
    const scroll = scroller();
    const row = searchRow();
    if (!scroll || !row) return;
    const header = scroll.querySelector(".mail-list-header");
    const height = row.offsetHeight;
    const away = scroll.scrollTop >= height;
    if (!away) scroll.classList.remove("mail-search-open");
    const open = scroll.classList.contains("mail-search-open");
    const search = header?.querySelector("[data-mail-search-reveal]");
    search?.toggleAttribute("inert", !away || open);
    header?.querySelector("[data-mail-scroll-top]")?.toggleAttribute("inert", scroll.scrollTop <= 0);
    scroll.style.setProperty("--mail-search-height", `${height}px`);
    scroll.style.setProperty("--mail-list-header-height", `${header?.offsetHeight || 0}px`);
    scroll.parentElement.style.setProperty("--mail-skeleton-top", `${open ? height : Math.max(0, height - scroll.scrollTop)}px`);
  }

  function queueChromeUpdate() {
    if (frame) return;
    frame = requestAnimationFrame(() => {
      frame = undefined;
      updateChrome();
    });
  }

  window.focusMailSearch = () => {
    const scroll = scroller();
    const row = searchRow();
    const input = row?.querySelector("#search");
    if (!scroll || !input) return false;
    // Sticky positioning brings this row back over the list without displacing it.
    if (scroll.scrollTop >= row.offsetHeight) scroll.classList.add("mail-search-open");
    updateChrome();
    input.focus({ preventScroll: true });
    return true;
  };

  function hideSearch() {
    const scroll = scroller();
    if (!scroll?.classList.contains("mail-search-open")) return false;
    scroll.classList.remove("mail-search-open");
    document.getElementById("search-suggest")?.classList.add("hidden");
    updateChrome();
    return true;
  }

  window.dismissMailSearch = () => {
    if (!hideSearch()) return false;
    scroller()?.querySelector("[data-mail-search-reveal]:not([inert])")?.focus({ preventScroll: true });
    return true;
  };

  document.addEventListener("focusout", (event) => {
    const row = event.target.closest?.("#mail-search-row");
    // Tapping a suggestion can blur the input without focusing the suggestion.
    // Only a known focus destination can dismiss it before the click arrives.
    if (row && event.relatedTarget && !row.contains(event.relatedTarget)) hideSearch();
  });
  document.addEventListener("scroll", (event) => {
    if (event.target.id === "mail-list-scroll") queueChromeUpdate();
  }, { capture: true, passive: true });
  window.addEventListener("resize", queueChromeUpdate, { passive: true });
  document.addEventListener("mimux:bulk-selection", queueChromeUpdate);

  function showDateForm() {
    const dialog = dateDialog();
    const scroll = scroller();
    const list = scroll?.querySelector("#message-list");
    if (!dialog || !list || dialog.open) return;
    const top = scroll.getBoundingClientRect().top + list.querySelector(".mail-list-header").offsetHeight;
    const row = [...list.querySelectorAll("[data-list-day]")].find((row) => row.offsetWidth && row.getBoundingClientRect().bottom > top);
    const today = new Date();
    const localDate = [today.getFullYear(), today.getMonth() + 1, today.getDate()]
      .map((part, index) => index ? String(part).padStart(2, "0") : part).join("-");
    dialog.querySelector("input[type=date]").value = list.dataset.jumpDate || row?.dataset.listDay || localDate;
    dialog.querySelector("[data-mail-date-error]").hidden = true;
    dialog.showModal();
  }

  function markPending(form, pending) {
    form.toggleAttribute("data-mail-date-busy", pending);
    form.querySelector("button[type=submit]").disabled = pending;
    form.querySelector("[data-mail-date-idle]").hidden = pending;
    form.querySelector("[data-mail-date-pending]").hidden = !pending;
  }

  function firstOnOrBefore(list, day) {
    return [...list.querySelectorAll("[data-list-day]")].find((row) => row.dataset.listDay <= day && row.offsetWidth);
  }

  function showJumpTarget(list, row, smooth) {
    const scroll = scroller();
    if (!scroll) return;
    hideSearch();
    const heading = row?.closest("[data-day-group]")?.querySelector("[data-day-separator]");
    const target = heading || row;
    const header = list.querySelector(".mail-list-header");
    const top = target ? scroll.scrollTop + target.getBoundingClientRect().top - scroll.getBoundingClientRect().top - header.offsetHeight : 0;
    scroll.scrollTo({ top, behavior: smooth && !reducedMotion.matches ? "smooth" : "instant" });
    if (target && !reducedMotion.matches) {
      target.animate([{ backgroundColor: "var(--color-indigo-500)", opacity: .65 }, {}], { duration: 650, easing: "ease-out" });
    }
    queueChromeUpdate();
  }

  document.addEventListener("click", (event) => {
    const target = event.target;
    if (target.closest?.("[data-mail-search-reveal]")) {
      window.focusMailSearch();
      return;
    }
    if (!target.closest?.("#mail-search-row") && hideSearch()) document.getElementById("search")?.blur();
    if (target.closest?.("[data-mail-scroll-top]")) {
      const scroll = scroller();
      if (!scroll) return;
      if (event.detail === 0) scroll.focus({ preventScroll: true });
      scroll.scrollTo({ top: 0, behavior: reducedMotion.matches ? "instant" : "smooth" });
    } else if (target.closest?.("[data-mail-date-open]")) showDateForm();
    else if (target.id === "mail-date-dialog" || target.closest?.("[data-mail-date-close]")) dateDialog()?.close();
  });

  document.addEventListener("submit", (event) => {
    const form = event.target;
    if (form.id !== "mail-date-form") return;
    event.preventDefault();
    const list = document.getElementById("message-list");
    if (!list?.dataset.listUrl || form.hasAttribute("data-mail-date-busy")) return;
    const date = form.elements.date.value;
    const through = list.querySelector("[data-page-through]")?.dataset.pageThrough;
    const windowStart = list.dataset.jumpDate;
    if ((!through || date >= through) && (!windowStart || date <= windowStart)) {
      const row = firstOnOrBefore(list, date);
      if (row) {
        dateDialog().close();
        showJumpTarget(list, row, true);
        return;
      }
    }
    form.querySelector("[data-mail-date-error]").hidden = true;
    markPending(form, true);
    window.htmx.ajax("GET", list.dataset.listUrl, {
      source: form, target: list, swap: "outerHTML", values: { date, jump: "1" },
    }).catch(() => {}); // afterRequest keeps the form open and reports failure.
  });

  document.addEventListener("close", (event) => {
    if (event.target.id !== "mail-date-dialog") return;
    const form = event.target.querySelector("form[data-mail-date-busy]");
    if (form) {
      markPending(form, false);
      window.htmx.trigger(form, "htmx:abort");
    }
  }, true);

  document.addEventListener("htmx:afterRequest", (event) => {
    const form = event.detail?.elt;
    if (form?.id !== "mail-date-form" || !form.hasAttribute("data-mail-date-busy")) return;
    markPending(form, false);
    if (event.detail.successful) return;
    const error = form.querySelector("[data-mail-date-error]");
    error.textContent = "Couldn’t jump to that date. Try again.";
    error.hidden = false;
  });

  document.addEventListener("htmx:beforeSwap", (event) => {
    if (event.detail?.requestConfig?.elt?.id !== "mail-date-form" || !event.detail.shouldSwap) return;
    markPending(event.detail.requestConfig.elt, false);
    dateDialog()?.close(); // Close before htmx takes the previous history snapshot.
  });

  document.addEventListener("htmx:afterSwap", (event) => {
    if (event.target.id !== "message-list") return;
    const source = event.detail?.requestConfig?.elt?.id;
    if (source !== "message-list" && scroller()) {
      hideSearch();
      scroller().scrollTop = 0;
    }
    queueChromeUpdate();
  });

  document.addEventListener("htmx:afterSettle", (event) => {
    if (event.target.id !== "message-list") return;
    // A background refresh may have restored the view beneath prepended rows.
    queueChromeUpdate();
    if (event.detail?.requestConfig?.elt?.id !== "mail-date-form") return;
    const list = event.target;
    showJumpTarget(list, firstOnOrBefore(list, list.dataset.jumpDate), false);
    list.querySelector("[data-mail-date-open]")?.focus({ preventScroll: true });
  });

  document.addEventListener("htmx:historyRestore", () => {
    hideSearch();
    queueChromeUpdate();
  });
  document.addEventListener("DOMContentLoaded", queueChromeUpdate);
  window.addEventListener("pageshow", queueChromeUpdate);
})();
