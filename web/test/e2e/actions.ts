import { test as base, type Locator } from '@playwright/test'

type Activate = (target: Locator) => Promise<void>

export const test = base.extend<{ activate: Activate }>({
  activate: async ({ hasTouch }, use) => {
    await use(target => hasTouch ? target.tap() : target.click())
  }
})

export { expect } from '@playwright/test'
