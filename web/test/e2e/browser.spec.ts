// Each test gets a loopback S3 mock. Reading the HTTP stream preserves file
// uploads that WebKit omits from Playwright's intercepted request.postData().
import { once } from 'node:events'
import { readFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import { text } from 'node:stream/consumers'
import type { Page } from '@playwright/test'
import { expect, test as base } from './actions'

const CONN_ID = 'mock'

interface Obj {
  body: string
  contentType: string
  lastModified: string
}

const CORS = {
  'access-control-allow-origin': '*',
  'access-control-allow-methods': 'GET,PUT,POST,DELETE,HEAD',
  'access-control-expose-headers': 'ETag, x-amz-version-id, x-amz-delete-marker, Content-Length, Content-Type, Last-Modified'
}

const esc = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')

/** Minimal path-style S3: ListBuckets, ListObjectsV2, Head/Get/Put/Delete object, DeleteObjects, versioning, tagging. */
function mockS3() {
  const store = new Map<string, Map<string, Obj>>([
    ['photos', new Map<string, Obj>([
      ['notes.txt', { body: 'notes', contentType: 'text/plain', lastModified: '2026-01-02T00:00:00.000Z' }],
      ['readme.md', { body: '# Hello\n\nworld', contentType: 'text/markdown', lastModified: '2026-01-02T00:00:00.000Z' }],
      ['docs/', { body: '', contentType: 'application/x-directory', lastModified: '2026-01-01T00:00:00.000Z' }],
      ['docs/a.txt', { body: 'aaa', contentType: 'text/plain', lastModified: '2026-01-03T00:00:00.000Z' }],
      ['docs/b.txt', { body: 'bbbb', contentType: 'text/plain', lastModified: '2026-01-04T00:00:00.000Z' }]
    ])],
    ['empty', new Map()]
  ])
  const log: string[] = []
  const versioned = new Set<string>()
  const server = createServer(async (req, res) => {
    const url = new URL(req.url ?? '/', 'http://127.0.0.1')
    const method = req.method
    function fulfill(status: number, body = '', headers: Record<string, string> = {}) {
      res.writeHead(status, { ...CORS, 'content-type': 'application/xml', ...headers })
      res.end(body)
    }
    if (method === 'OPTIONS') {
      return fulfill(204, '', { 'access-control-allow-headers': req.headers['access-control-request-headers'] ?? '' })
    }
    const parts = url.pathname.split('/').slice(1)
    const bucket = decodeURIComponent(parts[0] ?? '')
    const key = parts.slice(1).map(decodeURIComponent).join('/')
    log.push(`${method} ${bucket}/${key}${url.search}`)

    if (bucket === '_gos3') return fulfill(404, 'not found', { 'content-type': 'text/plain' })
    if (!bucket) {
      const xml = [...store.keys()].map(b => `<Bucket><Name>${b}</Name><CreationDate>2026-01-01T00:00:00.000Z</CreationDate></Bucket>`).join('')
      return fulfill(200, `<ListAllMyBucketsResult><Owner><ID>o</ID></Owner><Buckets>${xml}</Buckets></ListAllMyBucketsResult>`)
    }
    if (!key && method === 'PUT' && !url.search) {
      if (store.has(bucket)) return fulfill(409)
      store.set(bucket, new Map())
      return fulfill(200)
    }
    const objs = store.get(bucket)
    if (!objs) return fulfill(404, `<Error><Code>NoSuchBucket</Code><Message>The specified bucket does not exist</Message></Error>`)

    if (!key) {
      if (url.searchParams.has('versioning')) {
        if (method === 'PUT') {
          if (!(await text(req)).includes('<Status>Enabled</Status>')) return fulfill(400)
          versioned.add(bucket)
          return fulfill(200)
        }
        const status = versioned.has(bucket) ? '<Status>Enabled</Status>' : ''
        return fulfill(200, `<VersioningConfiguration>${status}</VersioningConfiguration>`)
      }
      if (method === 'POST' && url.searchParams.has('delete')) {
        const body = await text(req)
        const keys = [...body.matchAll(/<Key>([^<]*)<\/Key>/g)].map(m => m[1]!.replace(/&amp;/g, '&').replace(/&lt;/g, '<').replace(/&gt;/g, '>'))
        for (const k of keys) objs.delete(k)
        return fulfill(200, `<DeleteResult>${keys.map(k => `<Deleted><Key>${esc(k)}</Key></Deleted>`).join('')}</DeleteResult>`)
      }
      if (url.searchParams.has('versions')) {
        // One version per key, plus an older version of readme.md.
        const prefix = url.searchParams.get('prefix') ?? ''
        const rows: string[] = []
        const prefixes = new Set<string>()
        for (const [k, o] of [...objs.entries()].sort(([a], [b]) => (a < b ? -1 : 1))) {
          if (!k.startsWith(prefix)) continue
          const rest = k.slice(prefix.length)
          const i = rest.indexOf('/')
          if (i >= 0) {
            prefixes.add(prefix + rest.slice(0, i + 1))
            continue
          }
          rows.push(`<Version><Key>${esc(k)}</Key><VersionId>v2-${esc(k)}</VersionId><IsLatest>true</IsLatest><LastModified>${o.lastModified}</LastModified><ETag>"e"</ETag><Size>${o.body.length}</Size></Version>`)
          if (k === 'readme.md') rows.push(`<Version><Key>${k}</Key><VersionId>v1-old</VersionId><IsLatest>false</IsLatest><LastModified>2025-12-01T00:00:00.000Z</LastModified><ETag>"e0"</ETag><Size>3</Size></Version>`)
        }
        const cp = [...prefixes].map(p => `<CommonPrefixes><Prefix>${esc(p)}</Prefix></CommonPrefixes>`).join('')
        return fulfill(200, `<ListVersionsResult><Name>${bucket}</Name><Prefix>${esc(prefix)}</Prefix><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated>${rows.join('')}${cp}</ListVersionsResult>`)
      }
      if (url.searchParams.get('list-type') === '2') {
        const prefix = url.searchParams.get('prefix') ?? ''
        const delim = url.searchParams.get('delimiter') ?? ''
        const contents: string[] = []
        const prefixes = new Set<string>()
        for (const [k, o] of [...objs.entries()].sort(([a], [b]) => (a < b ? -1 : 1))) {
          if (!k.startsWith(prefix)) continue
          const rest = k.slice(prefix.length)
          const i = delim ? rest.indexOf(delim) : -1
          if (i >= 0) prefixes.add(prefix + rest.slice(0, i + 1))
          else contents.push(`<Contents><Key>${esc(k)}</Key><LastModified>${o.lastModified}</LastModified><ETag>"etag-${esc(k)}"</ETag><Size>${o.body.length}</Size><StorageClass>STANDARD</StorageClass></Contents>`)
        }
        const cp = [...prefixes].map(p => `<CommonPrefixes><Prefix>${esc(p)}</Prefix></CommonPrefixes>`).join('')
        return fulfill(200, `<ListBucketResult><Name>${bucket}</Name><Prefix>${esc(prefix)}</Prefix><Delimiter>${delim}</Delimiter><MaxKeys>1000</MaxKeys><KeyCount>${contents.length + prefixes.size}</KeyCount><IsTruncated>false</IsTruncated>${contents.join('')}${cp}</ListBucketResult>`)
      }
      return fulfill(200, '')
    }

    if (url.searchParams.has('tagging')) return fulfill(200, '<Tagging><TagSet></TagSet></Tagging>')
    const o = objs.get(key)
    if (method === 'PUT') {
      const body = await text(req)
      objs.set(key, { body, contentType: req.headers['content-type'] ?? 'application/octet-stream', lastModified: new Date().toISOString() })
      return fulfill(200, '', { etag: `"etag-${key}"` })
    }
    if (method === 'DELETE') {
      objs.delete(key)
      return fulfill(204)
    }
    if (!o) return fulfill(404, method === 'HEAD' ? '' : '<Error><Code>NoSuchKey</Code><Message>The specified key does not exist.</Message></Error>')
    const headers = { 'content-type': o.contentType, 'etag': `"etag-${key}"`, 'last-modified': new Date(o.lastModified).toUTCString(), 'content-length': String(Buffer.byteLength(o.body)) }
    const disposition = url.searchParams.get('response-content-disposition')
    if (disposition) res.setHeader('content-disposition', disposition)
    if (method === 'HEAD') return fulfill(200, '', headers)
    return fulfill(200, o.body, headers)
  })
  return { server, store, log, versioned }
}

async function seedConnection(page: Page, endpoint: string) {
  await page.addInitScript(([id, endpoint]) => {
    localStorage.setItem('gos3.connections.v1', JSON.stringify({
      version: 1,
      activeId: id,
      dismissedPresets: [],
      connections: [{ id, name: 'Mock S3', endpoint, region: 'us-east-1', accessKeyId: 'AKMOCK', secretAccessKey: 'SECRETMOCK', kind: 's3', forcePathStyle: true, remember: true, source: 'user' }]
    }))
  }, [CONN_ID, endpoint] as const)
}

const test = base.extend<{ s3: ReturnType<typeof mockS3> }>({
  s3: [async ({ page }, use) => {
    const mock = mockS3()
    const { server } = mock
    server.listen(0, '127.0.0.1')
    await once(server, 'listening')
    try {
      const address = server.address()
      if (!address || typeof address === 'string') throw new Error('Missing S3 mock port')
      await seedConnection(page, `http://127.0.0.1:${address.port}`)
      await use(mock)
    } finally {
      server.close()
      server.closeAllConnections()
    }
  }, { auto: true }]
})

test.describe('object browser', () => {
  test('creates a bucket with versioning enabled', async ({ page, activate, s3 }) => {
    await page.goto(`/_gos3/ui/servers/${CONN_ID}/buckets`)
    await activate(page.getByRole('main').getByRole('button', { name: 'Create bucket' }).first())
    const dialog = page.getByRole('dialog', { name: 'Create bucket' })
    await dialog.getByRole('textbox', { name: /Bucket name/ }).fill('archive')
    await activate(dialog.getByRole('switch', { name: 'Versioning' }))
    await activate(dialog.getByRole('button', { name: 'Create bucket' }))
    await expect(page).toHaveURL(/\/buckets\/archive\/objects\/$/)
    await expect(page.getByText('This bucket is empty')).toBeVisible()
    expect(s3.versioned.has('archive')).toBe(true)
  })

  test('browses buckets and folders, previews and downloads an object', async ({ page, activate, hasTouch, browserName }) => {
    await page.goto(`/_gos3/ui/servers/${CONN_ID}/buckets`)
    await expect(page.getByRole('heading', { name: 'Buckets' })).toBeVisible()
    await activate(page.getByRole('link', { name: 'photos', exact: true }))
    await expect(page).toHaveURL(/\/servers\/mock\/buckets\/photos\/objects\/$/)
    await expect(page.getByRole('link', { name: 'docs/' })).toBeVisible()
    await expect(page.getByRole('link', { name: 'readme.md' })).toBeVisible()

    await activate(page.getByRole('link', { name: 'docs/' }))
    await expect(page).toHaveURL(/\/objects\/docs\/$/)
    await expect(page.getByRole('link', { name: 'a.txt' })).toBeVisible()
    // The folder placeholder object itself is not listed.
    await expect(page.getByRole('link', { name: /^docs/ })).toHaveCount(0)

    // Object details open in a slideover driven by the URL.
    await activate(page.getByRole('link', { name: 'b.txt' }))
    await expect(page).toHaveURL(/\/objects\/docs\/b\.txt$/)
    const dialog = page.getByRole('dialog')
    await expect(dialog.getByText('etag-docs/b.txt')).toBeVisible()
    await expect(dialog.getByText('text/plain')).toBeVisible()
    await activate(dialog.getByRole('tab', { name: 'Preview' }))
    await expect(dialog.getByText('bbbb')).toBeVisible()
    if (hasTouch) await dialog.getByRole('button', { name: 'Close' }).first().tap()
    else await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    await expect(page).toHaveURL(/\/objects\/docs\/$/)

    await activate(page.getByRole('link', { name: 'b.txt' }))
    const downloadButton = dialog.getByRole('button', { name: 'Download', exact: true })
    if (browserName === 'webkit' && process.platform === 'linux') {
      // Linux WebKit renders this cross-origin attachment inline without a
      // download event. Check the navigation response, distinct from Preview.
      const [response] = await Promise.all([
        page.waitForResponse(r => r.request().isNavigationRequest() && new URL(r.url()).pathname === '/photos/docs/b.txt'),
        activate(downloadButton)
      ])
      expect(response.status()).toBe(200)
      expect(response.headers()['content-disposition']).toMatch(/^attachment; filename="b\.txt"(?:;|$)/)
      expect(await response.text()).toBe('bbbb')
    } else {
      const [download] = await Promise.all([
        page.waitForEvent('download'),
        activate(downloadButton)
      ])
      expect(download.suggestedFilename()).toBe('b.txt')
      expect(await readFile(await download.path(), 'utf8')).toBe('bbbb')
    }
  })

  test('legacy bucket links redirect into the browser', async ({ page }) => {
    await page.goto(`/_gos3/ui/servers/${CONN_ID}/buckets/photos?prefix=docs%2F`)
    await expect(page).toHaveURL(/\/objects\/docs\/$/)
    await expect(page.getByRole('link', { name: 'a.txt' })).toBeVisible()
  })

  test('creates folders, uploads files and deletes a selection', async ({ page, activate, s3: { store } }) => {
    await page.goto(`/_gos3/ui/servers/${CONN_ID}/buckets/photos/objects/docs/`)
    await expect(page.getByRole('link', { name: 'a.txt' })).toBeVisible()

    await activate(page.getByRole('button', { name: 'New folder' }))
    await page.getByLabel('Folder name').fill('reports')
    await activate(page.getByRole('button', { name: 'Create folder' }))
    await expect(page.getByRole('link', { name: 'reports/' })).toBeVisible()
    expect(store.get('photos')!.has('docs/reports/')).toBe(true)

    const [chooser] = await Promise.all([
      page.waitForEvent('filechooser'),
      activate(page.getByRole('main').getByRole('button', { name: 'Upload', exact: true }))
    ])
    await chooser.setFiles({ name: 'hello.txt', mimeType: 'text/plain', buffer: Buffer.from('hi there') })
    await expect(page.getByRole('region', { name: 'Uploads' }).getByText('1 upload complete')).toBeVisible()
    await expect(page.getByRole('link', { name: 'hello.txt' })).toBeVisible()
    expect(store.get('photos')!.get('docs/hello.txt')?.body).toBe('hi there')

    await activate(page.getByRole('checkbox', { name: 'Select a.txt' }))
    await activate(page.getByRole('checkbox', { name: 'Select b.txt' }))
    await expect(page.getByText('2 selected')).toBeVisible()
    await activate(page.getByRole('region', { name: 'Selection actions' }).getByRole('button', { name: 'Delete' }))
    // An empty table during the post-delete refresh does not prove deletion.
    await Promise.all([
      page.waitForResponse(response => {
        const url = new URL(response.url())
        return response.request().method() === 'GET' && response.ok()
          && url.searchParams.get('list-type') === '2' && url.searchParams.get('prefix') === 'docs/'
      }),
      activate(page.getByRole('dialog').getByRole('button', { name: 'Delete' }))
    ])
    expect(store.get('photos')!.has('docs/a.txt')).toBe(false)
    expect(store.get('photos')!.has('docs/b.txt')).toBe(false)
    expect(store.get('photos')!.has('docs/hello.txt')).toBe(true)
    await expect(page.getByRole('link', { name: 'hello.txt' })).toBeVisible()
    await expect(page.getByRole('link', { name: 'a.txt' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'b.txt' })).toHaveCount(0)
  })

  test('selects multiple objects and lists versions', async ({ page, activate, hasTouch, s3: { log } }) => {
    await page.goto(`/_gos3/ui/servers/${CONN_ID}/buckets/photos/objects/`)
    await activate(page.getByRole('checkbox', { name: 'Select docs' }))
    const notes = page.getByRole('checkbox', { name: 'Select notes.txt' })
    const readme = page.getByRole('checkbox', { name: 'Select readme.md' })
    if (hasTouch) {
      await readme.tap()
      await expect(notes).not.toBeChecked()
      await expect(page.getByText('2 selected')).toBeVisible()
      await notes.tap()
    } else {
      await readme.click({ modifiers: ['Shift'] })
      await expect(notes).toBeChecked()
    }
    await expect(page.getByText('3 selected')).toBeVisible()
    await activate(page.getByRole('checkbox', { name: 'Select all listed items' }))
    await expect(page.getByRole('region', { name: 'Selection actions' })).toBeHidden()

    await activate(page.getByRole('switch', { name: 'Show versions' }))
    await expect(page.getByRole('checkbox', { name: 'Select readme.md version v1-old' })).toBeVisible()
    await expect(page.getByText('Latest')).toHaveCount(2)
    expect(log.some(l => l.startsWith('GET photos/?') && l.includes('versions'))).toBe(true)
  })

  test('shows an empty state and a missing-bucket error', async ({ page }) => {
    await page.goto(`/_gos3/ui/servers/${CONN_ID}/buckets/empty/objects/`)
    await expect(page.getByText('This bucket is empty')).toBeVisible()
    await page.goto(`/_gos3/ui/servers/${CONN_ID}/buckets/nope/objects/`)
    await expect(page.getByText('Bucket nope does not exist')).toBeVisible()
  })
})
