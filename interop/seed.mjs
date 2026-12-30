import assert from 'node:assert/strict'
import { DatabaseSync } from 'node:sqlite'

const db = new DatabaseSync(process.argv[2])
db.exec('BEGIN IMMEDIATE')
for (const table of ['feed', 'entry']) {
  assert.equal(db.prepare('SELECT count(*) AS n FROM ' + table).get().n, 0)
}
db.exec(`
  INSERT INTO category(id,name) VALUES(2,'拾頁');
  INSERT INTO feed(id,url,name,category,cache_nbEntries,cache_nbUnreads) VALUES
    (1,'http://127.0.0.1:18971/a.xml','Alpha',2,104,104),
    (2,'http://127.0.0.1:18971/b.xml','Beta',1,1,1);
`)
const insert = db.prepare(`INSERT INTO entry(id,guid,title,content,link,date,id_feed)
  VALUES(?,?,?,?,?,?,?)`)
for (let i = 1; i <= 105; i++) {
  const date = 1700000000 + i
  insert.run(date * 1000000 + i, 'guid-' + i, 'Post ' + i, '<p>內文 ' + i + '</p>',
    'http://127.0.0.1:18971/' + i, date, i === 1 ? 2 : 1)
}
db.exec('COMMIT')
db.close()
