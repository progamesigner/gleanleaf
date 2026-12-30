import type { Article, Backend, Config, Feed } from '../backends/index'
import { storage, type Flags, type State } from './storage'

type Change = { entity: 'feed' | 'article', id: number, deleted: boolean, value?: Feed | Article }
type Page = { cursor: number, more: boolean, changes: Change[] }

function removeArticle(state: State, dirty: Set<string>, id: number) {
  state.articles.delete(id)
  delete state.pending[id]
  dirty.add('a' + id)
}

function apply(state: State, dirty: Set<string>, page: Page) {
  const invalid = new Error('拾頁同步資料格式錯誤。')
  if (!Number.isSafeInteger(page.cursor) || page.cursor < state.cursor ||
      typeof page.more !== 'boolean' || !Array.isArray(page.changes) ||
      (page.cursor === state.cursor && (page.more || page.changes.length))) throw invalid

  for (const { entity, id, deleted, value } of page.changes) {
    if (!Number.isSafeInteger(id) || id <= 0 || typeof deleted !== 'boolean' ||
        (!deleted && value?.id !== id)) throw invalid
    if (entity === 'feed') {
      dirty.add('f' + id)
      if (deleted) {
        state.feeds.delete(id)
        for (const article of state.articles.values()) {
          if (article.feed_id === id) removeArticle(state, dirty, article.id)
        }
      } else state.feeds.set(id, value as Feed)
    } else if (entity === 'article') {
      if (deleted) removeArticle(state, dirty, id)
      else {
        if (!value || !('feed_id' in value) || !Number.isSafeInteger(value.feed_id) ||
            typeof value.read !== 'boolean' || typeof value.starred !== 'boolean') throw invalid
        state.articles.set(id, value)
        dirty.add('a' + id)
      }
    } else throw invalid
  }
  if (!state.ready || state.cursor !== page.cursor) dirty.add('meta')
  state.cursor = page.cursor
  if (!page.more) state.ready = true
}

function requireCache(state: State) {
  if (!state.ready) throw new Error('請先連線完成首次同步。')
}

function articleById(state: State, id: number) {
  const article = state.articles.get(id)
  if (!article || !state.feeds.has(article.feed_id))
    throw Object.assign(new Error('找不到文章。'), { status: 404 })
  return { ...article, ...state.pending[id] }
}

function list(state: State, path: string, query: URLSearchParams) {
  if (path === 'feeds') {
    const unread = new Map<number, number>()
    for (const { id, read, feed_id } of state.articles.values()) {
      if (!(state.pending[id]?.read ?? read)) unread.set(feed_id, (unread.get(feed_id) ?? 0) + 1)
    }
    return Array.from(state.feeds.values(), feed => ({ ...feed, unread: unread.get(feed.id) ?? 0 }))
      .sort((a, b) => a.folder.localeCompare(b.folder) || a.title.localeCompare(b.title) || a.id - b.id)
  }

  const folder = query.get('folder')
  const cursor = query.get('before_id')
  const before = Number(cursor)
  if (cursor !== null && (!/^\+?\d+$/.test(cursor) || !Number.isSafeInteger(before) || before < 1))
    throw Object.assign(new Error('文章編號無效。'), { status: 400 })
  const offset = Math.max(0, Number(query.get('offset')))
  const limit = Math.min(500, Math.max(1, Number(query.get('limit') || 50)))
  const result: Article[] = []
  for (const { id, feed_id } of state.articles.values()) {
    if (cursor !== null && id >= before) continue
    const feed = state.feeds.get(feed_id)
    if (!feed || (query.get('feed') && feed_id !== Number(query.get('feed')))) continue
    if (folder && feed.folder !== folder && !feed.folder.startsWith(folder + '/')) continue
    const article = articleById(state, id)
    if (query.get('unread') === '1' && article.read) continue
    if (query.get('starred') === '1' && !article.starred) continue
    result.push(article)
  }
  return result.sort((a, b) => b.id - a.id).slice(offset, offset + limit)
}

export function createSync(backend: Backend, config: Config) {
  const cache = storage(config)

  async function sync() {
    const { access, exclusive } = await cache
    await exclusive(async () => {
      let cursor = await access(state => state.cursor)
      let limit = 500
      while (true) {
        let page: Page
        try {
          page = await backend.request('sync?cursor=' + cursor + '&limit=' + limit)
        } catch (error) {
          if (!(error instanceof Error) || error.cause !== 'RESPONSE_TOO_LARGE' || limit === 1) throw error
          limit = Math.floor(limit / 2)
          continue
        }
        await access((state, dirty) => apply(state, dirty, page))
        if (!page.more) break
        cursor = page.cursor
      }

      const queued = await access(state => Object.entries(state.pending))
      for (const [key, flags] of queued) {
        const id = Number(key)
        try {
          await backend.request('articles/' + id, 'PATCH', flags)
        } catch (error) {
          if ((error as { status?: number })?.status !== 404) throw error
          await access((state, dirty) => removeArticle(state, dirty, id))
          continue
        }
        await access((state, dirty) => {
          const article = state.articles.get(id)
          if (!article) return
          Object.assign(article, flags)
          dirty.add('a' + id)
          // A second tab may have changed either flag while PATCH was in flight.
          const pending = state.pending[id]
          if (!pending) return
          for (const field of ['read', 'starred'] as const) {
            if (pending[field] === flags[field]) delete pending[field]
          }
          if (!Object.keys(pending).length) delete state.pending[id]
        })
      }
    })
  }

  const request: Backend['request'] = async (path, method = 'GET', data) => {
    const [route, query] = path.split('?')
    const match = /^articles\/(\d+)$/.exec(route)
    const id = Number(match?.[1])
    if (method === 'GET' && (match || route === 'feeds' || route === 'articles')) {
      return (await cache).access(state => {
        requireCache(state)
        return match ? articleById(state, id) : list(state, route, new URLSearchParams(query))
      })
    }
    if (method === 'PATCH' && match && data && typeof data === 'object' &&
        Object.keys(data).length && Object.entries(data).every(([key, value]) =>
          (key === 'read' || key === 'starred') && typeof value === 'boolean')) {
      await (await cache).access((state, dirty) => {
        requireCache(state)
        articleById(state, id)
        state.pending[id] = { ...state.pending[id], ...data as Flags }
        dirty.add('meta')
      })
      // Explicit sync reports failures. Background retries leave unacknowledged edits queued.
      void sync().catch(() => {})
      return {}
    }
    return backend.request(path, method, data)
  }

  return {
    request, sync,
    pending: async () => (await cache).access(state => Object.keys(state.pending).length),
    clear: async () => (await cache).clear()
  }
}
