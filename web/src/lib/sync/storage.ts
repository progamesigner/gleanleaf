import type { Article, Config, Feed } from '../backends/index'

export type Flags = Partial<Pick<Article, 'read' | 'starred'>>
export interface State {
  cursor: number
  ready: boolean
  pending: Record<number, Flags>
  feeds: Map<number, Feed>
  articles: Map<number, Article>
}

const encode = (s: string) => new TextEncoder().encode(s)
const random = (size: number) => crypto.getRandomValues(new Uint8Array(size))
const name = 'gleanleaf-offline-v1'

function open(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const req = indexedDB.open(name, 1)
    req.onupgradeneeded = () => {
      req.result.createObjectStore('records').put(random(16), 'salt')
    }
    req.onerror = () => reject(req.error)
    req.onsuccess = () => {
      req.result.onversionchange = () => req.result.close()
      resolve(req.result)
    }
  })
}

function read<T>(req: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    req.onsuccess = () => resolve(req.result)
    req.onerror = () => reject(req.error)
  })
}

type Row = { key: string, iv: Uint8Array<ArrayBuffer>, data: ArrayBuffer }

export async function storage({ kind, base, username, password, token }: Config) {
  if (kind !== 'gleanleaf' || !(token || password)) throw new Error('請輸入拾頁帳密或裝置權杖。')
  if (!crypto.subtle || !navigator.locks || !globalThis.indexedDB)
    throw new Error('離線閱讀需要安全連線、Web Locks 和 IndexedDB。')

  const db = await open()
  const records = () => db.transaction('records').objectStore('records')
  const salt: Uint8Array = await read(records().get('salt'))
  const root = new URL(base || location.origin, location.href)
  const account = JSON.stringify([root.origin, root.pathname.replace(/\/+$/, ''), username || 'reader', !!token])
  const material = await crypto.subtle.importKey('raw', encode(token || password), 'PBKDF2', false, ['deriveBits'])
  const bits = await crypto.subtle.deriveBits({
    name: 'PBKDF2', hash: 'SHA-256', iterations: 600000,
    salt: new Uint8Array([...salt, ...encode(account)])
  }, material, 512)
  const scope = Array.from(new Uint8Array(bits, 32)).join('.')
  const secret = await crypto.subtle.importKey('raw', bits.slice(0, 32), 'AES-GCM', false, ['encrypt', 'decrypt'])
  const range = IDBKeyRange.bound([scope], [scope, []])
  const params = (key: string, iv: Uint8Array<ArrayBuffer>) =>
    ({ name: 'AES-GCM', iv, additionalData: encode(key) })

  let state: State | undefined
  let version = ''
  async function load(): Promise<State> {
    const meta: Row | undefined = await read(records().get([scope, 'meta']))
    if (state && version === String(meta?.iv)) return state
    const next: State = { cursor: 0, ready: false, pending: {}, feeds: new Map(), articles: new Map() }
    const rows: Row[] = await read(records().getAll(range))
    await Promise.all(rows.map(async ({ key, iv, data }) => {
      const bytes = await crypto.subtle.decrypt(params(key, iv), secret, data)
      const value = JSON.parse(new TextDecoder().decode(bytes))
      if (key === 'meta') Object.assign(next, value)
      else if (key.startsWith('f')) next.feeds.set(value.id, value)
      else next.articles.set(value.id, value)
    }))
    version = String(meta?.iv)
    state = next
    return next
  }

  function write(rows?: (Row | string)[]): Promise<void> {
    return new Promise((resolve, reject) => {
      const tx = db.transaction('records', 'readwrite')
      tx.oncomplete = () => resolve()
      tx.onabort = () => reject(tx.error ?? new Error('無法寫入離線資料。'))
      const store = tx.objectStore('records')
      if (!rows) store.delete(range)
      else for (const row of rows) {
        if (typeof row === 'string') store.delete([scope, row])
        else store.put(row, [scope, row.key])
      }
    })
  }

  async function access<T>(fn: (state: State, dirty: Set<string>) => T): Promise<T> {
    return await navigator.locks.request(scope, async () => {
      const current = await load()
      const dirty = new Set<string>()
      try {
        const result = fn(current, dirty)
        if (dirty.size) {
          dirty.add('meta')
          const { cursor, ready, pending, feeds, articles } = current
          const rows = await Promise.all(Array.from(dirty, async key => {
            const value = key === 'meta' ? { cursor, ready, pending }
              : (key.startsWith('f') ? feeds : articles).get(Number(key.slice(1)))
            if (!value) return key
            const iv = random(12)
            const data = await crypto.subtle.encrypt(params(key, iv), secret, encode(JSON.stringify(value)))
            return { key, iv, data }
          }))
          await write(rows)
          version = String((rows.find(r => typeof r !== 'string' && r.key === 'meta') as Row).iv)
        }
        return result
      } catch (error) {
        state = undefined
        throw error
      }
    })
  }

  const exclusive = (fn: () => Promise<void>) => navigator.locks.request(scope + '/sync', fn)
  const clear = () => exclusive(async () => await navigator.locks.request(scope, async () => {
    await write()
    state = undefined
  }))
  return { access, exclusive, clear }
}
