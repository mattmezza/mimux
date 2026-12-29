// SPDX-License-Identifier: AGPL-3.0-only
import {expect} from '@playwright/test'

export async function testSendButton(page) {
  const composer = page.getByRole('dialog',{name:'Compose message'})
  const button = name => composer.getByRole('button',{name, exact:true})
  const options = button('Send options')
  const send = button('Send')
  const instant = composer.getByRole('menuitem',{name:'Send now'})
  const viewport = page.viewportSize()
  await page.goto('/settings/composing')
  await page.getByLabel('Undo send delay').selectOption('10')
  const [saved] = await Promise.all([
    page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/settings')),
    page.getByRole('button',{name:'Save settings'}).click(),
  ])
  expect(saved.ok()).toBe(true)
  await page.setViewportSize({width:320,height:640})
  await page.goto('/compose')
  await expect(send).toHaveAttribute('title', /10 seconds/)
  const footer = await composer.locator('footer').boundingBox()
  const caret = await options.boundingBox()
  const primary = await send.boundingBox()
  expect(footer.x + footer.width - caret.x - caret.width).toBeLessThan(20)
  expect(primary.x + primary.width).toBeCloseTo(caret.x, 0)
  expect(primary.height).toBeGreaterThanOrEqual(44)
  await options.press('ArrowDown')
  await expect(instant).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(options).toBeFocused()
  await expect(instant).toBeHidden()
  await options.click()
  await composer.getByRole('menuitem',{name:'Schedule send'}).click()
  await expect(composer.getByLabel('Send at')).toBeFocused()
  await button('Cancel schedule').click()
  await composer.locator('[name=to]').fill('someone@example.test')
  const subject = composer.locator('[name=subject]')
  await subject.fill('Undo this message')
  const [response] = await Promise.all([
    page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/compose')),
    send.click(),
  ])
  const queued = await response.json()
  expect(queued.OutboxID).toBeGreaterThan(0)
  expect(queued.Scheduled).toBe(false)
  expect(Date.parse(queued.SendAt) - Date.now()).toBeGreaterThan(7000)
  await page.getByRole('button',{name:'Undo', exact:true}).click()
  await expect(subject).toHaveValue('Undo this message')

  // Verify immediate delivery without calling any SMTP server.
  const immediate = async route => route.fulfill({status:204})
  await page.route('**/compose', immediate)
  try {
    await subject.fill('See attached')
    await options.click()
    await expect(instant).toBeInViewport({ratio:1})
    await instant.click()
    const [request] = await Promise.all([
      page.waitForRequest(r => r.method() === 'POST' && r.url().endsWith('/compose')),
      button('Send anyway').click(),
    ])
    expect(request.postData()).toContain('name="send_mode"\r\n\r\nnow\r\n')
    await expect(composer).toHaveCount(0)
    await expect(page.getByRole('button',{name:'Undo',exact:true})).toBeHidden()
  } finally {
    await page.unroute('**/compose', immediate)
    await page.setViewportSize(viewport)
  }
}
