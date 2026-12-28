// SPDX-License-Identifier: AGPL-3.0-only
import { expect } from '@playwright/test'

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
  await delay.fill('7')
  await save()
  await page.reload()
  await expect(delay).toHaveValue('7')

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
