// SPDX-License-Identifier: AGPL-3.0-only
import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";
import vm from "node:vm";

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
const start = app.indexOf('// htmx snapshots the current page');
const end = app.indexOf('// The reading pane\'s header', start);

function restore(search, paneContent) {
  let restored;
  let closes = 0;
  const pane = { querySelector: (selector) => selector === "#reading-pane-empty" && paneContent === "empty" ? {} : null };
  vm.runInNewContext(app.slice(start, end), {
    document: {
      addEventListener: (name, fn) => { if (name === "htmx:historyRestore") restored = fn; },
      getElementById: (id) => id === "reading-pane" ? pane : null,
    },
    location: { search },
    URLSearchParams,
    closeReadingPane: () => { closes++; },
  });
  restored();
  return closes;
}

test("Back to the list clears a reading skeleton restored from htmx history", () => {
  assert.equal(restore("?f=1", "skeleton"), 1);
  assert.equal(restore("?q=hello", "message"), 1);
  assert.equal(restore("?f=1", "empty"), 0);
});

test("restoring a detail URL keeps its reading pane", () => {
  assert.equal(restore("?t=42&src=inbox", "message"), 0);
  assert.equal(restore("?q=hello&m=42", "message"), 0);
});

test("Back restores the previous Mail scroll without overwriting it on popstate", () => {
  const start = app.indexOf("// --- preserve the Mail list's scroll");
  const end = app.indexOf("// --- Hover-prefetch", start);
  const handlers = new Map();
  const list = { scrollTop: 4200 };
  const location = { href: "http://localhost/" };
  vm.runInNewContext(app.slice(start, end), {
    document: {
      addEventListener: (name, handler) => handlers.set(name, handler),
      getElementById: (id) => id === "mail-list-scroll" ? list : null,
    },
    location, URL,
    requestAnimationFrame: (callback) => callback(),
  });
  const save = handlers.get("htmx:beforeHistorySave");
  const restoreScroll = handlers.get("htmx:historyRestore");
  const jump = "/?f=u&date=2026-08-20";
  save({ detail: { path: "/" } });
  list.scrollTop = 52;
  // During popstate, the old DOM is still at 52 but the address bar is at /.
  save({ detail: { path: jump } });
  restoreScroll({ detail: { path: "/" } });
  assert.equal(list.scrollTop, 4200);
  restoreScroll({ detail: { path: jump } });
  assert.equal(list.scrollTop, 52);
});
