// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  function reminderBusy(section) {
    const owner = section.closest("dialog, [data-mail-invite-content]");
    return owner?.querySelector("[data-calendar-mutation][aria-busy=true], form.htmx-request");
  }

  function saveReminderSection(section, focus = "") {
    const form = document.getElementById(section.dataset.reminderForm);
    if (!form || reminderBusy(section)) return;
    form.dataset.reminderFocus = focus;
    form.requestSubmit();
  }

  function reminderControls(event) {
    const button = event.target.closest("[data-reminder-add], [data-reminder-remove]");
    if (!button) return;
    const list = button.closest("[data-reminder-list]");
    const rows = list.querySelector("[data-reminder-rows]");
    const add = list.querySelector("[data-reminder-add]");
    const max = Number(list.dataset.maxRows);
    const section = list.closest("[data-calendar-email-reminder]");
    if (section.dataset.reminderForm && reminderBusy(section)) return;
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
    else {
      section.querySelector("[data-reminder-count]").textContent = rows.children.length + " set";
      section.closest("form")?.dispatchEvent(new Event("input", { bubbles: true }));
    }
  }

  document.addEventListener("click", reminderControls);
  document.addEventListener("change", (event) => {
    const reminder = event.target.closest("[data-reminder-form]");
    if (reminder) saveReminderSection(reminder);

    if (event.target.name !== "reply_from") return;
    const picker = event.target.closest(".calendar-reply-from");
    const identity = picker?.querySelector("[data-calendar-reply-identity]");
    if (!identity) return;
    identity.textContent = event.target.value;
    identity.title = event.target.value;
    picker.open = false;
    picker.querySelector("summary").focus();
  });

  document.addEventListener("htmx:beforeSwap", (event) => {
    const { target, xhr } = event.detail;
    if (target?.id === "calendar-mail-reminder" && xhr.getResponseHeader("X-Workspace-Swap") === "true") {
      event.detail.shouldSwap = true;
      event.detail.isError = false;
    }
  });

  document.addEventListener("htmx:afterSwap", (event) => {
    const { target, requestConfig } = event.detail;
    if (target?.matches("[data-calendar-email-reminder]")) {
      const section = document.getElementById(target.id);
      const error = section?.querySelector("[role=alert]");
      const days = requestConfig?.elt?.dataset.reminderFocus;
      if (error) error.focus({ preventScroll: true });
      else if (days === "add") section?.querySelector("[data-reminder-add]")?.focus({ preventScroll: true });
      else if (days) {
        const input = [...(section?.querySelectorAll("[name=reminder_days]") ?? [])].find(field => field.value === days);
        input?.focus({ preventScroll: true });
        input?.select();
      }
      return;
    }
  });
})();
