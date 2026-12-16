import { expect, test } from './fixtures'

test('the embedded UI excludes bucket paths from script sources', async ({ page, ui }) => {
  await page.route('**/sample-bucket/fixture.js', route => route.fulfill({
    contentType: 'application/javascript',
    body: 'document.title = "unexpected bucket script"'
  }))
  await page.goto(ui())
  await expect(page.getByRole('main')).toBeVisible()
  const directive = await page.evaluate(() => new Promise<string>((resolve) => {
    document.addEventListener('securitypolicyviolation', (event) => {
      if (event.blockedURI.endsWith('/sample-bucket/fixture.js')) resolve(event.effectiveDirective)
    })
    const script = document.createElement('script')
    script.src = '/sample-bucket/fixture.js'
    script.onload = () => resolve('loaded')
    document.head.append(script)
  }))
  expect(directive).toMatch(/^script-src/)
  await expect(page).not.toHaveTitle('unexpected bucket script')
})
