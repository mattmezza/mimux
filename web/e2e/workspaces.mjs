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

  await page.getByRole('link', { name: /^(Review|View) invitations$/ }).click()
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
