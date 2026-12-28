// SPDX-License-Identifier: AGPL-3.0-only
export const viewportQuery = "(max-width: 767px)";

export function viewportHeaders(viewport = matchMedia(viewportQuery).matches ? "mobile" : "desktop") {
  return { "X-Mimux-Calendar-Viewport": viewport };
}

export function asPath(url) {
  return url.pathname + url.search;
}

export function calendarPath(path, fields) {
  const url = new URL(path, location.origin);
  for (const [name, value] of Object.entries(fields)) {
    url.searchParams.delete(name);
    if (Array.isArray(value)) {
      for (const entry of value) url.searchParams.append(name, entry);
    } else if (value !== null && value !== undefined) {
      url.searchParams.set(name, value);
    }
  }
  return asPath(url);
}

export function formValues(event) {
  event.preventDefault();
  return new FormData(event.currentTarget, event.submitter);
}

export function locationLink(text) {
  if (!text) return "";
  try {
    const url = new URL(text.trim());
    return ["http:", "https:"].includes(url.protocol) && !url.username && !url.password ? url.href : "";
  } catch {
    return "";
  }
}

export function dateKey(instant) {
  return instant?.slice(0, 10) || "";
}

export const statusIcons = {
  accepted: "check",
  tentative: "question-mark-circle",
  declined: "x-circle",
  cancelled: "x-circle",
  "needs-action": "exclamation-circle",
  failed: "exclamation-circle",
  uncertain: "exclamation-circle",
  delegated: "arrow-uturn-right",
  "saved-copy": "calendar-days",
  ignored: "archive-box",
};

export function modal(dialog) {
  function outside(event) {
    if (event.target !== dialog) return false;
    const rect = dialog.getBoundingClientRect();
    return event.clientX < rect.left || event.clientX > rect.right || event.clientY < rect.top || event.clientY > rect.bottom;
  }
  let pressedOutside = false;
  function press(event) {
    pressedOutside = outside(event);
  }
  function click(event) {
    if (pressedOutside && outside(event)) dialog.dispatchEvent(new Event("cancel", { cancelable: true }));
    pressedOutside = false;
  }
  dialog.addEventListener("pointerdown", press);
  dialog.addEventListener("click", click);
  dialog.showModal();
  return () => {
    dialog.removeEventListener("pointerdown", press);
    dialog.removeEventListener("click", click);
    dialog.close();
  };
}
