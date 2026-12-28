// SPDX-License-Identifier: AGPL-3.0-only
import {test} from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync, readdirSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
import {join} from 'node:path'
import {actionIcons} from '../src/mail/state.js'
import {statusIcons} from '../src/calendar/calendar.js'

test('workspace icons resolve to symbols in the bundled sprite', () => {
  const sprite = readFileSync(new URL('../static/icons/heroicons.svg', import.meta.url), 'utf8')
  const symbols = new Set([...sprite.matchAll(/<symbol id="([^"]+)"/g)].map(match => match[1]))
  const root = fileURLToPath(new URL('../src/', import.meta.url))
  for (const file of readdirSync(root, {recursive:true})) {
    if (!file.endsWith('.svelte')) continue
    const source = readFileSync(join(root, file), 'utf8')
    for (const [, name] of source.matchAll(/<(?:Icon\s+name|EmptyState\s+icon)=["']([^"']+)["']/g)) {
      assert.ok(symbols.has(name), file + ' uses missing icon ' + name)
    }
  }
  for (const name of [...Object.values(actionIcons), ...Object.values(statusIcons)]) {
    assert.ok(symbols.has(name), 'Missing action or status icon ' + name)
  }
})
