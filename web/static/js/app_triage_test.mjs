// SPDX-License-Identifier: AGPL-3.0-only
import assert from 'node:assert/strict';
import test from 'node:test';
import vm from 'node:vm';
import { readFile } from 'node:fs/promises';

const app = await readFile(new URL('./app.js', import.meta.url), 'utf8');
const source = app.slice(app.indexOf('// Keep local intent'), app.indexOf('// Rows remain in the DOM'));

function deferred() {
  let resolve, reject;
  const promise = new Promise((a, b) => { resolve = a; reject = b; });
  return { promise, resolve, reject };
}
function harness(thread = false) {
  const handlers = new Map(), calls = [], updates = [], toasts = [];
  const pane = { current: null };
  const parent = { id: 'msg-1', dataset: { members: '1 2', unreadMembers: '1 2' } };
  const rows = new Map(['1', '2', '3'].map(id => [id, { hasAttribute: () => true }]));
  const context = {
    Map, WeakMap, Set, Promise,
    document: {
      addEventListener(name, fn) { handlers.set(name, fn); },
      querySelectorAll() { return thread ? [parent] : []; },
      getElementById(id) { return id === "message-detail" ? pane.current : null; },
      body: { classList: { remove() {} }, dispatchEvent() {} },
    },
    window: {}, activeFilter: () => 'unread',
    rowsFor: id => rows.has(id) ? [rows.get(id)] : [],
    postMarkRead(id, read, wholeThread) {
      const done = deferred(); calls.push({ id, read, wholeThread, ...done }); return done.promise;
    },
    toast: (message, opts) => toasts.push({ message, opts }),
    refreshUnreadCounts() {}, mimuxSyncing: false, smAwaitList: false,
  };
  const sandbox = { ...context, record: (id, read) => updates.push([id, read]) };
  vm.runInNewContext(source + `
    applyReadState = record;
    applyPaneReadState = (_pane, id, read) => record(id, read);
    updateReadEmptyState = () => {};
    globalThis.api = {markRead, readChanges, readQueues, readingRequests, watchBulkRead, updateBatchRead, reconcileReaderReadStates};`, sandbox);
  return { ...sandbox.api, calls, updates, toasts, handlers, parent, pane };
}
const tick = async () => { for (let i = 0; i < 10; i++) await Promise.resolve(); };

test('different messages update immediately and persist concurrently', async () => {
  const h = harness();
  const a = h.markRead('1', true, false), b = h.markRead('3', true, false);
  assert.deepEqual(h.updates, [['1', true], ['3', true]]);
  await tick();
  assert.equal(h.calls.length, 2);
  h.calls.forEach(c => c.resolve()); await Promise.all([a, b]);
});

test('Undo updates immediately but persists after the original write', async () => {
  const h = harness();
  const a = h.markRead('1', true, false, true);
  h.toasts[0].opts.onUndo();
  assert.deepEqual(h.updates, [['1', true], ['1', false]]);
  await tick(); assert.equal(h.calls.length, 1);
  h.calls[0].resolve(); await a; await tick();
  assert.equal(h.calls[1].read, false);
  h.calls[1].resolve(); await tick();
});

test('a failed older request cannot undo newer intent; two failures restore the baseline', async () => {
  const h = harness();
  const a = h.markRead('1', true, false), b = h.markRead('1', false, false);
  await tick(); h.calls[0].reject(new Error('offline')); await a; await tick();
  assert.deepEqual(h.updates, [['1', true], ['1', false]]);
  h.calls[1].reject(new Error('offline')); await b;
  assert.deepEqual(h.updates.at(-1), ['1', false]);
  assert.equal(h.readChanges.size, 0);
});

test('a late bulk response preserves a newer single-message read action', async () => {
  const h = harness();
  const watched = h.watchBulkRead(['1', '2']);
  const single = h.markRead('1', false, false);
  await tick();
  h.calls[0].resolve();
  await single;
  h.readChanges.delete('1'); // A fresh list already retired the local override.
  h.updateBatchRead(['1', '2'], true, watched.pending, {1: {key: 'a', revision: 1}, 2: {key: 'b', revision: 1}});
  watched.done();
  assert.deepEqual(h.updates, [['1', false], ['2', true]]);
});

test('a reader opened after a bulk edit keeps its newer auto-read state', () => {
  const h = harness();
  const watched = h.watchBulkRead(['1', '2']);
  h.pane.current = { dataset: { messageId: '1', messageKey: 'a', readRevision: '3' } };
  h.updateBatchRead(['1', '2'], false, watched.pending, {1: {key: 'a', revision: 2}, 2: {key: 'b', revision: 1}});
  watched.done();
  assert.deepEqual(h.updates, [['2', false]]);
});

test('a newer reader response replaces an older batch override before a list swap', () => {
  const h = harness();
  const watched = h.watchBulkRead(['1']);
  h.updateBatchRead(['1'], false, watched.pending, {1: {key: 'a', revision: 2}});
  watched.done();
  h.pane.current = { dataset: { messageId: '1', messageKey: 'a', readRevision: '3', isRead: '1' } };
  h.reconcileReaderReadStates(h.pane.current);
  h.handlers.get('htmx:afterSwap')({ target: { id: 'sub-4', closest: () => true } });
  assert.deepEqual(h.updates, [['1', false], ['1', true], ['1', true]]);
  assert.equal(h.readChanges.get('1').revision, 3);
});

test('a reader ignores a bulk override for a previous message with the same ID', () => {
  const h = harness();
  const watched = h.watchBulkRead(['1']);
  h.updateBatchRead(['1'], false, watched.pending, {1: {key: 'a', revision: 4}});
  watched.done();
  h.pane.current = { dataset: { messageId: '1', messageKey: 'b', readRevision: '1', isRead: '1' } };
  h.reconcileReaderReadStates(h.pane.current);
  assert.deepEqual(h.updates, [['1', false]]);
  assert.equal(h.pane.current.dataset.readRevision, '1');
});

test('a reader left open on an old message does not block updates for its replacement', () => {
  const h = harness();
  h.pane.current = { dataset: { messageId: '1', messageKey: 'a', readRevision: '4' } };
  const watched = h.watchBulkRead(['1']);
  h.updateBatchRead(['1'], true, watched.pending, {1: {key: 'b', revision: 1}});
  watched.done();
  assert.deepEqual(h.updates, [['1', true]]);
  assert.equal(h.readChanges.get('1').key, 'b');
  assert.equal(h.pane.current.dataset.readRevision, '4');
});

test('a full list refresh retires the list override while an older reader keeps its own copy', () => {
  let endReaderRequest;
  const readerXHR = { addEventListener(name, listener) { if (name === 'loadend') endReaderRequest = listener; } };
  const h = harness(), listXHR = {};
  const before = h.handlers.get('htmx:beforeRequest');
  const afterSwap = h.handlers.get('htmx:afterSwap');
  const target = { id: 'message-list', closest: () => true };
  h.handlers.get('htmx:beforeSend')({ detail: { xhr: readerXHR, target: { id: 'reading-pane' }, requestConfig: { verb: 'get' } } });
  const watched = h.watchBulkRead(['1']);
  h.updateBatchRead(['1'], false, watched.pending, {1: {key: 'a', revision: 2}});
  watched.done();
  before({ detail: { xhr: listXHR } });
  afterSwap({ target, detail: { xhr: listXHR } });
  assert.equal(h.readChanges.size, 0);
  const stale = { dataset: { messageId: '1', messageKey: 'a', readRevision: '1', isRead: '1' } };
  h.reconcileReaderReadStates(stale, h.readingRequests.get(readerXHR));
  assert.equal(stale.dataset.readRevision, 2);
  assert.deepEqual(h.updates.at(-1), ['1', false]);
  endReaderRequest();
  assert.equal(h.readingRequests.size, 0);
});

test('messages created before the upgrade keep separate reader overrides', () => {
  const h = harness();
  const xhr = { addEventListener() {} };
  h.handlers.get('htmx:beforeSend')({ detail: { xhr, target: { id: 'reading-pane' }, requestConfig: { verb: 'get' } } });
  const watched = h.watchBulkRead(['1']);
  h.updateBatchRead(['1'], false, watched.pending, {1: {key: '', revision: 2}});
  watched.done();
  const unrelated = { dataset: { messageId: '2', messageKey: '', readRevision: '0', isRead: '1' } };
  h.reconcileReaderReadStates(unrelated, h.readingRequests.get(xhr));
  assert.equal(unrelated.dataset.readRevision, '0');
  assert.deepEqual(h.updates, [['1', false]]);
});

test('holding a triage shortcut after a completed batch leaves the next row alone', () => {
  const start = app.indexOf('const bulkShortcutKeys');
  const end = app.indexOf('const actionKeymap', start);
  let selected = true, singleDeletes = 0;
  const sandbox = {
    window: { mailBulk: { runAction: () => selected } },
    moveSelected: () => { singleDeletes++; },
  };
  vm.runInNewContext(app.slice(start, end) + '; globalThis.shortcut = runTriageShortcut;', sandbox);
  const key = { code: 'KeyD', key: 'd', repeat: false };
  sandbox.shortcut(key, 'delete', 'Deleted');
  selected = false;
  sandbox.shortcut({ ...key, repeat: true }, 'delete', 'Deleted');
  assert.equal(singleDeletes, 0);
  sandbox.shortcut(key, 'delete', 'Deleted');
  assert.equal(singleDeletes, 1);
});

test('thread Undo restores only messages that were unread', async () => {
  const h = harness(true); h.parent.dataset.unreadMembers = '2';
  const a = h.markRead('1', true, true, true);
  h.toasts[0].opts.onUndo();
  assert.deepEqual(h.updates, [['1', true], ['2', true], ['2', false]]);
  await tick(); assert.equal(h.calls.length, 1);
  h.calls[0].resolve(); await a; await tick();
  assert.equal(h.calls[1].id, '2'); assert.equal(h.calls[1].wholeThread, false);
  h.calls[1].resolve(); await tick();
});

test('stale background list responses are discarded while navigation is allowed', async () => {
  const h = harness(), xhr = {};
  h.handlers.get('htmx:beforeRequest')({ detail: { xhr } });
  const action = h.markRead('1', true, false);
  const event = { target: { id: 'message-list' }, detail: { xhr, shouldSwap: true, requestConfig: { elt: { id: 'message-list' } } } };
  h.handlers.get('htmx:beforeSwap')(event); assert.equal(event.detail.shouldSwap, false);
  event.detail.shouldSwap = true; event.detail.requestConfig.elt.id = 'folder-link';
  h.handlers.get('htmx:beforeSwap')(event); assert.equal(event.detail.shouldSwap, true);
  await tick(); h.calls[0].resolve(); await action;
});

test('pending local state is reapplied after a list response and retires only on a fresh response', async () => {
  const h = harness(), pendingXHR = {};
  const action = h.markRead('1', true, false);
  h.handlers.get('htmx:beforeRequest')({ detail: { xhr: pendingXHR } });
  const target = { id: 'message-list', closest: () => true };
  h.handlers.get('htmx:afterSwap')({ target, detail: { xhr: pendingXHR } });
  assert.deepEqual(h.updates.at(-1), ['1', true]); assert.equal(h.readChanges.size, 1);
  await tick(); h.calls[0].resolve(); await action;
  const xhr = {};
  h.handlers.get('htmx:beforeRequest')({ detail: { xhr } });
  h.handlers.get('htmx:afterSwap')({ target, detail: { xhr } });
  assert.equal(h.readChanges.size, 0);
  const event = { target, detail: { xhr: pendingXHR, shouldSwap: true, requestConfig: { elt: target } } };
  h.handlers.get('htmx:beforeSwap')(event); assert.equal(event.detail.shouldSwap, false);
});

test('gestures on expanded messages use the message ID and do not mark the whole thread', () => {
  const start = app.indexOf('function toggleRowRead(');
  const end = app.indexOf('// --- row gestures', start);
  const calls = [];
  const sandbox = { window: { htmx: {} }, markReadTimer: null, markReadByUser: (...args) => calls.push(args) };
  vm.runInNewContext(app.slice(start, end) + '; globalThis.toggle = toggleRowRead;', sandbox);
  sandbox.toggle({ id: 'msg-s42', dataset: { mid: '42' }, hasAttribute: () => true });
  assert.deepEqual(calls, [['42', true, false, true]]);
});

test('manual marking closes only the open message or its conversation when enabled', () => {
  const start = app.indexOf('function markReadByUser(');
  const end = app.indexOf('// Rows remain in the DOM', start);
  let enabled = false, closes = 0;
  const result = {};
  const pane = {
    dataset: { messageId: '2' },
    closest: () => enabled,
    querySelectorAll: () => [{ dataset: { msgId: '2' } }],
  };
  const sandbox = {
    document: { getElementById: id => id === 'message-detail' ? pane : { dataset: { members: '1 2' } } },
    markRead: () => result,
    closeReadingPane: () => { closes++; },
  };
  vm.runInNewContext(app.slice(start, end) + '; globalThis.mark = markReadByUser;', sandbox);
  assert.equal(sandbox.mark('2', true, false), result);
  enabled = true;
  sandbox.mark('3', true, false);
  sandbox.mark('2', false, false);
  assert.equal(closes, 0);
  sandbox.mark('2', true, false);
  sandbox.mark('1', true, true);
  assert.equal(closes, 2);
  pane.dataset.threadSeedId = '1';
  sandbox.mark('1', true, false);
  assert.equal(closes, 2);
  sandbox.mark('2', true, false);
  sandbox.mark('1', true, true);
  assert.equal(closes, 4);
});

test('delete shortcut on an open conversation moves the thread and offers one undo', async () => {
  const start = app.indexOf('function moveSelected(');
  const end = app.indexOf('// Fade + slide a row out', start);
  const calls = [];
  const row = { dataset: { members: '1' } };
  let undo;
  const sandbox = {
    window: {}, URLSearchParams, Event,
    selectedRow: () => row, currentId: () => '1',
    document: {
      getElementById: () => ({ dataset: { threadSeedId: '1' } }),
      body: { dispatchEvent: (event) => calls.push(event.type) },
    },
    postAction: async (path, opts) => {
      calls.push(opts ? [path, opts.body.toString()] : path);
      return { json: async () => ({ ids: ['1', '2'], undo_token: 'abc' }) };
    },
    closeReadingPane: () => calls.push('close'),
    removeRowAnimated: (removed) => calls.push(removed),
    toast: (_label, opts) => { undo = opts?.onUndo; },
  };
  vm.runInNewContext(app.slice(start, end) + '; globalThis.move = moveSelected;', sandbox);
  sandbox.move('delete', 'Deleted');
  await tick();
  assert.deepEqual(calls, ['/t/1/delete', 'close', row]);
  undo();
  await tick();
  assert.deepEqual(calls.slice(3), [
    ['/messages/undo-moves', 'undo_token=abc&id=1&id=2'],
    'mimux:refresh',
  ]);
});

test('a targeted event for the latest member preserves other unread messages in a collapsed thread', () => {
  const start = app.indexOf('function applyReadState('), end = app.indexOf('function markRead(', start);
  const parent = { dataset: { members: '1 2', unreadMembers: '1 2' } };
  const states = [];
  const sandbox = {
    document: { querySelectorAll: () => [parent], getElementById: () => null },
    mailBulk: { represents: (_row, id, key) => ({1: 'a', 2: 'b'})[id] === key, queueSync() {} },
    rowsFor: () => [],
    setRowRead: () => states.push('read'), setRowUnread: () => states.push('unread'),
    updateReadEmptyState() {},
  };
  vm.runInNewContext(app.slice(start, end) + '; globalThis.apply = applyReadState;', sandbox);
  sandbox.apply('2', true, 'replaced-message');
  assert.equal(parent.dataset.unreadMembers, '1 2');
  assert.deepEqual(states, []);
  sandbox.apply('2', true, 'b');
  assert.equal(parent.dataset.unreadMembers, '1');
  assert.deepEqual(states, ['unread']);
  sandbox.apply('1', true, 'a');
  assert.deepEqual(states, ['unread', 'read']);
  sandbox.apply('2', false, 'b');
  assert.equal(parent.dataset.unreadMembers, '2');
  assert.deepEqual(states, ['unread', 'read', 'unread']);
});
