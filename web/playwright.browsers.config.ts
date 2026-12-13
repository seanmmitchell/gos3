import { defineConfig, devices } from '@playwright/test'
import { mockOrigin, mockServer } from './test/e2e/mock-server'

function device(name: string) {
  const descriptor = devices[name]
  if (!descriptor) throw new Error(`Unknown Playwright device: ${name}`)
  // DeviceDescriptor omits the optional screen field from its type. Playwright
  // Test only forwards it to the browser through contextOptions.
  const { screen = descriptor.viewport, ...options } = descriptor as typeof descriptor & { screen?: typeof descriptor.viewport }
  return { ...options, contextOptions: { screen } }
}

const pixel = device('Pixel 7')
// On Windows, closing the last tab during context teardown can race Firefox's
// session store. Let Playwright close the window when it stops the browser.
const firefox = {
  ...device('Desktop Firefox'),
  launchOptions: process.platform === 'win32'
    ? { firefoxUserPrefs: { 'browser.tabs.closeWindowWithLastTab': false } }
    : undefined
}

export default defineConfig({
  testDir: 'test/e2e',
  testMatch: ['**/e2e/smoke.spec.ts', '**/e2e/servers.spec.ts', '**/e2e/browser.spec.ts', '**/e2e/profile.matrix.ts'],
  reporter: process.env.CI ? 'line' : 'list',
  use: { baseURL: mockOrigin, trace: 'retain-on-failure' },
  webServer: mockServer,
  projects: [
    { name: 'desktop-chrome', use: { ...device('Desktop Chrome'), channel: 'chrome' } },
    { name: 'desktop-firefox', use: firefox },
    { name: 'macos-safari', use: device('Desktop Safari') },
    { name: 'mobile-chrome', use: { ...pixel, channel: 'chrome' } },
    {
      // Firefox supports touch and viewport sizing but not Playwright's isMobile option.
      name: 'mobile-firefox',
      use: {
        ...firefox,
        viewport: pixel.viewport,
        contextOptions: pixel.contextOptions,
        deviceScaleFactor: pixel.deviceScaleFactor,
        hasTouch: true
      }
    },
    { name: 'iphone-safari', use: device('iPhone 13') },
    { name: 'ipad-safari', use: device('iPad (gen 7)') }
  ]
})
