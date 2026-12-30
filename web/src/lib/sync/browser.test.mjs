import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { test } from 'node:test'

const require = createRequire(import.meta.url)
const { chromium } = require('playwright')
const ts = require('typescript')

async function setup(t) {
  const browser = await chromium.launch()
  t.after(() => browser.close())
  const page = await browser.newPage()
  const clients = process.env.CLIENTS_FILE || new URL('../backends/index.ts', import.meta.url)
  const files = {
    '/clients': clients, '/sync': new URL('./index.ts', import.meta.url),
    '/storage': new URL('./storage.ts', import.meta.url)
  }
  await page.route('**/*', route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/') return route.fulfill({ contentType: 'text/html', body:
      '<script type="importmap">{"imports":{"@tauri-apps/api/core":"/core"}}</script>' })
    if (path === '/core') return route.fulfill({ contentType: 'text/javascript',
      body: 'export const invoke = (...args) => window.__TAURI_INTERNALS__.invoke(...args)' })
    if (!files[path]) return route.abort()
    const body = ts.transpileModule(readFileSync(files[path], 'utf8'), {
      compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 }
    }).outputText
    return route.fulfill({ contentType: 'text/javascript', body })
  })

  async function start() {
    await page.goto('https://reader.invalid/')
    await page.evaluate(async () => {
      const { createBackend } = await import('/clients')
      const { createSync } = await import('/sync')
      window.pages = []
      window.calls = []
      window.client = (options = {}) => {
        const config = {
          kind: 'gleanleaf', base: '', username: 'reader', password: 'test-secret',
          transport: async (url, init) => {
            calls.push([url, init.method, init.body])
            if (!pages.length) throw new TypeError('offline')
            const entry = pages.shift()
            const reply = await (typeof entry === 'function' ? entry() : entry)
            return Response.json(reply, { status: reply.status || 200 })
          }, ...options
        }
        return createSync(createBackend(config), config)
      }
      window.cache = client()
      window.feed = { entity: 'feed', id: 1, deleted: false, value: { id: 1, title: 'Private', folder: 'a/b' } }
      window.article = id => ({ entity: 'article', id, deleted: false,
        value: { id, feed_id: 1, read: false, starred: false, content: 'Private article' } })
      window.delta = (cursor, ...changes) => ({ cursor, changes, more: false })
    })
  }

  return { page, start }
}

test('desktop sync halves oversized pages and stops at one change', async t => {
  const { page, start } = await setup(t)
  await start()
  assert.deepEqual(await page.evaluate(async () => {
    const desktop = client({ base: 'https://reader.invalid', transport: undefined })
    const content = 'x'.repeat(34000)
    window.__TAURI_INTERNALS__ = {
      async invoke(command, { url }) {
        const params = new URL(url).searchParams
        const cursor = Number(params.get('cursor'))
        const limit = Number(params.get('limit'))
        calls.push([cursor, limit])
        if (calls.length > 15) throw new Error('Unexpected retry')
        if (cursor === 501) throw 'RESPONSE_TOO_LARGE'
        const changes = Array.from({ length: Math.min(limit, 500 - cursor) }, (_, i) => {
          const change = article(cursor + i + 1)
          change.value.content = content
          return change
        })
        if (cursor === 500) changes.push(feed)
        const next = cursor + changes.length
        const body = new TextEncoder().encode(JSON.stringify({ cursor: next, more: next < 501, changes }))
        if (body.length > 16 * 1024 * 1024) throw 'RESPONSE_TOO_LARGE'
        return { status: 200, headers: {}, body }
      }
    }
    await desktop.sync()
    const count = (await desktop.request('articles?limit=500')).length
    const requests = calls.splice(0)
    const error = await desktop.sync().catch(e => e.message)
    const retries = calls.splice(0)
    __TAURI_INTERNALS__.invoke = async (_, { url }) => {
      calls.push(url)
      return { status: 200, headers: {}, body: new TextEncoder().encode(JSON.stringify(delta(501))) }
    }
    await desktop.sync()
    return [count, requests, error, retries, calls]
  }), [500, [[0, 500], [0, 250], [250, 250], [500, 250]], '後端回應超過 16 MiB',
    [500, 250, 125, 62, 31, 15, 7, 3, 1].map(limit => [501, limit]),
    ['https://reader.invalid/api/v1/sync?cursor=501&limit=500']])
})

test('native sync survives reload and offline edits, isolates accounts and applies tombstones', async t => {
  const { page, start } = await setup(t)
  await start()
  await assert.rejects(page.evaluate(async () => {
    pages.push({ ...delta(1, feed), more: true })
    await cache.sync()
  }), /無法連線/)
  await assert.rejects(page.evaluate(() => cache.request('feeds')), /首次同步/)
  await start()
  assert.deepEqual(await page.evaluate(async () => {
    pages.push(delta(3, article(2), article(3)))
    await cache.sync()
    await cache.request('articles/2', 'PATCH', { read: true })
    await cache.request('articles/2', 'PATCH', { starred: true })
    return [calls[0][0], (await cache.request('articles?folder=a&offset=1&limit=1'))[0].id]
  }), ['/api/v1/sync?cursor=1&limit=500', 2])
  await start()
  assert.deepEqual(await page.evaluate(async () => [
    await cache.pending(), (await cache.request('feeds'))[0].unread,
    (await cache.request('articles?unread=1')).map(a => a.id),
    (await cache.request('articles?starred=1')).map(a => a.id),
    (await cache.request('articles/2')).content, calls.length
  ]), [1, 1, [3], [2], 'Private article', 0])

  assert.equal(await page.evaluate(async () => {
    const read = req => new Promise((resolve, reject) => {
      req.onsuccess = () => resolve(req.result)
      req.onerror = () => reject(req.error)
    })
    const db = await read(indexedDB.open('gleanleaf-offline-v1'))
    const store = db.transaction('records').objectStore('records')
    const rows = await Promise.all([read(store.getAllKeys()), read(store.getAll())])
    db.close()
    return /test-secret|Private article|reader/.test(JSON.stringify(rows, (_, value) =>
      value instanceof ArrayBuffer ? new TextDecoder().decode(value) : value))
  }), false)

  for (const options of [{ password: 'wrong' }, { username: 'other' }, { base: 'https://other.invalid' },
    { token: 'test-secret' }]) {
    await assert.rejects(page.evaluate(opts => client(opts).request('feeds'), options), /首次同步/)
  }
  assert.deepEqual(await page.evaluate(async () => {
    pages.push(delta(4, article(2)), { status: 503 })
    await cache.sync().catch(e => { if (e.status !== 503) throw e })
    const pending = await cache.pending()
    pages.push(delta(4), {})
    await cache.sync()
    return [pending, JSON.parse(calls.at(-1)[2]), await cache.pending(), (await cache.request('articles/2')).read]
  }), [1, { read: true, starred: true }, 0, true])

  // Hold one acknowledgement until another client has saved a conflicting edit.
  assert.deepEqual(await page.evaluate(async () => {
    const second = client()
    await second.pending()
    let acknowledge, started
    const wait = new Promise(resolve => { started = resolve })
    pages.push(delta(4), () => new Promise(resolve => {
      acknowledge = resolve
      started()
    }))
    await cache.request('articles/2', 'PATCH', { read: false })
    await wait
    await second.request('articles/2', 'PATCH', { read: true })
    acknowledge({})
    await cache.sync().catch(() => {})
    const result = [await cache.pending(), (await cache.request('articles/2')).read]
    pages.push(delta(4), {})
    await cache.sync()
    return [...result, JSON.parse(calls.at(-1)[2])]
  }), [1, true, { read: true }])

  await assert.rejects(page.evaluate(async () => {
    pages.push(delta(5, { ...feed, deleted: true }, { ...article(3), value: null }))
    await cache.sync()
  }), /格式/)
  assert.equal(await page.evaluate(async () => (await cache.request('articles')).length), 2)

  assert.deepEqual(await page.evaluate(async () => {
    await cache.request('articles/2', 'PATCH', { read: false })
    await cache.request('articles/3', 'PATCH', { starred: true })
    await cache.sync().catch(() => {})
    calls.length = 0
    pages.push(delta(5, { entity: 'article', id: 2, deleted: true }), { status: 404 })
    await cache.sync()
    return [calls.map(c => c[0]), await cache.pending(), await cache.request('articles')]
  }), [['/api/v1/sync?cursor=4&limit=500', '/api/v1/articles/3'], 0, []])

  await page.evaluate(async () => {
    pages.push(delta(6, article(4)))
    await cache.sync()
    await cache.request('articles/4', 'PATCH', { read: true })
    await cache.sync().catch(() => {})
    pages.push(delta(7, { entity: 'feed', id: 1, deleted: true }))
    await cache.sync()
  })
  await start()
  assert.deepEqual(await page.evaluate(async () =>
    [await cache.pending(), await cache.request('feeds'), await cache.request('articles')]), [0, [], []])
  await page.evaluate(() => cache.clear())
  await assert.rejects(page.evaluate(() => cache.request('feeds')), /首次同步/)
})
