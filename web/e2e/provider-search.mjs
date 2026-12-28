// SPDX-License-Identifier: AGPL-3.0-only
import {expect} from '@playwright/test'

// Use deterministic provider frames without contacting external mail servers.
export async function testProviderSearch(page) {
  const button = page.getByRole('button', {name:'Search on provider servers'})
  const panel = page.getByRole('region', {name:'Provider search'})
  const id = await page.locator('[data-row-key]').first().getAttribute('data-row-key')
  const rows = [id, '99999'].map((ID, index) => ({
    ID, Date:'2026-01-03T10:00:00Z', Account:'Personal', FromName:'Alice', Initials:'A',
    Subject: index ? 'Extra provider result' : 'Duplicate local message',
  }))
  const frame = (type, account, data) => page.evaluate(({type, account, data, request_id}) =>
    window.dispatchEvent(new CustomEvent('mimux:search-' + type, {detail:JSON.stringify({request_id, account, ...data})})),
    {type, account, data, request_id:requestID})
  // The actual loopback fixture has no running mail workers. It must
  // finish as unavailable rather than cache a successful empty search.
  await button.click()
  await expect(panel).toContainText('Search incomplete')
  const headers = {'Cache-Control':'private, no-store'}
  let requestID, respond
  const gate = new Promise(resolve => { respond = resolve })
  const routeSearch = async route => {
    const params = new URLSearchParams(route.request().postData())
    if (requestID) return route.fulfill({headers, json:{Cached:true, Rows:rows}})
    requestID = params.get('request_id')
    await gate
    await route.fulfill({headers, json:{RequestID:requestID, Accounts:['Personal', 'Work']}})
  }
  await page.route('**/search/server', routeSearch)
  try {
    await button.click()
    await expect.poll(() => !!requestID).toBe(true)
    await expect(panel).toContainText('Connecting to providers')
    await frame('started', 'Personal', {processed:0, total:3})
    await frame('results', 'Personal', {processed:1, total:3, rows})
    await expect(panel).toContainText('1/3 folders')
    await frame('done', 'Personal', {count:2})
    respond()
    await expect(panel).toContainText('1 of 2 accounts checked')
    await frame('progress', 'Work', {processed:4, total:6})
    await expect(panel).toContainText('4/6 folders')
    const bar = page.getByRole('progressbar', {name:'Accounts checked'})
    expect(await bar.evaluate(node => node.position)).toBeCloseTo((1 + 4/6) / 2)
    await frame('done', 'Work', {count:0, incomplete:true})
    await expect(panel).toContainText('Search incomplete')
    await expect(panel).toContainText('2 matches')
    await expect(page.getByText('Extra provider result')).toHaveCount(1)
    await expect(page.getByText('Duplicate local message')).toHaveCount(0)
    await button.click()
    await expect(panel).toContainText('Cached provider results')
    await expect(panel).toContainText('1 additional message')
    await expect(panel.getByRole('progressbar')).toHaveCount(0)
  } finally {
    respond()
    await page.unroute('**/search/server', routeSearch)
  }
}
