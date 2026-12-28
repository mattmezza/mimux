// SPDX-License-Identifier: AGPL-3.0-only
import { expect } from '@playwright/test'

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
  await checkIcon(page.getByRole('button', { name: 'Calendar display', exact: true }), 'adjustments-horizontal')
  await toggleCalendarDrawer.click()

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
