const port = Number(process.env.E2E_PORT || 4173)
export const mockOrigin = `http://127.0.0.1:${port}`

export const mockServer = {
  command: process.env.E2E_SKIP_UI_BUILD === '1'
    ? 'node test/e2e/serve.mjs'
    : 'pnpm exec nuxt generate && node test/e2e/serve.mjs',
  url: `${mockOrigin}/_gos3/ui/`,
  reuseExistingServer: !process.env.CI,
  timeout: 180_000,
  env: { E2E_PORT: String(port), NUXT_APP_BASE_URL: '/_gos3/ui/', NUXT_PUBLIC_EMBEDDED: 'true' }
}
