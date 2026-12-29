// SPDX-License-Identifier: AGPL-3.0-only

const TOUCH_THRESHOLD = 85, TOUCH_SLOP = 10
const WHEEL_IDLE = 250, WHEEL_THRESHOLD = 720, WHEEL_WINDOW = 550, WHEEL_MAX_DELTA = 160

export function attachPullRefresh(node, {enabled, update, refresh}) {
  const listeners = new AbortController()
  const options = {passive: true, signal: listeners.signal}
  const atTop = () => node.scrollTop <= 0
  let touch, wheel, wheelTimer

  function clearWheel() {
    clearTimeout(wheelTimer)
    wheel = undefined
  }

  function cancelTouch() {
    if (touch) update(0)
    touch = undefined
  }

  async function trigger() {
    update(1)
    try { await refresh() }
    finally { if (!listeners.signal.aborted) update(0) }
  }

  node.addEventListener('touchstart', event => {
    cancelTouch()
    if (!enabled() || !atTop() || event.touches.length !== 1) return
    clearWheel()
    update(0)
    const finger = event.touches[0]
    touch = {id: finger.identifier, x: finger.clientX, y: finger.clientY}
  }, options)

  function pullDistance(finger) {
    const dx = Math.abs(finger.clientX - touch.x)
    const dy = finger.clientY - touch.y
    return dy < -TOUCH_SLOP || (dx > TOUCH_SLOP && dx >= dy) ? null : dy
  }

  node.addEventListener('touchmove', event => {
    if (!touch) return
    const finger = event.touches[0]
    if (!enabled() || !atTop() || event.touches.length !== 1 || finger.identifier !== touch.id) {
      cancelTouch()
      return
    }
    const distance = pullDistance(finger)
    if (distance === null) cancelTouch()
    else update(Math.max(0, Math.min(1, (distance - TOUCH_SLOP) / (TOUCH_THRESHOLD - TOUCH_SLOP))))
  }, options)

  node.addEventListener('touchend', event => {
    if (!touch) return
    const finger = event.changedTouches[0]
    const distance = finger?.identifier === touch.id ? pullDistance(finger) : null
    cancelTouch()
    if (enabled() && atTop() && distance >= TOUCH_THRESHOLD) void trigger()
  }, options)
  node.addEventListener('touchcancel', cancelTouch, options)

  // Read scrollTop before the compositor applies the first wheel delta.
  node.addEventListener('wheel', event => {
    if (touch || !enabled()) return
    const now = performance.now()
    if (!wheel || now - wheel.last >= WHEEL_IDLE) {
      wheel = {eligible: atTop(), since: now, last: now, distance: 0}
    }
    wheel.last = now
    // A scroll that starts below the top stays ineligible through its momentum.
    const mode = event.deltaMode
    const dy = event.deltaY * (mode === 1 ? 32 : mode === 2 ? node.clientHeight : 1)
    if (!atTop() || dy >= 0 || event.ctrlKey || Math.abs(event.deltaX) > Math.abs(event.deltaY)) {
      wheel.eligible = false
      wheel.distance = 0
    }
    if (wheel.eligible) {
      // Require a deliberate pull within a short window so drift cannot add up.
      if (wheel.distance < WHEEL_THRESHOLD && now - wheel.since > WHEEL_WINDOW) {
        wheel.distance = 0
        wheel.since = now
      }
      wheel.distance = Math.min(wheel.distance + Math.min(-dy, WHEEL_MAX_DELTA), WHEEL_THRESHOLD)
    }
    update(wheel.distance / WHEEL_THRESHOLD)

    clearTimeout(wheelTimer)
    wheelTimer = setTimeout(() => {
      const ready = enabled() && atTop() && wheel.distance === WHEEL_THRESHOLD
      clearWheel()
      if (ready) void trigger()
      else update(0)
    }, WHEEL_IDLE)
  }, {passive: false, signal: listeners.signal})

  return () => {
    listeners.abort()
    clearWheel()
    update(0)
  }
}
