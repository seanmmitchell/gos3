import { defineConfig, devices } from '@playwright/test'
import { mockOrigin, mockServer } from './test/e2e/mock-server'

function device(name: string) {
  const descriptor = devices[name]
  if (!descriptor) throw new Error(`Unknown Playwright device: ${name}`)
  return descriptor
}

const pixel = device('Pixel 7')
// Concurrent Firefox launches on Windows can race session-store initialization
// when Playwright closes the first tab (Browser.removeBrowserContext).
const firefoxWorkers = process.platform === 'win32' ? 1 : undefined

export default defineConfig({
  testDir: 'test/e2e',
  testMatch: ['**/e2e/smoke.spec.ts', '**/e2e/servers.spec.ts', '**/e2e/browser.spec.ts', '**/e2e/profile.matrix.ts'],
  reporter: process.env.CI ? 'line' : 'list',
  use: { baseURL: mockOrigin, trace: 'retain-on-failure' },
  webServer: mockServer,
  projects: [
    { name: 'desktop-chrome', use: { ...device('Desktop Chrome'), channel: 'chrome' } },
    { name: 'desktop-firefox', workers: firefoxWorkers, use: device('Desktop Firefox') },
    { name: 'macos-safari', use: device('Desktop Safari') },
    { name: 'mobile-chrome', use: { ...pixel, channel: 'chrome' } },
    {
      // Firefox supports touch and viewport sizing but not Playwright's isMobile option.
      name: 'mobile-firefox',
      workers: firefoxWorkers,
      use: {
        ...device('Desktop Firefox'),
        viewport: pixel.viewport,
        contextOptions: { screen: { width: 412, height: 915 } },
        deviceScaleFactor: pixel.deviceScaleFactor,
        hasTouch: true
      }
    },
    { name: 'iphone-safari', use: device('iPhone 13') },
    { name: 'ipad-safari', use: device('iPad (gen 7)') }
  ]
})
