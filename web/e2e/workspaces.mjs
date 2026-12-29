// SPDX-License-Identifier: AGPL-3.0-only
import { expect } from '@playwright/test'

async function testCalendarDisplay(page, launch) {
  const dialog = page.getByRole('dialog', { name: 'Calendar display', exact: true })
  const button = name => dialog.getByRole('button', { name, exact: true })
  const choice = name => dialog.getByRole('combobox', { name, exact: true })
  const density = choice('Time grid density')
  const weekStart = choice('Start week on')
  const weekNumbers = dialog.getByRole('switch', { name: 'Week numbers', exact: true })
  const primary = choice('Primary time zone')
  const additional = choice('Additional time zone')
  const add = button('Add time zone')
  const remove = dialog.getByRole('button', { name: /^Remove time zone\b/ })
  const apply = button('Apply display')
  const cancel = button('Cancel')

  async function chooseZone(field, label, query, id) {
    const before = await field.boundingBox()
    await field.fill(query)
    const suggestions = dialog.getByRole('listbox', { name: label + ' suggestions', exact: true })
    await expect(suggestions.getByRole('option').first()).toHaveText(id.replaceAll('_', ' '))
    await expect(suggestions.getByRole('option').first()).toBeInViewport({ ratio: 1 })
    expect((await field.boundingBox()).y).toBeCloseTo(before.y, 0)
    await field.press('ArrowDown')
    await expect(suggestions.getByRole('option', { selected: true })).toHaveCount(1)
    await field.press('Enter')
    await expect(field).toHaveValue(id)
  }

  async function expectSavedDisplay() {
    await expect(density).toHaveValue('15')
    await expect(weekStart).toHaveValue('sunday')
    await expect(weekNumbers).toBeChecked()
    await expect(primary).toHaveValue('Europe/Zurich')
    await expect(additional).toHaveValue('America/New_York')
  }

  await launch.click()
  await expect(dialog.getByRole('heading', { name: 'Calendar display', exact: true })).toBeVisible()
  await expect(dialog.getByText('Desktop', { exact: true })).toBeVisible()
  await expect(density.locator('option')).toHaveText(['5 minutes', '10 minutes', '15 minutes', '30 minutes', '1 hour', '2 hours'])
  await expect(weekStart.locator('option')).toHaveText(['Monday', 'Sunday'])
  const bounds = await dialog.boundingBox()
  const footer = await dialog.locator('footer').boundingBox()
  expect(Math.abs(bounds.y + bounds.height - footer.y - footer.height)).toBeLessThanOrEqual(4)

  await density.selectOption('15')
  await weekStart.selectOption('sunday')
  await weekNumbers.click()
  await chooseZone(primary, 'Primary time zone', 'Zurich', 'Europe/Zurich')
  await add.click()
  await expect(additional).toBeFocused()
  await chooseZone(additional, 'Additional time zone', 'New York', 'America/New_York')
  for (const count of [2, 3]) {
    await add.click()
    await expect(additional.last()).toBeFocused()
    await expect(additional).toHaveCount(count)
  }
  await expect(add).toBeHidden()
  await remove.last().click()
  await remove.last().click()
  await expect(additional).toHaveCount(1)

  const [saved] = await Promise.all([
    page.waitForResponse(response => response.request().method() === 'POST' &&
      new URL(response.url()).pathname === '/calendar/display'),
    apply.click(),
  ])
  expect(saved.ok()).toBe(true)
  await expect(dialog).toHaveCount(0)
  await page.goto('/calendar')
  await launch.click()
  await expectSavedDisplay()

  await weekStart.selectOption('monday')
  await button('Remove time zone America/New_York').click()
  await cancel.click()
  await expect(dialog).toHaveCount(0)
  await launch.click()
  await expectSavedDisplay()
  await cancel.click()

  const viewport = page.viewportSize()
  try {
    await page.setViewportSize({ width: 320, height: 568 })
    await page.goto('/calendar')
    await launch.click()
    await expect(dialog.getByText('Mobile', { exact: true })).toBeVisible()
    await expect(dialog).toBeInViewport({ ratio: 1 })
    expect(await dialog.evaluate(node => node.scrollWidth - node.clientWidth)).toBeLessThanOrEqual(0)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320)
    await add.click()
    await expect(additional.last()).toBeFocused()
    await additional.last().fill('Tokyo')
    const tokyo = dialog.getByRole('option', { name: 'Asia/Tokyo', exact: true })
    await expect(tokyo).toBeInViewport({ ratio: 1 })
    await tokyo.click()
    await expect(additional.last()).toHaveValue('Asia/Tokyo')
    await expect(apply).toBeInViewport({ ratio: 1 })
    await expect(cancel).toBeInViewport({ ratio: 1 })
    await cancel.click()
    await expect(dialog).toHaveCount(0)
  } finally {
    await page.setViewportSize(viewport)
  }
}

async function testCalendarScrolling(page) {
  const scroller = page.locator('[data-calendar-scroll]')
  const periods = scroller.locator('[data-calendar-period]')
  const date = '2027-01-20'
  const layouts = [
    ['day', '2027-01-21', 1],
    ['3-day', '2027-01-23', 3],
    ['weekend', '2027-01-27', 2],
    ['workweek', '2027-01-27', 5],
    ['week', '2027-01-27', 7],
    ['month', '2027-02-20'],
    ['year', '2028-01-20'],
    ['agenda', '2027-02-19'],
  ]
  for (const [view, nextDate, columns] of layouts) {
    await page.goto(`/calendar?date=${date}&view=${view}`)
    await expect(periods).toHaveCount(3)
    const target = periods.last()
    const path = await target.getAttribute('data-calendar-period')
    expect(new URL(path, page.url()).searchParams.get('date')).toBe(nextDate)
    if (columns) {
      await expect(target.locator('[data-calendar-slot="time"]')).toHaveCount(columns)
      await expect(target).toHaveAttribute('inert', '')
    } else await expect(target.locator('.calendar-range-heading')).toBeAttached()

    const original = await scroller.evaluate(node => ({ top: node.scrollTop, history: history.length }))
    const distance = await target.evaluate((node, horizontal) => {
      const area = node.closest('[data-calendar-scroll]').getBoundingClientRect()
      const box = node.getBoundingClientRect()
      return horizontal ? box.left - area.left : box.top - area.top
    }, Boolean(columns))
    expect(distance).toBeGreaterThan(0)
    const box = await scroller.boundingBox()
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
    await page.mouse.wheel(columns ? distance : 0, columns ? 0 : distance)
    await expect(page).toHaveURL(new URL(path, page.url()).href)
    await expect(periods).toHaveCount(3)
    expect(await page.evaluate(() => history.length)).toBe(original.history)
    if (columns) expect(await scroller.evaluate(node => node.scrollTop)).toBeCloseTo(original.top, 0)
  }

  const previous = await page.getByRole('link', { name: 'Previous 30 days', exact: true }).getAttribute('href')
  const afterScroll = page.url()
  await page.getByRole('link', { name: 'Previous 30 days', exact: true }).click()
  await expect(page).toHaveURL(new URL(previous, afterScroll).href)
  await page.goBack()
  await expect(page).toHaveURL(afterScroll)

  const viewport = page.viewportSize()
  const touch = await page.context().newCDPSession(page)
  try {
    await touch.send('Emulation.setTouchEmulationEnabled', { enabled: true, maxTouchPoints: 1 })
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto(`/calendar?date=${date}&view=day`)
    await expect(periods).toHaveCount(3)
    const next = await periods.last().getAttribute('data-calendar-period')
    const box = await scroller.boundingBox()
    const y = Math.round(box.y + box.height * .6)
    const right = Math.round(box.x + box.width - 14)
    const left = Math.round(box.x + 14)
    await touch.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x: right, y }] })
    for (let step = 1; step <= 8; step++) {
      const x = Math.round(right + (left - right) * step / 8)
      await touch.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x, y }] })
    }
    await touch.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] })
    await expect(page).toHaveURL(new URL(next, page.url()).href)
    await expect(periods).toHaveCount(3)
    const target = periods.nth(1)
    await expect(target).toHaveAttribute('data-calendar-period', next)
    const firstAllDay = target.getByRole('link', { name: /^New all-day event on/ }).first()
    await firstAllDay.click()
    await expect(page.getByRole('dialog')).toBeVisible()
    await expect(page.locator('dialog input[name="start_date"]')).toHaveValue('2027-01-21')
    await page.keyboard.press('Escape')
    await expect(page).toHaveURL(new URL(next, page.url()).href)
  } finally {
    await touch.send('Emulation.setTouchEmulationEnabled', { enabled: false })
    await touch.detach()
    await page.setViewportSize(viewport)
  }
}

export async function testWorkspaces(page) {
  const footer = page.getByRole('contentinfo')
  const navigation = page.getByRole('navigation', { name: 'Workspaces' })
  const calendarSync = footer.getByRole('region', { name: 'Calendar sync status' })
  const peopleSync = footer.getByRole('region', { name: 'People sync status' })
  const mailSync = footer.getByRole('button', { name: /^(Accounts|Account details)/ })
  const calendarDrawer = page.getByRole('complementary', { name: 'Calendars', exact: true })
  const toggleCalendarDrawer = page.getByRole('button', { name: 'Toggle calendar list', exact: true })

  async function checkIcon(button, symbol) {
    const use = button.locator('svg use')
    await expect(use).toHaveAttribute('href', new RegExp(`#${symbol}$`))
    await expect.poll(() => use.evaluate(node => node.getBBox().width)).toBeGreaterThan(0)
  }

  async function checkSync(panel, workspace, connection, collection) {
    const trigger = panel.getByRole('button', { name: new RegExp(`^Sync details for ${connection},`) })
    const [response] = await Promise.all([
      page.waitForResponse(response => response.request().method() === 'GET' &&
        new URL(response.url()).pathname.startsWith(`/${workspace.toLowerCase()}/sync/account/`)),
      trigger.press('Enter'),
    ])
    expect(response.ok()).toBe(true)
    const dialog = page.getByRole('dialog', { name: `${workspace} sync`, exact: true })
    await expect(dialog.getByRole('heading', { name: collection, level: 4, exact: true })).toBeVisible()
    await expect(dialog.getByRole('button', { name: 'Sync now', exact: true })).toBeEnabled()
    await page.keyboard.press('Escape')
    await expect(dialog).toHaveCount(0)
  }

  await expect(calendarDrawer).toBeVisible()
  await toggleCalendarDrawer.click()
  await expect(calendarDrawer).toBeHidden()
  await expect(mailSync).toHaveCount(0)
  await checkSync(calendarSync, 'Calendar', 'Test calendar', 'Test calendar')
  const display = page.getByRole('button', { name: 'Calendar display', exact: true })
  await checkIcon(display, 'adjustments-horizontal')
  await toggleCalendarDrawer.click()
  await testCalendarDisplay(page, display)
  await testCalendarScrolling(page)

  await page.getByRole('link', { name: /^(Review|View) invitations$/ }).click()
  const invitationTabs = page.getByRole('navigation', { name: 'Invitation status' }).getByRole('link')
  await expect(invitationTabs).toHaveCount(3)
  for (const width of [1280, 320]) {
    const viewport = page.viewportSize()
    await page.setViewportSize({ width, height: viewport.height })
    const tabs = await invitationTabs.evaluateAll(nodes => nodes.map(node => node.getBoundingClientRect().toJSON()))
    expect(tabs).toHaveLength(3)
    expect(Math.max(...tabs.map(tab => tab.width)) - Math.min(...tabs.map(tab => tab.width))).toBeLessThan(1)
    expect(new Set(tabs.map(tab => tab.y)).size).toBe(1)
    await page.setViewportSize(viewport)
  }
  await page.getByRole('link', { name: 'Responded', exact: true }).click()
  await expect(page.getByText('No responses yet', { exact: true })).toBeVisible()

  await navigation.getByRole('link', { name: 'People', exact: true }).click()
  await expect(calendarSync).toHaveCount(0)
  await expect(mailSync).toHaveCount(0)
  await checkSync(peopleSync, 'People', 'Test CardDAV', 'Test address book')
  await page.getByRole('link', { name: /Browser Person/ }).click()
  await checkIcon(page.getByRole('button', { name: 'Copy person@example.test', exact: true }), 'document-duplicate')

  const desktopViewport = page.viewportSize()
  await page.setViewportSize({ width: 390, height: 844 })
  try {
    await expect(peopleSync).toBeHidden()
    await page.getByRole('link', { name: 'Back to People', exact: true }).click()
    await page.getByRole('button', { name: 'Address books', exact: true }).click()
    const drawer = page.getByRole('complementary', { name: 'Address books', exact: true })
    await checkSync(drawer, 'People', 'Test CardDAV', 'Test address book')
  } finally {
    await page.setViewportSize(desktopViewport)
  }

  await navigation.getByRole('link', { name: /^Mail/ }).click()
  await expect(peopleSync).toHaveCount(0)
  await expect(mailSync).toBeVisible()
}
