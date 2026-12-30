import type { Article, Config, Feed } from './index'

const modulePath = './index.ts'
const { createBackend }: typeof import('./index') = await import(modulePath)

function equal(actual: unknown, expected: unknown) {
  if (JSON.stringify(actual) !== JSON.stringify(expected)) {
    throw new Error(JSON.stringify({ actual, expected }))
  }
}

async function rejects(promise: Promise<unknown>, status: number) {
  try {
    await promise
  } catch (error) {
    equal((error as {status: number}).status, status)
    return
  }
  throw new Error('Expected status ' + status)
}

function fixture(kind: Config['kind'], replies: unknown[], overrides: Partial<Config> = {}) {
  const calls: Request[] = []
  const backend = createBackend({
    kind, username: 'reader', password: 'secret', base: 'https://feeds.example/api/',
    ...overrides,
    async transport(input, init) {
      calls.push(new Request(input, init))
      const next = replies.shift()
      if (next instanceof Response) return next
      return typeof next === 'string' ? new Response(next) : Response.json(next)
    }
  })
  return { ...backend, calls, query: (i: number) => new URL(calls[i].url).searchParams,
    form: async (i: number) => Object.fromEntries(await calls[i].formData()) }
}

async function native() {
  const { request, calls } = fixture('gleanleaf', [
    { more: false, cursor: 12, changes: [] }, new Response(null, { status: 204 }),
    '<opml/>', { added: 1 }, Response.json({error: 'busy'}, { status: 409 })
  ])
  equal((await request('sync?cursor=11')).cursor, 12)
  equal(calls[0].url, 'https://feeds.example/api/api/v1/sync?cursor=11')
  equal(calls[0].headers.get('Authorization'), 'Basic cmVhZGVyOnNlY3JldA==')
  await request('articles/7', 'PATCH', { read: true })
  equal(calls[1].headers.get('X-Reader'), '1')
  equal(await calls[1].json(), {read: true})
  equal(await (await request('export')).text(), '<opml/>')
  const data = new FormData()
  data.set('file', new Blob(['<opml/>']), 'test.opml')
  await request('import', 'POST', data)
  equal((await calls[3].formData().then(d => d.get('file')) as File).name, 'test.opml')
  await rejects(request('refresh', 'POST'), 409)
  const device = fixture('gleanleaf', [[], []], {token: 'fixture'})
  await device.request('feeds')
  equal(device.calls[0].headers.get('Authorization'), 'Bearer fixture')
  await device.request('articles?unread=1&before_id=51')
  equal(device.calls[1].url, 'https://feeds.example/api/api/v1/articles?unread=1&before_id=51')
}

async function google() {
  const streamId = 'feed/42'
  const id = 'tag:google.com,2005:reader/item/fff01234567890ab'
  const item = {id, origin: {streamId}, title: 'Second', published: 10,
    categories: ['user/17/state/com.google/starred'], summary: {content: 'summary'}}
  const { request, calls, form, query } = fixture('google', [
    'SID=test\r\nAuth=key==\r\n',
    {subscriptions: [{id: streamId, title: 'Feed', categories: [{label:'A/B'}]}]},
    {unreadcounts: [{id: streamId, count: 3}]},
    {items: [{...item, id: 'first'}], continuation: 'a+b/='}, {items: [item]},
    'T1', 'OK', 'T2', 'OK', 'T3', 'OK', 'T4', 'OK'
  ])
  const [feed]: Feed[] = await request('feeds')
  equal(feed.unread, 3)
  equal(calls[0].url, 'https://feeds.example/api/accounts/ClientLogin')
  equal((await form(0)).Passwd, 'secret')
  equal(calls[1].headers.get('Authorization'), 'GoogleLogin auth=key==')
  const [a]: Article[] = await request('articles?folder=A&unread=1&offset=1&limit=1')
  equal(query(3).get('xt'), 'user/-/state/com.google/read')
  equal(query(4).get('c'), 'a+b/=')
  equal([a.title,a.content,a.starred,a.feed_id], ['Second','summary',true,feed.id])
  await request('articles/' + a.id, 'PATCH', { read: true, starred: false })
  equal(await form(6), { i: id, a: 'user/-/state/com.google/read', T: 'T1' })
  equal(await form(8), { i: id, r: 'user/-/state/com.google/starred', T: 'T2' })
  equal((await request('articles/' + a.id)).read, true)
  await request('feeds', 'POST', {url:'https://example.org/rss', folder:'A'})
  equal(await form(10), {ac:'subscribe', s:'feed/https://example.org/rss', a:'user/-/label/A', T:'T3'})
  await request('feeds/' + feed.id, 'DELETE')
  equal(await form(12), {ac:'unsubscribe', s:streamId, T:'T4'})
  await rejects(fixture('google', ['Error=BadAuthentication']).request('feeds'), 401)
}

async function fever() {
  const item = {id: 90, feed_id: 9, title: 'Entry', url: '', html: 'body',
    created_on_time: 10, is_read: 0, is_saved: 1}
  const { request, query, form, capabilities } = fixture('fever', [
    {auth:1, feeds:[{id:9,title:'Feed',url:'https://example.org/rss'}], groups:[{id:8,title:'A'}],
      feeds_groups:[{group_id:8,feed_ids:'9'}], unread_item_ids:'90'},
    {auth:1,items:[item]}, {auth:1,items:[{...item,id:100}]}, {auth:1,items:[item]},
    {auth:1,saved_item_ids:'90'}, {auth:1,items:[item]}, {auth:1}, {auth:1}
  ])
  const [feed]: Feed[] = await request('feeds')
  equal([feed.unread,feed.folder], [1,'A'])
  equal(await form(0), { api_key: 'd86e2552797d076a6178f7b038ad6b69' })
  equal(query(1).get('with_ids'), '90')
  const [a]: Article[] = await request('articles?feed=9&offset=1&limit=1')
  equal(query(2).get('max_id'), '9223372036854775807')
  equal(query(3).get('max_id'), '100')
  equal([a.id,a.content,a.read,a.starred], [90,'body',false,true])
  equal(await request('articles?starred=1&unread=1'), [a])
  await request('articles/90', 'PATCH', {read:true,starred:false})
  equal([query(6).get('as'),query(7).get('as')], ['read','unsaved'])
  equal(capabilities.subscriptions, false)
  await rejects(request('feeds/9','DELETE'), 405)
  await rejects(fixture('fever', [{auth:0}]).request('feeds'), 401)
}

await native()
await google()
await fever()
