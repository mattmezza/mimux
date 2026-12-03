// SPDX-License-Identifier: AGPL-3.0-only
import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";
import vm from "node:vm";

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
const start = app.indexOf("function rowsFor(");
const end = app.indexOf("// Flip one thread-detail", start);

function classes(initial = []) {
  const values = new Set(initial);
  return {
    add: (...names) => names.forEach((name) => values.add(name)),
    remove: (...names) => names.forEach((name) => values.delete(name)),
    contains: (name) => values.has(name),
  };
}

function messageRow(id, { unread = true, sub = false, thread = false } = {}) {
  const attrs = new Set(unread ? ["data-unread"] : []);
  if (sub) attrs.add("data-mid");
  const toggle = thread ? {
    firstElementChild: { classList: classes(["rotate-90"]) },
    setAttribute(name, value) { this[name] = value; },
  } : null;
  const row = {
    id,
    classList: classes(),
    hasAttribute: (name) => attrs.has(name),
    setAttribute: (name) => attrs.add(name),
    removeAttribute: (name) => attrs.delete(name),
    querySelector(selector) {
      if (selector === ".thread-toggle") return toggle;
      return null;
    },
    closest: () => null,
  };
  return row;
}

function harness() {
  const parent = messageRow("msg-2", { thread: true });
  const first = messageRow("msg-s1", { sub: true });
  const latest = messageRow("msg-s2", { sub: true });
  const box = {
    id: "sub-2",
    classList: classes(),
    querySelector: (selector) => selector === "li[data-mid][data-unread]"
      ? [first, latest].find((row) => row.hasAttribute("data-unread")) || null : null,
    querySelectorAll: (selector) => selector === "li[data-mid]" ? [first, latest] : [],
  };
  first.closest = latest.closest = () => box;
  const nodes = { "msg-2": parent, "msg-s1": first, "msg-s2": latest, "sub-2": box };
  const context = {
    window: {},
    document: { getElementById: (id) => nodes[id] || null },
    activeFilter: () => "unread",
    setTimeout: (fn) => fn(),
  };
  vm.runInNewContext(`${app.slice(start, end)}; globalThis.read = markRowRead; globalThis.unread = markRowUnread;`, context);
  return { context, parent, first, latest, box };
}

test("reading the latest expanded message keeps an unread thread expanded", () => {
  const h = harness();
  h.context.read("2");
  assert.equal(h.latest.hasAttribute("data-unread"), false);
  assert.equal(h.first.hasAttribute("data-unread"), true);
  assert.equal(h.parent.hasAttribute("data-unread"), true);
  assert.equal(h.box.classList.contains("hidden"), false);
});

test("a whole-thread change updates loaded children and collapses the thread", () => {
  const h = harness();
  h.context.read("2", true);
  assert.equal(h.first.hasAttribute("data-unread"), false);
  assert.equal(h.latest.hasAttribute("data-unread"), false);
  assert.equal(h.parent.hasAttribute("data-unread"), false);
  assert.equal(h.box.classList.contains("hidden"), true);
});

test("unread counts update all badges and ignore an older response", async () => {
  const total = { textContent: 1, hidden: false };
  const inbox = { dataset: { unreadFolder: "10" }, textContent: 1, hidden: false };
  const archive = { dataset: { unreadFolder: "20" }, textContent: 0, hidden: true };
  const requests = [];
  const context = {
    document: {
      title: "(1) All inboxes — mimux",
      querySelector: (selector) => selector === "[data-unread-inbox]" ? total : null,
      querySelectorAll: () => [inbox, archive],
    },
    fetch: () => new Promise((resolve) => requests.push(resolve)),
    setFavicon: () => {},
    setAppBadgeCount: () => {},
  };
  const refresh = app.slice(app.indexOf("let unreadRequest"), app.indexOf('document.addEventListener("DOMContentLoaded", () => { updateViewTitle()'));
  vm.runInNewContext(refresh, context);
  const respond = (index, counts) => requests[index]({ ok: true, json: async () => counts });

  const older = context.refreshUnreadCounts();
  const newer = context.refreshUnreadCounts();
  respond(1, { inbox: 0, folders: { 10: 0, 20: 1 } });
  await newer;
  respond(0, { inbox: 1, folders: { 10: 1, 20: 0 } });
  await older;

  assert.equal(total.hidden, true);
  assert.equal(inbox.hidden, true);
  assert.equal(archive.hidden, false);
  assert.equal(archive.textContent, 1);
  assert.equal(context.document.title, "All inboxes — mimux");

  const restored = context.refreshUnreadCounts();
  respond(2, { inbox: 1, folders: { 10: 1, 20: 1 } });
  await restored;
  assert.equal(total.hidden, false);
  assert.equal(total.textContent, 1);
  assert.equal(total.title, "1 unread across all accounts");
  assert.equal(inbox.hidden, false);
  assert.equal(context.document.title, "(1) All inboxes — mimux");
});
