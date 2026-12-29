<script>
  let {url, dark = false, inline = false, onbodykey = () => {}, onframescroll, translated = () => {}} = $props()
  let frame = $state()
  let pending = $state(true)
  let documentInFrame = $state.raw(null)
  let scale = 1
  let fit = 1
  let lastURL = ''
  // The server adds this class for plain text and strips it from authored HTML.
  const plainText = doc => doc?.body?.querySelector(':scope > pre.mimux-plain')
  function zoom(value) {
    const doc = frame?.contentDocument
    if (!doc?.body) return
    scale = value
    const body = doc.body
    body.style.transformOrigin = '0 0'
    body.style.transform = value === 1 ? '' : `scale(${value})`
    body.style.boxSizing = value === 1 ? '' : 'border-box'
    body.style.width = value === 1 ? '' : `${100 / value}%`
    doc.documentElement.style.height = value === 1 ? '' : `${body.getBoundingClientRect().height}px`
  }
  function fitWidth() {
    const doc = frame?.contentDocument
    if (!doc?.body || !frame.clientWidth) return
    const plain = plainText(doc)
    if (plain) plain.style.fontSize = getComputedStyle(frame).getPropertyValue('--app-plain-message-size')
    zoom(1)
    fit = Math.min(1, frame.clientWidth / doc.documentElement.scrollWidth)
    if (fit < 1) zoom(fit)
  }
  function loaded(event) {
    const doc = event.currentTarget.contentDocument
    if (!doc || doc.URL === 'about:blank') return
    documentInFrame = doc
    pending = false
    fitWidth()
    const state = doc.querySelector('[data-mimux-error]') ? 'error' : ''
    translated(state, doc.URL)
    let pinch
    const distance = touches => Math.hypot(touches[0].clientX - touches[1].clientX, touches[0].clientY - touches[1].clientY)
    const midpoint = touches => ({x: (touches[0].clientX + touches[1].clientX) / 2, y: (touches[0].clientY + touches[1].clientY) / 2})
    const clamp = value => Math.min(4, Math.max(fit, value))
    doc.addEventListener('keydown', onbodykey)
    if (onframescroll) doc.addEventListener('scroll', () => {
      if (doc.scrollingElement) onframescroll(doc.scrollingElement)
    }, {passive: true})
    doc.addEventListener('wheel', event => {
      if (!event.ctrlKey) return
      event.preventDefault()
      zoom(clamp(scale * (event.deltaY < 0 ? 1.1 : 1 / 1.1)))
    }, {passive: false})
    doc.addEventListener('touchstart', event => {
      if (event.touches.length !== 2) return
      const point = midpoint(event.touches)
      const anchor = doc.elementFromPoint(point.x, point.y) || doc.body
      const rect = anchor.getBoundingClientRect()
      pinch = {distance: distance(event.touches), scale, anchor,
        x: (point.x - rect.left) / (rect.width || 1), y: (point.y - rect.top) / (rect.height || 1)}
    }, {passive: true})
    doc.addEventListener('touchmove', event => {
      if (!pinch || event.touches.length !== 2) return
      event.preventDefault()
      zoom(clamp(pinch.scale * distance(event.touches) / pinch.distance))
      const rect = pinch.anchor.getBoundingClientRect()
      const point = midpoint(event.touches)
      doc.defaultView.scrollBy(rect.left + rect.width * pinch.x - point.x, rect.top + rect.height * pinch.y - point.y)
    }, {passive: false})
    doc.addEventListener('touchend', () => pinch = null)
    doc.addEventListener('touchcancel', () => pinch = null)
  }
  $effect(() => {
    if (!frame || url === lastURL) return
    lastURL = url
    pending = true
    frame.contentWindow?.location.replace(url)
  })
  $effect(() => { documentInFrame?.documentElement.classList.toggle('mimux-dark', dark) })
  $effect(() => {
    if (!plainText(documentInFrame)) return
    const settings = new MutationObserver(fitWidth)
    settings.observe(document.documentElement, {attributeFilter: ['data-font-size']})
    const mobile = matchMedia('(width < 48rem)')
    mobile.addEventListener('change', fitWidth)
    return () => { settings.disconnect(); mobile.removeEventListener('change', fitWidth) }
  })
  $effect(() => {
    if (!frame || !window.ResizeObserver) return
    let width = frame.clientWidth
    const observer = new ResizeObserver(() => {
      if (frame.clientWidth === width) return
      width = frame.clientWidth
      fitWidth()
    })
    observer.observe(frame)
    return () => observer.disconnect()
  })
</script>
<div class="relative w-full {inline ? 'h-96 min-h-64 overflow-hidden rounded' : 'min-h-64 flex-1'}" aria-busy={pending}>
  <iframe bind:this={frame} onload={loaded} data-mail-body sandbox="allow-popups allow-popups-to-escape-sandbox allow-same-origin" class="absolute inset-0 size-full border-0 bg-white" title="Message body"></iframe>
  {#if pending}<div class="pointer-events-none absolute inset-0 grid place-items-center bg-zinc-950 text-sm text-indigo-300" role="status"><span class="size-6 animate-spin rounded-full border-2 border-indigo-500 border-r-transparent" aria-hidden="true"></span><span class="sr-only">Loading message body…</span></div>{/if}
</div>
