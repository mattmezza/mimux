// Finalize the embedded production bundle. Only hashed, public resources may
// enter Cache Storage. Keep the offline entry independent of any session.
import { readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { createHash } from 'node:crypto'
import { gzipSync } from 'node:zlib'

const dist = new URL('./dist/', import.meta.url)
const shell = readFileSync(new URL('index.html', dist), 'utf8')
const startup = [...shell.matchAll(/(?:src|href)="(\/assets\/[^"]+)"/g)].map(m => m[1])
if (!startup.some(path => path.endsWith('.js'))) throw new Error('Missing SPA entry')
const assets = readdirSync(new URL('assets/', dist)).sort().map(name => '/assets/' + name)
const worker = readFileSync(new URL('sw.js', import.meta.url), 'utf8')
const version = createHash('sha256').update(shell).update(worker).update(JSON.stringify(assets)).digest('hex').slice(0, 20)
writeFileSync(new URL('sw.js', dist), worker
  .replace('__VERSION__', version)
  .replace('__PRECACHE__', JSON.stringify(['/app-shell', ...startup]))
  .replace('__ASSETS__', JSON.stringify(assets)))
let entryBytes = 0
for (const path of assets) {
  const file = new URL(path.slice(1), dist)
  const data = readFileSync(file)
  const compressed = gzipSync(data, { level: 9 })
  const useGzip = compressed.length + 128 < data.length
  if (useGzip) writeFileSync(new URL(file.href + '.gz'), compressed)
  if (startup.includes(path) && /\.(?:js|css)$/.test(path)) {
    entryBytes += useGzip ? compressed.length : data.length
  }
}

console.log('SPA entry JS and CSS', entryBytes, 'bytes with gzip')
if (entryBytes > 64 * 1024) throw new Error('Entry JS and CSS exceed the 64 KiB compressed budget')
