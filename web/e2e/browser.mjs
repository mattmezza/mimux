// SPDX-License-Identifier: AGPL-3.0-only
import {chromium, expect} from '@playwright/test'

import {testSettings} from './settings.mjs'

const baseURL = process.argv[2]
const browser = await chromium.launch({args:['--disable-gpu']})
const context = await browser.newContext({baseURL, viewport:{width:1280, height:800}})
const page = await context.newPage()
const errors = []
page.setDefaultTimeout(7500)
page.on('pageerror', err => errors.push(err.stack))
page.on('dialog', dialog => dialog.accept())
page.on('response', response => {
  const headers = response.headers()
  if (headers['content-type']?.includes('application/json') && !headers['cache-control']?.includes('no-store'))
    errors.push('Cacheable API response ' + response.url())
})
const field = name => page.locator('[name="'+name+'"]')
const button = name => page.getByRole('button',{name, exact:true}).first()
const shown = text => page.getByText(text,{exact:true}).filter({visible:true}).first().waitFor()
try {
  await page.goto('/')
  await field('username').fill('browser')
  await field('password').fill('local-test-password')
  await page.locator('form button').first().click()
  await page.getByText('Browser test',{exact:true}).first().click()
  await expect(page.frameLocator('iframe[data-mail-body]').first().locator('body')).toContainText('Private message text')
  await page.goBack()
  await button('Compose').click()
  await field('to').fill('recipient@example.org')
  await field('subject').fill('Testing recipient')
  await page.locator('#compose-wysiwyg').fill('Testing message')
  await page.locator('dialog input[type=file]').setInputFiles({name:'example.txt',mimeType:'text/plain',buffer:Buffer.from('Example')})
  await button('Save draft').click()
  await shown('Draft saved')
  await page.keyboard.press('Escape')
  await page.goto('/drafts')
  await page.getByText('Testing recipient').click()
  await expect(page.locator('#compose-wysiwyg')).toHaveText('Testing message')
  await shown('example.txt')
  await page.getByLabel('Send options').selectOption('schedule')
  await page.getByLabel('Send at').fill('2099-01-03T10:00')
  await button('Schedule').click()
  await expect(field('subject')).toHaveCount(0)
  await page.goto('/outgoing')
  await button('Edit').click()
  await expect(field('subject')).toHaveValue('Testing recipient')
  await page.keyboard.press('Escape')

  await page.goto('/people/new')
  await field('name').fill('Browser Person')
  await field('emails').fill('person@example.test')
  await button('Save contact').click()
  await shown('Browser Person')
  await page.reload()
  await shown('Browser Person')

  await page.goto('/calendar/events/new')
  await field('title').fill('Browser event')
  await button('Save event').click()
  await shown('Browser event')
  await page.reload()
  await shown('Browser event')

  await testSettings(page)
  await page.setViewportSize({width:390,height:844})
  await page.goto('/')
  await shown('Browser test')
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
  await page.waitForFunction(() => !!navigator.serviceWorker.controller)
  const paths = await page.evaluate(async () => {
    const paths = []
    for (const key of await caches.keys()) {
      for (const req of await (await caches.open(key)).keys()) paths.push(new URL(req.url).pathname)
    }
    return paths
  })
  expect(paths).toContain('/app-shell')
  expect(paths.every(path => path === '/app-shell' || path.startsWith('/assets/'))).toBe(true)
  expect(paths.some(path => path.includes('pdf'))).toBe(false)
  await context.setOffline(true)
  await page.goto('/?t=1')
  await expect(page.getByText(/Check your connection/)).toBeVisible()
  await expect(page.locator('body')).not.toContainText('Browser test')
  await context.setOffline(false)
  await shown('Browser test')
  expect(errors).toEqual([])
} catch (error) {
  console.error(page.url(), (await page.locator('body').innerText()).slice(0,1200), errors)
  throw error
} finally {
  await browser.close()
}
