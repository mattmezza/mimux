// The install must finish caching a complete shell before activation.
// Existing tabs retain their worker while they may still need old chunks.
const CACHE = 'mimux-__VERSION__'
const STARTUP = __PRECACHE__
const ASSETS = new Set(__ASSETS__)
self.addEventListener('message', event => { if (event.data === 'activate') event.waitUntil(self.skipWaiting()) })
self.addEventListener('install', event => {
  event.waitUntil(caches.open(CACHE).then(cache => cache.addAll(STARTUP.map(url => new Request(url, {cache:'reload'})))))
})
self.addEventListener('activate', event => {
  event.waitUntil((async () => {
    for (const key of await caches.keys()) {
      if (key.startsWith('mimux-') && key !== CACHE) await caches.delete(key)
    }
    await self.clients.claim()
  })())
})
self.addEventListener('fetch', event => {
  const {request} = event
  const url = new URL(request.url)
  if (request.method !== 'GET' || url.origin !== self.location.origin) return
  if (request.mode === 'navigate') {
    event.respondWith(fetch(request).catch(async () => (await caches.open(CACHE)).match('/app-shell')))
  } else if (ASSETS.has(url.pathname) && !url.search && !request.headers.has('Range')) {
    event.respondWith((async () => {
      const cache = await caches.open(CACHE)
      const hit = await cache.match(request)
      if (hit) return hit
      const response = await fetch(request)
      if (response.ok && !response.redirected && response.headers.get('Cache-Control')?.includes('immutable')) {
        await cache.put(request, response.clone()).catch(() => {})
      }
      return response
    })())
  }
})
// --- Push notifications ---------------------------------------------------
// The payload arrives encrypted (only this install can decrypt it) and carries
// text and the URL that opens the corresponding message or calendar.
// See internal/mail/notify.go.
self.addEventListener("push", (e) => {
  let d = {};
  try {
    d = e.data ? e.data.json() : {};
  } catch (_) {
    d = {};
  }
  const title = d.title || "New mail";
  // Re-base absolute Mail links and relative Calendar links onto this origin.
  let url = "/";
  try {
    const u = new URL(d.url || "/", location.origin); // "" or missing => the app root
    url = u.pathname + u.search;
  } catch (_) {}
  e.waitUntil(
    (async () => {
      // Never swallow a push. Chrome requires a visible notification for every
      // one (that is what userVisibleOnly buys) and shows its own "site updated
      // in the background" notice otherwise; Safari can revoke a subscription
      // that repeatedly displays nothing. Mail is silent when the inbox is
      // already visible. Scheduled Calendar notifications still alert.
      const wins = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
      const silent = !d.tag && wins.some((c) => c.visibilityState === "visible");
      await self.registration.showNotification(title, {
        body: d.body || "",
        tag: "mimux-" + (d.tag || d.account || ""),
        data: { url },
        renotify: !silent,
        silent,
        icon: "/static/icons/icon-192.png",
        // NOT the icon: Android renders the badge as a silhouette of the alpha
        // channel, and the app icon is an opaque plate — its silhouette is a
        // blank rounded square. /icon.svg?p=badge is the same mark in opaque
        // white on nothing, which is what that derivation needs.
        // NOTE: the icon stays the stock-palette PNG rather than the
        // themed /icon.svg — that URL is cached immutable and unversioned here,
        // so it would go stale on a colour change. Wire the version in if the
        // notification icon ever needs to follow the user's colours.
        badge: "/icon.svg?p=badge",
      });
    })()
  );
});

self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  // Where the push said to go. Collapsed notifications (same tag) carry the
  // newest message's URL, which is the one the user is tapping about.
  const url = (e.notification.data && e.notification.data.url) || "/";
  e.waitUntil(
    (async () => {
      // Focus the app if it is already open anywhere, rather than piling up
      // duplicate windows — and point it at the message.
      const wins = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
      for (const c of wins) {
        if ("focus" in c) {
          await c.focus();
          // navigate() is same-origin only and can reject (it also fails on a
          // client the worker doesn't control); a focused window is still
          // better than a second one, so failure is not fatal.
          if ("navigate" in c) await c.navigate(url).catch(() => {});
          return;
        }
      }
      return self.clients.openWindow(url);
    })()
  );
});

