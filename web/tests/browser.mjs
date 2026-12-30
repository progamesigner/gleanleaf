import assert from 'node:assert/strict';
import { mkdir } from 'node:fs/promises';
import { chromium } from 'playwright';
import { preview } from 'vite';

const server = await preview({preview:{host:'127.0.0.1',port:0},configFile:false,build:{outDir:'build'}});
const origin = 'http://127.0.0.1:' + server.httpServer.address().port;
const errors = [];
let browser;
try {
  browser = await chromium.launch();
  const page = await browser.newPage({viewport:{width:1440,height:900},timezoneId:'Asia/Taipei'});
  page.setDefaultTimeout(5000);
  page.on('pageerror', error => errors.push(error.message) && console.error(error.message));
  const feeds = ['島嶼散步','山林筆記','慢讀週報','設計手記','城市觀察','開放文化'].map((title,i) => ({
    title,id:i+1,folder:['旅行','旅行','閱讀','設計','設計',''][i],kind:i===2?'newsletter':i===4?'web':'rss',
    url:'https://example.org/feed',interval:60,selector:'',last_checked:'',last_success:'',error:'',unread:1
  }));
  const articles = ['在海風裡，沿著北海岸慢慢走','霧散之後的檜木林','本週選讀｜書店裡的日常風景','從留白開始，重新認識版面','看見街角的老房子','給每個人的開放資料'].map((title,i)=>({
    id:10-i,feed_id:i+1,title,url:'https://example.org/',published:'2026-12-0'+(9-i)+'T01:30:00Z',read:false,starred:i===1,
    content:['清晨六點，我在金山下了車。街上的早餐店才剛拉起鐵門，空氣裡有一點海鹽的味道。沿著小路往前走，穿過最後一排矮房，海就在眼前。\n\n潮水退去，岩石間留下一窪一窪清澈的水。兩隻小白鷺站在岸邊，把細長的影子投在淺灘上。\n\n這趟散步沒有排好行程。累了就在堤岸坐一會兒，看漁船慢慢靠岸，再找間小店吃碗熱湯麵。',
      '沿著步道往上，陽光從枝葉之間落下，一路照亮腳邊的苔蘚。','小巷子裡的獨立書店，藏著一座城市的記憶。這週，我們拜訪了三位書店主人。',
      '翻開一本書，你會先注意到文字，還是紙張邊緣的空白？','一扇磨石子的窗框，留住了午後的光。','從一張地圖開始，整理社區裡的故事。'][i]
  }));
  let mutations = 0, legacy = false, ignoreOffset = false;
  await page.route('**/*', async route => {
    const req = route.request();
    const {pathname,searchParams:q,origin:host} = new URL(req.url());
    if (host !== origin) return route.abort();
    const reply = json => route.fulfill({json});
    if (pathname === '/accounts/ClientLogin') return route.fulfill({body:'Auth=fixture'});
    if (pathname.includes('/subscription/list')) return reply({subscriptions:[{title:'Google 訂閱',id:'feed/1'}]});
    if (pathname.includes('/unread-count')) return reply({unreadcounts:[]});
    if (pathname.includes('/stream/contents')) return reply({items:[{title:'Google 文章',id:'fixture',origin:{streamId:'feed/1'}}]});
    if (pathname === '/fever/') return reply({auth:1,feeds:[{id:1,title:'Fever 訂閱',url:''}],feeds_groups:[],groups:[],
      items:q.get('max_id')==='1'?[]:[{id:1,feed_id:1,title:'Fever 文章',html:'<p>文字</p><script>throw Error()</script>',url:'',created_on_time:1,is_read:0,is_saved:0}]});
    if (!pathname.startsWith('/api/v1/')) return route.continue();
    const path = pathname.slice(8);
    const headers = req.headers();
    if (headers.authorization !== 'Basic '+Buffer.from('reader:fixture').toString('base64') &&
        headers.authorization !== 'Bearer fixture') return route.fulfill({status:401,json:{error:'登入失敗'}});
    if (req.method() !== 'GET') {
      mutations++;
      assert.equal(headers['x-reader'],'1');
    }
    if (path === 'sync') return reply({cursor:1,more:false,changes:q.get('cursor')==='0'?
      [...feeds.map(value=>({entity:'feed',id:value.id,deleted:false,value})),...articles.map(value=>({entity:'article',id:value.id,deleted:false,value}))]:[]});
    if (path === 'status') return reply({ai:true});
    if (path === 'ask') return reply({answer:'模擬回答'});
    if (path === 'devices') return reply(req.method()==='POST'?{id:1,token:'test-only'}:[]);
    if (path === 'import') return reply({added:3,duplicates:2,failed:1});
    if (path === 'feeds') return reply(feeds);
    if (path === 'articles') {
      const offset = ignoreOffset ? 0 : Number(q.get('offset'));
      return reply(articles.filter(a=>(legacy||!q.has('before_id')||a.id<Number(q.get('before_id')))&&
        (!q.has('starred')||a.starred)&&(!q.has('unread')||!a.read))
        .slice(offset,offset+(ignoreOffset?50:Number(q.get('limit')))));
    }
    if (path.startsWith('articles/') && req.method()==='DELETE') {
      const index = articles.findIndex(a=>'articles/'+a.id===path);
      assert.ok(index >= 0);
      articles.splice(index,1);
      return reply({});
    }
    if (path.startsWith('articles/')) Object.assign(articles.find(a=>a.id===Number(path.split('/')[1])),req.postDataJSON());
    return reply({});
  });
  await mkdir('screenshots',{recursive:true});
  const shot = async name => {
    await page.evaluate(()=>document.fonts.ready);
    assert.equal(await page.evaluate(()=>document.body.scrollWidth<=innerWidth),true);
    await page.screenshot({path:'screenshots/'+name+'.png'});
  };
  const login = async () => {
    await page.fill('[name=password]','fixture');
    await page.click('[type=submit]');
    await page.waitForSelector('.entry');
  };
  const logout = async () => { await page.click('#settings'); await page.click('#logout'); };
  await page.goto(origin);
  await page.waitForSelector('[name=password]');
  await shot('login');
  await page.fill('[name=password]','incorrect');
  await page.click('[type=submit]');
  await page.waitForSelector('[role=alert]');
  await login();
  await page.waitForSelector('#ask');
  await shot('desktop');
  await page.click('#a10');
  await page.waitForSelector('#mark[title=標為未讀]');
  await page.keyboard.press('s');
  await page.waitForSelector('#star[aria-pressed=true]');
  await page.click('#saved');
  await page.waitForSelector('.entry');
  assert.equal(await page.locator('.entry').count(),2);
  await page.keyboard.press('j');
  await page.waitForSelector('#a9[aria-current=true]');
  await page.click('#ask');
  await page.fill('textarea','測試');
  await page.click('dialog [type=submit]');
  await page.getByText('模擬回答').waitFor();
  await page.click('#close');
  await page.click('#settings');
  await page.selectOption('[name=theme]','dark');
  await page.setInputFiles('[type=file]',{name:'sample.opml',mimeType:'text/xml',buffer:Buffer.from('<opml/>')});
  await page.click('dialog [type=submit]');
  await page.getByText(/新增 3 筆/).waitFor();
  await page.click('#close');
  await page.click('#settings');
  await page.click('#devices');
  await page.fill('input[name=name]','測試裝置');
  await page.click('dialog [type=submit]');
  await page.waitForSelector('input[readonly]');
  await page.click('#close');
  await page.setViewportSize({width:390,height:844});
  await shot('mobile-list');
  await page.click('#a10');
  await shot('mobile-reader');
  await page.click('#back');
  await page.click('#menu');
  await logout();
  await page.setViewportSize({width:1280,height:800});
  const newsletter = articles[2];
  const mail = id => ({...newsletter,id,title:'Issue '+id,read:true,
    content:newsletter.content.repeat(id===2?50:1)});
  const original = articles.splice(0,articles.length,...Array.from({length:52},(_,i)=>mail(52-i)));
  await login();
  await page.click('#a51');
  await page.keyboard.press('Escape');
  await page.click('#remove');
  await page.waitForSelector('dialog[open]');
  await page.evaluate(()=>window.dispatchEvent(new Event('online')));
  await page.waitForSelector('#a52[aria-current=true]');
  const prompt = await page.innerText('#panel b');
  const deletion = page.waitForRequest(req=>req.method()==='DELETE');
  await page.click('dialog [type=submit]');
  const path = new URL((await deletion).url()).pathname;
  assert.equal(prompt,'Issue 51');
  assert.equal(path,'/api/v1/articles/51');

  await page.waitForSelector('#a2');
  await page.click('#a2');
  await page.locator('#paper').evaluate(el=>el.scrollTop=150);
  legacy = true;
  articles.unshift(...Array.from({length:50},(_,i)=>mail(102-i)));
  await page.click('#more');
  await page.waitForSelector('#a1');
  assert.equal(await page.innerText('article h2'),'Issue 2');
  assert.equal(await page.locator('#paper').evaluate(el=>el.scrollTop),150);
  assert.equal(await page.locator('.entry').count(),51);
  assert.equal(await page.locator('#more').count(),0);
  await page.click('#all');
  await page.waitForSelector('#a102');
  await page.click('#more');
  await page.waitForSelector('#a2');
  assert.equal(await page.locator('.entry').count(),100);
  await page.click('#a2');
  await page.keyboard.press('j');
  await page.waitForSelector('#a1[aria-current=true]');
  await logout();
  const issue = id => ({...mail(id),read:false});
  await page.evaluate(() => {
    const send = window.fetch;
    window.articlePages = [];
    window.articleBytes = 34000;
    window.fetch = async (input,init) => {
      const url = new URL(input,location.href);
      if (url.pathname === '/api/v1/articles') {
        const limit = Number(url.searchParams.get('limit'));
        window.articlePages.push([Number(url.searchParams.get('offset')),limit]);
        if (limit * window.articleBytes > 16 * 1024 * 1024) throw 'RESPONSE_TOO_LARGE';
      }
      return send(input,init);
    };
    window.restoreFetch = () => window.fetch = send;
  });
  articles.splice(0,articles.length,...Array.from({length:600},(_,i)=>issue(600-i)));
  await login();
  await page.click('#more');
  await page.waitForSelector('#a501');
  assert.deepEqual(await page.evaluate(()=>window.articlePages.slice(-2)),[[50,500],[50,250]]);
  for (let id = 451; id > 0; id -= 50) {
    await page.click('#more');
    await page.waitForSelector('#a'+id);
  }
  assert.equal(await page.locator('.entry').count(),600);
  await logout();
  await page.evaluate(()=>{ window.articleBytes = 9 * 1024 * 1024; });
  articles.splice(0,articles.length,issue(3),issue(2),issue(1));
  await login();
  for (const id of [2,1]) {
    await page.click('#more');
    await page.waitForSelector('#a'+id);
  }
  await page.click('#more');
  await page.waitForSelector('#more',{state:'detached'});
  await logout();
  await page.evaluate(()=>{ window.restoreFetch(); });
  articles.splice(0,articles.length,...Array.from({length:3000},(_,i)=>issue(3000-i)));
  await login();
  for (let id = 2901; id > 0; id -= 50) {
    await page.click('#more');
    await page.waitForSelector('#a'+id);
  }
  assert.equal(await page.locator('.entry').count(),3000);
  await logout();
  articles.splice(0,articles.length,...Array.from({length:100},(_,i)=>issue(100-i)));
  await login();
  await page.click('#unread');
  await page.waitForSelector('#a51');
  articles.unshift(...Array.from({length:100},(_,i)=>issue(200-i)));
  await page.click('#more');
  await page.waitForSelector('#a1');
  assert.equal(await page.locator('.entry').count(),100);
  await page.click('#unread');
  await page.waitForSelector('#a200');
  articles.unshift(...Array.from({length:100},(_,i)=>issue(300-i)));
  ignoreOffset = true;
  await page.click('#more');
  await page.waitForSelector('#notice:has-text("重新整理")');
  ignoreOffset = false;
  for (const a of articles.slice(0,100)) a.read = true;
  await page.click('#more');
  await page.waitForSelector('#a101');
  assert.equal(await page.locator('.entry').count(),100);
  for (const a of articles.slice(100,120)) a.read = true;
  await page.click('#more');
  await page.waitForSelector('#a51');
  assert.equal(await page.locator('.entry').count(),150);
  await logout();
  for (legacy of [true,false]) {
    articles.splice(0,articles.length,...Array.from({length:100},(_,i)=>issue(100-i)));
    await login();
    await page.click('#unread');
    await page.waitForSelector('#a51');
    articles.unshift(...Array.from({length:10},(_,i)=>issue(110-i)));
    await page.click('#more');
    await page.waitForSelector('#a11');
    await page.waitForSelector('#a1');
    for (const a of articles.slice(0,10)) a.read = true;
    await page.click('#more');
    await page.waitForSelector('#more',{state:'detached'});
    assert.deepEqual(await page.locator('.entry').evaluateAll(rows=>rows.map(row=>row.id)),
      Array.from({length:100},(_,i)=>'a'+(100-i)));
    if (legacy) await logout();
  }
  await page.click('#unread');
  await page.waitForSelector('#a51');
  articles.splice(10,10);
  await page.click('#more');
  await page.waitForSelector('#a1');
  assert.equal(await page.locator('.entry').count(),100);
  await logout();
  articles.splice(0,articles.length,...original);
  for (const kind of ['google','fever']) {
    await page.selectOption('[name=kind]',kind);
    await page.fill('[name=base]',origin+(kind==='fever'?'/fever/':''));
    await page.fill('[name=username]','reader');
    await login();
    assert.match(await page.innerText('article h2'),/Google 文章|Fever 文章/);
    if (kind === 'fever') assert.equal(await page.innerText('.copy'),'文字');
    assert.equal(await page.locator('#ask').count(),0);
    await logout();
  }
  articles.unshift(...Array.from({length:50},(_,i)=>mail(60-i)));
  await page.selectOption('[name=kind]','gleanleaf');
  await page.locator('input[type=checkbox]').first().check();
  await page.locator('input[type=checkbox]').last().check();
  await login();
  await page.click('#more');
  await page.waitForSelector('#a5');
  assert.equal(await page.locator('.entry').count(),56);
  await page.click('#settings');
  assert.equal(await page.locator('#devices').count(),0);
  assert.ok(mutations >= 6);
  assert.equal(await page.evaluate(()=>JSON.stringify(localStorage).includes('fixture')),false);
  await page.evaluate(()=>navigator.serviceWorker.ready.then(()=>true));
  await page.context().setOffline(true);
  await page.reload();
  await page.waitForSelector('[name=password]');
  assert.deepEqual(errors,[]);
  console.log('Browser checks passed');
} finally {
  await browser?.close();
  server.httpServer.close();
}
