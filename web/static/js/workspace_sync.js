// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  const dialog = document.getElementById("workspace-sync-dialog");
  if (!dialog || dialog.dataset.ready) return;
  dialog.dataset.ready = "true";
  const detail = dialog.querySelector("#workspace-sync-detail");
  const requests = new WeakMap();
  let account;
  let refreshWorkspace = false;

  function showSyncedData() {
    if (!refreshWorkspace || dialog.open) return;
    refreshWorkspace = false;
    const path = location.pathname;
    const target = path === "/calendar" || path === "/calendar/invitations"
      ? document.getElementById("calendar-body") : document.getElementById("contacts-workspace");
    if (!target || target.querySelector("dialog[open], [data-calendar-grid-pending]")) return;
    window.htmx.ajax("GET", path + location.search, { source: dialog, target, swap: "outerHTML show:none" }).catch(() => {});
  }

  function showError(message) {
    const error = document.createElement("p");
    error.className = "m-4 rounded-md bg-red-500/10 p-3 text-sm text-red-400";
    error.setAttribute("role", "alert");
    error.textContent = message;
    detail.querySelector("[data-workspace-sync-error]")?.remove();
    error.dataset.workspaceSyncError = "";
    const form = detail.querySelector("form");
    if (form) form.before(error);
    else detail.replaceChildren(error);
  }

  function markSyncing(url) {
    for (const row of document.querySelectorAll("[data-workspace-sync-open]")) {
      if (row.dataset.workspaceSyncOpen !== url) continue;
      row.dataset.workspaceSyncState = "syncing";
      row.querySelector("[data-workspace-sync-age]").textContent = "Syncing…";
    }
  }

  document.addEventListener("htmx:beforeRequest", (event) => {
    const { elt, xhr } = event.detail;
    if (elt?.dataset?.workspaceSyncOpen) {
      account = elt.dataset.workspaceSyncOpen;
      requests.set(xhr, { url: account, sync: false });
      detail.replaceChildren(dialog.querySelector("template[data-workspace-sync-loading]").content.cloneNode(true));
      if (!dialog.open) dialog.showModal();
    } else if (elt?.dataset?.workspaceSyncForm) {
      const url = elt.dataset.workspaceSyncForm;
      requests.set(xhr, { url, sync: true });
      markSyncing(url);
      detail.querySelector("[data-workspace-sync-error]")?.remove();
    }
  });

  document.addEventListener("htmx:beforeSwap", (event) => {
    const request = requests.get(event.detail.xhr);
    if (request && request.url !== account) event.detail.shouldSwap = false;
  });

  document.addEventListener("htmx:afterRequest", (event) => {
    const request = requests.get(event.detail.xhr);
    if (!request) return;
    if (request.sync) {
      document.body.dispatchEvent(new Event("workspace:sync-status"));
      refreshWorkspace ||= event.detail.successful;
      showSyncedData();
    }
    if (request.url !== account || !dialog.open) return;
    if (!event.detail.successful) {
      showError(request.sync ? "Couldn’t finish syncing. Try again." : "Couldn’t load sync details. Close and try again.");
    }
  });

  // The person can close the dialog during sync. If they reopen it before the
  // sync settles, use the status poll to refresh those in-progress details.
  document.addEventListener("htmx:afterSettle", (event) => {
    if (event.target.id !== "workspace-sync-status" || !dialog.open || !account ||
        !detail.querySelector('[data-workspace-sync-state="syncing"]') || detail.querySelector(".htmx-request")) return;
    const row = [...event.target.querySelectorAll("[data-workspace-sync-open]")]
      .find((item) => item.dataset.workspaceSyncOpen === account);
    if (!row || row.dataset.workspaceSyncState === "syncing") return;
    window.htmx.ajax("GET", account, { source: detail, target: detail, swap: "innerHTML" }).catch(() => {});
  });

  dialog.addEventListener("click", (event) => {
    if (event.target === dialog || event.target.closest("[data-workspace-sync-close]")) dialog.close();
  });
  dialog.addEventListener("close", showSyncedData);
  // Leave Escape to the native dialog and keep app shortcuts from running.
  dialog.addEventListener("keydown", (event) => event.stopPropagation());
})();
