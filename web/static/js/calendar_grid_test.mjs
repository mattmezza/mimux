// SPDX-License-Identifier: AGPL-3.0-only
import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";
import vm from "node:vm";

const grid = await readFile(new URL("./calendar_grid.js", import.meta.url), "utf8");

test("the calendar clock marks ended events even in views without a time grid", () => {
  let now = Date.parse("2026-03-29T21:59:59Z");
  let tick;
  const root = new EventTarget();
  const makeEvent = (endsAt) => {
    const attributes = new Set();
    return {
      dataset: { calendarEndsAt: String(Date.parse(endsAt)) },
      toggleAttribute: (name, enabled) => enabled ? attributes.add(name) : attributes.delete(name),
      hasAttribute: (name) => attributes.has(name),
    };
  };
  const allDay = makeEvent("2026-03-29T22:00:00Z");
  const ongoing = makeEvent("2026-03-29T22:30:00Z");
  root.querySelector = () => null;
  root.querySelectorAll = (selector) => selector === "[data-calendar-ends-at]" ? [allDay, ongoing] : [];
  const document = Object.assign(new EventTarget(), { querySelector: () => root });
  vm.runInNewContext(grid, {
    document,
    window: new EventTarget(),
    Date: class extends Date { constructor() { super(now); } },
    setInterval: (callback) => { tick = callback; },
  });

  tick();
  assert(!allDay.hasAttribute("data-calendar-past"));
  now += 1000;
  tick();
  assert(allDay.hasAttribute("data-calendar-past"));
  assert(!ongoing.hasAttribute("data-calendar-past"));
});
