// SPDX-License-Identifier: AGPL-3.0-only
// One transport for all workspaces. Keep CSRF tokens in memory only.
let csrf = ''
export const setCSRF = value => { csrf = value }
export const emit = (name, detail) => window.dispatchEvent(new CustomEvent('mimux:' + name, {detail}))
export const compose = (path = '/compose') => emit('compose', path)
export const toast = (message, action, duration) => emit('toast', {message, action, duration})
export const reloadApp = () => emit('reload')

export async function api(path, init = {}) {
  const url = new URL(path, location.href)
  if (url.origin !== location.origin) throw new Error('Expected a local application URL')
  const headers = new Headers(init.headers)
  headers.set('Accept', 'application/json')
  if (csrf && init.method && init.method !== 'GET') headers.set('X-CSRF-Token', csrf)
  const response = await fetch(url, {...init, headers, mode:'same-origin', cache:'no-store'})
  const text = await response.text()
  const data = text && response.headers.get('content-type')?.includes('application/json') ? JSON.parse(text) : text || null
  if (response.status === 401 && data?.Redirect) {
    const next = location.pathname + location.search
    location.replace(data.Redirect + (data.Redirect === '/login' && next !== '/' ? '?next=' + encodeURIComponent(next) : ''))
  }
  if (!response.ok) {
    const message = data?.Error || data?.error || (typeof data === 'string' && data.trim()) || response.statusText
    throw Object.assign(new Error(message || 'Request failed'), {status: response.status, data})
  }
  return data
}

export function post(url, fields = {}, init = {}) {
  let body = fields instanceof HTMLFormElement ? new FormData(fields) : fields
  if (!(body instanceof FormData || body instanceof URLSearchParams)) {
    body = new URLSearchParams()
    for (const [k,v] of Object.entries(fields)) {
      for (const item of Array.isArray(v) ? v : [v]) if (item != null) body.append(k, item)
    }
  }
  return api(url, {...init, method: 'POST', body})
}

export function navigate(path, replace = false) {
  const url = new URL(path, location.href)
  if (url.origin !== location.origin) return
  if (url.pathname === '/compose') return compose(url.pathname + url.search)
  if (url.pathname === '/settings') url.pathname = '/settings/appearance'
  history[replace ? 'replaceState' : 'pushState']({}, '', url)
  emit('route')
}

export function followLink(e) {
  const a = e.target.closest?.('a[href]')
  if (!a || e.defaultPrevented || e.button || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey ||
      a.hasAttribute('download') || a.hasAttribute('data-native') || a.target || a.origin !== location.origin ||
      a.getAttribute('href').startsWith('#') || a.closest('[contenteditable]')) return
  if (!/^\/(?:u|f\/\d+|t\/\d+|messages\/\d+|compose|search|drafts|outgoing|filters\/?|settings(?:\/[a-z-]+|\/webhooks\/\d+\/deliveries)?|people(?:\/(?:new|import|\d+(?:\/(?:edit|delete))?))?|calendar(?:\/invitations|\/events\/(?:new|\d+(?:\/(?:edit|actions|remove))?))?|messages\/\d+\/invite\/activity)?$/.test(a.pathname) ||
      ['/settings/export','/settings/contacts'].includes(a.pathname)) return
  e.preventDefault()
  navigate(a.href)
}
