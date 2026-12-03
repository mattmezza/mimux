// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  function reminderBusy(section) {
    const owner = section.closest("dialog, [data-mail-invite-content]");
    return owner?.querySelector("[data-calendar-mutation][aria-busy=true], form.htmx-request");
  }

  function updateReminders(section, field) {
    const form = document.getElementById(section.dataset.reminderForm);
    const inherited = section.querySelector("[name=reminder_inherit]")?.checked;
    const rows = [...section.querySelectorAll("[data-reminder-row]")];
    for (const row of rows) {
      const email = row.querySelector("[data-delivery-email]");
      const push = row.querySelector("[data-delivery-push]");
      const address = row.querySelector("[name=reminder_account]");
      row.querySelector("[name=reminder_channels]").value = email.checked ? (push.checked ? "both" : "email") : (push.checked ? "push" : "");
      push.setCustomValidity(inherited || email.checked || push.checked ? "" : "Choose Email, Push, or both.");
      address.required = email.checked && !inherited;
    }
    if (!form) {
      const count = rows.filter(row => [...row.querySelectorAll("input, select")].every(control => control.validity.valid)).length;
      section.querySelector("[data-reminder-count]").textContent = count + " set";
      section.closest("form")?.dispatchEvent(new Event("input", { bubbles: true }));
      return;
    }
    if (reminderBusy(section) || !form.checkValidity()) return;
    const row = field?.closest("[data-reminder-row]");
    const address = row?.querySelector("[name=reminder_account]");
    form.reminderFocus = {
      selector: field?.matches("[data-delivery-email]") ? "[data-delivery-email]" :
        field?.matches("[data-delivery-push]") ? "[data-delivery-push]" :
        field?.name ? `[name="${field.name}"]` : "[data-reminder-add]",
      days: row?.querySelector("[name=reminder_days]").value,
      account: row?.querySelector("[data-delivery-email]").checked ? address?.value : "",
    };
    form.requestSubmit();
  }

  function reminderControls(event) {
    const button = event.target.closest("[data-reminder-add], [data-reminder-remove]");
    if (!button) return;
    const list = button.closest("[data-reminder-list]");
    const rows = list.querySelector("[data-reminder-rows]");
    const add = list.querySelector("[data-reminder-add]");
    const max = Number(list.dataset.maxRows);
    const section = list.closest("[data-calendar-reminder]");
    if (section.dataset.reminderForm && reminderBusy(section)) return;
    let focus = add;
    if (button === add && rows.children.length < max) {
      rows.append(list.querySelector("[data-reminder-template]").content.cloneNode(true));
      const input = rows.lastElementChild.querySelector("[name=reminder_days]");
      const used = new Set([...rows.querySelectorAll("[name=reminder_days]")].filter((field) => field !== input).map((field) => field.value));
      while (used.has(input.value) && Number(input.value) < Number(input.max)) input.value = String(Number(input.value) + 1);
      input.dispatchEvent(new Event("input", { bubbles: true }));
      input.focus();
      input.select();
      focus = input;
    } else if (button.hasAttribute("data-reminder-remove")) {
      const row = button.closest("[data-reminder-row]");
      const adjacent = row.nextElementSibling ?? row.previousElementSibling;
      row.remove();
      if (add) add.disabled = false;
      (adjacent?.querySelector("[data-reminder-remove]") ?? add ?? list.querySelector("[name=reminder_inherit]"))?.focus();
    }
    if (add) add.disabled = rows.children.length >= max;
    updateReminders(section, focus);
  }

  document.addEventListener("click", reminderControls);
  document.addEventListener("input", (event) => {
    if (event.target.name !== "reminder_days") return;
    const label = event.target.closest("[data-reminder-row]")?.querySelector("[data-reminder-unit]");
    if (label) label.textContent = Number(event.target.value) === 1 ? "day before" : "days before";
  });
  document.addEventListener("change", (event) => {
    const reminder = event.target.closest("[data-calendar-reminder]");
    if (reminder) updateReminders(reminder, event.target);

    const agenda = event.target.closest(".calendar-agenda-settings");
    if (agenda) {
      const push = agenda.querySelector("[data-delivery-push]");
      const valid = !agenda.querySelector("[name=enabled]").checked || agenda.querySelector("[data-delivery-email]").checked || push.checked;
      push.setCustomValidity(valid ? "" : "Choose Email, Push, or both.");
    }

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
    if (target?.matches("[data-calendar-reminder]")) {
      const section = document.getElementById(target.id);
      const error = section?.querySelector("[role=alert]");
      const focus = requestConfig?.elt?.reminderFocus;
      if (error) {
        error.focus({ preventScroll: true });
      } else if (focus) {
        const rows = [...(section?.querySelectorAll("[data-reminder-row]") ?? [])];
        const scope = focus.days ? rows.find(row => row.querySelector("[name=reminder_days]").value === focus.days &&
          (row.querySelector("[data-delivery-email]").checked ? row.querySelector("[name=reminder_account]").value : "") === focus.account) : section;
        const field = scope?.querySelector(focus.selector);
        field?.focus({ preventScroll: true });
      }
      return;
    }
  });
})();
