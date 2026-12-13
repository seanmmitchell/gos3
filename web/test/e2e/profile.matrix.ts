import { expect, test } from '@playwright/test'

// Independent expectations catch a mislabeled project or a fallback to desktop Chromium.
const profiles = {
  'desktop-chrome': { engine: 'chromium', viewport: [1280, 720], screen: [1920, 1080], touch: false },
  'desktop-firefox': { engine: 'firefox', viewport: [1280, 720], screen: [1920, 1080], touch: false },
  'macos-safari': { engine: 'webkit', viewport: [1280, 720], screen: [1792, 1120], touch: false },
  'mobile-chrome': { engine: 'chromium', viewport: [412, 839], screen: [412, 915], touch: true },
  'mobile-firefox': { engine: 'firefox', viewport: [412, 839], screen: [412, 915], touch: true },
  'iphone-safari': { engine: 'webkit', viewport: [390, 664], screen: [390, 844], touch: true },
  'ipad-safari': { engine: 'webkit', viewport: [810, 1080], screen: [810, 1080], touch: true }
} as const

test('uses the expected browser, viewport, screen and input mode', async ({ browser, channel, page, hasTouch, isMobile }, testInfo) => {
  const projects = testInfo.config.projects.map(project => project.name)
  expect(projects.sort()).toEqual(Object.keys(profiles).sort())
  const name = testInfo.project.name
  const { engine, viewport, screen: expectedScreen, touch } = profiles[name as keyof typeof profiles]
  expect(browser.browserType().name()).toBe(engine)
  if (engine === 'chromium') expect(channel).toBe('chrome')
  await page.goto('/_gos3/ui/servers')
  expect(await page.evaluate(() => [innerWidth, innerHeight])).toEqual(viewport)
  expect(await page.evaluate(() => [screen.width, screen.height])).toEqual(expectedScreen)
  expect(hasTouch).toBe(touch)
  expect(isMobile).toBe(touch && engine !== 'firefox')
})
