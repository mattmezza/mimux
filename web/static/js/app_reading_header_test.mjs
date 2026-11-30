// SPDX-License-Identifier: AGPL-3.0-only
import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";
import vm from "node:vm";

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
const start = app.indexOf("let hdrLastY =");
const end = app.indexOf("// --- thread view:", start);

function readingPane() {
  const pane = {
    firstElementChild: { style: { marginBottom: "-100px" } },
    classList: new Set(["hdr-away"]),
  };
  pane.classList.contains = pane.classList.has;
  pane.classList.toggle = (cls, enabled) => enabled ? pane.classList.add(cls) : pane.classList.delete(cls);
  const listeners = {};
  const frame = {
    closest: () => pane,
    contentDocument: { addEventListener: (type, callback) => { listeners[type] = callback; } },
  };
  const context = { document: { addEventListener() {} }, performance, frame };
  vm.runInNewContext(`${app.slice(start, end)}; watchBodyScroll(frame);`, context);
  return { pane, listeners };
}

test("an upward wheel gesture reveals the reading header without a scroll event", () => {
  const { pane, listeners } = readingPane();
  listeners.wheel({ deltaY: -30, deltaX: 0, ctrlKey: true });
  listeners.wheel({ deltaY: -5, deltaX: 30 });
  listeners.wheel({ deltaY: 30, deltaX: 0 });
  assert(pane.classList.has("hdr-away"));
  listeners.wheel({ deltaY: -30, deltaX: 0 });
  assert(!pane.classList.has("hdr-away"));
  assert.equal(pane.firstElementChild.style.marginBottom, "");
});

test("a downward finger swipe reveals the reading header without a scroll event", () => {
  const { pane, listeners } = readingPane();
  listeners.touchstart({ touches: [{ clientX: 15, clientY: 100 }] });
  listeners.touchmove({ touches: [{ clientX: 15, clientY: 104 }] });
  assert(pane.classList.has("hdr-away"));
  listeners.touchmove({ touches: [{ clientX: 18, clientY: 132 }] });
  assert(!pane.classList.has("hdr-away"));
});
