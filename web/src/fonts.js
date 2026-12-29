// SPDX-License-Identifier: AGPL-3.0-only
import inter from '@fontsource-variable/inter/files/inter-latin-wght-normal.woff2?url'
import jetBrainsMono from '@fontsource-variable/jetbrains-mono/files/jetbrains-mono-latin-wght-normal.woff2?url'
import geist from '@fontsource-variable/geist/files/geist-latin-wght-normal.woff2?url'
import geistMono from '@fontsource-variable/geist-mono/files/geist-mono-latin-wght-normal.woff2?url'

const families = {
  inter: [
    ['Inter Variable', inter, '100 900'],
    ['JetBrains Mono Variable', jetBrainsMono, '100 800'],
  ],
  geist: [
    ['Geist Variable', geist, '100 900'],
    ['Geist Mono Variable', geistMono, '100 900'],
  ],
}

export function registerAppFonts() {
  if (!window.FontFace || !document.fonts) return
  const root = document.documentElement
  let selected
  let active = []

  function apply() {
    const family = root.dataset.fontFamily === 'geist' ? 'geist' : 'inter'
    if (family === selected) return
    for (const face of active) document.fonts.delete(face)
    // URL imports emit hashed assets. Registering just the selected pair lets
    // the browser fetch each face when text actually needs it.
    active = families[family].map(([name, url, weight]) =>
      new FontFace(name, `url("${url}") format("woff2")`, { weight, display: 'swap' }))
    for (const face of active) document.fonts.add(face)
    selected = family
  }

  apply()
  new MutationObserver(apply).observe(root, { attributeFilter: ['data-font-family'] })
}
