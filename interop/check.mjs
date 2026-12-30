import assert from 'node:assert/strict'

const { createBackend } = await import(process.argv[2] ?? '../web/src/lib/backends/index.ts')
const root = 'http://127.0.0.1:18971'
function client(kind, password = 'demo-api') {
  const base = root + '/api/' + (kind === 'google' ? 'greader' : 'fever') + '.php'
  return createBackend({ kind, base, username: 'demo', password }).request
}

for (const kind of ['google', 'fever']) {
  const request = client(kind)
  const feeds = await request('feeds')
  assert.equal(feeds.length, 2)
  const alpha = feeds.find(f => f.title === 'Alpha')
  assert.equal(alpha.folder, '拾頁')
  assert.equal(alpha.url, root + '/a.xml')
  assert.equal(alpha.unread, 104)
  const [first] = await request('articles?limit=1')
  assert.equal(first.title, 'Post 105')
  assert.equal(first.feed_id, alpha.id)
  assert.equal(first.url, root + '/105')
  assert.equal(first.published, '2023-11-14T22:15:05.000Z')
  assert.match(first.content, /內文 105/)
  assert.deepEqual(await request('articles/' + first.id), first)
  for (const query of ['', 'unread=1', 'feed=' + alpha.id, 'folder=拾頁']) {
    const rows = await request('articles?limit=110&' + query)
    const count = query === '' || query === 'unread=1' ? 105 : 104
    assert.deepEqual(rows.map(a => a.title), Array.from({length: count}, (_, i) => 'Post ' + (105 - i)), query)
  }
  assert.deepEqual((await request('articles?offset=99&limit=3')).map(a => a.title),
    ['Post 6', 'Post 5', 'Post 4'])
  console.log(kind, 'lists OK')
}

for (const [writer, reader] of [['google', 'fever'], ['fever', 'google']]) {
  const request = client(writer)
  const [item] = await request('articles?limit=1')
  for (const enabled of [true, false]) {
    await request('articles/' + item.id, 'PATCH', { read: enabled, starred: enabled })
    const verify = client(reader)
    const [latest] = await verify('articles?limit=1')
    assert.equal(latest.title, item.title)
    assert.equal(latest.read, enabled)
    assert.equal(latest.starred, enabled)
    assert.deepEqual((await verify('articles?starred=1')).map(a => a.title), enabled ? [item.title] : [])
    assert.equal((await verify('articles?unread=1&limit=110')).length, enabled ? 104 : 105)
    assert.equal((await verify('feeds')).find(f => f.title === 'Alpha').unread, enabled ? 103 : 104)
    console.log(writer, '→', reader, enabled, 'OK')
  }
}

for (const kind of ['google', 'fever']) {
  await assert.rejects(client(kind, 'wrong')('feeds'), e => [401, 403].includes(e.status))
  console.log(kind, 'invalid password rejected')
}
