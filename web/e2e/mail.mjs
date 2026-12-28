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

  await button('Select messages').click()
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

  const searchPosition = await search.evaluate(node => node.getBoundingClientRect().top)
  await list.evaluate(node => node.scrollTo({top: 220}))
  await expect(button('Go to top')).toBeVisible()
  expect(await search.evaluate(node => node.getBoundingClientRect().top)).toBe(searchPosition)
  await button('Go to top').click()
  await expect.poll(() => list.evaluate(node => node.scrollTop)).toBe(0)

  const refresh = button('Refresh now')
  let releaseRefresh
  const pendingRefresh = new Promise(resolve => { releaseRefresh = resolve })
  const refreshRoute = async route => {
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
  const subjectPosition = await subject.evaluate(node => node.getBoundingClientRect().top)
  const scrolled = await page.locator('iframe[data-mail-body]').evaluate(node => {
    const scroller = node.contentDocument.scrollingElement
    scroller.scrollTop = 320
    return new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve(scroller.scrollTop))))
  })
  expect(scrolled).toBeGreaterThan(72)
  await expect(subject).toBeVisible()
  expect(await subject.evaluate(node => node.getBoundingClientRect().top)).toBe(subjectPosition)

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

  await page.goto('/')
  await expect(page.getByText('Browser test', {exact: true})).toBeVisible()
}
