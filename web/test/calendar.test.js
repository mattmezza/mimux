// SPDX-License-Identifier: AGPL-3.0-only
import assert from "node:assert/strict";
import test from "node:test";
import { calendarGrid, gridRange } from "../src/calendar/grid.js";
import { locationLink } from "../src/calendar/calendar.js";

test("selecting a timed range snaps both directions to the full slot", () => {
  const gesture = { step: 15, kind: "time", origin: 601 };
  assert.deepEqual(gridRange(gesture, 642), { start: 600, end: 645 });
  assert.deepEqual(gridRange(gesture, 577), { start: 570, end: 615 });
});

test("dragging a timed event in the month grid preserves its time of day", () => {
  const gesture = { card: true, step: 1440, kind: "day", origin: 0, start: 630, end: 720, operation: "move" };
  assert.deepEqual(gridRange(gesture, 1440), { start: 1440, end: 2880, value: "1440" });
});

test("resizing an event rejects inverted bounds and posts a civil time", () => {
  const gesture = { card: true, step: 15, kind: "time", origin: 660, start: 600, end: 660, operation: "end" };
  assert.equal(gridRange(gesture, 590), null);
  assert.deepEqual(gridRange(gesture, 689), { start: 600, end: 690, value: "1970-01-01T11:30" });
});

test("the calendar refreshes past markers even in agenda view", async (t) => {
  t.mock.method(Date, "now", () => Date.parse("2026-03-29T22:00:00Z"));
  t.mock.method(globalThis, "setInterval", () => 1);
  t.mock.method(globalThis, "clearInterval", () => {});
  const root = new EventTarget();
  const document = new EventTarget();
  const window = new EventTarget();
  const originalDocument = globalThis.document;
  const originalWindow = globalThis.window;
  globalThis.document = document;
  globalThis.window = window;
  t.after(() => {
    globalThis.document = originalDocument;
    globalThis.window = originalWindow;
  });
  const marked = new Map();
  const event = (end) => ({
    dataset: { calendarEndsAt: Date.parse(end) },
    toggleAttribute: (name, value) => marked.set(end + ":" + name, value),
  });
  const ended = "2026-03-29T22:00:00Z";
  const ongoing = "2026-03-29T22:30:00Z";
  root.querySelectorAll = (selector) => selector === "[data-calendar-ends-at]" ? [event(ended), event(ongoing)] : [];
  const grid = calendarGrid(root, {});
  t.after(grid.destroy);
  await Promise.resolve();
  assert.equal(marked.get(ended + ":data-calendar-past"), true);
  assert.equal(marked.get(ongoing + ":data-calendar-past"), false);
});

test("location links allow HTTP(S) without embedded credentials", () => {
  assert.equal(locationLink(" https://example.test/room "), "https://example.test/room");
  for (const value of ["Room 12", "javascript:alert(1)", "https://name:password@example.test/", "mailto:user@example.test"]) {
    assert.equal(locationLink(value), "");
  }
});
