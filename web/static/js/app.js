// mimux app glue: htmx CSRF, service worker, SSE, toasts, keybindings.

let recordingKeybinding = null;
let recordingKeys = [];
function keybindingError(message) {
  const el = document.getElementById("keybinding-error");
  if (!el) return;
  el.textContent = message || "";
  el.classList.toggle("hidden", !message);
}
function bindingConflict(input, value) {
  return [...document.querySelectorAll("[data-keybinding-input]")].find((other) => {
    if (other === input) return false;
    if (other.value === value) return true;
    const parts = value.split(" ");
    const theirs = other.value.split(" ");
    return (parts.length === 2 && theirs.length === 1 && parts[0] === theirs[0]) ||
      (parts.length === 1 && theirs.length === 2 && parts[0] === theirs[0]);
  });
}
window.beginKeyRecording = function (input) {
	if (recordingKeybinding === input && input.hasAttribute("data-recording")) return;
  if (recordingKeybinding) {
    recordingKeybinding.value = recordingKeybinding.dataset.beforeRecording ?? recordingKeybinding.defaultValue;
    recordingKeybinding.removeAttribute("data-recording");
  }
  recordingKeybinding = input;
  recordingKeys = [];
  input.dataset.beforeRecording = input.value;
  input.setAttribute("data-recording", "");
  input.value = input.dataset.sequence === "1" ? "Press first key…" : "Press a key…";
  keybindingError("");
};
window.resetKeybinding = function (input) {
  const conflict = bindingConflict(input, input.dataset.default);
  if (conflict) { keybindingError(`Default ${input.dataset.default} is currently used by ${conflict.dataset.label}.`); return; }
  input.value = input.dataset.default;
  input.removeAttribute("data-recording");
  recordingKeybinding = null;
  keybindingError("");
};
window.resetAllKeybindings = function () {
  document.querySelectorAll("[data-keybinding-input]").forEach((input) => {
    input.value = input.dataset.default;
    input.removeAttribute("data-recording");
  });
  recordingKeybinding = null;
  recordingKeys = [];
  keybindingError("");
};
document.addEventListener("keydown", (e) => {
  const input = recordingKeybinding;
  if (!input) return;
  e.preventDefault();
  e.stopImmediatePropagation();
	if (e.repeat) return;
  if (e.key === "Escape") {
    input.value = input.dataset.beforeRecording ?? input.defaultValue;
    input.removeAttribute("data-recording");
    recordingKeybinding = null;
    keybindingError("Recording cancelled. Escape is reserved for closing dialogs and panes.");
    return;
  }
  if (e.ctrlKey || e.metaKey || e.altKey) { keybindingError("Ctrl, Command, and Alt combinations are reserved by the browser and operating system."); return; }
  if (["Enter", "Tab", "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight"].includes(e.key)) {
    keybindingError(`${e.key.replace("Arrow", "Arrow ")} is reserved for controls and keyboard navigation.`);
    return;
  }
  const key = e.key === " " ? "Space" : e.key;
  if ([...key].length !== 1 && key !== "Space") { keybindingError("Press a printable character."); return; }
  recordingKeys.push(key);
  if (input.dataset.sequence === "1" && recordingKeys.length === 1) {
    input.value = `${key} then…`;
    return;
  }
  const value = recordingKeys.join(" ");
  const conflict = bindingConflict(input, value);
  if (conflict) {
    recordingKeys = [];
    input.value = input.dataset.sequence === "1" ? "Press first key…" : "Press a key…";
    keybindingError(`${value} is already used by ${conflict.dataset.label}. Choose another shortcut.`);
    return;
  }
  input.value = value;
  input.removeAttribute("data-recording");
  recordingKeybinding = null;
  recordingKeys = [];
  keybindingError("");
}, true);
document.addEventListener("submit", () => {
  if (!recordingKeybinding) return;
  recordingKeybinding.value = recordingKeybinding.dataset.beforeRecording ?? recordingKeybinding.defaultValue;
  recordingKeybinding.removeAttribute("data-recording");
  recordingKeybinding = null;
  recordingKeys = [];
}, true);
// Replace stale reading-pane content as soon as a message request starts.
// Templates live outside the htmx swap target, so this keeps working after
// every message/thread response replaces the pane's inner HTML.
document.addEventListener("htmx:beforeRequest", (e) => {
  const { elt, target, requestConfig, xhr } = e.detail;
  if (target?.id !== "reading-pane" || requestConfig?.verb !== "get") return;
  const match = /^\/(messages|t)\/(\d+)(?:\?|$)/.exec(requestConfig.path);
  if (!match) return;
  const row = document.getElementById(`msg-${match[2]}`);
  const thread = match[1] === "t" && (!row || row.querySelector("[data-thread-size]"));
  if (elt?.hasAttribute("data-message-row") && elt.closest("[data-close-on-mark-read]")) {
    const open = target.querySelector("#message-detail")?.dataset;
    const sameView = thread ? open?.threadSeedId === match[2] : !open?.threadSeedId && open?.messageId === match[2];
    // A desktop double-click starts with a normal click. Keep the open pane
    // intact so the read action can still identify and close it.
    if (sameView) {
      e.preventDefault();
      return;
    }
  }
  const template = document.getElementById(thread ? "reading-skeleton-thread" : "reading-skeleton-single");
  if (template) target.replaceChildren(template.content.cloneNode(true));
  armReadingWait(target, xhr);
});
document.addEventListener("htmx:afterRequest", (e) => {
  const pane = e.detail?.target;
  if (pane?.id !== "reading-pane" || e.detail.requestConfig?.verb !== "get") return;
  clearReadingWait(e.detail.xhr);
  if (!e.detail.failed || !pane.querySelector("[data-reading-skeleton]")) return;
  pane.innerHTML = '<div role="alert" class="m-auto p-6 text-center text-sm text-red-300">Couldn\'t load this message. Please try again.</div>';
});

// A reading-pane request can queue behind a sync sweep, and the worker will not
// get to it until the sweep yields (see sweepFolders in internal/mail). That is
// usually milliseconds; on a large account it can be the whole submitTimeout,
// and a pulsing skeleton for 30 seconds is a lie about what is happening. Past
// a couple of seconds, say it. Nothing here guesses at the server's queue: the
// hint is "waiting for the sync", which is the only reason a pane request
// outlives the network, and the response replaces the whole skeleton anyway.
const READING_WAIT_MS = 2500;
// Keyed on the request's own XHR (htmx carries the same one on htmx:beforeRequest
// and htmx:afterRequest), not a single module-global: two pane requests can be in
// flight at once — click message A, then B before A answers — and only the request
// that armed a timer may clear it. One global meant A's response cancelled B's
// timer, so a pane stuck behind the sync dropped back to an unexplained skeleton,
// which is the one thing this hint exists to prevent.
const readingWaits = new Map();

function clearReadingWait(xhr) {
  const timer = readingWaits.get(xhr);
  if (timer === undefined) return;
  clearTimeout(timer);
  readingWaits.delete(xhr);
}

function armReadingWait(scope, xhr) {
  clearReadingWait(xhr);
  const hint = scope?.querySelector?.("[data-reading-waiting]");
  if (!hint) return;
  readingWaits.set(xhr, setTimeout(() => {
    readingWaits.delete(xhr);
    hint.hidden = false;
  }, READING_WAIT_MS));
}

// The active quick filter, read from its canonical DOM reflection (the
// :data-filter attribute Alpine sets on the inbox root). "" when not on the inbox.
function activeFilter() {
  return document.querySelector("[data-filter]")?.dataset.filter || "";
}

// Google's favicon endpoint (see internal/mail avatarURL) has no real 404 an
// <img onerror> can catch: a missing favicon still decodes as a valid 16x16
// generic-globe placeholder PNG, so the image "loads" successfully. Real
// favicons we request come back at 32x32 or larger, so a naturalWidth at or
// below that placeholder's size is the tell. Swap it for the initials div,
// same fallback onerror already uses for genuine load failures.
function avatarFallback(img) {
  if (img.naturalWidth && img.naturalWidth > 16) return;
  var a = document.createElement("div");
  a.className = "absolute inset-0 w-full h-full flex items-center justify-center";
  a.textContent = img.dataset.init;
  img.replaceWith(a);
}
window.avatarFallback = avatarFallback;

// Favicon fetches are tiny and often finish (and would fire an inline
// onload/onerror) before this deferred script has even run, throwing
// "avatarFallback is not defined" and leaving the globe stuck — same trap on
// bfcache/htmx-restored markup, whose <img> is already complete by the time
// we see it. So thread_row's avatar <img> carries no inline handler; instead
// every avatar is swept here, where img.complete lets us judge it right away
// and real listeners catch the rest. data-avatar-checked keeps repeat sweeps
// (initial load, htmx swaps, pageshow) a no-op for images already settled.
function sweepAvatars() {
  document.querySelectorAll(".sender-avatar img:not([data-avatar-checked])").forEach((img) => {
    img.dataset.avatarChecked = "1";
    if (img.complete) {
      avatarFallback(img);
    } else {
      img.addEventListener("load", () => avatarFallback(img));
      img.addEventListener("error", () => avatarFallback(img));
    }
  });
}
sweepAvatars();
document.body.addEventListener("htmx:afterSwap", sweepAvatars);
window.addEventListener("pageshow", sweepAvatars);

// Send the CSRF token on every htmx mutation.
document.addEventListener("htmx:configRequest", (e) => {
  const meta = document.querySelector('meta[name="csrf-token"]');
  if (meta) e.detail.headers["X-CSRF-Token"] = meta.content;
  // Under the Unread filter, opening a message/thread must not mark it read.
  // Signal the server to skip the mark-read-at-open (and not set the delayed
  // pending flag either). POSTs (manual toggle) are unaffected.
  if (activeFilter() === "unread" && (e.detail.verb || "").toLowerCase() === "get"
      && /^\/(messages|t)\/\d+/.test(e.detail.path || "")) {
    e.detail.headers["X-Mimux-No-Auto-Read"] = "1";
  }
});

if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("/sw.js");
}

// --- Web Push opt-in (Settings → Notifications) ----------------------------
// Notification permission is one-shot per origin: a prompt that gets dismissed
// can never be asked again without the user digging through browser settings.
// So nothing here runs on its own — refresh() only *reads* the current state,
// and requestPermission() is reached exclusively from the button's click
// handler (which is also what iOS requires: the ask must be inside the gesture).
function pushSupported() {
  return (
    window.isSecureContext &&
    "serviceWorker" in navigator &&
    "PushManager" in window &&
    typeof Notification !== "undefined"
  );
}

// isIOS covers iPhone/iPad including iPadOS, which reports itself as a Mac and
// is only distinguishable by having a touchscreen.
function isIOS() {
  const ua = navigator.userAgent;
  return /iPhone|iPod|iPad/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1);
}

function isStandalone() {
  return window.matchMedia("(display-mode: standalone)").matches || navigator.standalone === true;
}

// urlB64ToUint8Array converts the server's base64url VAPID public key into the
// byte array PushManager.subscribe wants.
function urlB64ToUint8Array(b64) {
  const padded = (b64 + "=".repeat((4 - (b64.length % 4)) % 4)).replace(/-/g, "+").replace(/_/g, "/");
  const raw = atob(padded);
  const out = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
  return out;
}

function refreshPushDevices() {
  if (window.htmx && document.getElementById("push-devices")) {
    htmx.ajax("GET", "/push/devices", { target: "#push-devices", swap: "outerHTML" });
  }
}

// pushUI is the Alpine component behind the Settings → Notifications section.
// Each unsupported case gets its own explanation rather than one dead button:
// no HTTPS, iOS outside the Home Screen app, no Push API at all, or permission
// already refused.
function pushUI(vapidKey) {
  return {
    key: vapidKey,
    state: "checking", // checking | insecure | ios-tab | unsupported | denied | off | on
    busy: false,
    async refresh() {
      if (!window.isSecureContext) return (this.state = "insecure");
      if (!pushSupported()) {
        // iOS exposes no PushManager at all in a normal tab — the fix is to
        // install the web app, not to change a setting.
        return (this.state = isIOS() && !isStandalone() ? "ios-tab" : "unsupported");
      }
      if (!this.key) return (this.state = "unsupported");
      if (Notification.permission === "denied") return (this.state = "denied");
      try {
        const reg = await navigator.serviceWorker.ready;
        const sub = await reg.pushManager.getSubscription();
        this.state = sub ? "on" : "off";
      } catch (e) {
        this.state = "unsupported";
      }
    },
    async enable() {
      this.busy = true;
      try {
        // Must be the first await: on iOS the permission ask has to happen
        // inside the click's task, and anything awaited before it breaks that.
        const perm = await Notification.requestPermission();
        if (perm !== "granted") {
          this.state = perm === "denied" ? "denied" : "off";
          toast("Notifications weren't allowed.");
          return;
        }
        const reg = await navigator.serviceWorker.ready;
        const sub = await reg.pushManager.subscribe({
          userVisibleOnly: true,
          applicationServerKey: urlB64ToUint8Array(this.key),
        });
        const k = sub.toJSON().keys || {};
        await postAction("/push/subscribe", {
          body: { endpoint: sub.endpoint, p256dh: k.p256dh || "", auth: k.auth || "" },
        });
        this.state = "on";
        refreshPushDevices();
        toast("Notifications enabled on this device.");
      } catch (e) {
        toast("Couldn't enable notifications on this device.");
        this.refresh();
      } finally {
        this.busy = false;
      }
    },
    async disable() {
      this.busy = true;
      try {
        const reg = await navigator.serviceWorker.ready;
        const sub = await reg.pushManager.getSubscription();
        if (sub) {
          // Tell the server first — after unsubscribe() the endpoint is gone
          // and the row would be left behind until a push failed on it.
          await postAction("/push/unsubscribe", { body: { endpoint: sub.endpoint } });
          await sub.unsubscribe();
        }
        this.state = "off";
        refreshPushDevices();
        toast("Notifications turned off on this device.");
      } catch (e) {
        toast("Couldn't turn notifications off.");
      } finally {
        this.busy = false;
      }
    },
    test() {
      postAction("/push/test")
        .then(() => toast("Test notification sent."))
        .catch(() => toast("Couldn't send the test notification."));
    },
  };
}

// Signing out on a device also drops its push subscription: a signed-out
// browser has no business showing who mailed you and what about. Only this
// device's subscription goes — the others belong to sessions that are still
// signed in.
document.addEventListener("submit", (e) => {
  const form = e.target;
  if (e.defaultPrevented || !form || form.getAttribute("action") !== "/logout" || form.dataset.pushCleared) return;
  if (!pushSupported()) return;
  e.preventDefault();
  form.dataset.pushCleared = "1";
  navigator.serviceWorker.getRegistration()
    .then((reg) => reg?.pushManager.getSubscription())
    .then((sub) => {
      if (!sub) return null;
      return postAction("/push/unsubscribe", { body: { endpoint: sub.endpoint } }).then(() => sub.unsubscribe());
    })
    .catch(() => {})
    .finally(() => form.submit());
});

// --- App theme (dark/light/system), stored client-side in localStorage. The
// flash-free initial apply lives inline in base.html <head>; these keep it in
// sync when the user switches (Settings) or the OS preference flips. ---
function resolveTheme(mode) {
  if (mode === "dark" || mode === "light") return mode;
  return matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
}
function applyTheme() {
  var t = resolveTheme(localStorage.getItem("mimux.theme") || "system");
  document.documentElement.dataset.theme = t;
  document.documentElement.style.colorScheme = t;
}
window.setTheme = function (mode) {
  try { localStorage.setItem("mimux.theme", mode); } catch (_) {}
  applyTheme();
};
matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => {
  if ((localStorage.getItem("mimux.theme") || "system") === "system") applyTheme();
});

document.addEventListener("alpine:init", () => {
  Alpine.data("replyAttribution", ({ language, template, dateFormat, sender }) => ({
    language,
    template,
    dateFormat,
    get example() {
      if (this.language !== "custom") {
        return Array.from(this.$refs.languages.options)
          .find(option => option.value === this.language)?.dataset.example || "";
      }
      const date = Array.from(this.$refs.dates.options)
        .find(option => option.value === this.dateFormat)?.dataset.example || "";
      return this.template.trim().replace(/\{(date|sender)\}/g, (_, token) => token === "date" ? date : sender);
    },
  }));
});

// --- Alpine UI state (sidebar collapse, per-account tree open/closed, quick
// filter) persisted in localStorage so it survives reloads. Referenced by
// x-data="mimuxUI" on the page roots. Registered on alpine:init so it's available
// regardless of script load order (a bare global raced Alpine's boot). ---
document.addEventListener("alpine:init", () => {
  Alpine.data("mimuxUI", function () {
  const KEY = "mimux.ui";
  let saved = {};
  try { saved = JSON.parse(localStorage.getItem(KEY)) || {}; } catch (_) {}
  // A ?filter= in the URL (bookmarked/shared) wins over the saved preference.
  const urlFilter = new URLSearchParams(location.search).get("filter") || "";
  return {
    sidebarOpen: false, // mobile drawer
    collapsed: !!saved.collapsed, // desktop sidebar hidden
    filter: urlFilter || saved.filter || "", // "" | "unread" | "starred"
    accts: saved.accts || {}, // account name -> true when collapsed
    _save() {
      try {
        localStorage.setItem(KEY, JSON.stringify({ collapsed: this.collapsed, filter: this.filter, accts: this.accts }));
      } catch (_) {}
    },
    toggleCollapse() { this.collapsed = !this.collapsed; this._save(); },
    acctOpen(name) { return !this.accts[name]; }, // default open
    // Reassign the whole object (not just a key) so Alpine reliably reacts even
    // for account names it hasn't seen before.
    toggleAcct(name) { this.accts = { ...this.accts, [name]: !this.accts[name] }; this._save(); },
    setFilter(f) {
      this.filter = this.filter === f ? "" : f;
      this._save();
      this._syncFilterURL();
      this.$nextTick(() => {
        updateReadEmptyState();
        window.mailBulk?.reset();
      });
    },
    // Keep the active filter in the address bar so it's bookmarkable, without
    // adding a history entry per toggle.
    _syncFilterURL() {
      const u = new URL(location.href);
      if (this.filter) u.searchParams.set("filter", this.filter);
      else u.searchParams.delete("filter");
      history.replaceState(history.state, "", u);
    },
  };
  });
});

// The workspace link lives in the browser because HTMX may have changed the
// URL since rendering the link. Keep it per tab across Settings sections,
// redirects and refreshes.
{
  const storageKey = "mimux.settingsReturn";
  function workspace(value) {
    let url;
    try { url = new URL(value); } catch { return null; }
    if (url.origin !== location.origin) return null;
    if (/^\/calendar(?:\/|$)/.test(url.pathname)) return { url, name: "Calendar" };
    url.pathname = url.pathname.replace(/^\/contacts(?=\/|$)/, "/people");
    if (/^\/people(?:\/|$)/.test(url.pathname)) return { url, name: "People" };
    if (/^\/(?:search|drafts|outgoing|u)?$/.test(url.pathname) || /^\/(?:f|t|messages)\/\d+$/.test(url.pathname)) {
      return { url, name: "Mail" };
    }
    return null;
  }

  function remember(origin) {
    try { sessionStorage.setItem(storageKey, origin.url.href); } catch {}
  }

  document.addEventListener("click", (event) => {
    if (!event.target.closest?.("[data-settings-link]")) return;
    const origin = workspace(location.href);
    if (origin) remember(origin);
  }, true);

  function updateSettingsNavigation() {
    const back = document.querySelector("[data-settings-back]");
    if (!back) return;
    const current = document.querySelector("#settings-shell nav [aria-current='page']");
    const menu = current?.closest("ul");
    if (menu && menu.scrollWidth > menu.clientWidth) {
      current.scrollIntoView({ block: "nearest", inline: "nearest" });
    }
    let saved;
    try { saved = workspace(sessionStorage.getItem(storageKey)); } catch {}
    const referrer = workspace(document.referrer);
    const samePage = saved && referrer &&
      referrer.url.pathname === saved.url.pathname && referrer.url.search === saved.url.search;
    const origin = samePage ? saved : referrer ?? saved;
    if (origin) {
      remember(origin);
      back.href = origin.url.href;
      back.title = "Back to " + origin.name;
      back.setAttribute("aria-label", back.title);
    }
  }

  updateSettingsNavigation();
  document.addEventListener("htmx:afterSwap", (event) => {
    if (event.target.id === "settings-shell") updateSettingsNavigation();
  });
  document.addEventListener("htmx:historyRestore", updateSettingsNavigation);
}

// Keep slow workspace settings requests visible without replacing the settings
// shell or moving the user's scroll position to show feedback above the fold.
document.addEventListener("htmx:afterSettle", (event) => {
  if (!["workspace-settings", "workspace-settings-feedback"].includes(event.target.id)) return;
  const message = document.querySelector("#workspace-settings-feedback p");
  if (!message) return;
  const bounds = message.getBoundingClientRect();
  const pane = document.getElementById("main-content")?.getBoundingClientRect();
  if (!pane) return;
  if (bounds.top < pane.top || bounds.bottom > pane.bottom) toast(message.textContent.trim());
});
document.addEventListener("htmx:afterRequest", (event) => {
  if (event.detail.target?.id !== "workspace-settings" || !event.detail.failed) return;
  toast("Couldn't update settings. Please try again.");
});

// --- offline banner: sw.js falls back to the last-cached page when a fetch
// fails, but the user should know they're looking at stale data. ---
function updateOfflineBanner() {
  let el = document.getElementById("offline-banner");
  if (navigator.onLine) {
    el?.remove();
    return;
  }
  if (el) return;
  el = document.createElement("div");
  el.id = "offline-banner";
  el.setAttribute("role", "status");
  el.className = "fixed top-0 inset-x-0 z-[70] bg-amber-500 text-zinc-950 text-xs text-center py-1";
  el.textContent = "You're offline — showing the last synced inbox.";
  document.body.prepend(el);
}
window.addEventListener("online", updateOfflineBanner);
window.addEventListener("offline", updateOfflineBanner);
document.addEventListener("DOMContentLoaded", updateOfflineBanner);
// The banner is prepended to <body>, which is htmx's history element, so one
// offline moment gets baked into the snapshot and comes back on Back/Forward
// while online. Re-check against navigator.onLine after every restore.
document.body.addEventListener("htmx:historyRestore", updateOfflineBanner);

// --- toasts ---
// opts.onUndo, when given, adds an "Undo" action and extends the auto-dismiss
// to 10s (5s otherwise). Stack is capped at 3 (oldest drops first).
function toast(msg, opts) {
  const box = document.getElementById("toasts");
  if (!box) return;
  while (box.children.length >= 3) box.firstElementChild.remove();
  const el = document.createElement("div");
  el.className =
    "pointer-events-auto max-w-xs rounded-md bg-zinc-800 border border-zinc-700 text-zinc-100 text-xs px-3 py-2 shadow-lg transition-opacity duration-150 flex items-center gap-3";
  el.setAttribute("role", "status");
  const label = document.createElement("span");
  label.className = "flex-1";
  label.textContent = msg || "Something went wrong.";
  el.appendChild(label);
  const dismiss = () => {
    el.style.opacity = "0";
    setTimeout(() => {
      el.remove();
      if (!box.firstElementChild && typeof box.hidePopover === "function" && box.matches(":popover-open")) box.hidePopover();
    }, 200);
  };
  if (opts && opts.onUndo) {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.textContent = "Undo";
    btn.className = "shrink-0 font-medium text-indigo-400 hover:text-indigo-300";
    btn.onclick = () => { opts.onUndo(); dismiss(); };
    el.appendChild(btn);
  }
  box.appendChild(el);
  // Bring the shared stack above native dialogs, including when a dialog
  // opened after an older toast.
  if (typeof box.showPopover === "function") {
    if (box.matches(":popover-open")) box.hidePopover();
    box.popover = "manual";
    box.showPopover();
  }
  setTimeout(dismiss, opts && opts.onUndo ? 10000 : 5000);
}

function showActionToasts() {
  for (const notice of document.querySelectorAll("[data-action-toast]")) {
    toast(notice.dataset.actionToast);
    notice.remove();
    const param = notice.dataset.toastParam;
    if (!param) continue;
    const url = new URL(location.href);
    if (!url.searchParams.has(param)) continue;
    url.searchParams.delete(param);
    history.replaceState(history.state, "", url);
  }
}
document.addEventListener("DOMContentLoaded", showActionToasts);
document.addEventListener("htmx:afterSwap", showActionToasts);
document.addEventListener("htmx:historyRestore", () => {
  document.getElementById("toasts")?.replaceChildren();
  showActionToasts();
});

// Success toast with an Undo action for a just-moved message (archive/delete/
// spam). id/folderId are the message id and its folder *before* the move.
// Undo posts via postAction (see postMarkRead below for why not htmx.ajax):
// swap:"none" fire-and-forget requests sit on document.body's request lock,
// where a burst of them drops all but the first/last and reports success
// regardless.
function toastUndo(label, id, folderId) {
  toast(label, {
    onUndo: () => {
      postAction(`/messages/${id}/undo-move`, { body: { folder: folderId } })
        .then(() => document.body.dispatchEvent(new Event("mimux:refresh")))
        .catch(() => toast("Couldn't undo — try again."));
    },
  });
}
window.toastUndo = toastUndo;

// Sidebar list links (All inboxes / folders) swap #message-list via htmx. On
// the filters/drafts pages there is no #message-list, so intercept the click in
// the capture phase — before htmx's handler — and navigate to the link's href
// instead. stopPropagation keeps htmx from also trying (and failing) to swap.
document.addEventListener("click", (e) => {
  const link = e.target.closest && e.target.closest('a[hx-target="#message-list"]');
  if (!link || document.getElementById("message-list")) return;
  const href = link.getAttribute("href");
  if (href && href !== "#") {
    e.preventDefault();
    e.stopPropagation();
    window.location.assign(href);
  }
}, true);

// --- "Syncing…" spinner ---
// One boolean, owned by the server. It arrives twice: stamped on <body> by the
// initial render, then pushed on every sync-status SSE event. Nothing here
// polls, guesses or waits out a timer — the client only mirrors what it's told.
// The one bit of logic is requirement (2): when the last account finishes, the
// message list must be refreshed BEFORE the spinner goes, so it never vanishes
// ahead of the mail it was promising.
let mimuxSyncing = document.body.classList.contains("mimux-syncing");
let smAwaitList = false; // spinner is on borrowed time, waiting for the list
function setSyncing(on) {
  if (on) {
    mimuxSyncing = true;
    smAwaitList = false; // something started again: the pending hide is void
    document.body.classList.add("mimux-syncing");
    return;
  }
  if (!mimuxSyncing) return;
  mimuxSyncing = false;
  if (!document.getElementById("message-list")) {
    document.body.classList.remove("mimux-syncing"); // no list to wait for
    return;
  }
  smAwaitList = true;
  document.body.dispatchEvent(new Event("mimux:refresh"));
}
document.body.addEventListener("htmx:afterSwap", (e) => {
  // Any #message-list swap settles the debt, not just the one we asked for: a
  // new-mail refresh racing ours is an equally fresh list. htmx fires afterSwap
  // on the newly inserted content, so this bubbles up to body.
  if (smAwaitList && e.target.id === "message-list") {
    smAwaitList = false;
    document.body.classList.remove("mimux-syncing");
  }
});

// --- server-sent events ---
(function () {
  if (!window.EventSource) return;
  let es;
  // The stream drops on any network change (wifi/VPN switch, laptop sleep, a
  // backgrounded mobile/PWA tab getting suspended). EventSource reconnects on
  // its own, but events sent while it was down are gone — nothing replays
  // them — including a whole sync that started AND finished while
  // disconnected, so the accounts are already back to "ok" by the time we're
  // listening again and there's no sync-status event left to show. Refresh
  // once on every reconnect. Skipped on the first open, where the page has just
  // loaded its own fresh data. Sync state needs no help here: the server sends
  // a sync-status the moment the stream opens, reconnects included.
  let opened = false;
  function connect() {
    es = new EventSource("/events");
    es.addEventListener("open", () => {
      if (opened) {
        document.body.dispatchEvent(new Event("mimux:refresh"));
        refreshUnreadCounts();
      }
      opened = true;
    });
    es.addEventListener("read-state", (e) => {
      const state = JSON.parse(e.data);
      const id = String(state.id);
      const detail = document.getElementById("message-detail");
      const message = [...readingReadNodes(detail)].find((node) => readNodeId(node) === id);
      const found = applyPersistedReadState(id, state.read, state, message);
      // Marking an older message unread elsewhere can make a conversation
      // enter this list for the first time. Only that case needs a fetch.
      if (!state.read && found === false) document.body.dispatchEvent(new Event("mimux:refresh"));
      refreshUnreadCounts();
    });
    es.addEventListener("new-mail", () => { document.body.dispatchEvent(new Event("mimux:refresh")); refreshUnreadCounts(); });
    // data is "1"/"0": is ANY account syncing, computed server-side (handleEvents).
    es.addEventListener("sync-status", (e) => { setSyncing(e.data === "1"); document.body.dispatchEvent(new Event("mimux:sync")); refreshUnreadCounts(); });
    es.addEventListener("toast", (e) => toast(e.data));
    es.addEventListener("search-started", (e) => searchAcctState(JSON.parse(e.data).account, "start"));
    es.addEventListener("search-results", (e) => appendServerResults(JSON.parse(e.data)));
    es.addEventListener("search-done", (e) => { const d = JSON.parse(e.data); searchAcctState(d.account, "done", d.count); });
  }
  connect();

  // Coming back to a tab that has been sitting there for hours: whatever the
  // stream missed while the tab was frozen/asleep is missed for good, and a
  // dropped event looks exactly like no event, so the list can be stale with
  // nothing left to tell us. Re-render it from the server's DB — one local
  // query, no IMAP, no spinner, and free when nothing changed.
  //
  // NOTE: a REFRESH, not a sync. The POST /refresh on visibility that used
  // to live here was deleted for good reason (4c6ee6c): the server syncs on its
  // own cadence whether or not a browser is open. This is the cheap sibling —
  // no timer, no staleness stamp, no endpoint.
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) return;
    // readyState 2 = CLOSED: EventSource gave up (or the resumed machine's
    // socket died in a way it noticed). It will never retry on its own.
    if (!es || es.readyState === 2) connect();
    document.body.dispatchEvent(new Event("mimux:refresh"));
    refreshUnreadCounts();
  });
})();

// --- tab title reflects what's on screen ---
// Subject when reading a message/thread, folder/search name on the list,
// compose kind while composing — so the tab is spottable in a crowded
// window. Reads text already rendered for the human (h1, #list-title, the
// compose header) rather than fetching or tracking anything new; fires off
// the same htmx:afterSettle hooks the rest of the app already uses.
const pageTitle = document.title;
function updateViewTitle() {
  const composeH2 = document.querySelector("#compose-window h2");
  if (composeH2) { document.title = `${composeH2.textContent.trim()} — mimux`; return; }
  const subject = document.querySelector("#reading-pane #message-detail h1");
  if (subject) {
    let s = subject.textContent.trim();
    if (s.length > 60) s = s.slice(0, 60).trimEnd() + "…";
    document.title = `${s} — mimux`;
    return;
  }
  const list = document.getElementById("list-title");
  // List view: carry over any "(N) " unread badge already in the title —
  // this fires on every list swap, refreshUnreadCounts doesn't, and a bare
  // overwrite here would drop the badge until the next unread fetch.
  const badge = (document.title.match(/^\(\d+\)\s+/) || [""])[0];
  document.title = badge + (list ? `${list.textContent.trim()} — mimux` : pageTitle);
}
document.addEventListener("htmx:afterSettle", (e) => {
  if (!e.target || !["message-list", "reading-pane", "compose-root"].includes(e.target.id)) return;
  updateViewTitle();
});
// htmx:afterSettle never fires for a close: forceCloseCompose clears
// #compose-root with plain innerHTML, not a swap. Same function, both paths.
window.updateViewTitle = updateViewTitle;

// --- unread counts: sidebar, tab title, favicon dot, OS app badge ---
// Plain href, captured once before anything swaps it — the dot href travels
// with the element itself via data-dot-href (base.html), surviving the clone
// below, but there's nowhere left to read the plain one back from once it's
// been replaced.
const faviconPlainHref = document.querySelector('link[rel="icon"]')?.getAttribute("href") || "";
// Chrome sometimes ignores a mutated link.href, so swap the element itself
// rather than its href attribute.
function setFavicon(unread) {
  const cur = document.querySelector('link[rel="icon"]');
  if (!cur) return;
  const want = unread ? cur.dataset.dotHref : faviconPlainHref;
  if (!want || cur.getAttribute("href") === want) return;
  const next = cur.cloneNode(true);
  next.setAttribute("href", want);
  cur.replaceWith(next);
}

// Installed-PWA dock/taskbar badge — absent on Safari/Firefox, and it throws
// in some contexts even where present, so feature-detect and swallow.
function setAppBadgeCount(n) {
  if (!("setAppBadge" in navigator)) return;
  try {
    const p = n > 0 ? navigator.setAppBadge(n) : navigator.clearAppBadge();
    if (p && p.catch) p.catch(() => {});
  } catch (e) { /* ignore */ }
}

let unreadRequest = 0;
async function refreshUnreadCounts() {
  const request = ++unreadRequest;
  let counts;
  try {
    const response = await fetch("/unread", { headers: { Accept: "application/json" } });
    if (!response.ok) return;
    counts = await response.json();
  } catch (e) { return; }
  // A response from before a newer read change must not overwrite its counts.
  if (request !== unreadRequest) return;

  const n = counts.inbox;
  const total = document.querySelector("[data-unread-inbox]");
  if (total) {
    total.textContent = n;
    total.title = `${n} unread across all accounts`;
    total.hidden = n === 0;
  }
  for (const badge of document.querySelectorAll("[data-unread-folder]")) {
    const count = counts.folders[badge.dataset.unreadFolder] ?? 0;
    badge.textContent = count;
    badge.hidden = count === 0;
  }
  // Favicon dot and OS badge track unread mail regardless of what's on
  // screen — mail read is still unread while you're looking at something
  // else, unlike the tab title below.
  setFavicon(n > 0);
  setAppBadgeCount(n);
  // Title prefix: list views only (task: tab-spotting a message needs its
  // subject clean, not "(3) Subject"): skip the prefix while a message/thread
  // is open.
  if (document.querySelector("#reading-pane #message-detail")) return;
  const base = document.title.replace(/^\(\d+\)\s+/, "");
  document.title = n > 0 ? `(${n}) ${base}` : base;
}
document.addEventListener("DOMContentLoaded", () => { updateViewTitle(); refreshUnreadCounts(); });
document.addEventListener("mimux:unread", refreshUnreadCounts);
document.addEventListener("htmx:historyRestore", refreshUnreadCounts);

// --- search: scope pill, folder tracking, suggestions, server results ---
const SCOPES = ["folder", "account", "all"];
function cycleScope() {
  const pill = document.getElementById("scope-pill");
  const input = document.getElementById("search-scope");
  if (!pill || !input) return;
  const next = SCOPES[(SCOPES.indexOf(input.value) + 1) % SCOPES.length];
  input.value = next;
  pill.textContent = next;
}
// Delegated from document, NOT bound to the element: htmx replaces the whole
// body on history restore (Back out of a search or an open message — the usual
// way to navigate on mobile), which drops any listener bound to the old pill
// node and leaves the pill dead for the rest of the page's life.
// #11: on iOS Safari, tapping this button right after the adjacent search
// input had focus can blur the input without firing "click" (the tap is
// swallowed as a focus-dismiss gesture), so the pill looks unresponsive on
// mobile. Handle touchend too; preventDefault there suppresses the synthesized
// click that would otherwise double-fire cycleScope().
document.addEventListener("click", (e) => {
  if (e.target.closest?.("#scope-pill")) cycleScope();
});
document.addEventListener("touchend", (e) => {
  if (!e.target.closest?.("#scope-pill")) return;
  e.preventDefault();
  cycleScope();
});

// Keep the search form's folder context in sync with the visible list.
function syncSearchFolder() {
  const list = document.getElementById("message-list");
  const f = document.getElementById("search-folder");
  if (list && f && list.dataset.folder != null) f.value = list.dataset.folder;
}
// Keyboard selection (and scroll) has to survive a list re-render — a resync,
// new mail or undo swaps a whole new #message-list in, so both the selected row
// and the scroll position die with the old element. Stash them before the swap
// and re-apply after. Only for refreshes the list requests itself: a folder
// switch or a search is a different list, where resurrecting a selection (by id
// or by position) is never what the user meant.
let selBefore = null;
document.addEventListener("htmx:beforeSwap", (e) => {
  if (!e.target || e.target.id !== "message-list") return;
  const scroller = document.getElementById("mail-list-scroll");
  if (!scroller) return;
  const r = selectedRow();
  selBefore = e.detail?.requestConfig?.elt?.id !== "message-list" ? null
    : { id: r?.id, i: r ? listRows().indexOf(r) : -1, scroll: scroller.scrollTop, anchors: listRows().map((row) => ({ id: row.id, top: row.getBoundingClientRect().top })).filter((a) => a.top >= scroller.getBoundingClientRect().top), ids: new Set(listRows().map((x) => x.id)) };
});
// afterSettle, not afterSwap: with hx-swap="outerHTML" the new section is only
// in the DOM by then — at afterSwap the class would land on the doomed one.
document.addEventListener("htmx:afterSettle", (e) => {
  if (!e.target || e.target.id !== "message-list" || !selBefore) return;
  const prev = selBefore;
  selBefore = null;
  const scroller = document.getElementById("mail-list-scroll");
  if (!scroller) return;
  scroller.scrollTop = prev.scroll;
  const anchor = prev.anchors.find((a) => document.getElementById(a.id)?.offsetParent !== null && document.getElementById(a.id));
  if (anchor) scroller.scrollTop += document.getElementById(anchor.id).getBoundingClientRect().top - anchor.top;
  // Rows that weren't in the pre-swap snapshot just arrived at the top — a
  // fresh render/folder switch/search takes no snapshot, so nothing animates then.
  listRows().forEach((row) => { if (!prev.ids.has(row.id)) row.classList.add("row-enter"); });
  if (prev.i < 0) return;
  const rows = listRows();
  // Same message if it's still there; otherwise whatever took its place (same
  // index, clamped to the last row) — archive/delete/filter shifts the rest up,
  // so that's the row the user was heading towards.
  const row = rows.find((r) => r.id === prev.id) || rows[Math.min(prev.i, rows.length - 1)];
  // Not selectRow(): no scrollIntoView (the viewport must not jump under a
  // background refresh) and no warmRow (a prefetch every 60s is a fetch storm).
  if (row) row.classList.add("bg-zinc-800");
});
// hx-preserve keeps an expanded thread's sub-rows across a list swap, but the
// disclosure button is a NEW element rendered closed — point it back at the
// state its container actually has.
document.addEventListener("htmx:afterSettle", (e) => {
  if (!e.target || e.target.id !== "message-list") return;
  e.target.querySelectorAll("li[id^='sub-']").forEach((box) => {
    const btn = box.previousElementSibling?.querySelector(".thread-toggle");
    if (!btn) return;
    const rows = box.firstElementChild;
    const stale = rows && (rows.childElementCount !== Number(btn.dataset.threadSize) ||
      rows.dataset.threadLocations !== btn.dataset.threadLocations);
    if (box.classList.contains("hidden")) {
      if (stale) box.replaceChildren();
      return;
    }
    btn.setAttribute("aria-expanded", "true");
    btn.firstElementChild.classList.add("rotate-90");
    if (stale) {
      box.replaceChildren();
      htmx.trigger(btn, "mimux:thread-refresh");
    }
  });
});
// A page appended by the #list-more sentinel can, in one race, repeat a row the
// first page already showed: page one carries every unread conversation however
// old, and later pages skip those — but a conversation read since page one
// rendered is no longer skipped, so it arrives a second time. Two <li>s with one
// id breaks every #msg-<id> htmx target in the list, so drop the late copy and
// keep the one already on screen (it holds the selection). A whole-list refresh
// can't produce this: it replaces the list outright, back at page one.
document.addEventListener("htmx:afterSettle", (e) => {
  if (!e.target?.closest?.("#message-list-items")) return;
  const seen = new Set();
  document.querySelectorAll("#message-list-items li[id]").forEach((li) => {
    if (seen.has(li.id)) li.remove();
    else seen.add(li.id);
  });
  // A date can continue on the next page. Keep it in one section so its
  // checkbox and quick-filter visibility cover every loaded row in the section.
  let previous;
  for (const group of document.querySelectorAll("#message-list-items > [data-day-group]")) {
    if (previous?.dataset.dayGroup === group.dataset.dayGroup) {
      previous.lastElementChild.append(...group.lastElementChild.children);
      group.remove();
    } else {
      const heading = group.querySelector("[data-day-separator]");
      if (heading) heading.hidden = false;
      previous = group;
    }
  }
  document.querySelectorAll("#message-list-items [data-day-group]").forEach(cleanupDayGroup);
  window.mailBulk?.queueSync();
});
document.addEventListener("htmx:afterSwap", (e) => {
  if (!e.target || e.target.id !== "message-list") return;
  syncSearchFolder();
  // Navigating the list (folder switch, search, g i / 0 / 1-9) with a message
  // open on mobile would leave the fullscreen reading pane sitting on top of
  // the new list. Background refreshes (mimux:refresh from new-mail, undo,
  // pull-to-refresh) request from the list element itself — those must keep
  // the open message. On desktop the pane is a normal column, nothing to do.
  if (e.detail?.requestConfig?.elt?.id !== "message-list" &&
      window.matchMedia("(max-width: 767px)").matches) closeReadingPane();
});
document.addEventListener("DOMContentLoaded", syncSearchFolder);

function submitSearch(query) {
  const input = document.getElementById("search");
  const form = document.getElementById("search-form");
  if (!input || !form || !window.htmx) return;
  if (query != null) input.value = query;
  document.getElementById("search-suggest")?.classList.add("hidden");
  htmx.trigger(form, "submit");
}

// Suggestion clicks (recent-query buttons carry data-suggest-query).
document.addEventListener("click", (e) => {
  const q = e.target.closest("[data-suggest-query]");
  if (q) { submitSearch(q.dataset.suggestQuery); return; }
  // Click outside the search box closes the dropdown.
  if (!e.target.closest("#search-form")) document.getElementById("search-suggest")?.classList.add("hidden");
});

function starredSearch() {
  const scope = document.getElementById("search-scope");
  const pill = document.getElementById("scope-pill");
  if (scope) scope.value = "all";
  if (pill) pill.textContent = "all";
  submitSearch("is:starred");
}

// --- streamed server-search results ---
function shownMsgIds() {
  return new Set([...document.querySelectorAll("#message-list [data-msgid]")].map((el) => el.dataset.msgid));
}
function appendServerResults(data) {
  let ul = document.getElementById("search-local-items");
  if (!ul) {
    const list = document.getElementById("message-list");
    if (!list) return;
    ul = document.createElement("ul");
    ul.id = "search-local-items";
    list.appendChild(ul);
  }
  const seen = shownMsgIds();
  const tmp = document.createElement("tbody");
  tmp.innerHTML = data.html;
  [...tmp.children].forEach((row) => {
    const id = row.dataset.msgid;
    if (id && seen.has(id)) return; // dedup against local + already-streamed
    seen.add(id);
    ul.appendChild(row);
    if (window.htmx) htmx.process(row);
  });
}
function searchAcctState(account, state, count) {
  const el = document.querySelector(`[data-search-acct="${CSS.escape(account)}"]`);
  if (!el) return;
  if (state === "done") {
    el.querySelector(".search-spinner")?.classList.remove("animate-spin", "border-t-indigo-400");
    el.querySelector(".search-spinner")?.classList.add("border-t-transparent", "opacity-40");
    const c = el.querySelector(".search-acct-count");
    if (c) c.textContent = (count || 0) + " found";
  }
}

// --- keybinding manager ---
// Central map; entries return false to fall through without preventing default.
// Only rows the user can actually see: the quick filters hide non-matching rows
// with display:none (see [data-filter] in app.css), so j/k must skip them.
function listRows() {
  return [...document.querySelectorAll("#message-list [data-message-row]")].filter((r) => r.offsetParent !== null);
}
// Visible rows only, like listRows: a filter switch (or a list re-render) can
// leave the class on a row nobody can see any more, and acting on that row is
// never what the user meant.
function selectedRow() {
  return listRows().find((r) => r.classList.contains("bg-zinc-800")) || null;
}
function selectRow(row) {
  if (!row) return;
  // Query directly (not listRows) so a now-hidden previous selection is cleared.
  document.querySelectorAll("#message-list [data-message-row].bg-zinc-800").forEach((r) => r.classList.remove("bg-zinc-800"));
  row.classList.add("bg-zinc-800");
  row.scrollIntoView({ block: "nearest" });
  window.warmRow?.(row); // same debounced prefetch hover uses, so o/Enter is warm
}
function moveSelection(delta) {
  const pane = readingScroller();
  if (pane) { pane.scrollBy({ top: delta * 120, behavior: "smooth" }); return true; }
  const rows = listRows();
  if (!rows.length) return true;
  let i = rows.indexOf(selectedRow());
  i = i < 0 ? (delta > 0 ? 0 : rows.length - 1) : Math.min(rows.length - 1, Math.max(0, i + delta));
  selectRow(rows[i]);
  rows[i].focus?.({ preventScroll: true });
  return true;
}
// J/K: same two contexts as moveSelection, but all the way to the end.
function jumpEdge(dir) {
  const pane = readingScroller();
  if (pane) { pane.scrollTo({ top: dir > 0 ? pane.scrollHeight : 0, behavior: "smooth" }); return true; }
  const rows = listRows();
  const row = dir > 0 ? rows.at(-1) : rows[0];
  selectRow(row);
  row?.focus?.({ preventScroll: true });
  return true;
}
function currentId() {
  const r = selectedRow();
  // Sub-rows of an expanded thread carry data-mid (their id is msg-s<id>, since
  // the thread row owns msg-<id>); every other row keys off its own id.
  return r ? (r.dataset.mid || r.id.replace("msg-", "")) : null;
}
function openSelected() {
  // Nothing selected yet (fresh list, htmx history restore, filter switch):
  // open the first row, the same fallback focusSection uses — Enter/o doing
  // nothing at all is what reads as "the shortcut is broken".
  const r = selectedRow() || listRows()[0];
  if (!r) return true;
  selectRow(r);
  r.click();
  return true;
}
function flagSelected(path) {
  const id = currentId();
  const row = selectedRow();
  if (!id || !window.htmx) return true;
  // A sub-row is one message: never mark the whole thread, and swap the sub-row
  // markup back in (?sub=1), not the plain row that would lose the indent.
  const sub = !!row?.dataset.mid;
  if (path === "read" || path === "unread") {
    // Thread-level: the row id is the thread root, so tell the server to mark
    // EVERY message in the thread. Swap nothing and flip the row in place —
    // swapping the single-message fragment in would clobber a multi-message
    // thread row.
    markReadByUser(id, path === "read", !sub);
    return true;
  }
  const button = row.querySelector(".star-btn");
  if (button) button.click();
  else {
    // Search results don't render a star button but support the shortcut.
    postAction(`/messages/${id}/${row.hasAttribute("data-starred") ? "unstar" : "star"}`, {
      headers: { Accept: "application/json" },
    }).then(response => response.json()).then(applyMailStars).catch(() => toast("Couldn't change the star."));
  }
  return true;
}
function moveSelected(path, label) {
  const row = selectedRow(); // the element, so a sub-row animates out, not its thread row
  const threadID = document.getElementById("message-detail")?.dataset.threadSeedId;
  const id = currentId();
  if (threadID && (!row || id === threadID && !row.dataset.mid)) {
    return moveThread(threadID, path, label, row || document.getElementById(`msg-${threadID}`));
  }
  if (row?.dataset.members !== undefined) return moveThread(id, path, label, row);
  const folderId = row?.dataset.folder;
  if (!id) return true;
  // postAction, not htmx.ajax: swap:"none" fire-and-forget on document.body's
  // shared lock (see postMarkRead below) — the same bug that hit mark-read.
  postAction(`/messages/${id}/${path}`)
    .then((res) => {
      if (res.status === 204) return;
      closeReadingPane();
      removeRowAnimated(row);
      if (folderId) toastUndo(label, id, folderId);
    })
    .catch(() => toast("Couldn't move that message — try again."));
  return true;
}

function moveThread(id, path, label, row) {
  postAction(`/t/${id}/${path}`)
    .then((res) => res.json())
    .then(({ ids, undo_token }) => {
      if (!ids.length) return;
      if (ids.includes(id)) {
        closeReadingPane();
        removeRowAnimated(row);
      } else {
        document.body.dispatchEvent(new Event("mimux:refresh"));
      }
      toast(label, {
        onUndo: () => {
          const body = new URLSearchParams({ undo_token });
          ids.forEach((id) => body.append("id", id));
          postAction("/messages/undo-moves", { body })
            .then(() => document.body.dispatchEvent(new Event("mimux:refresh")))
            .catch(() => toast("Couldn't undo — try again."));
        },
      });
    })
    .catch(() => toast("Couldn't move that conversation — try again."));
  return true;
}
window.moveThread = moveThread;

// Fade + slide a row out, then drop it (see .row-removing in app.css).
function removeRowAnimated(el) {
  if (!el) return;
  const group = el.closest("[data-day-group]");
  const root = !el.hasAttribute("data-mid") && el.id?.startsWith("msg-") ? el.id.slice(4) : "";
  const sub = root ? document.getElementById(`sub-${root}`) : null;
  el.classList.add("row-removing");
  setTimeout(() => {
    el.remove();
    sub?.remove();
    cleanupDayGroup(group);
    window.mailBulk?.queueSync();
  }, 200);
}
window.removeRowAnimated = removeRowAnimated;

// Date wrappers are presentation only. Never leave a separator (or an
// hx-preserved sub-row container) behind without a top-level conversation.
function cleanupDayGroup(group) {
  if (!group?.matches?.("[data-day-group]")) return;
  if (!group.querySelector(":scope > ul > li[data-message-row]")) group.remove();
}

// Reset the reading pane back to its empty placeholder — used by back
// buttons, Escape (mobile), and after archive/delete/spam. Keeping the
// #reading-pane-empty marker is what tells the mobile layout CSS to show the
// list again (see app.css).
function closeReadingPane() {
  const rp = document.getElementById("reading-pane");
  const placeholder = document.getElementById("reading-empty-template");
  if (rp && placeholder) rp.replaceChildren(placeholder.content.cloneNode(true));
  // No HTMX swap, so htmx:afterSettle never fires. Restore the
  // title ourselves, then the unread badge it doesn't carry (see refreshUnreadCounts).
  updateViewTitle();
  refreshUnreadCounts();
  // Opening a thread pushes ?t=<id>&src=<src> (bookmarkable); drop it now so a
  // refresh on the list reloads the list, not the closed message.
  const p = new URLSearchParams(location.search);
  if (p.has("t") || (location.pathname === "/" && p.has("m"))) {
    p.delete("t");
    p.delete("m");
    p.delete("src");
    const qs = p.toString();
    history.replaceState(history.state, "", location.pathname + (qs ? "?" + qs : ""));
  }
  // The pane just lost whatever had focus — hand it back to the list so j/k
  // keep working (focusSection clamps at 0, so -1 always lands on the list).
  focusSection(-1);
}
window.closeReadingPane = closeReadingPane;

// htmx snapshots the current page when a detail request pushes its URL. The
// request has already replaced the pane with a skeleton by then, so Back can
// restore that skeleton as if it were a message. On mobile, any nonempty pane
// covers the list. A list URL must always restore the empty pane marker.
document.addEventListener("htmx:historyRestore", () => {
  const params = new URLSearchParams(location.search);
  if (params.has("t") || params.has("m")) return;
  const pane = document.getElementById("reading-pane");
  if (pane && !pane.querySelector("#reading-pane-empty")) closeReadingPane();
});

// The reading pane's header slides out of the way while you scroll down and
// comes straight back on the first upward scroll (see .hdr-away in app.css) —
// always one flick away, never eating body height while reading. Same on
// mobile and desktop, just different scrollers feed it: the pane itself on
// mobile (thread view, where the whole conversation is one flow), each body
// iframe's own document (single message, where the iframe swallows the
// gesture entirely), and on desktop the thread's own message list (the pane
// itself doesn't scroll there — only its children do).
let hdrLastY = 0, hdrFrom = null, hdrGuardUntil = 0;
function setReadingHeaderAway(pane, away, reclaim = false) {
  const header = pane.firstElementChild;
  if (!header || pane.classList.contains("hdr-away") === away) return;
  pane.classList.toggle("hdr-away", away);
  // An iframe or sibling scroller can use the freed space. Keep the header's
  // space when the pane itself scrolls so its scroll position stays stable.
  if (reclaim || header.style.marginBottom) hdrGuardUntil = performance.now() + 240;
  header.style.marginBottom = reclaim && away ? -header.offsetHeight + "px" : "";
}
function hdrScroll(pane, scroller, y, reclaim) {
  // A different scroller (htmx swapped the message, or the gesture moved
  // between the pane and the body iframe) means a different coordinate space:
  // re-baseline instead of reading the jump as a scroll.
  if (scroller !== hdrFrom) { hdrFrom = scroller; hdrLastY = y; return; }
  if (Math.abs(y - hdrLastY) < 8) return; // ignore jitter and rubber-banding
  // reclaim mode grows the scroller by the header's own height (below), which
  // browsers apply by clamping scrollTop to the new, smaller max — a real
  // "scrollTop changed" event that reads exactly like the user flicking back
  // up. Ignore scroll events for the duration of that resize (matches the
  // margin-bottom transition in app.css) so the clamp can't flip us back.
  // NOTE: 240ms = the 200ms CSS transition + a frame of slack, tune if
  // the transition duration in app.css ever changes.
  if (reclaim && performance.now() < hdrGuardUntil) { hdrLastY = y; return; }
  const away = y > hdrLastY && y > 64;
  hdrLastY = y;
  setReadingHeaderAway(pane, away, reclaim);
}
// Capture phase: scroll doesn't bubble, and #message-detail is swapped in by
// htmx. Thread view scrolls the pane itself on mobile.
document.addEventListener("scroll", (e) => {
  const p = e.target;
  if (p && p.id === "message-detail") { hdrScroll(p, p, p.scrollTop, false); return; }
  // Desktop thread view: the pane never scrolls itself there (see the
  // overflow:hidden pane in app.css), only this direct child does — a sibling
  // of the header, so reclaiming its height can't feed back into this scrollTop
  // the way it would if the header lived inside the measured scroller.
  if (p && p.parentElement?.id === "message-detail" && p.classList?.contains("overflow-y-auto")) {
    hdrScroll(p.parentElement, p, p.scrollTop, true);
  }
}, true);

// An upward gesture can begin at the scroll boundary, or in a short body that
// fits once the header is hidden. Those gestures never fire a scroll event.
function watchHeaderReveal(target, getPane) {
  const reveal = (event) => {
    const pane = getPane(event);
    if (pane) setReadingHeaderAway(pane, false);
  };
  target.addEventListener("wheel", (e) => {
    if (!e.ctrlKey && !e.metaKey && !e.shiftKey && -e.deltaY > Math.abs(e.deltaX)) reveal(e);
  }, { passive: true });

  let start = null;
  target.addEventListener("touchstart", (e) => {
    start = e.touches.length === 1 ? e.touches[0] : null;
  }, { passive: true });
  target.addEventListener("touchmove", (e) => {
    if (!start || e.touches.length !== 1) return;
    const dx = e.touches[0].clientX - start.clientX;
    const dy = e.touches[0].clientY - start.clientY;
    if (Math.abs(dy) < 10 && Math.abs(dx) < 10) return;
    if (dy > Math.abs(dx)) reveal(e);
    start = null;
  }, { passive: true });
}
watchHeaderReveal(document, (e) => e.target.closest?.("#message-detail"));
document.addEventListener("focusin", (e) => {
  const pane = e.target.closest?.("#message-detail.hdr-away");
  if (pane?.firstElementChild.contains(e.target)) setReadingHeaderAway(pane, false);
});

// Gestures in the same-origin body iframe never bubble up to the pane.
function watchBodyScroll(frame) {
  const doc = frame.contentDocument;
  const pane = frame.closest("#message-detail");
  if (doc && pane) {
    doc.addEventListener("scroll", () => hdrScroll(pane, doc, doc.scrollingElement.scrollTop, true), { passive: true });
    watchHeaderReveal(doc, () => pane);
  }
}

// --- thread view: collapse/expand a message, lazy-loading its content ---
function toggleThreadMessage(header) {
  const item = header.closest("[data-thread-msg]");
  if (!item) return;
  const body = item.querySelector("[data-thread-body]");
  const expanded = item.classList.toggle("expanded");
  header.setAttribute("aria-expanded", String(expanded));
  if (body) {
    body.hidden = !expanded;
    if (expanded) {
      const frame = body.querySelector("iframe[data-src]");
      if (frame && !frame.src) frame.src = frame.dataset.src;
      for (const fragment of body.querySelectorAll("[data-thread-fragment]")) {
        window.htmx?.trigger(fragment, "mimux:thread-expanded");
      }
    }
  }
}
window.toggleThreadMessage = toggleThreadMessage;

function scrollToLatestThreadMessage(detail) {
  const messages = detail?.querySelector("[data-thread-messages]");
  const latest = messages?.querySelector("[data-thread-latest]");
  if (!latest?.previousElementSibling) return;

  // On phones the whole pane scrolls and its header is sticky. On desktop
  // only the messages scroll, with the header and summary outside that area.
  const paneScrolls = getComputedStyle(messages).overflowY === "visible";
  const scroller = paneScrolls ? detail : messages;
  const inset = paneScrolls ? detail.firstElementChild.offsetHeight : 0;
  const offset = latest.getBoundingClientRect().top - scroller.getBoundingClientRect().top - inset;
  scroller.scrollTop += offset;
  // Keep the back arrow visible on open. Subsequent user scrolls can hide it.
  hdrFrom = scroller;
  hdrLastY = scroller.scrollTop;
}

// --- resizable message-list column: drag #list-resizer to set --list-w on the
// stable #main-content (so the width survives htmx list swaps), persisted. ---
(function initListResize() {
  const KEY = "mimux.listw";
  const MIN = 240, MAX = 700;
  const main = () => document.getElementById("main-content");
  function clamp(px) {
    const m = main();
    const hi = m ? Math.min(MAX, m.clientWidth - 320) : MAX;
    return Math.max(MIN, Math.min(px, hi));
  }
  function apply(px) {
    main()?.style.setProperty("--list-w", px + "px");
    document.getElementById("list-resizer")?.setAttribute("aria-valuenow", String(Math.round(px)));
  }
  function persist(px) { if (px > 0) localStorage.setItem(KEY, String(Math.round(px))); }
  const saved = parseInt(localStorage.getItem(KEY) || "", 10);
  if (saved > 0) apply(saved);
  // Keyboard: focus the separator and use arrow keys (Home/End for min/max).
  document.addEventListener("keydown", (e) => {
    if (!e.target || e.target.id !== "list-resizer") return;
    const cur = parseInt(getComputedStyle(main()).getPropertyValue("--list-w")) || 416;
    let next = cur;
    if (e.key === "ArrowLeft") next = cur - 24;
    else if (e.key === "ArrowRight") next = cur + 24;
    else if (e.key === "Home") next = MIN;
    else if (e.key === "End") next = MAX;
    else return;
    e.preventDefault();
    next = clamp(next);
    apply(next);
    persist(next);
  });
  document.addEventListener("mousedown", (e) => {
    const handle = e.target.closest && e.target.closest("#list-resizer");
    if (!handle) return;
    const m = main();
    if (!m) return;
    e.preventDefault();
    handle.classList.add("dragging");
    const left = m.getBoundingClientRect().left;
    document.body.style.userSelect = "none";
    document.body.style.cursor = "col-resize";
    let last = 0;
    const move = (ev) => {
      last = clamp(ev.clientX - left);
      apply(last);
    };
    const up = () => {
      document.removeEventListener("mousemove", move);
      document.removeEventListener("mouseup", up);
      handle.classList.remove("dragging");
      document.body.style.userSelect = "";
      document.body.style.cursor = "";
      persist(last);
    };
    document.addEventListener("mousemove", move);
    document.addEventListener("mouseup", up);
  });
})();

// --- pull-to-refresh (mobile): drag the message list down while it's already
// scrolled to the top to trigger a full re-sync (same as the Refresh button).
// Desktop gets the same gesture from the wheel/trackpad — keep scrolling up
// with the list already at the top. Both paths share one indicator and one
// trigger. Listeners live on document so they survive htmx
// list swaps.
(function initPullToRefresh() {
  const TOUCH_THRESHOLD = 112, TOUCH_SLOP = 10;
  const WHEEL_IDLE = 250, WHEEL_THRESHOLD = 720, WHEEL_WINDOW = 550, WHEEL_MAX_DELTA = 160;
  let touch, wheel, busy = false;
  const indicator = () => document.getElementById("ptr-indicator");
  const listFor = target => target.closest?.("#message-list")?.closest("#mail-list-scroll");

  function show(progress) {
    const el = indicator();
    if (!el) return;
    const amount = Math.max(0, Math.min(progress, 1));
    el.toggleAttribute("data-visible", amount > 0);
    el.toggleAttribute("data-ready", amount === 1);
    el.style.setProperty("--refresh-accent", `${amount * 70}%`);
    el.style.setProperty("--refresh-scale", .82 + .25 * amount);
    el.style.setProperty("--refresh-offset", `${amount * 38}px`);
  }

  function hide() {
    indicator()?.removeAttribute("data-loading");
    show(0);
  }

  function trigger() {
    if (busy) return;
    busy = true;
    indicator()?.setAttribute("data-loading", "");
    toast("Syncing all accounts…");
    // postAction, not htmx.ajax: swap:"none" body-scoped request (see
    // postMarkRead below) — a star/move firing at the same time could drop
    // this on body's shared queue and resolve it as if it had synced.
    // /refresh flips every account to "syncing" before it answers, so the
    // spinner is already up over SSE by the time this resolves.
    postAction("/refresh")
      .then(() => document.body.dispatchEvent(new Event("mimux:refresh")))
      .catch(() => {})
      .then(() => { busy = false; hide(); });
  }

  function cancelTouch() {
    if (touch) hide();
    touch = null;
  }

  function clearWheel() {
    clearTimeout(wheel?.timer);
    wheel = null;
  }

  document.addEventListener("touchstart", (e) => {
    const list = listFor(e.target);
    if (!list || busy || list.scrollTop > 0 || e.touches.length !== 1) {
      cancelTouch();
      return;
    }
    clearWheel();
    hide();
    const finger = e.touches[0];
    touch = { list, id: finger.identifier, x: finger.clientX, y: finger.clientY, distance: 0 };
  }, { passive: true });
  document.addEventListener("touchmove", (e) => {
    if (!touch) return;
    const finger = e.touches[0];
    if (e.touches.length !== 1 || finger.identifier !== touch.id || !touch.list.isConnected || touch.list.scrollTop > 0) {
      cancelTouch();
      return;
    }
    const dx = Math.abs(finger.clientX - touch.x);
    const dy = finger.clientY - touch.y;
    if (dy < -TOUCH_SLOP || (dx > TOUCH_SLOP && dx >= dy)) {
      cancelTouch();
      return;
    }
    touch.distance = dy;
    show((dy - TOUCH_SLOP) / (TOUCH_THRESHOLD - TOUCH_SLOP));
  }, { passive: true });
  document.addEventListener("touchend", () => {
    if (!touch) return;
    const ready = touch.list.isConnected && touch.distance >= TOUCH_THRESHOLD;
    touch = null;
    if (ready) trigger(); else hide();
  });
  document.addEventListener("touchcancel", cancelTouch, { passive: true });

  // Wheel/trackpad equivalent. There is no touchend to release, so the gesture
  // ends when the deltas stop: IDLE ms of quiet fires it (past the threshold)
  // or drops the accumulator, so trackpad momentum can never add up into a sync
  // long after the fling. A gesture only counts if the list was ALREADY at the
  // top when it started — flinging up from halfway down lands at the top with
  // momentum to spare, exactly the case touch avoids by requiring the pull to
  // begin at the top.
  //
  // A trackpad never goes IDLE during a slow, hesitant scroll at the top of the
  // list (a finger resting near the pad keeps feeding tiny deltas), so a plain
  // cumulative counter eventually crosses any fixed threshold from accidental
  // drift alone. WHEEL_WINDOW fixes that: the accumulator must clear
  // WHEEL_THRESHOLD within WHEEL_WINDOW ms of the pull starting, or it restarts
  // — turning this into a force/velocity check, not a patience check. A
  // deliberate overscroll clears it, while small follow-on deltas and single
  // large accelerated events still leave the list alone.
  document.addEventListener("wheel", (e) => {
    if (touch || busy) return;
    const list = listFor(e.target);
    if (!list) {
      if (wheel?.distance) hide();
      clearWheel();
      return;
    }
    const now = performance.now();
    if (wheel?.list !== list || now - wheel.last > WHEEL_IDLE) {
      clearWheel();
      wheel = { list, fromTop: list.scrollTop <= 0, since: now, last: now, distance: 0 };
    }
    wheel.last = now;
    // deltaMode 0 = pixels, 1 = lines, 2 = pages.
    const dy = e.deltaY * (e.deltaMode === 1 ? 32 : e.deltaMode === 2 ? list.clientHeight : 1);
    if (!wheel.fromTop || dy >= 0 || list.scrollTop > 0 || e.ctrlKey || Math.abs(e.deltaX) > Math.abs(e.deltaY)) {
      if (wheel.distance) hide();
      clearTimeout(wheel.timer);
      wheel.distance = 0;
      wheel.fromTop = false;
      return;
    }
    if (wheel.distance < WHEEL_THRESHOLD && now - wheel.since > WHEEL_WINDOW) {
      wheel.distance = 0;
      wheel.since = now;
    }
    wheel.distance = Math.min(wheel.distance + Math.min(-dy, WHEEL_MAX_DELTA), WHEEL_THRESHOLD);
    show(wheel.distance / WHEEL_THRESHOLD);
    clearTimeout(wheel.timer);
    wheel.timer = setTimeout(() => {
      const ready = list.isConnected && list.scrollTop <= 0 && wheel.distance === WHEEL_THRESHOLD;
      clearWheel();
      if (ready) trigger(); else hide();
    }, WHEEL_IDLE);
  }, { passive: true });
})();

// --- attachments: inline preview (image/pdf/text) without downloading. The
// attachment endpoint is same-origin and served under a locked-down CSP, so
// embedding it here is safe. Toggles the preview panel; loads it only once. ---
function stopPDFPreview(holder) {
  const state = holder?._pdfPreview;
  if (!state) return;
  state.cancelled = true;
  state.observer?.disconnect();
  state.renderTasks.forEach((task) => { try { task.cancel(); } catch (_) {} });
  state.renderTasks.clear();
  state.loadingTask?.destroy();
  holder._pdfPreview = null;
  delete holder.dataset.loaded;
  holder.removeAttribute("aria-busy");
  holder.replaceChildren();
}

document.addEventListener("htmx:beforeCleanupElement", (event) => {
  const root = event.detail?.elt || event.target;
  if (!(root instanceof Element)) return;
  if (root.matches?.("[data-preview]")) stopPDFPreview(root);
  root.querySelectorAll?.("[data-preview]").forEach(stopPDFPreview);
});

async function startPDFPreview(holder, url) {
  // Even a small, hostile PDF can advertise thousands of pages or enormous
  // media boxes. Keep both DOM and raster memory bounded; pages outside the
  // scroll viewport are placeholders and old canvases are evicted.
  const MAX_PAGES = 100, MAX_CANVASES = 6, MAX_PIXELS = 12_000_000, MAX_EDGE = 4096;
  const state = { cancelled: false, active: 0, queue: [], queued: new Set(), renderTasks: new Map(), rendered: new Map() };
  holder._pdfPreview = state;
  const pdfjs = await import("/static/js/pdf.min.mjs");
  if (state.cancelled) return;
  pdfjs.GlobalWorkerOptions.workerSrc = "/static/js/pdf.worker.min.mjs";
  state.loadingTask = pdfjs.getDocument({ url });
  const pdf = await state.loadingTask.promise;
  state.pdf = pdf;
  if (state.cancelled) return;

  const toolbar = document.createElement("div");
  toolbar.className = "mb-2 flex items-center justify-between gap-3 text-[11px] text-zinc-400";
  const status = document.createElement("span");
  status.textContent = `${pdf.numPages} page${pdf.numPages === 1 ? "" : "s"}${pdf.numPages > MAX_PAGES ? `; preview limited to ${MAX_PAGES}` : ""}`;
  const native = document.createElement("a");
  native.href = url;
  native.target = "_blank";
  native.rel = "noopener";
  native.className = "shrink-0 underline text-indigo-300 hover:text-indigo-200";
  native.textContent = "Open in accessible PDF viewer";
  native.setAttribute("aria-label", "Open PDF in the browser viewer for searchable text, links, and assistive technology");
  toolbar.append(status, native);

  const pages = document.createElement("div");
  pages.className = "space-y-3 max-h-[32rem] overflow-auto rounded bg-zinc-800/50 p-2";
  pages.setAttribute("aria-label", `Visual preview of ${Math.min(pdf.numPages, MAX_PAGES)} PDF pages`);
  const count = Math.min(pdf.numPages, MAX_PAGES);
  for (let number = 1; number <= count; number++) {
    const slot = document.createElement("div");
    slot.dataset.pdfPage = String(number);
    slot.className = "min-h-64 flex items-center justify-center bg-zinc-800 text-zinc-500 text-xs";
    slot.setAttribute("aria-label", `PDF page ${number} visual preview`);
    slot.textContent = `Page ${number}`;
    pages.appendChild(slot);
  }
  holder.replaceChildren(toolbar, pages);
  holder.removeAttribute("aria-busy");

  const evict = () => {
    while (state.rendered.size > MAX_CANVASES) {
      const candidate = [...state.rendered].find(([slot]) => slot.dataset.visible !== "1") || state.rendered.entries().next().value;
      const [slot, page] = candidate;
      page.cleanup();
      state.rendered.delete(slot);
      slot.replaceChildren(`Page ${slot.dataset.pdfPage}`);
      slot.classList.add("min-h-64");
    }
  };
  const pump = () => {
    while (!state.cancelled && state.active < 2 && state.queue.length) {
      const slot = state.queue.shift();
      state.queued.delete(slot);
      if (!slot.isConnected || slot.dataset.visible !== "1" || state.rendered.has(slot)) continue;
      state.active++;
      let loadedPage = null;
      (async () => {
        const number = Number(slot.dataset.pdfPage);
        const page = loadedPage = await pdf.getPage(number);
        if (state.cancelled || slot.dataset.visible !== "1") { page.cleanup(); return; }
        const natural = page.getViewport({ scale: 1 });
        const available = Math.max(1, pages.clientWidth - 16);
        const cssScale = Math.min(2, available / natural.width, MAX_EDGE / natural.height);
        const viewport = page.getViewport({ scale: cssScale });
        let ratio = Math.min(window.devicePixelRatio || 1, 2);
        ratio = Math.min(ratio, MAX_EDGE / viewport.width, MAX_EDGE / viewport.height,
          Math.sqrt(MAX_PIXELS / (viewport.width * viewport.height)));
        ratio = Math.max(0.1, ratio);
        const canvas = document.createElement("canvas");
        canvas.width = Math.max(1, Math.floor(viewport.width * ratio));
        canvas.height = Math.max(1, Math.floor(viewport.height * ratio));
        canvas.style.width = `${Math.floor(viewport.width)}px`;
        canvas.style.height = `${Math.floor(viewport.height)}px`;
        canvas.className = "block max-w-full h-auto mx-auto bg-white shadow-sm";
        canvas.setAttribute("aria-hidden", "true");
        slot.replaceChildren(canvas);
        slot.classList.remove("min-h-64");
        const task = page.render({ canvasContext: canvas.getContext("2d"), viewport,
          transform: ratio === 1 ? null : [ratio, 0, 0, ratio, 0, 0] });
        state.renderTasks.set(slot, task);
        await task.promise;
        state.renderTasks.delete(slot);
        if (!state.cancelled) { state.rendered.set(slot, page); evict(); }
        else page.cleanup();
      })().catch((err) => {
        state.renderTasks.delete(slot);
        loadedPage?.cleanup();
        if (!state.cancelled && err?.name !== "RenderingCancelledException") console.error("PDF page preview failed", err);
      }).finally(() => { state.active--; pump(); });
    }
  };
  state.observer = new IntersectionObserver((entries) => {
    entries.forEach((entry) => {
      const slot = entry.target;
      slot.dataset.visible = entry.isIntersecting ? "1" : "0";
      if (entry.isIntersecting && !state.rendered.has(slot) && !state.queued.has(slot)) {
        state.queued.add(slot); state.queue.push(slot);
      } else if (!entry.isIntersecting) {
        const task = state.renderTasks.get(slot);
        if (task) { try { task.cancel(); } catch (_) {} }
      }
    });
    evict(); pump();
  }, { root: pages, rootMargin: "320px 0px" });
  pages.querySelectorAll("[data-pdf-page]").forEach((slot) => state.observer.observe(slot));
}

window.previewAttachment = async function (btn, url, kind) {
  const holder = btn.closest("[data-attachment]")?.querySelector("[data-preview]");
  if (!holder) return;
  if (holder.dataset.loaded) {
    if (kind === "pdf" && !holder.classList.contains("hidden")) {
      stopPDFPreview(holder);
      holder.classList.add("hidden");
      return;
    }
    holder.classList.toggle("hidden"); return;
  }
  holder.dataset.loaded = "1";
  holder.classList.remove("hidden");
  // Fetching the part means a live IMAP round-trip, so show the same spinner
  // the list header uses until the element fires load (or errors).
  holder.setAttribute("aria-busy", "true");
  holder.innerHTML = `<span data-preview-spinner role="status" class="flex items-center gap-1.5 text-[11px] text-zinc-500"><svg aria-hidden="true" class="size-3 animate-spin" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65"><use href="/static/icons/heroicons.svg#loader"/></svg>Loading preview…</span>`;
  if (kind === "pdf") {
    let state;
    try {
      const loading = startPDFPreview(holder, url);
      state = holder._pdfPreview;
      await loading;
    } catch (err) {
      // Closing and immediately reopening starts a new preview in the same
      // holder. A late rejection from the cancelled load must not replace the
      // newer preview with its error state.
      if (holder._pdfPreview !== state || state?.cancelled || !holder.dataset.loaded) return;
      console.error("PDF preview failed", err);
      holder.removeAttribute("aria-busy");
      holder.replaceChildren();
      const alert = document.createElement("div");
      alert.role = "alert";
      alert.className = "text-xs text-red-300";
      alert.append("This PDF could not be previewed. ");
      const download = document.createElement("a");
      download.className = "underline hover:text-red-200";
      download.href = url + (url.includes("?") ? "&" : "?") + "dl=1";
      download.textContent = "Download it instead";
      alert.append(download, ".");
      holder.append(alert);
    }
    return;
  }
  const el = document.createElement(kind === "image" ? "img" : "iframe");
  if (kind === "image") { el.alt = ""; el.className = "max-h-96 max-w-full rounded hidden"; }
  else { el.title = "Attachment preview"; el.className = "w-full h-96 rounded border-0 bg-white hidden"; }
  // NOTE: an iframe fires load even for an error page, so a failed fetch
  // just shows the browser's own error inside the frame.
  const done = () => {
    holder.querySelector("[data-preview-spinner]")?.remove();
    holder.removeAttribute("aria-busy");
    el.classList.remove("hidden");
  };
  el.addEventListener("load", done);
  el.addEventListener("error", done);
  el.src = url;
  holder.appendChild(el);
};

// Reload an already-displayed message body without adding a nested iframe
// history entry. Otherwise browser Back visits stale translated/image-blocked
// body states before it can return the mobile reading pane to the list.
window.loadBody = function (frame, url) {
  if (!frame || !url) return;
  if (frame.contentWindow) {
    frame.closest("[data-mail-body-frame]")?.setAttribute("data-body-pending", "");
    frame.contentWindow.location.replace(url);
  }
};

// --- per-message dark/light: email bodies render light by default (many
// hardcode black text). A Settings pref sets the default mode; another remembers
// the per-message choice in localStorage. applyBodyTheme runs on iframe load;
// toggleBodyTheme flips + (when remembering) persists the choice. ---
function bodyThemePrefs() {
  const d = document.getElementById("message-detail");
  return { dark: d?.dataset.darkDefault === "1", remember: d?.dataset.rememberTheme === "1" };
}
function msgIdFromFrame(frame) {
  const src = (frame && (frame.getAttribute("src") || frame.getAttribute("data-src"))) || "";
  const m = src.match(/\/messages\/(\d+)\/body/);
  return m ? m[1] : "";
}
window.applyBodyTheme = function (frame) {
  const doc = frame && frame.contentDocument;
  // A collapsed thread message starts with an about:blank frame. Keep its
  // spinner ready for the first expansion.
  if (doc?.URL === "about:blank") return;
  frame?.closest("[data-mail-body-frame]")?.removeAttribute("data-body-pending");
  if (!doc) return;
  const { dark, remember } = bodyThemePrefs();
  let wantDark = dark;
  if (remember) {
    const saved = localStorage.getItem("mimux.msgtheme." + msgIdFromFrame(frame));
    if (saved) wantDark = saved === "dark";
  }
  doc.documentElement.classList.toggle("mimux-dark", wantDark);
  fitBodyWidth(frame);
  setupBodyZoom(frame);
  watchBodyScroll(frame);
};

// --- email body zoom: fit-to-width by default, pinch / ctrl+wheel to zoom ---
// Transform-based, NOT CSS zoom (zoom on the iframe's <html> crushed layouts
// on mobile engines — see 9e45774): scale the body from the top-left and widen
// its layout box by the inverse, so the visual width always equals the iframe
// width. Zooming in narrows the layout width, so text reflows larger instead
// of forcing horizontal panning.
function bodyZoom(frame, scale) {
  const doc = frame.contentDocument;
  if (!doc || !doc.body) return;
  frame.dataset.zoom = scale;
  const b = doc.body;
  if (Math.abs(scale - 1) < 0.001) {
    b.style.transform = b.style.width = b.style.boxSizing = doc.documentElement.style.height = "";
    return;
  }
  b.style.transformOrigin = "0 0";
  b.style.transform = "scale(" + scale + ")";
  b.style.boxSizing = "border-box";
  b.style.width = 100 / scale + "%";
  // The layout height doesn't scale with the transform; clamp the document to
  // the visual height so zooming out doesn't leave a dead scroll area.
  doc.documentElement.style.height = b.getBoundingClientRect().height + "px";
}
function fitBodyWidth(frame) {
  const doc = frame.contentDocument;
  if (!doc || !doc.body || !frame.clientWidth) return;
  bodyZoom(frame, 1); // reset so the natural width is measurable
  const fit = Math.min(1, frame.clientWidth / doc.documentElement.scrollWidth);
  frame.dataset.fitZoom = fit;
  if (fit < 1) bodyZoom(frame, fit);
}
function setupBodyZoom(frame) {
  const doc = frame.contentDocument;
  if (!doc) return;
  // Listeners go on each freshly loaded document, so re-loads never stack.
  const clamp = (z) => Math.min(4, Math.max(+frame.dataset.fitZoom || 1, z));
  doc.addEventListener("wheel", (e) => {
    if (!e.ctrlKey) return; // plain scrolling stays scrolling
    e.preventDefault();
    bodyZoom(frame, clamp((+frame.dataset.zoom || 1) * (e.deltaY < 0 ? 1.1 : 1 / 1.1)));
  }, { passive: false });
  let pinch = null;
  const dist = (e) => Math.hypot(e.touches[0].clientX - e.touches[1].clientX, e.touches[0].clientY - e.touches[1].clientY);
  const midpoint = (e) => ({
    x: (e.touches[0].clientX + e.touches[1].clientX) / 2,
    y: (e.touches[0].clientY + e.touches[1].clientY) / 2,
  });
  doc.addEventListener("touchstart", (e) => {
    if (e.touches.length !== 2) return;
    const point = midpoint(e);
    const anchor = doc.elementFromPoint(point.x, point.y) || doc.body;
    const rect = anchor.getBoundingClientRect();
    pinch = {
      d: dist(e), z: +frame.dataset.zoom || 1, anchor,
      // Keep the same relative point in the touched element beneath the
      // fingers. bodyZoom deliberately reflows text as it scales, so changing
      // transform-origin alone cannot preserve the user's focal point.
      rx: rect.width ? (point.x - rect.left) / rect.width : 0.5,
      ry: rect.height ? (point.y - rect.top) / rect.height : 0.5,
    };
  }, { passive: true });
  doc.addEventListener("touchmove", (e) => {
    if (!pinch || e.touches.length !== 2) return;
    e.preventDefault(); // keep the page itself from scrolling/zooming
    bodyZoom(frame, clamp(pinch.z * (dist(e) / pinch.d)));
    const point = midpoint(e);
    const rect = pinch.anchor.getBoundingClientRect();
    doc.defaultView.scrollBy(
      rect.left + rect.width * pinch.rx - point.x,
      rect.top + rect.height * pinch.ry - point.y,
    );
  }, { passive: false });
  doc.addEventListener("touchend", () => { pinch = null; });
}
// Re-fit on rotation/resize (e.g. phone flipped landscape), debounced since
// resize fires continuously while dragging a desktop window.
let fitResizeTimer = null;
window.addEventListener("resize", () => {
  clearTimeout(fitResizeTimer);
  fitResizeTimer = setTimeout(() => {
    document.querySelectorAll('iframe[src*="/body"]').forEach((f) => {
      if (f.contentDocument) fitBodyWidth(f);
    });
  }, 150);
});
function paintMailStar(btn, any, all) {
  const thread = btn.hasAttribute("data-star-thread");
  const pressed = all ? "true" : any ? "mixed" : "false";
  if (btn.getAttribute("aria-pressed") === pressed) return;
  btn.setAttribute("aria-pressed", pressed);
  btn.setAttribute("hx-post", btn.getAttribute("hx-post").replace(/\/(star|unstar)$/, all ? "/unstar" : "/star"));
  btn.querySelector("[data-star-icon]").classList.toggle("text-amber-400", any);
  btn.querySelector("svg").setAttribute("fill", all ? "currentColor" : "none");
  const label = (all ? "Unstar" : "Star") + (thread ? " thread" : "");
  btn.title = label + " (s)";
  btn.setAttribute("aria-label", label);
  const text = btn.querySelector("[data-star-label]");
  if (text) text.textContent = label;
  htmx.process(btn);
}

// Keep expanded rows and the currently open body intact when either kind of
// star action changes the same conversation.
function applyMailStars(state) {
  for (const button of document.querySelectorAll("button[data-star-thread]")) {
    const id = button.dataset.starThread;
    if (!(id in state.messages)) continue;
    paintMailStar(button, state.starred, state.all_starred);
    button.closest("li[data-message-row]")?.toggleAttribute("data-starred", state.starred);
  }
  for (const button of document.querySelectorAll("button[data-star-message]")) {
    const starred = state.messages[button.dataset.starMessage];
    if (starred !== undefined) paintMailStar(button, starred, starred);
  }
  for (const id of Object.keys(state.messages)) {
    const starred = state.messages[id];
    const row = document.getElementById(`msg-${id}`);
    if (row && !row.querySelector("[data-star-thread]")) row.toggleAttribute("data-starred", starred);
    document.getElementById(`msg-s${id}`)?.toggleAttribute("data-starred", starred);
    const message = document.querySelector(`[data-thread-msg][data-msg-id="${id}"] [data-thread-message-star]`);
    if (message) message.hidden = !starred;
  }
  window.mailBulk?.queueSync();
}

window.applyMailStarResponse = function (event) {
  const { xhr, successful } = event.detail;
  if (successful && xhr.getResponseHeader("Content-Type")?.includes("application/json")) {
    applyMailStars(JSON.parse(xhr.responseText));
  } else {
    toast("Couldn't change the star.");
  }
};
window.toggleBodyTheme = function (frame) {
  const doc = frame && frame.contentDocument;
  if (!doc) return;
  const isDark = doc.documentElement.classList.toggle("mimux-dark");
  if (bodyThemePrefs().remember) {
    const id = msgIdFromFrame(frame);
    if (id) localStorage.setItem("mimux.msgtheme." + id, isDark ? "dark" : "light");
  }
};

// --- compose ---
function openMessageId() {
  return document.getElementById("message-detail")?.dataset.messageId || null;
}
// Remembers what had focus before compose opened, so closing it can put focus
// back (e.g. on the list) instead of dropping it on <body>.
let preComposeFocus = null;
function openCompose(query) {
  if (!window.htmx) return true;
  preComposeFocus = document.activeElement;
  // source, not just target: without one this defaults to document.body and
  // can sit behind another in-flight body-scoped request on htmx's shared lock.
  htmx.ajax("GET", `/compose${query}`, { source: "#compose-root", target: "#compose-root", swap: "innerHTML" });
  return true;
}
function replyCompose(mode) {
  const id = openMessageId();
  if (!id) return true;
  return openCompose(`?reply=${id}&mode=${mode}`);
}
// Serialized snapshot of the compose's initial state, taken after prefill and
// editor init (htmx:afterSwap below). closeCompose() compares the live state to
// this to decide whether to show the close guard. Null when compose is closed.
let composeBaseline = null;
let composeCloseAfterSave = false;

// composeState serializes the user-editable fields into a comparable string.
// The WYSIWYG body is read as the contenteditable's innerHTML — the same
// browser-normalized form the baseline was captured in, so a no-op open/close
// compares equal. Non-wysiwyg reads the textarea directly.
function composeState() {
  const form = document.getElementById("compose-form");
  if (!form) return null;
  const g = (n) => form.querySelector(`[name="${n}"]`)?.value ?? "";
  const editor = document.getElementById("compose-wysiwyg");
  const body = editor ? editor.innerHTML : g("body");
  return JSON.stringify([g("from"), g("to"), g("cc"), g("bcc"), g("subject"), body]);
}
function snapshotComposeBaseline() { composeBaseline = composeState(); }
function markComposeClean() { snapshotComposeBaseline(); }
function isComposeDirty() {
  return composeBaseline !== null && composeState() !== composeBaseline;
}
window.markComposeClean = markComposeClean;

// forceCloseCompose tears down the compose without any guard — used after a
// send/schedule/discard/save-and-close, where there is nothing left to protect.
function forceCloseCompose() {
  const root = document.getElementById("compose-root");
  if (root) root.innerHTML = "";
  if (preComposeFocus && document.contains(preComposeFocus)) preComposeFocus.focus();
  preComposeFocus = null;
  composeBaseline = null;
  composeCloseAfterSave = false;
  clearComposeAutosaveTimer();
  composeSending = false;
  if (location.pathname === "/compose") history.replaceState(history.state, "", "/");
  updateViewTitle();
}
window.forceCloseCompose = forceCloseCompose;

// closeCompose is every user-initiated close path (X button, Escape). Dirty →
// show the guard modal; clean → close immediately with no modal.
function closeCompose() {
  if (composeSending) return;
  if (isComposeDirty()) {
    document.getElementById("compose-close-guard")?.removeAttribute("hidden");
    return;
  }
  forceCloseCompose();
}
window.closeCompose = closeCompose;

// Keep focus and the editor selection when a pointer clicks a layout button.
document.addEventListener("mousedown", (e) => {
  if (e.target.closest?.("[data-compose-layout]") && document.activeElement?.closest("#compose-form")) e.preventDefault();
});

// Change containers in place so the form, editor and selected files survive.
document.addEventListener("click", (e) => {
  const button = e.target.closest?.("[data-compose-layout]");
  if (!button || button.hidden || composeSending) return;
  const outer = document.getElementById("compose-window");
  const panel = document.getElementById("compose-panel");
  const form = document.getElementById("compose-form");
  const from = outer.dataset.layout;
  const layout = button.dataset.composeLayout;
  outer.className = outer.dataset[layout];
  panel.className = panel.dataset[layout];
  outer.dataset.layout = form.elements.layout.value = layout;
  if (layout === "popup") panel.removeAttribute("aria-modal");
  else panel.setAttribute("aria-modal", "true");

  const actions = button.closest("[data-compose-window-actions]");
  actions.querySelectorAll("[data-compose-layout]").forEach((action) => {
    action.hidden = action.dataset.composeLayout === layout;
  });
  if (!form.contains(document.activeElement)) {
    actions.querySelector(`[data-compose-layout="${from}"]`)?.focus({ preventScroll: true });
  }
});

// One compose window at a time. The popup layout leaves the app clickable
// behind it, so hitting "c" or another message's Reply while writing is easy —
// and would silently replace the unsaved compose. Block it at the one place
// every open path routes through (all of them target #compose-root), except
// requests fired from inside compose itself (send, save draft).
document.addEventListener("htmx:beforeRequest", (e) => {
  const root = document.getElementById("compose-root");
  if (!root || !root.firstElementChild) return;
  if (e.detail.target?.id !== "compose-root") return;
  if (e.detail.elt && root.contains(e.detail.elt)) return;
  if (!composeSending && !isComposeDirty()) return; // untouched: replacing it loses nothing
  e.preventDefault();
  window.toast?.("Finish or close the message you're writing first.");
  root.querySelector("#compose-panel")?.scrollIntoView({ block: "nearest" });
  focusComposeBody(root);
});

function composeGuardKeep() {
  const m = document.getElementById("compose-close-guard");
  if (m) m.hidden = true;
}
function composeGuardDiscard() {
  if (composeSending) return;
  const m = document.getElementById("compose-close-guard");
  if (m) m.hidden = true;
  // Discard only drops the newer edits; any draft row saved earlier this session
  // stays as-is (we simply don't UPDATE it).
  forceCloseCompose();
}
function composeGuardSave() {
  if (composeSending) return;
  const m = document.getElementById("compose-close-guard");
  if (m) m.hidden = true;
  composeCloseAfterSave = true;
  document.getElementById("compose-save-draft")?.click();
}
window.composeGuardKeep = composeGuardKeep;
window.composeGuardDiscard = composeGuardDiscard;
window.composeGuardSave = composeGuardSave;

// composeAttachSent: how many picked files the in-flight save handed over. The
// server keeps those with the draft and sends back its own chip row for them,
// so the form drops exactly that many — the ones picked while the request was
// in flight are the tail of the list and stay, to go up with the next save.
let composeAttachSent = 0;
document.body.addEventListener("htmx:beforeRequest", (e) => {
  if (e.detail.elt?.id !== "compose-save-draft") return;
  // Autosave presses the same button, so this is where the two part ways: the
  // timer raises the flag immediately before its synthetic click, and htmx
  // issues the request from inside that click. Consumed here rather than in
  // the response handler so a manual save queued behind an autosave still
  // confirms.
  composeSaveSilent = composeAutosaveClick;
  composeAutosaveClick = false;
  composeAttachSent = document.querySelector('#compose-form input[type=file][name="attachments"]')?.files.length || 0;
});

// onDraftSaved runs after the "Save draft" hx-post returns: confirm, mark the
// session clean, hand the uploaded files over to the draft, and finish a
// save-and-close if the guard requested one. An autosave is silent — a toast
// every few seconds while you type is noise, not confirmation.
function onDraftSaved(event) {
  const silent = composeSaveSilent;
  composeSaveSilent = false;
  if (!event.detail.successful) return;
  if (!silent) toast("Draft saved");
  markComposeClean();
  if (composeAttachSent) {
    window.dispatchEvent(new CustomEvent("compose-saved", { detail: { n: composeAttachSent } }));
    composeAttachSent = 0;
  }
  if (composeCloseAfterSave && !composeSending) forceCloseCompose();
}
window.onDraftSaved = onDraftSaved;

// --- draft autosave (opt-in, Settings → Composing) -------------------------
// Debounce-saves the draft ~3s after the last keystroke by clicking the same
// "Save draft" button the user would — reuses its htmx wiring (request, the
// OOB draft-id swap, onDraftSaved) instead of duplicating it. Gated per-form
// by data-autosave, rendered from the ComposeAutosave pref. The one thing it
// does NOT inherit is the confirmation toast: see the beforeRequest listener
// above for how the two saves are told apart.
let composeAutosaveTimer = null;
let composeAutosaveClick = false; // raised for the timer's synthetic click only
let composeSaveSilent = false; // the save in flight came from the timer
let composeSending = false; // true while POST /compose (send) is in flight

// Update the actual controls synchronously so every send entry point (including
// keyboard shortcuts and Send anyway) shares one accessible busy state.
function setComposeSending(sending) {
  composeSending = sending;
  if (sending) composeCloseAfterSave = false;
  const root = document.getElementById("compose-window");
  if (!root) return;
  root.querySelector("#compose-form")?.setAttribute("aria-busy", String(sending));
  root.querySelectorAll("[data-compose-send-control], #compose-save-draft").forEach((el) => {
    el.disabled = sending;
  });
  root.querySelectorAll("[data-compose-send-label]").forEach((el) => { el.hidden = sending; });
  root.querySelectorAll("[data-compose-send-progress]").forEach((el) => { el.hidden = !sending; });
  const more = root.querySelector("details.send-more summary");
  more?.setAttribute("aria-disabled", String(sending));
}

function clearComposeAutosaveTimer() {
  if (composeAutosaveTimer) clearTimeout(composeAutosaveTimer);
  composeAutosaveTimer = null;
}

// composeIsEmpty: no recipients, no subject, no body — nothing worth saving.
function composeIsEmpty() {
  const form = document.getElementById("compose-form");
  if (!form) return true;
  const g = (n) => (form.querySelector(`[name="${n}"]`)?.value ?? "").trim();
  const editor = document.getElementById("compose-wysiwyg");
  const body = editor ? editor.innerText.trim() : g("body");
  return !g("to") && !g("cc") && !g("bcc") && !g("subject") && !body;
}

function scheduleComposeAutosave() {
  const form = document.getElementById("compose-form");
  if (!form || form.dataset.autosave !== "1") return;
  clearComposeAutosaveTimer();
  composeAutosaveTimer = setTimeout(() => {
    composeAutosaveTimer = null;
    if (composeSending || composeIsEmpty() || !isComposeDirty()) return;
    composeAutosaveClick = true;
    document.getElementById("compose-save-draft")?.click();
    composeAutosaveClick = false;
  }, 3000);
}
// Delegated so it survives every compose-root swap without re-wiring: covers
// to/cc/bcc/subject (plain inputs), the plain/markdown textarea, and the
// WYSIWYG contenteditable (input bubbles from all of them).
document.addEventListener("input", (e) => {
  if (e.target.closest?.("#compose-form")) scheduleComposeAutosave();
});

// --- compose address typeahead -------------------------------------------
// The dropdown itself is server-rendered by htmx (partials/address_suggest.html)
// and hides itself when the response is empty, so all that's left here is the
// keyboard cursor and pasting the pick back into the field. Everything is
// delegated from document: compose is re-rendered by htmx in three layouts.
function addrBox(input) { return document.getElementById(`${input.name}-suggest`); }
function addrOptions(input) {
  const box = addrBox(input);
  return box ? [...box.querySelectorAll("[role=option]")] : [];
}
function addrClose(input) {
  const box = addrBox(input);
  if (box) box.innerHTML = "";
  input.setAttribute("aria-expanded", "false");
}
function addrSelect(opts, i) {
  opts.forEach((o, j) => o.setAttribute("aria-selected", j === i ? "true" : "false"));
  opts[i].scrollIntoView({ block: "nearest" });
}
// Replace only the token being typed and keep the trailing comma, so the
// addresses already in the field survive and the next one can be typed right
// away. Mirrors composeFragment() in internal/server/compose.go.
function addrAccept(input, opt) {
  const cut = input.value.lastIndexOf(",");
  input.value = (cut < 0 ? "" : input.value.slice(0, cut + 1) + " ") + opt.dataset.addr + ", ";
  input.dispatchEvent(new Event("change", { bubbles: true }));
  addrClose(input);
  input.focus();
}
// Capture phase: the global keymap also listens on document, and Escape there
// closes the whole compose window. While the dropdown is open these keys are
// ours, and stopPropagation keeps them from reaching it.
document.addEventListener("keydown", (e) => {
  const input = e.target;
  if (!(input instanceof HTMLInputElement) || !input.hasAttribute("data-addr-input")) return;
  const opts = addrOptions(input);
  if (!opts.length) return;
  const cur = opts.findIndex((o) => o.getAttribute("aria-selected") === "true");
  if (e.key === "ArrowDown") addrSelect(opts, cur < 0 ? 0 : (cur + 1) % opts.length);
  else if (e.key === "ArrowUp") addrSelect(opts, cur < 0 ? opts.length - 1 : (cur - 1 + opts.length) % opts.length);
  else if (e.key === "Escape") addrClose(input);
  // Nothing highlighted means the user is typing a free-form address: leave
  // Enter to submit the form and Tab to move on, exactly as before.
  else if ((e.key === "Enter" || e.key === "Tab") && cur >= 0) addrAccept(input, opts[cur]);
  else return;
  e.preventDefault();
  e.stopPropagation();
}, true);
// mousedown default = blur the input, which would close the dropdown before the
// click lands on the option.
document.addEventListener("mousedown", (e) => {
  if (e.target.closest?.("[role=listbox] [role=option]")) e.preventDefault();
});
document.addEventListener("click", (e) => {
  const opt = e.target.closest?.("[role=listbox] [role=option][data-addr]");
  if (!opt) return;
  const input = opt.closest("[role=listbox]").previousElementSibling;
  if (input) addrAccept(input, opt);
});
document.addEventListener("focusout", (e) => {
  if (e.target instanceof HTMLInputElement && e.target.hasAttribute("data-addr-input")) addrClose(e.target);
});
document.addEventListener("htmx:afterSwap", (e) => {
  const box = e.target;
  if (!(box instanceof HTMLElement) || box.getAttribute("role") !== "listbox") return;
  box.previousElementSibling?.setAttribute("aria-expanded", box.children.length ? "true" : "false");
});

// --- click-to-copy on the addresses in a message header -------------------
// navigator.clipboard needs a secure context (https / localhost). Where it is
// missing the buttons lose their affordance (see .no-clipboard in app.css) and
// the click is a no-op — the address stays selectable text either way.
if (!navigator.clipboard) document.documentElement.classList.add("no-clipboard");

let sourceModalReturnFocus = null;
document.addEventListener("htmx:beforeRequest", (e) => {
  if (e.detail?.target?.id === "source-modal-root") sourceModalReturnFocus = document.activeElement;
});
document.addEventListener("htmx:afterSwap", (e) => {
  if (e.target?.id !== "source-modal-root") return;
  e.target.querySelector("[data-source-modal] button, [data-source-modal] [tabindex]")?.focus();
});
function closeSourceModal() {
  const root = document.getElementById("source-modal-root");
  if (root) root.replaceChildren();
  if (sourceModalReturnFocus?.isConnected) sourceModalReturnFocus.focus();
  sourceModalReturnFocus = null;
}

function copyMessageHeaders() {
  const text = document.querySelector("[data-message-headers]")?.textContent || "";
  if (!navigator.clipboard) { toast("Clipboard access isn't available."); return; }
  navigator.clipboard.writeText(text).then(
    () => toast("Headers copied."),
    () => toast("Couldn't copy the headers."),
  );
}
document.addEventListener("click", (e) => {
  const btn = e.target.closest?.("[data-copy-addr]");
  if (!btn || !navigator.clipboard) return;
  const addr = btn.dataset.copyAddr;
  // data-copy-label names the thing in the toast instead of echoing the value —
  // used by the API token panel, which must not shout a secret across the page.
  const what = btn.dataset.copyLabel || addr;
  navigator.clipboard.writeText(addr).then(
    () => toast(`Copied ${what}`),
    () => toast("Couldn't copy to the clipboard."),
  );
});
document.addEventListener("keydown", (e) => {
  const modal = document.querySelector("[data-source-modal]");
  if (!modal || e.key !== "Tab") return;
  const focusable = [...modal.querySelectorAll('button, a[href], [tabindex]:not([tabindex="-1"])')]
    .filter((el) => !el.disabled && !el.hidden);
  if (!focusable.length) { e.preventDefault(); return; }
  const first = focusable[0], last = focusable[focusable.length - 1];
  if (e.shiftKey && document.activeElement === first) { last.focus(); e.preventDefault(); }
  else if (!e.shiftKey && document.activeElement === last) { first.focus(); e.preventDefault(); }
}, true);

// --- send later / undo send / schedule / attachment reminder ---
// Attachment-hint keywords (English + Italian). Mirrors mail.attachWords in
// internal/mail/attachhint.go — keep the two in sync.
const attachKeywords = /\b(attach|attached|attachment|attachments|attaching|enclosed|allegato|allegati|allegata|allegate|allego)\b/i;

// Remove only complete quote regions, preserving authored text between and
// below them. Unmarked legacy forwards are ambiguous, so retain their text.
function stripQuotedText(text, replyAttribution) {
  const tags = /<!--[^]*?-->|<\/?([a-z][a-z0-9-]*)\b(?:[^>"']|"[^"]*"|'[^']*')*>/gi;
  let depth = 0, start = 0, kept = 0, unquoted = "";
  for (const tag of text.matchAll(tags)) {
    if (tag[1]?.toLowerCase() !== "blockquote") continue;
    if (tag[0].startsWith("</")) {
      if (!depth) continue;
      if (--depth === 0) {
        unquoted += text.slice(kept, start) + "\n";
        kept = tag.index + tag[0].length;
      }
    } else {
      if (depth === 0) start = tag.index;
      depth++;
    }
  }
  const lines = (unquoted + text.slice(kept)).split(/\r?\n/);
  return lines.filter((line, i) => {
    if (/^[ \t]*>/.test(line)) return false;
    if (/^[ \t]*(?:On .+ wrote:|---------- Forwarded message ----------)[ \t]*$/i.test(line) || replyAttribution?.test(line.trim())) {
      let next = i + 1;
      while (next < lines.length && !lines[next].trim()) next++;
      if (next < lines.length && /^[ \t]*>/.test(lines[next])) return false;
    }
    return true;
  }).join("\n");
}

function setSendMode(m) {
  if (composeSending) return;
  const el = document.getElementById("compose-send-mode");
  if (el) el.value = m;
}

// Fires the compose submit after the attachment-reminder gate. skipGate=true
// bypasses it ("Send anyway"). The primary Send button, "Send now" and the
// schedule/Ctrl+Enter paths all route through here so the gate is enforced once.
function submitCompose(skipGate) {
  const form = document.getElementById("compose-form");
  if (!form || composeSending) return true;
  document.querySelector("details.send-more[open]")?.removeAttribute("open");
  syncComposeEditor();
  if (!form.reportValidity()) return true;
  if (!skipGate && needsAttachmentReminder(form)) {
    const modal = document.getElementById("attach-reminder-modal");
    if (modal) { modal.hidden = false; return true; }
  }
  clearComposeAutosaveTimer();
  form.requestSubmit();
  return true;
}
window.submitCompose = submitCompose;
window.setSendMode = setSendMode;

// htmx validates and serializes the form before beforeRequest. Start the busy
// state only when it actually sends, so invalid forms never get stuck. Blocking
// other compose requests also prevents an attachment edit/save during SMTP.
document.addEventListener("htmx:beforeRequest", (e) => {
  const form = document.getElementById("compose-form");
  const elt = e.detail.elt;
  if (!form || !elt || !form.contains(elt)) return;
  if (composeSending) { e.preventDefault(); return; }
  if (elt === form && !e.defaultPrevented) setComposeSending(true);
});

function needsAttachmentReminder(form) {
  const files = form.querySelector('input[type=file][name="attachments"]');
  if (files && files.files && files.files.length) return false;
  // Saved uploads have no file input on reopen, and original-forward chips
  // stay metadata-only until send. Either one still counts as attached.
  if (form.querySelector('#compose-attachments [data-attachment]')) return false;
  if (form.querySelector('input[name="forward_attachment"]:checked')) return false;
  if (form.querySelector('[name="forward_eml_id"]')?.value > 0) return false;
  const subject = form.querySelector('[name="subject"]')?.value || "";
  const pattern = form.dataset.replyAttributionPattern;
  const body = stripQuotedText(form.querySelector('textarea[name="body"]')?.value || "",
    pattern ? new RegExp(pattern) : null);
  // Strip HTML tags so the WYSIWYG markup doesn't hide/emit false keywords.
  const text = (subject + " " + body).replace(/<[^>]+>/g, " ");
  return attachKeywords.test(text);
}

function updateForwardAttachment(chip, included) {
  if (!chip) return;
  const box = chip.querySelector('input[name="forward_attachment"]');
  const btn = chip.querySelector("button[data-filename]");
  const filename = btn?.dataset.filename || chip.querySelector("[data-forward-name]")?.textContent || "attachment";
  if (box) box.checked = included;
  chip.classList.toggle("opacity-60", !included);
  chip.querySelector("[data-forward-name]")?.classList.toggle("line-through", !included);
  if (btn) {
    btn.querySelector("[data-forward-action]").textContent = included ? "Remove" : "Include";
    btn.setAttribute("aria-label", `${included ? "Remove" : "Include"} original attachment ${filename}`);
    btn.title = `${included ? "Remove" : "Include"} original attachment`;
  }
  const status = document.getElementById("forward-attachment-status");
  if (status) status.textContent = `${filename} ${included ? "included" : "excluded"} from the forward.`;
}
window.onForwardAttachmentCheck = function (box) { updateForwardAttachment(box.closest("[data-forward-attachment]"), box.checked); };
window.toggleForwardAttachment = function (btn) {
  const chip = btn.closest("[data-forward-attachment]");
  updateForwardAttachment(chip, !chip.querySelector('input[name="forward_attachment"]').checked);
};

// Handles the 204 from POST /compose: close compose, then show the right toast
// (Undo for delayed send, a confirmation for scheduled send). Non-204 responses
// re-render the form inline with an error, so we leave those alone.
function onComposeResponse(event) {
  setComposeSending(false);
  const xhr = event.detail.xhr;
  if (!xhr || xhr.status !== 204) return;
  const outboxId = xhr.getResponseHeader("Mimux-Outbox-Id");
  const scheduled = xhr.getResponseHeader("Mimux-Scheduled");
  forceCloseCompose();
  if (outboxId) {
    toast("Sending…", {
      onUndo: () => {
        if (!window.htmx) return;
        // source, not just target: see openCompose above for why.
        htmx.ajax("POST", `/outbox/${outboxId}/undo`, { source: "#compose-root", target: "#compose-root", swap: "innerHTML" });
      },
    });
  } else if (scheduled) {
    const d = new Date(scheduled);
    toast("Scheduled for " + (isNaN(d) ? scheduled : d.toLocaleString()) + ".");
  }
}
window.onComposeResponse = onComposeResponse;

// --- schedule picker ---
function openSchedulePicker() {
  if (composeSending) return;
  document.querySelector("details.send-more[open]")?.removeAttribute("open");
  const tz = document.getElementById("schedule-tz");
  if (tz && !tz.options.length) {
    let zones = [];
    try { zones = Intl.supportedValuesOf("timeZone"); } catch (e) { zones = []; }
    const local = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (!zones.length) zones = [local, "UTC"];
    for (const z of zones) {
      const o = document.createElement("option");
      o.value = z; o.textContent = z;
      if (z === local) o.selected = true;
      tz.appendChild(o);
    }
  }
  const when = document.getElementById("schedule-when");
  if (when && !when.value) {
    const d = new Date(Date.now() + 3600000);
    d.setSeconds(0, 0);
    const pad = (n) => String(n).padStart(2, "0");
    when.value = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
  }
  const modal = document.getElementById("schedule-modal");
  if (modal) modal.hidden = false;
}
window.openSchedulePicker = openSchedulePicker;

// Interpret a wall-clock "YYYY-MM-DDTHH:MM" as local time in IANA zone tz and
// return the corresponding UTC Date. Uses Intl to read tz's offset; DST-boundary
// hours are approximated (acceptable for a send scheduler).
function zonedWallToUTC(wall, tz) {
  const [d, t] = wall.split("T");
  const [Y, Mo, D] = d.split("-").map(Number);
  const [H, Mi] = t.split(":").map(Number);
  const guess = Date.UTC(Y, Mo - 1, D, H, Mi);
  const dtf = new Intl.DateTimeFormat("en-US", {
    timeZone: tz, hour12: false, year: "numeric", month: "2-digit",
    day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit",
  });
  const p = Object.fromEntries(dtf.formatToParts(new Date(guess)).map((x) => [x.type, x.value]));
  const asUTC = Date.UTC(+p.year, +p.month - 1, +p.day, +p.hour % 24, +p.minute, +p.second);
  return new Date(guess - (asUTC - guess));
}

function confirmSchedule() {
  const when = document.getElementById("schedule-when")?.value;
  const tz = document.getElementById("schedule-tz")?.value;
  if (!when) { toast("Pick a date and time."); return; }
  const utc = zonedWallToUTC(when, tz);
  if (isNaN(utc.getTime())) { toast("Invalid date."); return; }
  document.getElementById("compose-send-at").value = utc.toISOString();
  setSendMode("schedule");
  const modal = document.getElementById("schedule-modal");
  if (modal) modal.hidden = true;
  submitCompose();
}
window.confirmSchedule = confirmSchedule;

// Localize [data-utc] timestamps (e.g. the Drafts-page Scheduled list) to the
// viewer's zone. Server renders a UTC fallback so no-JS still reads sensibly.
function localizeTimes() {
  document.querySelectorAll(".local-time[data-utc]").forEach((el) => {
    const d = new Date(el.dataset.utc);
    if (!isNaN(d)) el.textContent = d.toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
  });
}
document.addEventListener("DOMContentLoaded", localizeTimes);

// focusComposeBody puts the caret at the top of the message body — above the
// quoted reply, so you can just start typing. Preferred over the "To" field:
// on a reply it's already filled, and on a new message you usually know what
// you want to say before who gets it.
function focusComposeBody(root) {
  const editor = root.querySelector("#compose-wysiwyg");
  if (editor) {
    editor.focus();
    const r = document.createRange();
    r.setStart(editor, 0);
    r.collapse(true);
    const sel = window.getSelection();
    sel.removeAllRanges();
    sel.addRange(r);
    return;
  }
  const ta = root.querySelector('textarea[name="body"]');
  if (!ta) return;
  ta.focus();
  ta.setSelectionRange(0, 0);
  ta.scrollTop = 0;
}

// Focus management: compose opens onto the message body; a message opening
// moves focus into the reading pane so keyboard/AT users land somewhere sane.
// composeFormEl is the form node this listener last set up. hx-target is an
// INHERITED attribute, so every hx-swap="none" request fired from inside the
// compose form — save draft, remove a kept attachment — inherits the form's
// hx-target="#compose-root" and htmx still runs a (no-op) swap against it,
// firing htmx:afterSwap with compose-root as the target. Acting on that reset
// the caret to position 0 and yanked focus out of whatever field was being
// typed in, on every single save; with autosave on, every three seconds.
// Comparing the form node is what tells a real swap from that phantom one.
let composeFormEl = null;
function mountCompose(root) {
  const form = root?.querySelector("#compose-form") ?? null;
  if (form === composeFormEl) return;
  composeFormEl = form;
  clearComposeAutosaveTimer();
  composeSending = false;
  if (!form) return;
  initComposeEditor();
  snapshotComposeBaseline();
  focusComposeBody(root);
}
function mountPageCompose() {
  mountCompose(document.getElementById("compose-root"));
}
document.addEventListener("DOMContentLoaded", mountPageCompose);
document.addEventListener("htmx:historyRestore", mountPageCompose);
document.addEventListener("htmx:afterSwap", (e) => {
  if (e.target?.id === "compose-root") mountCompose(e.target);
  // Format switch: only the editor block was replaced, so re-wire it and tell
  // the signature code which variant applies from now on.
  if (e.target && e.target.id === "compose-body-wrap") {
    initComposeEditor();
    const sig = document.getElementById("compose-sig-data");
    if (sig) sig.dataset.mode = document.getElementById("compose-mode")?.value || "plain";
    focusComposeBody(e.target);
  }
  if (e.target && e.target.id === "reading-pane") {
    const detail = e.target.querySelector("#message-detail");
    detail?.focus({ preventScroll: true });
    scrollToLatestThreadMessage(detail);
    const changes = readingRequests.get(e.detail?.xhr);
    reconcileReaderReadStates(detail, changes);
    const latest = detail?.dataset.threadSeedId ? detail.querySelector("[data-thread-latest]") : detail;
    const read = latest && readNodeIsRead(latest, detail);
    const captured = latest && changes?.get(readStateKey(readNodeId(latest), latest.dataset.messageKey));
    if (!read && detail?.dataset.markReadPending) {
      // Delay configured: flip the row once the timer fires.
      scheduleMarkRead(detail);
    } else if (read && activeFilter() !== "unread" && (!captured || captured.revision < Number(latest.dataset.readRevision))) {
      applyReadState(readNodeId(latest), true, latest.dataset.messageKey);
    }
  }
});

// "⋯" quick-action menus (details/summary): close on outside click, and after
// a menu action is chosen (native behavior would leave them hanging open).
document.addEventListener("click", (e) => {
  document.querySelectorAll("details.msg-actions-more[open]").forEach((d) => {
    if (!d.contains(e.target) || e.target.closest(".msg-actions-more-menu button")) d.removeAttribute("open");
  });
});

// --- mark read/unread -----------------------------------------------------
// postAction persists one fire-and-forget mutation. Deliberately NOT htmx.ajax:
// htmx.ajax called without a `source` element runs the request through
// document.body's request lock (issueAjaxRequest defaults elt to the body), so a
// POST issued while any other body-scoped request is still in flight is never
// sent — it goes onto body's queue with the "last" strategy, which DUMPS
// whatever was already queued — and its promise resolves immediately anyway. On
// a high-latency link (mobile) marking several messages in quick succession
// therefore flipped every row to read while only the first and the last POST
// ever reached the server; the rest were silently dropped and came back unread
// on the next refresh. htmx also resolves on any HTTP status (xhr.onload), so a
// 403 (stale CSRF) or a redirect to /login read as success too.
// fetch() has no shared lock and reports the real status; redirect:"manual"
// keeps an auth redirect from being followed and mistaken for a 200.
// Shared by every swap:"none" mutation that used to hit this bug: mark-read,
// undo-move, archive/delete/spam/move, pull-to-refresh.
function postAction(path, opts) {
  const meta = document.querySelector('meta[name="csrf-token"]');
  const headers = Object.assign({ "X-CSRF-Token": meta ? meta.content : "" }, opts && opts.headers);
  const init = { method: "POST", headers, credentials: "same-origin", redirect: "manual" };
  if (opts && opts.body) {
    headers["Content-Type"] = "application/x-www-form-urlencoded";
    init.body = new URLSearchParams(opts.body).toString();
  }
  return fetch(path, init).then((res) => {
    if (!res.ok) {
      const error = new Error(path + " failed: " + res.status);
      error.response = res;
      throw error;
    }
    return res;
  });
}

function postMarkRead(id, read, thread) {
  return postAction(`/messages/${id}/${read ? "read" : "unread"}`, thread ? { headers: { "X-Mimux-Thread": "1" } } : undefined);
}

// Keep local intent over list responses that were generated before the POST
// finished. Entries expire on the next response requested after persistence.
const readChanges = new Map();
const readQueues = new Map();
const readSnapshots = new WeakMap();
// Readers can snapshot the DB before fetching a body. Keep changes made
// during that request even if a newer list swap has retired its overrides.
const readingRequests = new Map();
const readQueueKeys = new Map();
let readRevision = 0;
document.addEventListener("htmx:beforeRequest", (e) => {
  if (!e.detail?.xhr) return;
  readSnapshots.set(e.detail.xhr, { revision: readRevision,
    settled: [...readChanges].filter(([, c]) => !c.pending) });
});
document.addEventListener("htmx:beforeSend", (e) => {
  const { target, requestConfig, xhr } = e.detail;
  if (target?.id !== "reading-pane" || requestConfig?.verb !== "get") return;
  readingRequests.set(xhr, new Map());
  xhr.addEventListener("loadend", () => readingRequests.delete(xhr), { once: true });
});
document.addEventListener("htmx:beforeSwap", (e) => {
  const snapshot = e.detail?.xhr && readSnapshots.get(e.detail.xhr);
  if (e.target?.id !== "message-list" || !snapshot || snapshot.revision === readRevision) return;
  // Navigation remains authoritative; only discard obsolete background list
  // refreshes. A canceled response must also settle the sync indicator.
  if (e.detail.requestConfig?.elt?.id !== "message-list") return;
  e.detail.shouldSwap = false;
  if (!mimuxSyncing) {
    smAwaitList = false;
    document.body.classList.remove("mimux-syncing");
  }
});
document.addEventListener("htmx:afterSwap", (e) => {
  if (!e.target?.closest?.("#message-list")) return;
  const snapshot = e.detail?.xhr && readSnapshots.get(e.detail.xhr);
  // Only a full list response can retire overrides. Appending a page cannot
  // establish that the existing rows reflect the persisted state.
  if (e.target.id === "message-list" && snapshot?.revision === readRevision) {
    if (snapshot.settled.length) readRevision++;
    snapshot.settled.forEach(([id, change]) => {
      if (readChanges.get(id) === change) readChanges.delete(id);
    });
  }
  readChanges.forEach((c, id) => applyReadState(id, c.read, c.key));
  updateReadEmptyState();
});

function updateReadEmptyState() {
  const list = document.getElementById("message-list");
  if (!list) return;
  let empty = list.querySelector("[data-triage-empty]");
  const done = activeFilter() === "unread" && list.querySelector("#message-list-items") &&
    !list.querySelector('li[data-message-row]:not([data-mid])[data-unread]');
  if (done && !empty) {
    empty = document.createElement("p");
    empty.dataset.triageEmpty = "";
    empty.className = "p-8 text-center text-sm text-zinc-400";
    empty.textContent = "No unread messages left.";
    list.appendChild(empty);
  } else if (!done) empty?.remove();
}

// Thread membership lets an individual message event update a collapsed
// conversation correctly without fetching or replacing the list.
function applyReadState(id, read, key) {
  const parents = [...document.querySelectorAll("#message-list [data-members]")];
  const parent = parents.find((row) => key === undefined
    ? row.dataset.members.trim().split(/\s+/).includes(id)
    : globalThis.mailBulk?.represents(row, id, key));
  const matchingRows = rowsFor(id, false).filter((row) => key === undefined || (row.dataset.bulkKey ?? row.dataset.messageKey) === key);
  if (parent) {
    const unread = new Set(parent.dataset.unreadMembers.trim().split(/\s+/).filter(Boolean));
    if (read) unread.delete(id); else unread.add(id);
    parent.dataset.unreadMembers = [...unread].join(" ");
  }
  matchingRows.filter((row) => !parent || row.dataset.mid).forEach(read ? setRowRead : setRowUnread);
  if (parent) {
    if (parent.dataset.unreadMembers.trim()) setRowUnread(parent); else setRowRead(parent);
  }
  applyPaneReadState(document.getElementById("message-detail"), id, read, key);
  updateReadEmptyState();
  globalThis.mailBulk?.queueSync();
  return !!parent || matchingRows.length > 0;
}

function applyPaneReadState(pane, id, read, key) {
  if (pane?.dataset.messageId === id && (key === undefined || pane.dataset.messageKey === key)) pane.dataset.isRead = read ? "1" : "0";
  pane?.querySelectorAll("[data-thread-msg]").forEach((block) => {
    if (block.dataset.msgId === id && (key === undefined || block.dataset.messageKey === key)) {
      setThreadMsgRead(block, read);
    }
  });
  pane?.querySelectorAll("[data-read-toggle]").forEach((btn) => {
    const block = btn.closest("[data-thread-msg]");
    const isRead = block ? !block.hasAttribute("data-unread") : pane.dataset.isRead === "1";
    const label = `Mark ${isRead ? "unread" : "read"}`;
    btn.title = label + " (u)";
    btn.setAttribute("aria-label", label);
    const text = btn.querySelector("[data-read-label]");
    if (text) text.textContent = label;
  });
}

const pendingBulkReadResults = new Set();

function supersedeBulkRead(ids) {
  for (const pending of pendingBulkReadResults) {
    for (const id of ids) pending.delete(id);
  }
}

function watchBulkRead(ids) {
  supersedeBulkRead(ids);
  const pending = new Set(ids);
  pendingBulkReadResults.add(pending);
  return { pending, done: () => pendingBulkReadResults.delete(pending) };
}

function readingReadNodes(detail) {
  if (!detail) return [];
  return detail.dataset.threadSeedId ? detail.querySelectorAll("[data-thread-msg]") : [detail];
}

function readNodeId(node) {
  return node.dataset.msgId || node.dataset.messageId;
}

function readNodeIsRead(node, detail) {
  return node === detail ? node.dataset.isRead === "1" : !node.hasAttribute("data-unread");
}

function readStateKey(id, key) {
  return `${id}:${key}`;
}

function applyPersistedReadState(id, read, { key, revision }, message) {
  const previous = readChanges.get(id);
  if (previous && (previous.pending || (previous.key === key && previous.revision > revision))) return;
  if (message && message.dataset.messageKey === key) {
    if (Number(message.dataset.readRevision) > revision) return;
    message.dataset.readRevision = revision;
  }
  const change = { read, pending: false, key, revision };
  const identity = readStateKey(id, key);
  for (const changes of readingRequests.values()) {
    if (!changes.has(identity) || changes.get(identity).revision < revision) changes.set(identity, change);
  }
  const found = applyReadState(id, read, key);
  if (previous?.key === undefined || previous.key === key || found) {
    readChanges.set(id, change);
    readRevision++;
  }
  return found;
}

function reconcileReaderReadStates(detail, duringRequest) {
  for (const message of readingReadNodes(detail)) {
    const id = readNodeId(message);
    const key = message.dataset.messageKey;
    const current = readChanges.get(id);
    const captured = duringRequest?.get(readStateKey(id, key));
    const change = current?.key === key && current?.revision >= (captured?.revision ?? 0) ? current : captured;
    if (!change) continue;
    const revision = Number(message.dataset.readRevision);
    if (change.revision > revision) {
      message.dataset.readRevision = change.revision;
      applyPaneReadState(detail, id, change.read, key);
    } else if (change.revision < revision) {
      applyPersistedReadState(id, readNodeIsRead(message, detail), { key, revision }, message);
    }
  }
}

function updateBatchRead(ids, read, pending, versions) {
  const detail = document.getElementById("message-detail");
  const opened = new Map([...readingReadNodes(detail)].map((message) => [readNodeId(message), message]));
  for (const id of ids) {
    if (pending.has(id)) applyPersistedReadState(id, read, versions[id], opened.get(id));
  }
  refreshUnreadCounts();
}

function markRead(id, read, thread, offerUndo = false) {
  id = String(id);
  const parent = [...document.querySelectorAll("#message-list [data-members]")]
    .find((row) => row.dataset.members.trim().split(/\s+/).includes(id));
  const ids = thread && parent ? parent.dataset.members.trim().split(/\s+/) : [id];
  supersedeBulkRead(ids);
  const unread = new Set(parent?.dataset.unreadMembers.trim().split(/\s+/) || []);
  const changes = ids.map((mid) => {
    const previous = readChanges.get(mid);
    const wasRead = previous ? previous.read : parent ? !unread.has(mid)
      : !rowsFor(mid, false).some((row) => row.hasAttribute("data-unread"));
    const change = { read, pending: true, previous, wasRead };
    readChanges.delete(mid);
    readChanges.set(mid, change);
    return { mid, previous, wasRead, change };
  });
  readRevision++;
  ids.forEach((mid) => applyReadState(mid, read));
  const key = parent?.id || readQueueKeys.get(id) || id;
  ids.forEach((mid) => readQueueKeys.set(mid, key));
  const prior = readQueues.get(key) || Promise.resolve();
  const request = prior.catch(() => {}).then(() => postMarkRead(id, read, thread));
  readQueues.set(key, request);
  const result = request.then(() => {
    changes.forEach(({ change }) => { change.pending = false; });
    readRevision++;
    refreshUnreadCounts();
    // An unread action can restore a message omitted by a previous server list.
    if (!read && !rowsFor(id, false).length) document.body.dispatchEvent(new Event("mimux:refresh"));
  }, () => {
    changes.forEach(({ mid, previous, wasRead, change }) => {
      change.failed = true;
      change.pending = false;
      if (readChanges.get(mid) !== change) return;
      let restore = previous, fallback = wasRead;
      while (restore?.failed) { fallback = restore.wasRead; restore = restore.previous; }
      readChanges.delete(mid);
      if (restore) readChanges.set(mid, restore);
      applyReadState(mid, restore ? restore.read : fallback);
    });
    readRevision++;
    toast(`Couldn't mark ${read ? "read" : "unread"} — try again.`);
  }).finally(() => {
    if (readQueues.get(key) === request) readQueues.delete(key);
  });
  if (offerUndo && read && activeFilter() === "unread") {
    toast("Marked read", { onUndo: () => {
      changes.filter((c) => !c.wasRead).forEach(({ mid }) => markRead(mid, false, false));
    } });
  }
  return result;
}

function toggleMessageRead(btn, id) {
  const block = btn.closest("[data-thread-msg]");
  const pane = document.getElementById("message-detail");
  const row = block || (btn.closest("#row-ctx-menu") && rowsFor(id, false)[0]);
  const read = row ? row.hasAttribute("data-unread") : pane?.dataset.isRead !== "1";
  return markReadByUser(id, read, false);
}
window.toggleMessageRead = toggleMessageRead;

function markReadByUser(id, read, thread, offerUndo = false) {
  const result = markRead(id, read, thread, offerUndo);
  if (!read) return result;
  const pane = document.getElementById("message-detail");
  if (!pane?.closest("[data-close-on-mark-read]")) return result;
  const target = String(id);
  const parent = thread ? document.getElementById(`msg-${target}`) : null;
  const members = parent?.dataset.members?.trim().split(/\s+/) ?? [target];
  const matches = pane.dataset.threadSeedId
    ? (thread && pane.dataset.threadSeedId === target) ||
      [...pane.querySelectorAll("[data-thread-msg].expanded")].some((item) => members.includes(item.dataset.msgId))
    : members.includes(pane.dataset.messageId);
  if (matches) closeReadingPane();
  return result;
}

// Rows remain in the DOM for instant undo; the Unread filter removes them
// from layout immediately. No network completion controls their visibility.
function rowsFor(id, wholeThread) {
  if (!id) return [];
  const parent = document.getElementById(`msg-${id}`);
  const sub = document.getElementById(`msg-s${id}`);
  if (!wholeThread && sub) return [sub];
  if (wholeThread && parent?.querySelector(".thread-toggle")) {
    const box = document.getElementById(`sub-${id}`);
    return [...(box?.querySelectorAll("li[data-mid]") || []), parent];
  }
  return [parent, sub].filter(Boolean);
}
function markRowRead(id, wholeThread = false) { rowsFor(id, wholeThread).forEach(setRowRead); }
function setRowRead(row) {
  row.classList.add("triaged-read");
  if (!row.hasAttribute("data-unread")) return;
  row.removeAttribute("data-unread");
  row.querySelector(".unread-dot")?.remove();
  const sender = row.querySelector(".row-sender");
  if (sender) { sender.classList.remove("text-zinc-100", "font-semibold"); sender.classList.add("text-zinc-400"); }
  const subject = row.querySelector(".row-subject");
  if (subject) { subject.classList.remove("text-zinc-100", "font-medium"); subject.classList.add("text-zinc-400"); }
  // Brief highlight so the state change is noticeable when it fires on a delay.
  row.classList.add("read-flash");
  setTimeout(() => row.classList.remove("read-flash"), 700);

  if (!row.hasAttribute("data-mid") && row.querySelector(".thread-toggle") && activeFilter() === "unread") {
    const root = row.id.startsWith("msg-") ? row.id.slice(4) : "";
    const sub = root && document.getElementById(`sub-${root}`);
    sub?.classList.add("hidden");
    const toggle = row.querySelector(".thread-toggle");
    toggle.setAttribute("aria-expanded", "false");
    toggle.firstElementChild?.classList.remove("rotate-90");
  }

  // A sub-row carries one message's state while its parent carries the
  // conversation aggregate. Once the final unread sub-row is cleared, update
  // that aggregate too. Under the Unread filter, collapse it at the same time
  // so preserved sub-rows never float beneath a hidden thread header.
  if (row.hasAttribute("data-mid")) {
    const sub = row.closest('li[id^="sub-"]');
    if (sub && !sub.querySelector('li[data-mid][data-unread]')) {
      const root = sub.id.slice(4);
      const parent = document.getElementById(`msg-${root}`);
      if (parent?.hasAttribute("data-unread")) setRowRead(parent);
      if (parent && activeFilter() === "unread") {
        sub.classList.add("hidden");
        const toggle = parent.querySelector(".thread-toggle");
        toggle?.setAttribute("aria-expanded", "false");
        toggle?.firstElementChild?.classList.remove("rotate-90");
      }
    }
  }
}

// Inverse of markRowRead: flip a row back to unread in place (re-add the dot,
// re-bold). Used by the double-click read/unread toggle.
function markRowUnread(id, wholeThread = false) { rowsFor(id, wholeThread).forEach(setRowUnread); }
function setRowUnread(row) {
  row.classList.remove("triaged-read");
  if (row.hasAttribute("data-unread")) return;
  row.setAttribute("data-unread", "");
  const senderRow = row.querySelector(".row-sender")?.parentElement;
  if (senderRow && !senderRow.querySelector(".unread-dot")) {
    const dot = document.createElement("span");
    dot.className = "unread-dot w-1.5 h-1.5 rounded-full bg-indigo-500 shrink-0";
    senderRow.insertBefore(dot, senderRow.firstElementChild);
  }
  const sender = row.querySelector(".row-sender");
  if (sender) { sender.classList.add("text-zinc-100", "font-semibold"); sender.classList.remove("text-zinc-400"); }
  const subject = row.querySelector(".row-subject");
  if (subject) { subject.classList.add("text-zinc-100", "font-medium"); subject.classList.remove("text-zinc-400"); }
}
window.markRowUnread = markRowUnread;
window.markRowRead = markRowRead;

// Flip one thread-detail message block's read indicator in place (dot + bold),
// mirroring markRowRead/Unread but for thread_detail's markup.
function setThreadMsgRead(block, read) {
  if (!block || read === !block.hasAttribute("data-unread")) return;
  const sender = block.querySelector(".thread-sender");
  if (read) {
    block.removeAttribute("data-unread");
    block.querySelector(".thread-unread-dot")?.remove();
    if (sender) { sender.classList.remove("text-zinc-100", "font-semibold"); sender.classList.add("text-zinc-300"); }
  } else {
    block.setAttribute("data-unread", "");
    const hdr = block.querySelector(".thread-msg-hdr");
    if (hdr && !hdr.querySelector(".thread-unread-dot")) {
      const dot = document.createElement("span");
      dot.className = "thread-unread-dot w-1.5 h-1.5 rounded-full bg-indigo-500 shrink-0";
      hdr.insertBefore(dot, hdr.firstElementChild);
    }
    if (sender) { sender.classList.add("text-zinc-100", "font-semibold"); sender.classList.remove("text-zinc-300"); }
  }
}

// Recompute the thread's list row from the pane: unread iff any message unread.
// The pane root (#message-detail) carries data-message-id === thread RootID.
function syncThreadRow(pane) {
  const rootId = pane && pane.dataset.messageId;
  if (!rootId) return;
  const parent = document.getElementById(`msg-${rootId}`);
  if (!parent) return;
  if (pane.querySelector("[data-thread-msg][data-unread]")) setRowUnread(parent);
  else setRowRead(parent);
}

// Thread header "Mark thread read/unread": flip every message in the pane and
// persist each change, then repaint the row. NOTE: one POST per changed
// message — threads are small; a bulk endpoint would need a thread_id the store
// doesn't have (threading is derived from headers at render time).
function markThreadRead(read, btn) {
  if (!window.htmx) return;
  // Same button rendered in a row's right-click menu: there is no thread in the
  // pane to walk, so mark the whole thread server-side (X-Mimux-Thread, like the
  // row gestures do) and flip the row.
  const ctx = btn && btn.closest("#row-ctx-menu");
  if (ctx) {
    markReadByUser(ctx.dataset.mid, read, true);
    return;
  }
  const pane = document.getElementById("message-detail");
  if (!pane) return;
  let changed = false;
  pane.querySelectorAll("[data-thread-msg]").forEach((block) => {
    if (read === !block.hasAttribute("data-unread")) return; // already in desired state
    const id = block.dataset.msgId;
    if (!id) return;
    changed = true;
    setThreadMsgRead(block, read);
    markRead(id, read, false);
  });
  syncThreadRow(pane);
  if (read && changed && pane.closest("[data-close-on-mark-read]")) closeReadingPane();
}

window.markThreadRead = markThreadRead;

// Toggle a row's read/unread state in place (the POST response is ignored —
// swapping the single-message fragment would corrupt thread rows).
function toggleRowRead(row) {
  if (!row || !window.htmx) return;
  const id = row.dataset.mid || row.id.replace(/^msg-/, "");
  if (!id) return;
  const makeRead = row.hasAttribute("data-unread"); // unread -> read, else -> unread
  if (markReadTimer) { clearTimeout(markReadTimer); markReadTimer = null; }
  // X-Mimux-Thread tells the server this is a thread-level toggle: EVERY message in
  // the thread gets marked, not just the row's latest (the row id is the thread
  // root). Otherwise a refresh leaves the thread partially unread.
  markReadByUser(id, makeRead, !row.dataset.mid, true);
}

// --- row gestures (double-click/tap + swipe) ------------------------------
// What each gesture does is a preference (Settings > Reading, store.AllRowActions),
// stamped on the inbox wrapper as data-dbl-action / data-swipe-left / data-swipe-right.
// The actions themselves reuse the same endpoints and helpers as the keyboard
// shortcuts and the row/detail buttons — nothing new server-side.
const ROW_ACTIONS = {
  unread: {
    label: (r) => (r.hasAttribute("data-unread") ? "Mark read" : "Mark unread"),
    icon: "envelope",
  },
  star: {
    label: (r) => r.querySelector(".star-btn")?.getAttribute("aria-label") || (r.hasAttribute("data-starred") ? "Unstar" : "Star"),
    icon: "star",
  },
  archive: {
    label: () => "Archive",
    icon: "archive-box-arrow-down",
  },
  delete: {
    label: () => "Delete",
    icon: "trash",
  },
  open: {
    label: () => "Open",
    icon: "arrow-right",
  },
};

// Read a gesture preference off the inbox wrapper (absent on other pages).
function rowGesturePref(key, def) {
  const el = document.querySelector("[data-dbl-action]");
  return (el && el.dataset[key]) || def;
}

// Perform a gesture action on a row. Everything routes through the existing
// helpers, so undo toasts, row animations and thread-aware marking come free.
function runRowAction(row, action) {
  if (!row || !ROW_ACTIONS[action]) return;
  if (action === "unread") return toggleRowRead(row);
  if (action === "open") return row.click();
  selectRow(row); // flagSelected/moveSelected act on the selected row
  if (action === "star") flagSelected("star");
  else if (action === "archive") moveSelected("archive", "Archived");
  else if (action === "delete") moveSelected("delete", "Deleted");
}

// Double-click (desktop) a list row. The preceding click can open a row that
// isn't already displayed. Ignored while text is selected or when the double-click
// landed on one of the row's own controls (star button, links, checkbox).
document.addEventListener("dblclick", (e) => {
  const row = e.target.closest && e.target.closest("#message-list li[data-message-row]");
  if (!row || e.target.closest("button, a, input, label, select, textarea")) return;
  // Don't hijack a double-click the user is making to select text in the row
  // (rows are user-select:none, so this only bites if that ever changes).
  const sel = window.getSelection && window.getSelection();
  if (sel && !sel.isCollapsed && row.contains(sel.anchorNode)) return;
  runRowAction(row, rowGesturePref("dblAction", "unread"));
});

// #8: double-tap (mobile) runs the double-tap action WITHOUT opening the message.
// Touch devices don't get a real dblclick before the row's own hx-get="click"
// navigates away on the first tap, so we hold the first tap's click for the
// double-tap window: a second tap within it cancels the open and runs the
// action instead; otherwise the held tap opens the message as normal.
// Desktop mouse clicks never fire touchend, so this doesn't touch that path.
// A touch that moved more than MOVE_THRESHOLD px between start and end is a
// scroll/drag, not a tap — ignored entirely so lifting a finger mid-scroll
// doesn't open whatever row happens to be underneath.
//
// The same handlers drive swipe-to-act: once the gesture is clearly horizontal
// it locks to that axis, reveals a coloured action pane in the strip the row
// uncovers (1:1 with the finger) and fires past the commit threshold. A
// direction set to "none" never paints and never preventDefaults, so vertical
// scrolling and pull-to-refresh (which only reads vertical distance) are
// untouched.
(function () {
  const DOUBLE_TAP_MS = 300;
  const MOVE_THRESHOLD = 10;
  const AXIS_LOCK = 8;    // px of travel before the gesture picks an axis
  const COMMIT = 0.35;    // fraction of the row width that fires the action
  const FLICK = 0.5;      // px/ms: a fast flick commits before the threshold
  let pendingRow = null, pendingTimer = null;
  let startX = 0, startY = 0, startT = 0;
  let swRow = null, axis = null, dx = 0, pane = null;
  let mouseDown = false, suppressClick = false, lastTouchTime = 0;
  let lastScrollT = 0, scrollTap = false;

  const swipeAction = (left) => rowGesturePref(left ? "swipeLeft" : "swipeRight", left ? "none" : "unread");

  function paint(action, left, dist) {
    if (!pane) {
      pane = document.createElement("div");
      pane.className = "swipe-pane";
      swRow.classList.add("swipe-row");
      swRow.appendChild(pane);
    }
    if (pane.dataset.act !== action) {
      pane.dataset.act = action;
      pane.innerHTML = `<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65"><use href="/static/icons/heroicons.svg#${ROW_ACTIONS[action].icon}"/></svg><span>${ROW_ACTIONS[action].label(swRow)}</span>`;
    }
    pane.classList.toggle("from-start", !left); // swipe right uncovers the left edge
    pane.classList.toggle("committed", dist > swRow.clientWidth * COMMIT);
    pane.style.width = dist + "px";
    swRow.style.setProperty("--swipe-x", (left ? -dist : dist) + "px");
  }

  // Spring the row back and drop the pane (the action, if any, runs separately).
  function settle() {
    if (!swRow) return;
    const r = swRow, p = pane;
    pane = null;
    r.classList.add("swipe-settling");
    r.style.setProperty("--swipe-x", "0px");
    if (p) p.style.width = "0px";
    setTimeout(() => {
      r.classList.remove("swipe-settling", "swipe-row");
      r.style.removeProperty("--swipe-x");
      if (p) p.remove();
    }, 260);
  }

  // Shared by touchmove and mousemove: axis-lock, then paint the pane 1:1 with
  // the pointer. Returns true once committed to the horizontal axis with an
  // enabled action, which is touch's cue to preventDefault (stop the list
  // scrolling under the finger) — mouse has no such scroll to fight.
  function trackMove(x, y) {
    const dx0 = x - startX, dy0 = y - startY;
    if (!axis) {
      if (Math.abs(dy0) > AXIS_LOCK && Math.abs(dy0) >= Math.abs(dx0)) { swRow = null; axis = "v"; return false; }
      if (Math.abs(dx0) <= AXIS_LOCK) return false;
      axis = "h";
    }
    const action = swipeAction(dx0 < 0);
    if (!ROW_ACTIONS[action]) { dx = 0; return false; } // direction disabled: stay out of the way
    dx = dx0;
    paint(action, dx0 < 0, Math.min(Math.abs(dx0), swRow.clientWidth));
    return true;
  }

  document.addEventListener("touchstart", (e) => {
    lastTouchTime = Date.now(); // so a synthesized mousedown right after doesn't double-fire
    // NOTE: "the list was still moving" == a scroll event fired in the last
    // 100ms — momentum scroll emits one per frame, so a fling is always inside
    // it and a settled list never is. Ceiling: a deliberate tap landing within
    // 100ms of any scroll (incl. selectRow's scrollIntoView) is eaten too.
    // Upgrade path if that ever bites: compare #message-list scrollTop across a
    // rAF instead of timing the events.
    scrollTap = Date.now() - lastScrollT < 100;
    window.__ctxTap = false; // set by the contextmenu handler if this press long-presses
    const t = e.touches[0];
    if (!t) return;
    startX = t.clientX;
    startY = t.clientY;
    startT = Date.now();
    axis = null;
    dx = 0;
    const r = e.target.closest && e.target.closest("#message-list li[data-message-row]");
    swRow = r && !e.target.closest("button, a, input, label") ? r : null;
  }, { passive: true });

  document.addEventListener("touchmove", (e) => {
    const t = e.touches[0];
    if (!swRow || !t) return;
    if (trackMove(t.clientX, t.clientY)) e.preventDefault(); // committed to horizontal — don't let the list scroll too
  }, { passive: false });

  document.addEventListener("touchend", (e) => {
    if (axis === "h" && pane) {
      e.preventDefault(); // a swipe must not synthesize a click that opens the row
      const r = swRow, w = r.clientWidth || 1, dt = Math.max(1, Date.now() - startT);
      const fire = Math.abs(dx) > w * COMMIT || (Math.abs(dx) > 40 && Math.abs(dx) / dt > FLICK);
      const action = swipeAction(dx < 0);
      settle();
      swRow = null;
      if (fire) runRowAction(r, action);
      return;
    }
    swRow = null;
    const row = e.target.closest && e.target.closest("#message-list li[data-message-row]");
    // Any of the row's own buttons (star, thread disclosure) handles its own
    // tap — never turn it into an open or a double-tap action.
    if (!row || e.target.closest?.("button, [data-bulk-check]")) return;
    const t = e.changedTouches[0];
    if (t && Math.hypot(t.clientX - startX, t.clientY - startY) > MOVE_THRESHOLD) return;
    // A long press already opened the row menu, and a tap that arrests a fling
    // only stops the scroll — both must not also open the row. preventDefault
    // here kills the browser-synthesized click, which covers the disabled-gesture
    // path below too (that one returns without ever calling it).
    if (window.__ctxTap || scrollTap) { e.preventDefault(); return; }
    const dblAct = rowGesturePref("dblAction", "unread");
    if (!ROW_ACTIONS[dblAct]) return; // gesture disabled: let the tap open the row, undelayed
    e.preventDefault(); // suppress the synthesized click; we drive it ourselves
    if (pendingRow === row) {
      clearTimeout(pendingTimer);
      pendingTimer = null;
      pendingRow = null;
      runRowAction(row, dblAct);
      return;
    }
    pendingRow = row;
    pendingTimer = setTimeout(() => {
      pendingRow = null;
      row.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
    }, DOUBLE_TAP_MS);
  });

  // Desktop drag mirrors touch swipe exactly — same prefs, same thresholds,
  // same paint/settle. Left button only; right-click keeps the context menu
  // (contextmenu handler below) and double-click keeps dblclick above.
  document.addEventListener("mousedown", (e) => {
    // A touch device fires a synthesized mousedown right after touchend; touch
    // already ran (and preventDefault'd) its own gesture, so ignore the echo.
    if (e.button !== 0 || Date.now() - lastTouchTime < 500) return;
    const r = e.target.closest && e.target.closest("#message-list li[data-message-row]");
    if (!r || e.target.closest("button, a, input, label")) { swRow = null; return; }
    startX = e.clientX;
    startY = e.clientY;
    startT = Date.now();
    axis = null;
    dx = 0;
    swRow = r;
    mouseDown = true;
  });

  document.addEventListener("mousemove", (e) => {
    if (!mouseDown || !swRow) return; // cheap bail — no drag in progress
    trackMove(e.clientX, e.clientY);
  });

  function endDrag(fireAction) {
    mouseDown = false;
    if (axis === "h" && pane) {
      const r = swRow, w = r.clientWidth || 1, dt = Math.max(1, Date.now() - startT);
      const fire = fireAction && (Math.abs(dx) > w * COMMIT || (Math.abs(dx) > 40 && Math.abs(dx) / dt > FLICK));
      const action = swipeAction(dx < 0);
      settle();
      swRow = null;
      // The browser fires its synthesized click (if any) synchronously off this
      // same mouseup, before any timeout runs — so a 0ms self-clear is a safe net
      // for the case a drag ends over an element that never gets one at all,
      // without risking eating a real click that comes later.
      suppressClick = true;
      setTimeout(() => { suppressClick = false; }, 0);
      if (fire) runRowAction(r, action);
      return;
    }
    swRow = null;
  }

  document.addEventListener("mouseup", (e) => {
    if (!mouseDown) return;
    endDrag(true);
  });

  // Button released outside the window, or the pointer left the page entirely
  // (e.g. dragged off the top edge): settle instead of leaving the row stuck.
  document.documentElement.addEventListener("mouseleave", () => {
    if (!mouseDown) return;
    endDrag(false);
  });

  // Suppresses exactly the one click a committed/aborted drag would otherwise
  // synthesize on mouseup — armed only in endDrag, consumed here, never leaks
  // into the next plain click.
  document.addEventListener("click", (e) => {
    if (!suppressClick) return;
    suppressClick = false;
    e.preventDefault();
    e.stopPropagation();
  }, true);

  // Capture, so it sees scrolls on the list (which don't bubble).
  document.addEventListener("scroll", () => { lastScrollT = Date.now(); }, true);
})();

// --- right-click context menu on list rows --------------------------------
// It IS the reading pane's "⋯" overflow menu: /rowmenu/<id> renders the same
// .msg-actions-more-menu (same qa_btn_t / qa_btn / qa_move templates, same
// endpoints), and we drop it into a zero-size fixed <details class="msg-actions-more">
// at the pointer — so the existing outside-click closer, the Escape precedence
// chain and the menu CSS all apply with nothing new. Long-press on mobile comes
// free: browsers fire contextmenu for it.
// Right-click also selects the row (like every mail client), so j/k and the
// keyboard shortcuts continue from where the pointer was.
function closeRowMenu() {
  document.getElementById("row-ctx-menu")?.removeAttribute("open"); // toggle handler cleans up
}

document.addEventListener("contextmenu", (e) => {
  const row = e.target.closest && e.target.closest("#message-list li[data-message-row]");
  if (!row || !window.htmx) return;
  e.preventDefault();
  // Touch only: tells the touchend tap logic this press was a long press, so
  // the lift opens the menu and nothing else. Cleared on every touchstart, and
  // never read on the mouse path — desktop right-click stays untouched.
  window.__ctxTap = true;
  closeRowMenu(); // one menu at a time
  selectRow(row);
  const id = row.dataset.mid || row.id.replace(/^msg-/, "");
  // A sub-row is always one message; a row with a disclosure button is a
  // conversation and gets the thread-wide actions.
  const q = row.dataset.mid ? "?sub=1" : row.querySelector(".thread-toggle") ? "?t=1" : "";
  const d = document.createElement("details");
  d.id = "row-ctx-menu";
  d.className = "msg-actions-more";
  d.dataset.mid = id;
  d.dataset.at = Date.now();
  d.tabIndex = -1;
  d.open = true;
  d.style.left = e.clientX + "px";
  d.style.top = e.clientY + "px";
  document.body.appendChild(d);
  // Everything that closes it (Escape, outside click, chosen action) only drops
  // [open]; clean up and hand focus back to the row from this one place.
  d.addEventListener("toggle", () => {
    if (d.open) return;
    d.remove();
    row.isConnected && row.focus({ preventScroll: true });
  });
  d.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" || ev.key === "Tab") return; // Escape: the global chain closes us
    if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
      const items = [...d.querySelectorAll("button, summary")].filter((el) => el.offsetParent !== null);
      if (items.length) {
        const i = items.indexOf(document.activeElement);
        items[(i + (ev.key === "ArrowDown" ? 1 : items.length - 1) + items.length) % items.length].focus();
      }
      ev.preventDefault();
    }
    ev.stopPropagation(); // an open menu owns the keyboard — no j/k under it
  });
  // source: d, not just target — see openCompose above for why.
  htmx.ajax("GET", `/rowmenu/${id}${q}`, { source: d, target: d, swap: "innerHTML" }).then(() => {
    const m = d.firstElementChild;
    if (!m) return closeRowMenu();
    // Clamp into the viewport (the menu is height-capped in CSS, so this always
    // fits). offsetWidth/Height, not getBoundingClientRect: the pop-in animation
    // scales the box and would make it measure short.
    d.style.left = Math.max(8, Math.min(e.clientX, innerWidth - m.offsetWidth - 8)) + "px";
    d.style.top = Math.max(8, Math.min(e.clientY, innerHeight - m.offsetHeight - 8)) + "px";
    d.focus({ preventScroll: true }); // arrows/Escape land on the menu, not the list
  });
});
// Scrolling the list (or the page) out from under a pointer-anchored menu closes
// it — but not scrolling the menu's own "Move to" tree, and not the scroll
// selectRow itself fires a frame later when the clicked row wasn't fully visible.
document.addEventListener("scroll", (e) => {
  const d = document.getElementById("row-ctx-menu");
  if (d && Date.now() - d.dataset.at > 250 && !e.target.closest?.("#row-ctx-menu")) closeRowMenu();
}, true);

// Open a bookmarked thread or a specific email in the Mail reading pane.
document.addEventListener("DOMContentLoaded", () => {
  if (location.pathname !== "/" || !window.htmx) return;
  const p = new URLSearchParams(location.search);
  const message = p.get("m");
  const id = message || p.get("t");
  if (!/^\d+$/.test(id || "")) return;
  const src = p.get("src") || "u";
  const path = message ? `/messages/${id}` : `/t/${id}?src=${encodeURIComponent(src)}`;
  // source, not just target — see openCompose above for why.
  htmx.ajax("GET", path, { source: "#reading-pane", target: "#reading-pane", swap: "innerHTML" });
  document.getElementById(`msg-${id}`)?.classList.add("bg-zinc-800");
});

// Mark-as-read-after-N-seconds: when the server defers read-marking (a delay is
// configured), the opened message carries data-mark-read-pending + a delay. We
// POST /read once it's been on screen that long, cancelling if the user leaves
// the message first, then flip the list row to read (the POST response is
// ignored — we update the row in place so thread rows and the Unread filter
// keep working).
let markReadTimer = null;
function scheduleMarkRead(detail) {
  if (markReadTimer) { clearTimeout(markReadTimer); markReadTimer = null; }
  if (!detail || !detail.dataset.markReadPending) return;
  const delay = parseInt(detail.dataset.markReadDelay || "0", 10);
  const id = detail.dataset.messageId;
  if (!id || !(delay > 0) || !window.htmx) return;
  markReadTimer = setTimeout(() => {
    // Only fire if this message is still the one on screen, and the user hasn't
    // switched to the Unread filter mid-read (which turns off auto-read).
    const cur = document.querySelector("#message-detail");
    if (cur && cur.dataset.messageId === id && activeFilter() !== "unread") {
      markRead(id, true, false);
    }
  }, delay * 1000);
}

// Insert text above the (possibly quoted) compose body, mode-aware. Used by the
// AI draft panel and the template picker. In WYSIWYG mode `content` is a
// sanitized HTML fragment (isHTML=true) and goes straight into the
// contenteditable; plain text is paragraph-ized for it, or prepended raw to the
// body textarea in plain/markdown modes.
function insertComposeText(content, isHTML) {
  const editor = document.getElementById("compose-wysiwyg");
  if (editor && isHTML) {
    editor.innerHTML = content + editor.innerHTML;
    syncComposeEditor();
    return;
  }
  if (editor) {
    // plain text into a wysiwyg editor (shouldn't normally happen): paragraph-ize
    const html = content.split(/\n{2,}/).map((p) =>
      `<p>${escapeHTML(p).replace(/\n/g, "<br>")}</p>`).join("");
    editor.innerHTML = html + editor.innerHTML;
    syncComposeEditor();
    return;
  }
  const body = document.querySelector('#compose-form textarea[name="body"]');
  if (body) {
    body.value = content + (body.value ? "\n\n" + body.value : "");
    body.dispatchEvent(new Event("input", { bubbles: true }));
  }
}

// aiAssist drives the compose "Draft with AI" panel (partials/compose.html).
// Replies fetch candidate directions from POST /ai/options; picking one (or the
// free-text box) generates a formatted draft via POST /ai/draft; refine chips
// hit POST /ai/refine. Everything is JSON; the draft is only committed to the
// editor on "Insert", so refining never clobbers the quoted thread.
document.addEventListener("alpine:init", () => {
  Alpine.data("aiAssist", (init) => ({
    kind: init.kind,
    // Read live: the format selector can change mid-compose, and the AI draft
    // has to come back in whatever format the editor is in right now.
    get mode() { return document.getElementById("compose-mode")?.value || "plain"; },
    isReply: init.kind === "reply" || init.kind === "reply_all",
    starters: ["Follow up", "Introduction", "Thank you"],
    open: false,
    loading: false,
    loadingMsg: "",
    stage: "menu",
    options: [],
    showFree: false,
    freeInput: "",
    draft: "",
    draftIsHTML: false,

    toggle() {
      this.open = !this.open;
      if (this.open && this.isReply && !this.options.length && !this.loading) this.loadOptions();
    },
    ctx() { return this.$refs.ctx ? this.$refs.ctx.textContent.trim() : ""; },
    subjectEl() { return document.querySelector('#compose-form [name="subject"]'); },

    async post(url, body) {
      const meta = document.querySelector('meta[name="csrf-token"]');
      const res = await fetch(url, {
        method: "POST",
        headers: { "Content-Type": "application/x-www-form-urlencoded", "X-CSRF-Token": meta ? meta.content : "" },
        body: new URLSearchParams(body).toString(),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || "AI request failed.");
      return data;
    },

    async loadOptions() {
      this.loading = true; this.loadingMsg = "Reading the message…";
      try {
        const data = await this.post("/ai/options", { context: this.ctx() });
        this.options = data.options || [];
      } catch (e) { this.open = false; toast(e.message); }
      finally { this.loading = false; }
    },

    async generate(direction) {
      this.loading = true; this.loadingMsg = "Writing your draft…";
      const wantSubject = !this.isReply && this.subjectEl() && !this.subjectEl().value.trim();
      try {
        const data = await this.post("/ai/draft", {
          mode: this.mode,
          context: this.isReply ? this.ctx() : "",
          direction,
          want_subject: wantSubject ? "1" : "0",
        });
        this.draft = data.draft || "";
        this.draftIsHTML = this.mode === "html";
        if (wantSubject && data.subject) {
          const s = this.subjectEl();
          s.value = data.subject;
          s.dispatchEvent(new Event("input", { bubbles: true }));
        }
        this.stage = "draft";
      } catch (e) { toast(e.message); }
      finally { this.loading = false; }
    },

    async refine(action) {
      this.loading = true; this.loadingMsg = "Refining…";
      try {
        const data = await this.post("/ai/refine", { mode: this.mode, text: this.draft, action });
        this.draft = data.draft || this.draft;
      } catch (e) { toast(e.message); }
      finally { this.loading = false; }
    },

    insert() {
      if (!this.draft.trim()) return;
      insertComposeText(this.draft, this.draftIsHTML);
      this.open = false; this.stage = "menu"; this.freeInput = ""; this.showFree = false;
    },
  }));

  // attachBox owns the compose attachment selection. A native FileList is
  // immutable and can't be renamed, so the truth lives in `items` and
  // input.files is rebuilt from it through a DataTransfer on every change —
  // what the multipart form uploads is therefore exactly what the chips show.
  // Renaming builds a fresh File around the same blob, so the MIME filename is
  // the typed one with no server-side plumbing.
  Alpine.data("attachBox", () => ({
    items: [], // {id, f: File, name: string}
    seq: 0,
    over: false,

    add(files) {
      for (const f of files || []) this.items.push({ id: ++this.seq, f, name: f.name });
      this.sync();
    },
    remove(i) { this.items.splice(i, 1); this.sync(); },
    // Looked up from the document, not via x-ref or $el: the file input sits
    // inside the nested aiAssist x-data (where an x-ref would register), and
    // $el is whichever element the calling expression lives on, not the root.
    // There is only ever one compose form open — see openCompose.
    input() { return document.querySelector('#compose-form input[type=file][name="attachments"]'); },
    sync() {
      const dt = new DataTransfer();
      for (const it of this.items) {
        const name = (it.name || "").trim() || it.f.name;
        it.name = name;
        dt.items.add(name === it.f.name ? it.f : new File([it.f], name, { type: it.f.type }));
      }
      const el = this.input();
      if (el) el.files = dt.files;
    },
    fmtSize(n) {
      const u = ["B", "KB", "MB", "GB"];
      let i = 0;
      while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
      return (i ? n.toFixed(1) : n) + " " + u[i];
    },

    // Only file drags are ours. A text drag (dragging a selection around inside
    // the body editor) carries text/* instead, and is left to the browser so
    // rich-text drag-move keeps working.
    isFiles(e) { return [...(e.dataTransfer?.types || [])].includes("Files"); },
    onDragOver(e) { if (this.isFiles(e)) { e.preventDefault(); this.over = true; } },
    // relatedTarget still inside the form = just crossing a child, not leaving.
    onDragLeave(e) { if (!document.getElementById("compose-form")?.contains(e.relatedTarget)) this.over = false; },
    onDrop(e) {
      if (!this.isFiles(e)) return;
      e.preventDefault();
      this.over = false;
      this.add(e.dataTransfer.files);
    },
  }));
});

// onComposeFormatChange runs on the format selector before htmx's own change
// listener (inline handlers are bound at parse time, htmx's later), so
// stopImmediatePropagation here cancels the swap. Leaving Rich text is the one
// lossy direction — markup is flattened to its text — so confirm it, but only
// when there is markup to lose.
function onComposeFormatChange(e, sel) {
  syncComposeEditor();
  const prev = document.getElementById("compose-mode-from")?.value || "";
  const editor = document.getElementById("compose-wysiwyg");
  const hasMarkup = editor && editor.querySelector("b,strong,i,em,u,s,a,img,table,ul,ol,blockquote,font,h1,h2,h3,[style]");
  if (prev === "html" && sel.value !== "html" && hasMarkup) {
    if (!confirm("Switching away from Rich text keeps the words but drops the formatting. Continue?")) {
      sel.value = prev;
      e.stopImmediatePropagation();
    }
  }
}
window.onComposeFormatChange = onComposeFormatChange;

function escapeHTML(s) {
  const d = document.createElement("div");
  d.textContent = s;
  return d.innerHTML;
}

// --- WYSIWYG / markdown compose editor ---
// Syncs the contenteditable into the hidden textarea[name=body] so the current
// content rides along on the next save/submit. Called on edit, after a toolbar
// command, before form submit, on AI insert, and before an explicit save.
function syncComposeEditor() {
  const editor = document.getElementById("compose-wysiwyg");
  if (!editor) return;
  const body = document.querySelector('#compose-form textarea[name="body"]');
  if (!body) return;
  body.value = editor.innerHTML;
}

let composeSavedRange = null;
function saveComposeRange() {
  const sel = window.getSelection();
  const editor = document.getElementById("compose-wysiwyg");
  if (sel && sel.rangeCount && editor && editor.contains(sel.anchorNode)) {
    composeSavedRange = sel.getRangeAt(0);
  }
}
// Track the editor selection on every change — crucially this fires even when a
// drag-selection is released outside the editor (e.g. over the toolbar), which
// an editor-local mouseup would miss, leaving a stale range for the next
// command. One global listener; a no-op when no editor is on the page.
document.addEventListener("selectionchange", saveComposeRange);

function restoreComposeRange() {
  const editor = document.getElementById("compose-wysiwyg");
  if (!editor) return;
  editor.focus();
  if (composeSavedRange) {
    const sel = window.getSelection();
    sel.removeAllRanges();
    sel.addRange(composeSavedRange);
  }
}
function execCompose(cmd, val) {
  restoreComposeRange();
  document.execCommand(cmd, false, val ?? null);
  saveComposeRange();
  syncComposeEditor();
}

// initComposeEditor is idempotent: a data-wired flag on each element guards
// against being called more than once for the same DOM (a re-fired htmx swap
// would otherwise double-bind the toolbar → toggle commands cancel out and the
// link prompt shows twice).
function initComposeEditor() {
  const editor = document.getElementById("compose-wysiwyg");
  if (editor && !editor.dataset.wired) {
    editor.dataset.wired = "1";
    editor.addEventListener("input", syncComposeEditor);
    editor.addEventListener("keydown", (e) => {
      if (e.ctrlKey && e.key === "Enter") { e.preventDefault(); submitCompose(); }
    });
  }
  const toolbar = document.querySelector("[data-compose-toolbar]");
  if (toolbar && !toolbar.dataset.wired) {
    toolbar.dataset.wired = "1";
    // Pressing any toolbar BUTTON must not steal focus/selection from the
    // editor, so execCommand acts on the still-focused editor. Selects and the
    // color <input> are not buttons, so they keep their native behavior.
    toolbar.addEventListener("mousedown", (e) => {
      if (e.target.closest("button")) e.preventDefault();
    });
    toolbar.addEventListener("click", (e) => {
      const cmdBtn = e.target.closest("[data-cmd]");
      if (cmdBtn) { execCompose(cmdBtn.dataset.cmd); return; }
      const blockBtn = e.target.closest("[data-cmd-block]");
      if (blockBtn) { execCompose("formatBlock", blockBtn.dataset.cmdBlock); return; }
      if (e.target.closest("[data-cmd-unlink]")) { execCompose("unlink"); return; }
      if (e.target.closest("[data-cmd-link]")) {
        const url = prompt("Link URL:");
        if (url) execCompose("createLink", url);
      }
    });
    const font = toolbar.querySelector("[data-cmd-font]");
    if (font) font.addEventListener("change", () => { if (font.value) execCompose("fontName", font.value); font.selectedIndex = 0; });
    const size = toolbar.querySelector("[data-cmd-size]");
    if (size) size.addEventListener("change", () => { if (size.value) execCompose("fontSize", size.value); size.selectedIndex = 0; });
    const color = toolbar.querySelector("[data-cmd-color]");
    if (color) color.addEventListener("input", () => execCompose("foreColor", color.value));
  }
  // Markdown Write/Preview tabs.
  const tabs = document.querySelector("[data-md-tabs]");
  if (tabs && !tabs.dataset.wired) {
    tabs.dataset.wired = "1";
    const write = document.querySelector("[data-md-write]");
    const preview = document.querySelector("[data-md-preview]");
    tabs.addEventListener("click", (e) => {
      const t = e.target.closest("[data-md-tab]");
      if (!t) return;
      const showPreview = t.dataset.mdTab === "preview";
      write.classList.toggle("hidden", showPreview);
      preview.classList.toggle("hidden", !showPreview);
      tabs.querySelectorAll("[data-md-tab]").forEach((b) => b.classList.toggle("md-tab-active", b === t));
    });
  }
  initComposeSignature();
}

// --- signatures: auto-insert the identity's linked signature, swap on From
// change, and let the user skip it. All state is per-open (module vars reset in
// initComposeSignature); insertion is marked with a [data-signature] wrapper
// (WYSIWYG) or tracked verbatim (textarea) so it can be cleanly replaced. ---
let composeSigText = "";      // exact block inserted into a textarea body
let composeSigSkipped = false; // user unticked the Signature toggle

function composeSigData() {
  const el = document.getElementById("compose-sig-data");
  if (!el) return null;
  let sigs = {};
  try { sigs = JSON.parse(el.dataset.sigs || "{}") || {}; } catch (e) { sigs = {}; }
  return { el, sigs, kind: el.dataset.kind || "new", mode: el.dataset.mode || "plain" };
}

function sigVariantText(s, mode) {
  if (!s) return "";
  if (mode === "html") return s.html || "";
  if (mode === "markdown") return s.markdown || "";
  return s.plain || "";
}

// applyComposeSignature removes any current signature and, unless it doesn't
// apply (unlinked / first-message-only on a reply) or was skipped, inserts the
// variant for `addr`. Idempotent — safe to call on every From change.
function applyComposeSignature(addr) {
  const d = composeSigData();
  if (!d) return;
  const editor = document.getElementById("compose-wysiwyg");
  const body = document.querySelector('#compose-form textarea[name="body"]');
  if (editor) {
    editor.querySelectorAll("[data-signature]").forEach((n) => n.remove());
  } else if (body && composeSigText && body.value.includes(composeSigText)) {
    body.value = body.value.replace(composeSigText, "");
  }
  composeSigText = "";
  const s = d.sigs[(addr || "").toLowerCase().trim()];
  const isReply = d.kind === "reply" || d.kind === "reply_all";
  const applies = !!s && !(s.apply === "first" && isReply);
  updateSigToggle(applies);
  if (!applies || composeSigSkipped) { if (editor) syncComposeEditor(); return; }
  const variant = sigVariantText(s, d.mode);
  if (editor) {
    const div = document.createElement("div");
    div.setAttribute("data-signature", "");
    div.innerHTML = variant; // sanitized server-side in composeSignatures
    editor.appendChild(div);
    syncComposeEditor();
  } else if (body) {
    composeSigText = "\n\n-- \n" + variant;
    body.value += composeSigText;
  }
}

function updateSigToggle(applies) {
  const wrap = document.getElementById("compose-sig-toggle-wrap");
  if (!wrap) return;
  wrap.hidden = !applies;
  const cb = document.getElementById("compose-sig-toggle");
  if (cb) cb.checked = applies && !composeSigSkipped;
}

function onComposeSigToggle(cb) {
  composeSigSkipped = !cb.checked;
  const from = document.querySelector('#compose-form [name="from"]');
  applyComposeSignature(from ? from.value : (composeSigData()?.el.dataset.from || ""));
}
window.onComposeSigToggle = onComposeSigToggle;

// initComposeSignature wires the From selector and does the initial insert. The
// wired flag makes it run once per compose open.
function initComposeSignature() {
  const el = document.getElementById("compose-sig-data");
  if (!el || el.dataset.wired) return;
  el.dataset.wired = "1";
  composeSigText = "";
  composeSigSkipped = false;
  const fromSel = document.querySelector('#compose-form select[name="from"]');
  if (fromSel) fromSel.addEventListener("change", () => applyComposeSignature(fromSel.value));
  const from = (fromSel ? fromSel.value : "") || el.dataset.from || "";
  if (el.dataset.auto) {
    applyComposeSignature(from);
  } else {
    // Reopened draft / undo restore: body already carries its signature; don't
    // re-insert, but keep the toggle available (skipped so it isn't re-added).
    composeSigSkipped = true;
    applyComposeSignature(from);
  }
}

// Ensure the hidden body textarea is current before the form submits.
document.addEventListener("submit", (e) => {
  if (e.target && e.target.id === "compose-form") {
    if (composeSending) {
      e.preventDefault();
      e.stopImmediatePropagation();
      return;
    }
    syncComposeEditor();
  }
}, true);

// --- h/l: move focus between the two panes (messages ↔ reading). A subtle
// inset ring (see [data-section-focus] in app.css) shows which pane holds
// focus. The sidebar is deliberately out of the cycle: it has no keyboard
// action of its own (folders have their own g/0–9 jumps), so landing there was
// a dead end that only cost a keypress to leave. ---
function sectionEls() {
  return [document.getElementById("message-list"), document.getElementById("reading-pane")];
}
let curSection = 0; // start on the message list
function focusSection(delta, { moveFocus = true } = {}) {
  const secs = sectionEls();
  curSection = Math.max(0, Math.min(secs.length - 1, curSection + delta));
  const el = secs[curSection];
  if (!el) return true;
  secs.forEach((s) => s && s.removeAttribute("data-section-focus"));
  el.setAttribute("data-section-focus", "");
  if (!moveFocus) return true;
  if (el.id === "message-list") {
    const row = selectedRow() || listRows()[0];
    if (row) { selectRow(row); row.focus?.(); }
  } else if (el.id === "reading-pane") {
    (el.querySelector("#message-detail") || el).focus?.({ preventScroll: true });
  }
  return true;
}

// The reading pane's scroll container, but only while that pane holds section
// focus — that's what makes j/k scroll the email instead of moving the list
// selection. Desktop scrolls the inner column, mobile scrolls #message-detail
// itself (see app.css), so just take whichever actually overflows.
// NOTE: keys typed while a body *iframe* has focus never reach us — click
// the pane chrome (or press l) to get them back. Cross-document key forwarding
// isn't worth it.
function readingScroller() {
  const rp = document.getElementById("reading-pane");
  if (!rp || !rp.hasAttribute("data-section-focus")) return null;
  // Single-message view has no inner column: the body iframe fills the pane and
  // scrolls its own (same-origin) document — the same one applyBodyTheme styles.
  return [rp.querySelector("#message-detail > .flex-1.overflow-y-auto"),
          rp.querySelector("#body-frame")?.contentDocument?.scrollingElement,
          document.getElementById("message-detail")]
    .find((e) => e && e.scrollHeight > e.clientHeight + 4) || null;
}

function openWorkspaceEditor(workspace, fallbackURL) {
  if (document.querySelector("dialog[open], #help-overlay:not([hidden]), #accounts-overlay:not([hidden]), #about-overlay:not([hidden]), #compose-root > [data-layout]:not([data-layout='popup'])")) {
    return false;
  }
  const links = document.getElementById(workspace)?.querySelectorAll("[data-workspace-new]");
  const trigger = links && [...links].find((link) => link.getClientRects().length);
  if (trigger) trigger.click();
  else window.location.assign(fallbackURL);
  return true;
}

// A key held through the end of a bulk action still belongs to that action.
const bulkShortcutKeys = new Set();
function runTriageShortcut(event, action, label) {
  const key = event.code || event.key;
  if (!event.repeat) bulkShortcutKeys.delete(key);
  else if (bulkShortcutKeys.has(key)) return true;
  if (window.mailBulk?.runAction(action)) {
    bulkShortcutKeys.add(key);
    return true;
  }
  return label ? moveSelected(action, label) : flagSelected(action);
}

const actionKeymap = {
  focus_list: () => focusSection(-1),
  focus_reading: () => focusSection(1),
  search: () => window.focusMailSearch?.(),
  help: () => toggleHelp(),
  compose: () => openCompose(""),
  new_calendar_event: () => openWorkspaceEditor("calendar-body", "/calendar/events/new"),
  new_contact: () => openWorkspaceEditor("contacts-workspace", "/people/new"),
  next: () => moveSelection(1),
  previous: () => moveSelection(-1),
  last: () => jumpEdge(1),
  first: () => jumpEdge(-1),
  open: () => openSelected(),
  // Space expands/collapses the selected thread by clicking its disclosure
  // button — the same control the mouse uses, so the htmx fetch, the hidden
  // class, aria-expanded and the chevron all stay owned by thread_row.html.
  // Returns false (no preventDefault, so the page/pane keeps scrolling) on a
  // single-message row, a sub-row, or while the reading pane holds focus.
  toggle_thread: () => {
    if (readingScroller()) return false;
    const btn = selectedRow()?.querySelector(".thread-toggle");
    if (!btn) return false;
    btn.click();
    return true;
  },
  toggle_selection: () => window.mailBulk?.toggleFocused() || false,
  mark_read: (event) => runTriageShortcut(event, "read"),
  mark_unread: (event) => runTriageShortcut(event, "unread"),
  star: () => flagSelected("star"),
  cycle_filter: () => cycleFilter(),
  archive: (event) => runTriageShortcut(event, "archive", "Archived"),
  delete: (event) => runTriageShortcut(event, "delete", "Deleted"),
  delete_alt: (event) => runTriageShortcut(event, "delete", "Deleted"),
  spam: (event) => runTriageShortcut(event, "spam", "Marked as spam"),
  reply: () => replyCompose("reply"),
  reply_all: () => replyCompose("all"),
  forward: () => replyCompose("forward"),
  goto_inbox: () => { jumpInbox(); return true; },
  goto_sent: () => { jumpSent(); return true; },
  goto_starred: () => { starredSearch(); return true; },
  goto_drafts: () => { window.location.href = "/drafts"; return true; },
  goto_calendar: () => { window.location.href = "/calendar"; return true; },
  goto_contacts: () => { window.location.href = "/people"; return true; },
  goto_unified: () => jumpUnified(),
};
for (let n = 1; n <= 9; n++) {
  actionKeymap[`goto_account_${n}`] = () => jumpAccountInbox(n - 1);
}
const keymap = {};
const sequenceKeymap = {};
const sequencePrefixes = new Set();
Object.entries(window.SM_KEYBINDINGS || {}).forEach(([action, binding]) => {
  const fn = actionKeymap[action];
  if (!fn || typeof binding !== "string" || !binding) return;
  if (binding.includes(" ")) {
    sequenceKeymap[binding] = fn;
    sequencePrefixes.add(binding.split(" ")[0]);
  } else keymap[binding] = fn;
});
let pendingSequence = "";
let pendingSequenceTimer = 0;
function hasPendingKeySequence() { return pendingSequence !== ""; }
// f cycles the quick filters (All → Unread → Starred). Clicks the sidebar
// buttons so Alpine keeps owning the state (persistence, ?filter= in the URL).
function cycleFilter() {
  const btns = [...document.querySelectorAll('[aria-label="Quick filters"] button')];
  if (!btns.length) return false;
  const i = btns.findIndex((b) => b.getAttribute("aria-pressed") === "true");
  btns[(i + 1) % btns.length].click();
  return true;
}

function jumpUnified() {
  const el = document.querySelector("[data-unified]");
  if (el) { el.click(); return true; }
  window.location.href = "/";
  return true;
}
function jumpAccountInbox(i) {
  const el = document.querySelectorAll("[data-account-inbox]")[i];
  if (el) el.click();
  return true;
}
// g i: current account's inbox, or the unified view when already unified.
function jumpInbox() {
  const el = document.querySelector("[data-account-inbox]") || document.querySelector("[data-unified]");
  if (el) { el.click(); return; }
  window.location.href = "/";
}
// g t: jump to a Sent folder. NOTE: picks the first account's Sent folder
// (matches jumpInbox's single-account-first simplicity) — fine for the
// common single/primary-account case; per-pane "current account" tracking
// would need folder->account plumbing not otherwise needed anywhere.
function jumpSent() {
  document.querySelector("[data-sent]")?.click();
}

function toggleHelp() {
  const el = document.getElementById("help-overlay");
  if (el) el.hidden = !el.hidden;
  return true;
}
document.addEventListener("mimux:help", toggleHelp);

function toggleAbout() {
  const el = document.getElementById("about-overlay");
  if (el) el.hidden = !el.hidden;
  return true;
}
document.addEventListener("mimux:about", toggleAbout);

// Opens (never toggles) — the same mimux:accounts event also drives the overlay's
// hx-get, so a second dispatch while it's open would refetch, not close. Escape
// and the backdrop close it.
function openAccounts() {
  const el = document.getElementById("accounts-overlay");
  if (el) el.hidden = false;
}
document.addEventListener("mimux:accounts", openAccounts);

document.addEventListener("keydown", (e) => {
  // Ctrl+Enter sends from the compose body field (submit syncs the editor).
  if (e.ctrlKey && e.key === "Enter" && e.target?.matches?.('#compose-form textarea[name="body"]')) {
    submitCompose();
    e.preventDefault();
    return;
  }
  if (e.ctrlKey || e.metaKey || e.altKey) return;
  if (e.target?.closest?.("#mail-date-dialog, #mail-bulk-move-dialog")) return;
  const composeRoot = document.getElementById("compose-root");
  const composeWin = composeRoot && composeRoot.firstElementChild;
  // The popup layout leaves the rest of the app visible and interactive, so it
  // only claims Escape while focus is actually inside it; fullscreen/modal
  // cover the app and claim it whatever has focus (as compose always did).
  const composeOwnsEsc = composeWin &&
    (composeWin.dataset.layout !== "popup" || composeRoot.contains(document.activeElement));
  if (e.key === "Escape" && composeOwnsEsc) {
    // Dismiss a stacked modal first (guard > schedule/attachment), else the
    // guard routes the close. Only one modal is ever open at a time.
    for (const id of ["compose-close-guard", "schedule-modal", "attach-reminder-modal"]) {
      const m = document.getElementById(id);
      if (m && !m.hidden) { m.hidden = true; e.preventDefault(); return; }
    }
    closeCompose();
    e.preventDefault();
    return;
  }
  const t = e.target;
  // No list shortcuts while focus sits anywhere in the compose window — a
  // button or the panel itself is not an input, and in the popup layout the
  // list is right there behind it waiting to eat c/r/j.
  if (composeRoot && t instanceof Node && composeRoot.contains(t)) return;
  if (t instanceof HTMLElement && !t.matches("[data-bulk-check] input") &&
      (t.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(t.tagName))) {
    // Search box: Tab cycles scope, Escape clears and returns to the inbox.
    if (t.id === "search") {
      if (e.key === "Tab") { cycleScope(); e.preventDefault(); return; }
      if (e.key === "Escape") {
        if (window.dismissMailSearch?.()) { e.preventDefault(); return; }
        t.value = "";
        document.getElementById("search-suggest")?.classList.add("hidden");
        t.blur();
        jumpInbox();
        return;
      }
    }
    // NOTE: an input inside an open "⋯"-style popover (the label add-form
    // text field) needs Escape to close that popover, not just blur — this
    // branch returns before the generic details.msg-actions-more[open] closer
    // below ever runs, so it can't be reused as-is for a focused input.
    const popover = e.key === "Escape" && t.closest("details.msg-actions-more[open]");
    if (popover) popover.removeAttribute("open");
    if (e.key === "Escape") t.blur();
    return;
  }
  // A focused control owns its own Enter/Space: activating it is the browser's
  // job, not the list keymap's (which would open the selected row instead —
  // that's what made the star and thread-disclosure buttons keyboard-dead).
  if (t instanceof HTMLElement && (e.key === "Enter" || e.key === " ") && t.closest("button, summary, a[href], [data-bulk-check]")) return;
  if (e.key === "Escape") {
    if (document.querySelector("[data-source-modal]")) { closeSourceModal(); return; }
    const accounts = document.getElementById("accounts-overlay");
    if (accounts && !accounts.hidden) { accounts.hidden = true; return; }
    const about = document.getElementById("about-overlay");
    if (about && !about.hidden) { about.hidden = true; return; }
    const help = document.getElementById("help-overlay");
    if (help && !help.hidden) { help.hidden = true; return; }
    // Modals living inside the reading pane, then an open "⋯" menu — both are
    // more specific than the pane that contains them.
    const modal = document.querySelector('[id^="unsub-modal-"]:not([hidden])');
    if (modal) { modal.hidden = true; return; }
    const menu = document.querySelector("details.msg-actions-more[open], details.send-more[open]");
    if (menu) { menu.removeAttribute("open"); return; }
    if (window.mailBulk?.clear()) { e.preventDefault(); return; }
    closeReadingPane();
    return;
  }
  if (e.shiftKey && ["ArrowUp", "ArrowDown"].includes(e.key) &&
      window.mailBulk?.extend(e.key === "ArrowUp" ? -1 : 1)) {
    e.preventDefault();
    return;
  }
  if (e.key === "Enter") { if (openSelected()) e.preventDefault(); return; }
  const key = e.key === " " ? "Space" : e.key;
  if (e.repeat && (pendingSequence || sequencePrefixes.has(key) || actionKeymap.toggle_selection === keymap[key])) {
    e.preventDefault();
    return;
  }
  if (pendingSequence) {
    const fn = sequenceKeymap[`${pendingSequence} ${key}`];
    pendingSequence = "";
    clearTimeout(pendingSequenceTimer);
    if (fn) fn(e);
    // A second sequence key is always consumed. Falling through to its direct
    // binding could archive/delete mail after a mistyped go-to shortcut.
    e.preventDefault();
    return;
  }
  if (sequencePrefixes.has(key)) {
    pendingSequence = key;
    clearTimeout(pendingSequenceTimer);
    pendingSequenceTimer = setTimeout(() => (pendingSequence = ""), 800);
    e.preventDefault();
    return;
  }
  const fn = keymap[key];
  if (fn && fn(e) !== false) e.preventDefault();
});

// --- Outgoing page: live countdown for "Sending soon" rows. Ticks every second
// over whatever .out-countdown[data-send-at] elements are in the DOM right now,
// so htmx list-poll swaps (which replace the rows) are picked up automatically
// with no rebinding. No-op on pages that have none. ---
(function () {
  function tick() {
    const els = document.querySelectorAll(".out-countdown[data-send-at]");
    if (!els.length) return;
    const now = Date.now();
    els.forEach((el) => {
      const t = new Date(el.dataset.sendAt).getTime();
      if (isNaN(t)) return;
      const s = Math.round((t - now) / 1000);
      el.textContent = s > 0 ? `Sending in ${s}s…` : "Sending…";
    });
  }
  setInterval(tick, 1000);
  document.addEventListener("DOMContentLoaded", tick);
  document.addEventListener("htmx:afterSwap", (e) => {
    if (e.target && e.target.id === "outgoing-list") tick();
  });
})();

// --- preserve the Mail list's scroll across htmx history navigation. htmx
// restores the body HTML on Back but not an inner overflow container's
// scrollTop, so returning to a search/inbox list would jump to the top. Stash
// the list's scroll keyed by URL when htmx snapshots the page, reapply when it
// restores. Fixes both list<->detail flows (inbox threads and search results).
(function () {
  const pos = Object.create(null);
  const list = () => document.getElementById("mail-list-scroll");
  // On popstate the address bar already points to the destination, while htmx
  // saves the previous page. Its event path identifies the snapshot being saved.
  const key = (e) => new URL(e.detail?.path || location.href, location.href).href;
  const save = (e) => { const l = list(); if (l) pos[key(e)] = l.scrollTop; };
  document.addEventListener("htmx:beforeHistorySave", save);
  document.addEventListener("htmx:historyRestore", (e) => {
    const y = pos[key(e)];
    if (y == null) return;
    requestAnimationFrame(() => { const l = list(); if (l) l.scrollTop = y; });
  });
})();

// --- Hover-prefetch message bodies. Opening a message is two requests: the
// detail shell (fast — sqlite) and the body iframe, which on a message whose
// body isn't cached yet goes out over IMAP and can take seconds. The body URL
// has no side effects (mark-as-read lives on /messages/{id}, not on
// /messages/{id}/body), so warming it on hover is safe. Fetching it fills the
// server's body cache and, via the service worker, the browser's — so the
// click that follows is a local read.
//
// The debounce is the point: firing per row would queue an IMAP fetch for
// every row the cursor sweeps over, onto the single serialized per-account
// command channel that is already what makes a cold body slow. 150ms is under
// the time it takes to move-and-click, so a deliberate hover still wins.
//
// Keyboard nav warms the same way: selectRow calls window.warmRow, sharing the
// one timer so holding j through 20 rows only warms the row you settle on.
(function () {
  const WARM_AFTER_MS = 150;
  const warmed = new Set();
  let timer;

  function warm(url) {
    if (warmed.has(url)) return;
    warmed.add(url);
    // Read the response to completion: that's what lets the service worker
    // finish caching its copy, and it's a few kB.
    fetch(url, { credentials: "same-origin" })
      .then((r) => {
        if (!r.ok) throw new Error(r.status);
        return r.text();
      })
      .catch(() => warmed.delete(url)); // let a real click retry it
  }

  // Debounced warm for one row; null/no-data-prefetch just cancels the pending one.
  window.warmRow = (row) => {
    clearTimeout(timer);
    if (!row || !row.dataset.prefetch) return;
    const url = row.dataset.prefetch;
    timer = setTimeout(() => warm(url), WARM_AFTER_MS);
  };

  document.addEventListener("mouseover", (e) => {
    const row = e.target.closest && e.target.closest("[data-prefetch]");
    if (row) window.warmRow(row);
    else clearTimeout(timer);
  });
})();
