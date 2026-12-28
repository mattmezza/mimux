// SPDX-License-Identifier: AGPL-3.0-only
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {runInNewContext} from 'node:vm'

const src = readFileSync(new URL('../sw.js',import.meta.url),'utf8')
const origin = 'https://mail.example.test'
const asset = '/assets/Mail-test.js'
const startup = ['/app-shell','/assets/main-test.js']

function worker(previous = []) {
  const events = {}, names = new Set(previous), writes = []
  let skipped = false, claimed = false
  const cache = {
    addAll: async requests => writes.push(...requests.map(r => r.url)),
    put: async request => writes.push(request.url),
    match: async path => path === '/app-shell' ? 'public shell' : undefined,
  }
  const caches = {
    keys: async () => [...names],
    delete: async key => names.delete(key),
    open: async key => {names.add(key); return cache}
  }
  const self = {
    location:{origin},
    clients:{claim:async () => {claimed=true}},
    skipWaiting:async () => {skipped=true},
    addEventListener:(name, callback) => events[name] = callback
  }
  class LocalRequest extends Request {
    constructor(url,options) {super(new URL(url,origin),options)}
  }
  const fetch = async req => {
    if (req.mode === 'navigate') throw new Error('offline')
    return new Response('asset',{headers:{'cache-control':'public, immutable'}})
  }
  runInNewContext(src.replace('__VERSION__','new'), {
    self, caches, fetch, Request:LocalRequest, URL, __PRECACHE__:startup, __ASSETS__:[...startup.slice(1), asset]
  })
  function dispatch(type, data={}) {
    let result
    const capture = promise => {result=promise}
    events[type]({...data,waitUntil:capture,respondWith:capture})
    return result
  }
  return {dispatch,writes,names,skipped:()=>skipped,claimed:()=>claimed}
}

test('updates wait for user approval, remove only superseded application caches and claim the page', async () => {
  const sw = worker(['mimux-old','another-app'])
  await sw.dispatch('install')
  assert.deepEqual(sw.writes,startup.map(path => origin+path))
  assert.equal(sw.skipped(),false)
  assert.ok(sw.names.has('mimux-old'))
  await sw.dispatch('message',{data:'activate'})
  assert.equal(sw.skipped(),true)
  await sw.dispatch('activate')
  assert.equal(sw.claimed(),true)
  assert.deepEqual([...sw.names],['another-app','mimux-new'])
})

test('the first SPA install retires legacy private caches immediately',async () => {
  const sw = worker(['mimux-v8'])
  await sw.dispatch('install')
  assert.ok(sw.skipped())
  await sw.dispatch('activate')
  assert.deepEqual([...sw.names],['mimux-new'])
})

test('only allowlisted static assets enter the cache, navigation falls back to the public shell', async () => {
  const sw = worker()
  for (const path of ['/app','/events','/login','/','/calendar','/people','/compose','/messages/1/body','/assets/unlisted.js',asset+'?q=x']) {
    assert.equal(sw.dispatch('fetch',{request:new Request(origin+path)}),undefined)
  }
  for (const opts of [{method:'POST'},{headers:{Range:'bytes=0-256'}}]) {
    assert.equal(sw.dispatch('fetch',{request:new Request(origin+asset,opts)}),undefined)
  }
  assert.equal(sw.dispatch('fetch',{request:new Request('https://other.example.test'+asset)}),undefined)
  const offline = await sw.dispatch('fetch',{request:{url:origin+'/people/12',mode:'navigate',method:'GET'}})
  assert.equal(offline,'public shell')
  await sw.dispatch('fetch',{request:new Request(origin+asset)})
  assert.deepEqual(sw.writes,[origin+asset])
})
