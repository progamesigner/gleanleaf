import type { Article, Feed } from './native.generated'
export type { Article, Feed } from './native.generated'

export interface Config {
  kind: 'gleanleaf' | 'google' | 'fever'
  base: string
  username: string
  password: string
  token?: string
  transport?: typeof fetch
}

export interface Backend {
  capabilities: {
    subscriptions: boolean
    editFeed: boolean
    refresh: boolean
    ask: boolean
    opml: boolean
    newsletter: boolean
    sync: boolean
    deleteArticle: boolean
    read: boolean
    star: boolean
  }
  request(path: string, method?: string, data?: unknown): Promise<any>
}

type Params = Record<string, string>
type Send = (url: string, options?: RequestInit) => Promise<Response>
const bytes = (s: string) => new TextEncoder().encode(s)
const failure = (status: number, message: string) => Object.assign(new Error(message), { status })

async function desktop(base: string, kind: Config['kind'], req: Request) {
  const { invoke } = await import('@tauri-apps/api/core')
  const reply = await invoke<{status: number, headers: Params, body: number[]}>('backend_request', {
    base, kind, url: req.url, method: req.method, headers: Object.fromEntries(req.headers),
    body: Array.from(new Uint8Array(await req.arrayBuffer()))
  })
  return new Response([204, 205, 304].includes(reply.status) ? null : new Uint8Array(reply.body),
    { status: reply.status, headers: reply.headers })
}

function sender({base, kind, transport}: Config): Send {
  return async (url, options) => {
    const init: RequestInit = { ...options, credentials: 'omit', redirect: 'error', cache: 'no-store' }
    let response: Response
    try {
      response = !transport && typeof window !== 'undefined' && '__TAURI_INTERNALS__' in window
        ? await desktop(base, kind, new Request(url, init))
        : await (transport ?? fetch)(url, init)
    } catch (cause) {
      if (cause === 'RESPONSE_TOO_LARGE') throw new Error('後端回應超過 16 MiB', { cause })
      throw new TypeError('無法連線。請檢查服務網址、網路、TLS 憑證與跨來源設定（CORS）。', { cause })
    }
    if (!response.ok) {
      const detail = await response.json().catch(() => null)
      throw failure(response.status, detail?.error || 'HTTP ' + response.status)
    }
    return response
  }
}

function native(config: Config, root: string, send: Send): Backend['request'] {
  const login = (config.username || 'reader') + ':' + config.password
  const Authorization = config.token ? 'Bearer ' + config.token
    : 'Basic ' + btoa(Array.from(bytes(login), b => String.fromCharCode(b)).join(''))
  return async (path, method = 'GET', data) => {
    const headers: Params = { Authorization }
    if (method !== 'GET') headers['X-Reader'] = '1'
    let body
    if (data instanceof FormData) body = data
    else if (data !== undefined) {
      headers['Content-Type'] = 'application/json'
      body = JSON.stringify(data)
    }
    const response = await send(root + '/api/v1/' + path, { method, headers, body })
    if (path === 'export') return response.blob()
    const text = await response.text()
    return text ? JSON.parse(text) : {}
  }
}

function feed(id: number, title: string, url: string, folder: string, unread = 0): Feed {
  return { id, title, url, folder, unread, kind: 'rss', selector: '', interval: 0,
    last_checked: '', last_success: '', error: '' }
}

function iso(seconds?: number) {
  return seconds ? new Date(seconds * 1000).toISOString() : ''
}

type Flags = Partial<Pick<Article, 'read' | 'starred'>>
interface Remote {
  feeds(): Promise<Feed[]>
  pages(query: URLSearchParams, size: number): AsyncIterable<Article[]>
  update(id: number, flags: Flags): Promise<void>
  subscribe?(data: Partial<Feed>): Promise<void>
  unsubscribe?(id: number): Promise<void>
  detail?(id: number): Promise<Article | undefined>
}

function external(remote: Remote): Backend['request'] {
  const articles = new Map<number, Article>()
  let feeds: Feed[] | undefined
  return async (path, method = 'GET', data) => {
    const [route, search] = path.split('?')
    const query = new URLSearchParams(search)
    if (route === 'feeds' && method === 'GET') return feeds = await remote.feeds()
    if (route === 'feeds' && method === 'POST' && remote.subscribe) {
      await remote.subscribe(data as Partial<Feed>)
      feeds = undefined
      return {}
    }
    if (/^feeds\/\d+$/.test(route) && method === 'DELETE' && remote.unsubscribe) {
      await remote.unsubscribe(Number(route.slice(6)))
      feeds = undefined
      return {}
    }
    if (route === 'articles' && method === 'GET') {
      const offset = Math.max(0, Number(query.get('offset')) || 0)
      const limit = Math.min(500, Math.max(1, Number(query.get('limit')) || 50))
      const folder = query.get('folder')
      const selected = Number(query.get('feed'))
      if (folder !== null && !feeds) feeds = await remote.feeds()
      const allowed = folder === null ? undefined : new Set(feeds?.filter(f =>
        f.folder === folder || f.folder.startsWith(folder + '/')).map(f => f.id))
      const seen = new Set<number>()
      const result: Article[] = []
      for await (const page of remote.pages(query, Math.min(100, offset + limit))) {
        for (const a of page) {
          if ((selected && selected !== a.feed_id) || (allowed && !allowed.has(a.feed_id)) ||
              (query.get('unread') === '1' && a.read) ||
              (query.get('starred') === '1' && !a.starred) || seen.has(a.id)) continue
          seen.add(a.id)
          if (seen.size <= offset) continue
          articles.set(a.id, { ...a })
          result.push(a)
          if (result.length === limit) return result
        }
      }
      return result
    }
    if (/^articles\/\d+$/.test(route)) {
      const id = Number(route.slice(9))
      const cached = articles.get(id)
      if (method === 'GET') {
        const item = cached ?? await remote.detail?.(id)
        if (!item) throw failure(404, '找不到文章，請重新載入清單。')
        return { ...item }
      }
      if (method === 'PATCH') {
        const { read, starred } = data as Flags
        const flags: Flags = {}
        if (typeof read === 'boolean') flags.read = read
        if (typeof starred === 'boolean') flags.starred = starred
        if (!Object.keys(flags).length) throw failure(400, '請指定已讀或星號狀態。')
        await remote.update(id, flags)
        if (cached) Object.assign(cached, flags)
        return {}
      }
    }
    throw failure(405, '這個服務不支援此操作。')
  }
}

// Reader stream and item IDs are opaque strings, sometimes larger than a JS integer.
function identifiers() {
  const ids = new Map<string, number>()
  const keys: string[] = []
  return {
    id(key: string) {
      if (!key) throw failure(502, '服務未提供識別碼。')
      if (!ids.has(key)) ids.set(key, keys.push(key))
      return ids.get(key)!
    },
    key(id: number) {
      if (!keys[id - 1]) throw failure(404, '識別碼已失效，請重新載入清單。')
      return keys[id - 1]
    }
  }
}

interface ReaderItem {
  id: string
  origin: { streamId: string }
  title: string
  alternate?: {href: string}[]
  canonical?: {href: string}[]
  published?: number
  updated?: number
  content?: {content: string}
  summary?: {content: string}
  categories?: string[]
}

interface Subscription {
  id: string
  title: string
  url?: string
  categories?: {label: string}[]
}

function google(config: Config, root: string, send: Send): Remote {
  const feeds = identifiers()
  const articles = identifiers()
  const state = 'user/-/state/com.google/'
  let login: Promise<string> | undefined

  async function authenticate() {
    const response = await send(root + '/accounts/ClientLogin', {
      method: 'POST',
      body: new URLSearchParams({ Email: config.username, Passwd: config.password, service: 'reader' })
    })
    const token = /^Auth=(.+)$/m.exec(await response.text())?.[1].trim()
    if (!token) throw failure(401, 'Google Reader 登入失敗，請檢查 API 帳號和密碼。')
    return 'GoogleLogin auth=' + token
  }

  async function api(path: string, body?: URLSearchParams) {
    try {
      const Authorization = await (login ??= authenticate())
      return await send(root + '/reader/api/0/' + path, {
        headers: { Authorization }, method: body ? 'POST' : 'GET', body
      })
    } catch (error) {
      if (!(error instanceof Error && 'status' in error) || error.status === 401 || error.status === 403) login = undefined
      throw error
    }
  }

  async function write(path: string, params: Params) {
    const T = (await (await api('token')).text()).trim()
    if (!T) throw failure(401, '未取得寫入權杖。')
    const response = await api(path, new URLSearchParams({ ...params, T }))
    if ((await response.text()).trim() !== 'OK') throw failure(502, '服務未確認寫入成功。')
  }

  function article(item: ReaderItem): Article {
    const has = (tag: string) => !!item.categories?.some(c => c.endsWith('/state/com.google/' + tag))
    return {
      id: articles.id(item.id), feed_id: feeds.id(item.origin.streamId), title: item.title,
      url: item.alternate?.[0]?.href ?? item.canonical?.[0]?.href ?? '',
      content: item.content?.content ?? item.summary?.content ?? '',
      published: iso(item.published || item.updated), read: has('read'), starred: has('starred')
    }
  }

  return {
    async feeds() {
      const { subscriptions }: {subscriptions: Subscription[]} =
        await (await api('subscription/list?output=json')).json()
      const { unreadcounts }: {unreadcounts: {id: string, count: number}[]} =
        await (await api('unread-count?output=json')).json()
      const counts = new Map(unreadcounts.map(c => [c.id, Number(c.count)]))
      return subscriptions.map(s => feed(feeds.id(s.id), s.title,
        s.url ?? (s.id.startsWith('feed/http') ? s.id.slice(5) : ''),
        s.categories?.[0]?.label ?? '', counts.get(s.id)))
    },
    async *pages(query, size) {
      const selected = Number(query.get('feed'))
      const stream = query.get('starred') === '1' ? state + 'starred'
        : selected ? feeds.key(selected) : state + 'reading-list'
      const path = 'stream/contents/' + (stream.startsWith('feed/')
        ? 'feed/' + encodeURIComponent(stream.slice(5)) : stream)
      const params = new URLSearchParams({ output: 'json', n: String(size) })
      if (query.get('unread') === '1') params.set('xt', state + 'read')
      const cursors = new Set<string>()
      while (true) {
        const { items, continuation }: {items: ReaderItem[], continuation?: string} =
          await (await api(path + '?' + params)).json()
        yield items.map(article)
        if (!continuation || !items.length) return
        if (cursors.has(continuation)) throw failure(502, '服務重複傳回同一個分頁游標。')
        cursors.add(continuation)
        params.set('c', continuation)
      }
    },
    async update(id, flags) {
      for (const [tag, enabled] of Object.entries(flags)) {
        await write('edit-tag', { i: articles.key(id), [enabled ? 'a' : 'r']: state + tag })
      }
    },
    async subscribe({url, title, folder, kind}) {
      if (!url || (kind && kind !== 'rss')) throw failure(400, '請提供 RSS 或 Atom 網址。')
      const params: Params = { ac: 'subscribe', s: 'feed/' + url }
      if (title) params.t = title
      if (folder) params.a = 'user/-/label/' + folder
      await write('subscription/edit', params)
    },
    unsubscribe: id => write('subscription/edit', { ac: 'unsubscribe', s: feeds.key(id) })
  }
}

// Fever requires RFC 1321 MD5 of UTF-8 username:password. Web Crypto omits MD5.
function feverKey(login: string) {
  const input = bytes(login)
  const padded = new Uint8Array(Math.ceil((input.length + 9) / 64) * 64)
  padded.set(input)
  padded[input.length] = 128
  const view = new DataView(padded.buffer)
  view.setBigUint64(padded.length - 8, BigInt(input.length) * 8n, true)
  const shifts = [7,12,17,22, 5,9,14,20, 4,11,16,23, 6,10,15,21]
  const hash = [0x67452301, 0xefcdab89, 0x98badcfe, 0x10325476]
  for (let offset = 0; offset < padded.length; offset += 64) {
    let [a, b, c, d] = hash
    for (let i = 0; i < 64; i++) {
      const round = i >> 4
      const word = [i, 5*i+1, 3*i+5, 7*i][round] % 16
      const f = [(b & c) | (~b & d), (d & b) | (~d & c), b ^ c ^ d, c ^ (b | ~d)][round]
      const k = Math.floor(Math.abs(Math.sin(i + 1)) * 2 ** 32)
      const sum = a + f + k + view.getUint32(offset + word * 4, true)
      const shift = shifts[round * 4 + i % 4]
      const rotated = (sum << shift) | (sum >>> (32 - shift))
      ;[a, b, c, d] = [d, (b + rotated) | 0, b, c]
    }
    ;[a, b, c, d].forEach((v, i) => hash[i] = (hash[i] + v) | 0)
  }
  hash.forEach((v, i) => view.setUint32(i * 4, v, true))
  return Array.from(padded.slice(0, 16), b => b.toString(16).padStart(2, '0')).join('')
}

interface FeverItem {
  id: number
  feed_id: number
  title: string
  url: string
  html: string
  created_on_time: number
  is_read: number
  is_saved: number
}

interface FeverReply {
  auth: number
  feeds: {id: number, title: string, url: string}[]
  groups: {id: number, title: string}[]
  feeds_groups: {group_id: number, feed_ids: string}[]
  unread_item_ids: string
  saved_item_ids: string
  items: FeverItem[]
}

function fever(config: Config, send: Send): Remote {
  const api_key = feverKey(config.username + ':' + config.password)
  const endpoint = config.base || '/fever/'
  const owners = new Map<number, number>()
  async function api(params: Params) {
    const url = endpoint + (endpoint.includes('?') ? '&' : '?') + 'api&' + new URLSearchParams(params)
    const response = await send(url, { method: 'POST', body: new URLSearchParams({ api_key }) })
    const reply: FeverReply = await response.json()
    if (Number(reply.auth) !== 1) throw failure(401, 'Fever 登入失敗，請檢查 API 帳號和密碼。')
    return reply
  }

  function number(value: number | string) {
    const n = Number(value)
    if (!Number.isSafeInteger(n) || n < 1) throw failure(502, 'Fever 識別碼超出可用範圍。')
    return n
  }

  const ids = (csv: string) => csv ? csv.split(',').filter(Boolean).map(number) : []

  async function items(params: Params): Promise<Article[]> {
    const reply = await api({ items: '', ...params })
    return reply.items.map(item => {
      const id = number(item.id)
      const feed_id = number(item.feed_id)
      return { id, feed_id, title: item.title, url: item.url, content: item.html || '',
        published: iso(item.created_on_time), read: !!Number(item.is_read), starred: !!Number(item.is_saved) }
    }).sort((a,b) => b.id - a.id)
  }

  async function* batches(keys: number[]) {
    for (let i = 0; i < keys.length; i += 50) {
      yield await items({ with_ids: keys.slice(i, i + 50).join(',') })
    }
  }

  return {
    async feeds() {
      const reply = await api({ feeds: '', groups: '', unread_item_ids: '' })
      const groups = new Map(reply.groups.map(g => [Number(g.id), g.title]))
      const folders = new Map<number, string>()
      for (const link of reply.feeds_groups) {
        for (const id of ids(link.feed_ids)) {
          if (!folders.has(id)) folders.set(id, groups.get(Number(link.group_id)) ?? '')
        }
      }
      const unread = ids(reply.unread_item_ids)
      for await (const page of batches(unread.filter(id => !owners.has(id)))) {
        for (const a of page) owners.set(a.id, a.feed_id)
      }
      const counts = new Map<number, number>()
      for (const id of unread) {
        const owner = owners.get(id)
        if (owner) counts.set(owner, (counts.get(owner) ?? 0) + 1)
      }
      return reply.feeds.map(f => feed(number(f.id), f.title, f.url,
        folders.get(Number(f.id)) ?? '', counts.get(Number(f.id))))
    },
    async *pages(query) {
      const unread = query.get('unread') === '1'
      const starred = query.get('starred') === '1'
      if (unread || starred) {
        const field = starred ? 'saved_item_ids' : 'unread_item_ids'
        const keys = ids((await api({ [field]: '' }))[field])
        yield* batches(keys.sort((a,b) => b - a))
        return
      }
      // FreshRSS applies descending order only when max_id is present.
      const params: Params = { max_id: '9223372036854775807' }
      if (query.get('feed')) params.feed_ids = query.get('feed')!
      while (true) {
        const page = await items(params)
        if (!page.length) return
        const last = page[page.length - 1].id
        if (last >= Number(params.max_id)) throw failure(502, 'Fever 分頁游標未更新。')
        yield page
        params.max_id = String(last)
      }
    },
    async detail(id) {
      return (await items({ with_ids: String(id) })).find(item => item.id === id)
    },
    async update(id, flags) {
      for (const [tag, enabled] of Object.entries(flags)) {
        const state = tag === 'read' ? 'read' : 'saved'
        await api({ mark: 'item', id: String(number(id)), as: enabled ? state : 'un' + state })
      }
    }
  }
}

export function createBackend(config: Config): Backend {
  const root = config.base.replace(/\/+$/, '')
  const send = sender(config)
  const own = config.kind === 'gleanleaf'
  return {
    capabilities: {
      subscriptions: config.kind !== 'fever', editFeed: own, refresh: own, ask: own,
      opml: own, newsletter: own, sync: own, deleteArticle: own, read: true, star: true
    },
    request: own ? native(config, root, send)
      : external(config.kind === 'google' ? google(config, root, send) : fever(config, send))
  }
}
