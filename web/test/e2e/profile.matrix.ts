import { expect, test } from '@playwright/test'

// Independent expectations catch a mislabeled project or a fallback to desktop Chromium.
const profiles = {
  'desktop-chrome': ['chromium', 1280, 720, false],
  'desktop-firefox': ['firefox', 1280, 720, false],
  'macos-safari': ['webkit', 1280, 720, false],
  'mobile-chrome': ['chromium', 412, 839, true],
  'mobile-firefox': ['firefox', 412, 839, true],
  'iphone-safari': ['webkit', 390, 664, true],
  'ipad-safari': ['webkit', 810, 1080, true]
} as const

test('uses the expected browser, viewport and input mode', async ({ browser, channel, page, hasTouch, isMobile }, testInfo) => {
  const projects = testInfo.config.projects.map(project => project.name)
  expect(projects.sort()).toEqual(Object.keys(profiles).sort())
  const name = testInfo.project.name
  const [engine, width, height, touch] = profiles[name as keyof typeof profiles]
  expect(browser.browserType().name()).toBe(engine)
  if (engine === 'chromium') expect(channel).toBe('chrome')
  await page.goto('/_gos3/ui/servers')
  expect(await page.evaluate(() => [innerWidth, innerHeight])).toEqual([width, height])
  expect(hasTouch).toBe(touch)
  expect(isMobile).toBe(touch && engine !== 'firefox')
  if (name === 'mobile-firefox') {
    expect(await page.evaluate(() => [screen.width, screen.height])).toEqual([412, 915])
  }
})
