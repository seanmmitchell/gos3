import { defineConfig, devices } from '@playwright/test'
import { mockOrigin, mockServer } from './test/e2e/mock-server'

const pixel = devices['Pixel 7']

export default defineConfig({
  testDir: 'test/e2e',
  testMatch: ['**/e2e/smoke.spec.ts', '**/e2e/servers.spec.ts'],
  reporter: process.env.CI ? 'line' : 'list',
  use: { baseURL: mockOrigin, trace: 'retain-on-failure' },
  webServer: mockServer,
  projects: [
    { name: 'desktop-chrome', use: { ...devices['Desktop Chrome'], channel: 'chrome' } },
    { name: 'desktop-firefox', use: devices['Desktop Firefox'] },
    { name: 'macos-safari', use: devices['Desktop Safari'] },
    { name: 'mobile-chrome', use: { ...pixel, channel: 'chrome' } },
    {
      // Firefox supports touch and viewport sizing but not Playwright's isMobile option.
      name: 'mobile-firefox',
      use: {
        ...devices['Desktop Firefox'],
        viewport: pixel.viewport,
        screen: pixel.screen,
        deviceScaleFactor: pixel.deviceScaleFactor,
        hasTouch: true
      }
    },
    { name: 'iphone-safari', use: devices['iPhone 13'] },
    { name: 'ipad-safari', use: devices['iPad (gen 7)'] }
  ]
})
