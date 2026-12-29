// SPDX-License-Identifier: AGPL-3.0-only
import {expect} from '@playwright/test'

export async function testMail(page) {
  const button = name => page.getByRole('button', {name, exact: true})
  const checkbox = number => page.getByRole('checkbox', {name: `Select Layout message 0${number}`, exact: true})
  const list = page.getByRole('group', {name: 'Scrollable messages'})
  const search = page.getByRole('combobox', {name: 'Search mail'})
  await page.getByRole('link', {name: 'Layout fixtures', exact: true}).click()
  await expect(checkbox(1)).toBeVisible()
  await expect(checkbox(1).locator('.row-avatar')).toBeVisible()
  const selectAll = page.getByRole('checkbox', {name: 'Select all shown messages'})
  await expect(selectAll).toHaveCount(0)

  await button('Select messages').click()
  await expect(selectAll).toBeVisible()
  await expect(checkbox(1).locator('.row-avatar')).toHaveCount(0)
  await checkbox(1).click()
  await checkbox(3).click({modifiers: ['Shift']})
  for (const i of [1, 2, 3]) await expect(checkbox(i)).toBeChecked()
  await expect(checkbox(4)).not.toBeChecked()
  await button('Clear selection').click()

  await button('Select messages').click()
  await checkbox(3).click()
  await checkbox(1).click({modifiers: ['Shift']})
  for (const i of [1, 2, 3]) await expect(checkbox(i)).toBeChecked()
  await button('Clear selection').click()

  await button('Select messages').click()
  await checkbox(1).press('Space')
  await checkbox(3).press('Shift+Space')
  for (const i of [1, 2, 3]) await expect(checkbox(i)).toBeChecked()
  await button('Clear selection').click()

  await list.focus()
  const searchPosition = await topOf(search)
  await list.evaluate(node => node.scrollTo({top: 220}))
  await expect.poll(() => topOf(search)).toBeLessThan(searchPosition - 40)
  await list.evaluate(node => node.scrollTo({top: 210}))
  await expect.poll(() => topOf(search)).toBe(searchPosition)
  await button('Go to top').click()
  await expect.poll(() => list.evaluate(node => node.scrollTop)).toBe(0)

  const older = number => list.getByText(`Layout message ${number}`, {exact: true})
  // The old unread message arrived on page one. The intervening read rows
  // must still load automatically and precede it in the date group.
  await expect(older(212)).toHaveCount(1)
  await expect(older(210)).toHaveCount(0)
  await list.evaluate(node => node.scrollTo({top: node.scrollHeight}))
  await expect(older(210)).toHaveCount(1)
  await expect(older(215)).toHaveCount(1)
  const olderOrder = await list.getByText(/^Layout message 21[0-5]$/).allTextContents()
  expect(olderOrder).toEqual(['Layout message 210', 'Layout message 211', 'Layout message 212', 'Layout message 213', 'Layout message 214', 'Layout message 215'])
  await expect(button('Load older messages')).toHaveCount(0)

  const filters = page.getByRole('group', {name: 'Quick filters'})
  await filters.getByRole('button', {name: 'Starred', exact: true}).click()
  await expect(older(214)).toBeVisible()
  await expect(older(210)).toHaveCount(0)
  const all = filters.getByRole('button', {name: 'All', exact: true})
  await expect(all.locator('svg')).toBeVisible()
  await all.click()
  await expect(checkbox(1)).toBeVisible()

  const refresh = button('Refresh now')
  const compose = button('Compose')
  expect((await refresh.boundingBox()).height).toBe((await compose.boundingBox()).height)
  await expect(refresh).toHaveCSS('border-radius', await compose.evaluate(node => getComputedStyle(node).borderRadius))
  let requests = 0
  let releaseRefresh
  const pendingRefresh = new Promise(resolve => { releaseRefresh = resolve })
  const refreshRoute = async route => {
    expect(route.request().method()).toBe('POST')
    requests++
    await pendingRefresh
    await route.fulfill({status: 204})
  }
  await page.route('**/refresh', refreshRoute)
  try {
    await refresh.click()
    await expect(refresh).toHaveAttribute('aria-busy', 'true')
    await expect(refresh.locator('svg')).toHaveClass(/animate-spin/)
    releaseRefresh()
    await expect(refresh).toHaveAttribute('aria-busy', 'false')
    await expect(refresh.locator('svg')).not.toHaveClass(/animate-spin/)

    await list.hover()
    await list.evaluate(node => node.scrollTop = 100)
    const scrollUp = async () => {
      for (let i = 0; i < 5; i++) await page.mouse.wheel(0, -160)
    }
    await scrollUp()
    await expect.poll(() => list.evaluate(node => node.scrollTop)).toBe(0)
    await page.waitForTimeout(300)
    expect(requests).toBe(1)
    await scrollUp()
    await expect(page.locator('[data-pull-refresh="ready"]')).toBeVisible()
    await expect.poll(() => requests).toBe(2)
    await expect(page.locator('[data-pull-refresh]')).toHaveCount(0)
  } finally {
    releaseRefresh()
    await page.unroute('**/refresh', refreshRoute)
  }

  const messageLink = list.locator('a[data-message-link]').filter({hasText: 'Layout message 01'})
  const messageID = await messageLink.getAttribute('data-row-key')
  const folder = new URL(page.url()).searchParams.get('f')
  await page.goto(`/messages/${messageID}?f=${folder}`)
  const header = page.locator('#message-detail > header')
  const subject = header.getByRole('heading', {name: 'Layout message 01', exact: true})
  await expect(subject).toBeVisible()
  const content = page.frameLocator('iframe[data-mail-body]')
  await expect(content.locator('body')).toContainText('Newsletter content')
  const subjectPosition = await topOf(subject)
  const frameScroll = top => page.locator('iframe[data-mail-body]').evaluate((node, top) => {
    const scroller = node.contentDocument.scrollingElement
    scroller.scrollTop = top
    return scroller.scrollTop
  }, top)
  expect(await frameScroll(320)).toBeGreaterThan(72)
  await expect.poll(() => topOf(subject)).toBeLessThan(subjectPosition - 60)
  await frameScroll(310)
  await expect.poll(() => topOf(subject)).toBe(subjectPosition)

  const trigger = header.getByRole('button', {name: 'Unsubscribe', exact: true})
  const dialog = page.getByRole('dialog', {name: 'Unsubscribe from this sender?'})
  const unsubscribePath = `**/messages/${messageID}/unsubscribe`
  let unsubscribeRequests = 0
  const unsubscribeRoute = async route => {
    expect(route.request().method()).toBe('POST')
    unsubscribeRequests++
    await route.fulfill({status: 204})
  }
  await page.route(unsubscribePath, unsubscribeRoute)
  try {
    await trigger.click()
    await expect(dialog).toContainText('This sends a request to')
    await dialog.getByRole('button', {name: 'Cancel', exact: true}).click()
    await expect(dialog).not.toBeVisible()
    expect(unsubscribeRequests).toBe(0)
    await trigger.click()
    await dialog.getByRole('button', {name: 'Unsubscribe', exact: true}).click()
    await expect(dialog).not.toBeVisible()
    await expect.poll(() => unsubscribeRequests).toBe(1)
  } finally {
    await page.unroute(unsubscribePath, unsubscribeRoute)
  }

  await testMobileSwipes(page, folder)
  await page.goto('/')
  await expect(page.getByText('Browser test', {exact: true})).toBeVisible()
}

const topOf = locator => locator.evaluate(node => node.getBoundingClientRect().top)

async function testMobileSwipes(page, folder) {
  const viewport = page.viewportSize()
  const touch = await page.context().newCDPSession(page)
  const setSwipePreferences = async route => {
    const response = await route.fetch()
    const data = await response.json()
    await route.fulfill({response, json: {...data, Prefs: {...data.Prefs, SwipeLeftAction: 'archive', SwipeRightAction: 'unread'}}})
  }
  await page.route('**/app', setSwipePreferences)
  const list = page.getByRole('group', {name: 'Scrollable messages'})
  const row = number => list.locator('[data-swipe-row]').filter({hasText: `Layout message 0${number}`})
  const action = (number, name) => row(number).getByRole('button', {name: `${name}: Layout message 0${number}`, exact: true})
  const swipe = async (target, deltas, finish = 'touchEnd', vertical = false) => {
    const box = await target.locator('[data-message-link]').boundingBox()
    const x = vertical ? box.x + box.width / 2 : deltas[0] < 0 ? box.x + box.width - 16 : box.x + 16
    const y = box.y + box.height / 2
    await touch.send('Input.dispatchTouchEvent', {type: 'touchStart', touchPoints: [{x, y}]})
    for (const delta of deltas) {
      await touch.send('Input.dispatchTouchEvent', {type: 'touchMove', touchPoints: [vertical ? {x, y: y + delta} : {x: x + delta, y}]})
    }
    await touch.send('Input.dispatchTouchEvent', {type: finish, touchPoints: []})
  }
  let refreshRequests = 0
  const refreshRoute = async route => {
    expect(route.request().method()).toBe('POST')
    refreshRequests++
    await route.fulfill({status: 204})
  }
  await page.route('**/refresh', refreshRoute)
  try {
    await page.setViewportSize({width: 390, height: 844})
    await touch.send('Emulation.setTouchEmulationEnabled', {enabled: true, maxTouchPoints: 1})
    await page.goto(`/?f=${folder}&filter=`)
    await expect(row(2)).toBeVisible()
    await swipe(row(2), [20, 70, 120], 'touchCancel', true)
    await expect(page.locator('[data-pull-refresh]')).toHaveCount(0)
    expect(refreshRequests).toBe(0)
    await swipe(row(2), [20, 70, 120], 'touchEnd', true)
    await expect.poll(() => refreshRequests).toBe(1)
    await swipe(row(2), [26, 54, 72])
    await expect(action(2, 'Mark unread')).toBeInViewport()
    await expect(row(2).locator('[aria-label="Unread"]')).toHaveCount(0)
    await action(2, 'Mark unread').click()
    await expect(row(2).locator('[aria-label="Unread"]')).toHaveCount(1)
    await expect(action(2, 'Mark read')).toHaveCount(0)

    await swipe(row(3), [-30, -55, -75])
    await expect(action(3, 'Archive')).toBeInViewport()
    await page.keyboard.press('Escape')
    await expect(action(3, 'Archive')).toHaveCount(0)
    await expect(row(3).locator('.swipe-content')).toHaveCSS('transform', 'none')
    await swipe(row(3), [-45, -140, -250, -20])
    await expect(action(3, 'Archive')).toHaveCount(0)
    await expect(row(3).locator('.swipe-content')).toHaveCSS('transform', 'none')
    await swipe(row(3), [-60, -155, -250], 'touchCancel')
    await expect(row(3).locator('.swipe-content')).toHaveCSS('transform', 'none')
    await swipe(row(3), [-60, -155, -250])
    await expect(row(3)).toHaveCount(0)
    const notice = page.locator('.notices').filter({hasText: 'Archived'})
    await expect(notice.getByRole('button', {name:'Undo', exact:true})).toBeVisible()
    expect(refreshRequests).toBe(1)
  } finally {
    await touch.send('Emulation.setTouchEmulationEnabled', {enabled: false})
    await touch.detach()
    await page.unroute('**/refresh', refreshRoute)
    await page.unroute('**/app', setSwipePreferences)
    await page.setViewportSize(viewport)
  }
}
