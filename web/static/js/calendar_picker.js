// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  const initialized = new WeakSet();
  let currentPicker;

  function setColor(dot, option) {
    dot.dataset.calendarColor = option.dataset.calendarColor ?? "";
    dot.style.setProperty("--calendar-color", option.dataset.accountColor ?? "");
  }

  function initialize(picker) {
    if (initialized.has(picker)) return;
    const select = picker.querySelector("select");
    if (select.selectedIndex < 0) return;
    const toggle = picker.querySelector("[role=combobox]");
    const list = picker.querySelector("[role=listbox]");
    const name = toggle.querySelector("[data-calendar-picker-value]");
    const dot = toggle.querySelector(".calendar-picker-dot");
    const options = [...select.options];
    const items = options.map((option, index) => {
      const item = document.createElement("li");
      item.className = "calendar-picker-choice";
      item.id = `${list.id}-${index}`;
      item.setAttribute("role", "option");
      const color = dot.cloneNode();
      setColor(color, option);
      const text = document.createElement("span");
      text.textContent = option.text;
      item.append(color, text);
      return item;
    });
    list.replaceChildren(...items);
    let active = select.selectedIndex;
    let typed = "";
    let lastKeyTime = 0;

    function updateValue() {
      const selected = select.selectedIndex;
      if (selected < 0) return;
      name.textContent = options[selected].text;
      setColor(dot, options[selected]);
      for (const [index, item] of items.entries()) item.setAttribute("aria-selected", String(index === selected));
    }

    function highlight(index) {
      delete items[active].dataset.active;
      active = Math.max(0, Math.min(index, items.length - 1));
      items[active].dataset.active = "";
      toggle.setAttribute("aria-activedescendant", items[active].id);
      const item = items[active];
      const top = item.offsetTop;
      const bottom = top + item.offsetHeight;
      if (top < list.scrollTop) list.scrollTop = top;
      else if (bottom > list.scrollTop + list.clientHeight) list.scrollTop = bottom - list.clientHeight;
    }

    function setOpen(open, index = select.selectedIndex) {
      list.hidden = !open;
      toggle.setAttribute("aria-expanded", String(open));
      if (open) {
        const button = toggle.getBoundingClientRect();
        const scroller = picker.closest(".calendar-dialog-content, .mail-invite-sheet, .mail-invite-scroll, #reading-pane");
        const bounds = scroller?.getBoundingClientRect();
        const below = Math.min(window.innerHeight, bounds?.bottom ?? window.innerHeight) - button.bottom;
        const above = button.top - Math.max(0, bounds?.top ?? 0);
        const openUp = below < Math.min(list.scrollHeight + 8, 170) && above > below;
        list.toggleAttribute("data-open-up", openUp);
        list.style.setProperty("--calendar-picker-room", `${Math.max(44, (openUp ? above : below) - 8)}px`);
        if (currentPicker?.element !== picker) {
          currentPicker?.close();
          currentPicker = { element: picker, close: () => setOpen(false) };
        }
        highlight(index);
      } else {
        if (currentPicker?.element === picker) currentPicker = undefined;
        typed = "";
        toggle.removeAttribute("aria-activedescendant");
      }
    }

    function choose(index) {
      const changed = index !== select.selectedIndex;
      select.selectedIndex = index;
      updateValue();
      setOpen(false);
      if (changed) select.dispatchEvent(new Event("change", { bubbles: true }));
    }

    toggle.addEventListener("click", () => setOpen(list.hidden));
    toggle.addEventListener("keydown", (event) => {
      if (event.ctrlKey || event.altKey || event.metaKey || event.isComposing) return;
      const { key } = event;
      if (key === "Tab") {
        if (!list.hidden) choose(active);
        return;
      }
      if (key === "Escape" && !list.hidden) {
        setOpen(false);
        event.preventDefault();
        event.stopPropagation();
      } else if (key === "Enter" || key === " ") {
        if (list.hidden) setOpen(true);
        else choose(active);
      } else if (key === "ArrowDown" || key === "ArrowUp" || key === "Home" || key === "End") {
        const current = list.hidden ? select.selectedIndex : active;
        const destination = { ArrowDown: current + 1, ArrowUp: current - 1, Home: 0, End: items.length - 1 }[key];
        if (list.hidden) setOpen(true, destination);
        else highlight(destination);
      } else if (key.length === 1) {
        const now = performance.now();
        const letter = key.toLocaleLowerCase();
        typed = (now - lastKeyTime < 650 && typed !== letter ? typed : "") + letter;
        lastKeyTime = now;
        if (list.hidden) {
          setOpen(true);
          typed = letter;
        }
        const start = active + Number(typed.length === 1);
        for (let offset = 0; offset < items.length; offset++) {
          const index = (start + offset) % items.length;
          if (options[index].text.toLocaleLowerCase().startsWith(typed)) {
            highlight(index);
            break;
          }
        }
      } else return;
      event.preventDefault();
    });
    list.addEventListener("click", (event) => {
      const item = event.target.closest("[role=option]");
      if (item) {
        choose(items.indexOf(item));
        toggle.focus({ preventScroll: true });
      }
    });
    select.addEventListener("change", updateValue);
    picker.querySelector("label").htmlFor = toggle.id;
    initialized.add(picker);
    select.hidden = true;
    toggle.hidden = false;
    updateValue();
    setOpen(false);
  }

  function initializeWithin(root) {
    if (root.matches?.("[data-calendar-picker]")) initialize(root);
    for (const picker of root.querySelectorAll("[data-calendar-picker]")) initialize(picker);
  }

  document.addEventListener("click", (event) => {
    if (currentPicker && !currentPicker.element.contains(event.target)) currentPicker.close();
  });
  document.addEventListener("htmx:load", (event) => initializeWithin(event.detail.elt));
  document.addEventListener("htmx:historyRestore", () => initializeWithin(document));
  document.addEventListener("htmx:beforeCleanupElement", (event) => {
    if (currentPicker && event.detail.elt.contains(currentPicker.element)) currentPicker.close();
  });
  initializeWithin(document);
})();
