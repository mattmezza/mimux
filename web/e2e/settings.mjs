// SPDX-License-Identifier: AGPL-3.0-only
import { expect } from '@playwright/test'

async function testPresentation(page, { button, delay, save }) {
  const viewport = page.viewportSize()
  const themeBefore = await page.evaluate(() => localStorage.getItem('mimux.theme'))
  const canvasColors = new Set()
  const about = page.getByRole('dialog', { name: 'About mimux', exact: true })
  const saveFooter = page.locator('footer').filter({ has: button('Save settings') })

  try {
    for (const [theme, value] of [['dark', '6'], ['light', '7']]) {
      await page.setViewportSize(viewport)
      await page.evaluate(theme => window.setTheme(theme), theme)
      await expect(page.locator('html')).toHaveAttribute('data-theme', theme)
      await button('About').click()
      await expect(about).toBeVisible()

      await page.setViewportSize({ width: 320, height: 680 })
      await expect(about).toBeInViewport({ ratio: 1 })
      const { scrollWidth, clientWidth } = await about.evaluate(node => ({
        scrollWidth: node.scrollWidth, clientWidth: node.clientWidth,
      }))
      expect(scrollWidth).toBeLessThanOrEqual(clientWidth)
      await expect(about.locator('header img')).toBeVisible()
      await expect(about.getByText('Matteo Merola', { exact: true })).toBeVisible()
      await expect(about.getByTitle('Release notes')).toHaveAttribute('href', /\/releases\/tag\/.+/)
      await expect(about.getByRole('heading', { name: 'Licence', exact: true })).toBeVisible()
      for (const [name, href] of [
        ['github.com/mattmezza/mimux', 'https://github.com/mattmezza/mimux'],
        ['AGPL-3.0', 'https://github.com/mattmezza/mimux/blob/main/LICENSE'],
        ['mimux Pro', 'https://mimux.dev/pricing/'],
        ['Licensing details', 'https://github.com/mattmezza/mimux/blob/main/LICENSING.md'],
        ['mimux.dev', 'https://mimux.dev'],
        ['Docs', 'https://docs.mimux.dev'],
        ['Legal', 'https://mimux.dev/legal/'],
        ['Privacy', 'https://mimux.dev/privacy/'],
      ]) {
        await expect(about.getByRole('link', { name, exact: true })).toHaveAttribute('href', href)
      }
      await about.getByRole('button', { name: 'Close', exact: true }).click()
      await expect(about).toHaveCount(0)

      await expect(saveFooter).toBeInViewport({ ratio: 1 })
      const colors = await saveFooter.evaluate(footer => {
        let surface = footer
        while (surface && getComputedStyle(surface).backgroundColor === 'rgba(0, 0, 0, 0)') {
          surface = surface.parentElement
        }
        return {
          footer: surface ? getComputedStyle(surface).backgroundColor : 'transparent',
          canvas: getComputedStyle(document.body).backgroundColor,
        }
      })
      expect(colors.footer).toBe(colors.canvas)
      canvasColors.add(colors.canvas)
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320)
      await delay.fill(value)
      await save()
      await page.reload()
      await expect(delay).toHaveValue(value)
    }
    expect(canvasColors.size).toBe(2)
  } finally {
    await page.setViewportSize(viewport)
    await page.evaluate(theme => {
      if (theme === null) localStorage.removeItem('mimux.theme')
      window.setTheme(theme)
    }, themeBefore)
  }
}

export async function testSettings(page) {
  const section = (name) => page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name, exact: true })
  const button = (name) => page.getByRole('button', { name, exact: true })
  const choice = (name) => page.getByRole('combobox', { name, exact: true })
  const field = (name) => page.locator('[name="' + name + '"]')
  const save = async () => {
    const [response] = await Promise.all([
      page.waitForResponse((response) =>
        new URL(response.url()).pathname === '/settings' && response.request().method() === 'POST'),
      button('Save settings').click(),
    ])
    expect(response.status()).toBe(204)
  }

  await page.goto('/settings/reading')
  const delay = page.getByLabel('Mark as read after (seconds)', { exact: true })
  await expect(delay).toBeVisible()
  await testPresentation(page, { button, delay, save })

  await section('Composing').click()
  const formatting = choice('Editor format')
  await expect(formatting).toHaveValue('html')
  await formatting.selectOption('markdown')
  await save()
  await section('Reading').click()
  await expect(delay).toHaveValue('7')
  await section('Composing').click()
  await expect(formatting).toHaveValue('markdown')

  await section('Accounts').click()
  await expect(page.getByRole('heading', { name: 'Mail accounts', exact: true })).toBeVisible()
  await button('Edit').click()
  await expect(field('name')).toHaveValue('Personal')
  await expect(field('oauth2_client_secret')).toHaveValue('')
  await expect(page.locator('body')).not.toContainText('private-client-secret')
  await button('Cancel').click()

  await page.goto('/filters')
  await page.getByRole('link', { name: 'New rule', exact: true }).click()
  await page.getByLabel('Rule name', { exact: true }).fill('Browser filter')
  await choice('Account').selectOption('Personal')
  await choice('Field for condition 1').selectOption('subject')
  await page.getByLabel('Value for condition 1', { exact: true }).fill('Browser test')
  await choice('Type for action 1').selectOption('star')
  await button('Save rule').click()
  const rule = page.locator('article').filter({ has: page.getByRole('heading', { name: 'Browser filter', exact: true }) })
  await expect(rule).toContainText('Subject contains "Browser test"')
  await expect(rule).toContainText('Star')

  await rule.getByRole('link', { name: 'Test', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Dry run', exact: true })).toBeVisible()
  await expect(page.getByText('1 of 1 recent inbox messages matched.', { exact: true })).toBeVisible()
  await page.getByRole('link', { name: 'Cancel', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Dry run', exact: true })).toBeHidden()
  await rule.getByRole('button', { name: 'Disable', exact: true }).click()
  await expect(rule.getByRole('button', { name: 'Enable', exact: true })).toBeVisible()
  await rule.getByRole('button', { name: 'Delete', exact: true }).click()
  await expect(rule).toHaveCount(0)
}
