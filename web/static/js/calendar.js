// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  const root = document.querySelector("[data-calendar-workspace]");
  if (!root) return;

  if (matchMedia("(min-width: 65rem)").matches) {
    const details = root.querySelector("[data-calendar-sources]");
    if (details) details.open = true;
  }

  const allDay = root.querySelector('[name="all_day"]');
  const toggleTimes = () => {
    root.querySelectorAll("[data-calendar-timed]").forEach((field) => {
      field.hidden = allDay.checked;
      const input = field.querySelector("input");
      if (input) input.disabled = allDay.checked;
    });
    const end = root.querySelector("[data-calendar-end-label]");
    if (end) end.textContent = allDay.checked ? "Last day" : "End date";
  };
  if (allDay) {
    toggleTimes();
    allDay.addEventListener("change", toggleTimes);
  }

  // The app-wide keymap remains available. Claim only the calendar equivalents,
  // and leave navigation inside the contact picker and event form to the browser.
  document.addEventListener("keydown", (event) => {
    if (event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey ||
        event.target.closest?.("input, textarea, select, [contenteditable], #compose-root")) return;
    const back = root.querySelector("[data-calendar-back]");
    if (back && event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      back.click();
      return;
    }
    const keybindings = window.SM_KEYBINDINGS || {};
    let delta = 0;
    if (event.key === (keybindings.next || "j")) delta = 1;
    if (event.key === (keybindings.previous || "k")) delta = -1;
    if (!delta) return;
    const items = [...root.querySelectorAll("[data-calendar-event]")].filter((item) => item.getClientRects().length);
    if (!items.length) return;
    const current = items.indexOf(document.activeElement);
    const target = current < 0 ? (delta < 0 ? items.length - 1 : 0) : Math.max(0, Math.min(current + delta, items.length - 1));
    event.preventDefault();
    event.stopPropagation();
    items[target].focus();
  }, { capture: true });
})();
