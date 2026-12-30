import { chromium } from 'playwright';
import { spawn } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import assert from 'node:assert/strict';
import path from 'node:path';
import { mkdir } from 'node:fs/promises';

await mkdir('.svelte-kit',{recursive:true});

const password = randomUUID();
const addr = '127.0.0.1:19732';
const server = spawn(path.resolve(process.argv[2]),['serve'],{
  cwd:'..', env:{PATH:process.env.PATH,GLEANLEAF_DB:path.resolve('.svelte-kit/'+randomUUID()+'.db'),
    GLEANLEAF_ADDR:addr,GLEANLEAF_PASSWORD:password},stdio:'inherit'
});
let browser;
try {
  browser = await chromium.launch();
  const page = await browser.newPage();
  page.setDefaultTimeout(6000);
  page.on('pageerror',e=>console.error(e.message));
  page.on('response',r=>{ if (r.status()>=400) console.error(new URL(r.url()).pathname,r.status()); });
  for(let i=0; i<100; i++) {
    if (server.exitCode !== null) throw Error('Server exited '+server.exitCode);
    if (await fetch('http://'+addr).then(r=>r.status).catch(()=>false)) break;
    await new Promise(resolve=>setTimeout(resolve,100));
  }
  await page.goto('http://'+addr);
  const login = async secret => {
    await page.fill('[name=password]',secret);
    await page.click('[type=submit]');
    await page.waitForSelector('#settings');
  };
  await login(password);
  await page.click('#settings');
  await page.setInputFiles('[type=file]',{name:'test.eml',mimeType:'message/rfc822',
    buffer:Buffer.from('From: Demo <demo@example.org>\r\nSubject: Test Newsletter\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\nTest body')});
  await page.click('dialog [type=submit]');
  await page.getByText('已匯入電子報。').waitFor();
  await page.click('#close');
  await page.click('.entry');
  await page.waitForSelector('#mark[title=標為未讀]');
  await page.click('#star');
  await page.waitForSelector('#star[aria-pressed=true]');
  await page.click('#settings');
  await page.click('#devices');
  await page.fill('[name=name]','Demo');
  await page.click('dialog [type=submit]');
  const token = await page.inputValue('input[readonly]');
  assert.ok(token.length>10);
  await page.click('#close');
  await page.click('#settings');
  await page.click('#logout');
  await page.locator('[type=checkbox]').first().check();
  await page.locator('[type=checkbox]').last().check();
  await login(token);
  await page.click('#saved');
  await page.waitForSelector('#star[aria-pressed=true]');
  assert.equal(await page.innerText('article h2'),'Test Newsletter');
  for (const kind of ['google','fever']) {
    await page.click('#settings');
    await page.click('#logout');
    await page.selectOption('[name=kind]',kind);
    await page.fill('[name=base]','http://'+addr+(kind==='fever'?'/fever/':''));
    await page.fill('[name=username]','reader');
    await login(password);
    await page.click('#saved');
    await page.waitForSelector('#star[aria-pressed=true]');
    assert.equal(await page.innerText('article h2'),'Test Newsletter');
  }
  await page.evaluate(()=>navigator.serviceWorker.ready.then(()=>true));
  await page.context().setOffline(true);
  await page.reload();
  await page.locator('[type=checkbox]').first().check();
  await page.locator('[type=checkbox]').last().check();
  await login(token);
  await page.waitForSelector('.entry');
  console.log('Engine checks passed');
} finally {
  await browser?.close();
  server.kill();
}
