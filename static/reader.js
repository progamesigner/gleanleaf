'use strict';

const $ = selector => document.querySelector(selector);
const icons = {
  plus:'M5 12h14M12 5v14', close:'M5 5l14 14M5 19 19 5', menu:'M3 5h18M3 12h18M3 19h18',
  up:'m6 15 6-6 6 6', down:'m6 9 6 6 6-6', left:'m15 6-6 6 6 6',
  settings:'M3 7h4m4 0h10M3 17h10m4 0h4M7 4h4v6H7zM13 14h4v6h-4z',
  keys:'M2 5h20v14H2zM6 9h.1M10 9h.1M14 9h.1M18 9h.1M8 14h8',
  refresh:'M20 10a8 8 0 1 0-1 7M20 4v6h-6',
  type:'M3 18 9 4l6 14M6 12h6M16 11h4v7h-4v-4h4',
  trash:'M3 6h18M9 3h6M6 6l1 15h10l1-15M10 10v7M14 10v7',
  read:'m4 12 5 5L20 6', unread:'M20 12a8 8 0 1 1-8-8M21 6a3 3 0 1 1-6 0 3 3 0 0 1 6 0',
  folder:'M2 5h8l2 3h10v12H2z', rss:'M4 4a16 16 0 0 1 16 16M4 10a10 10 0 0 1 10 10M6 19a1 1 0 1 1-2 0 1 1 0 1 1 2 0',
  newsletter:'M2 5h20v14H2zM2 6l10 8L22 6',
  web:'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0M3 12h18M12 3q-8 9 0 18 8-9 0-18',
  book:'M12 6Q8 3 2 4v15q6-1 10 2 4-3 10-2V4Q16 3 12 6v15',
  open:'M10 5H4v15h15v-6M14 4h6v6M20 4 10 14'
};
function node(tag, value, className = '') {
  const el = document.createElement(tag);
  el.textContent = value;
  el.className = className;
  return el;
}
function icon(name) {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.setAttribute('viewBox','0 0 24 24');
  svg.setAttribute('aria-hidden','true');
  const path = document.createElementNS(svg.namespaceURI,'path');
  path.setAttribute('d',icons[name]);
  svg.append(path);
  return svg;
}
function button(text, action, style) {
  const el = node('button', text, style);
  el.onclick = action;
  return el;
}
for (const el of document.querySelectorAll('[data-icon]')) {
  el.prepend(icon(el.dataset.icon));
  if (el.title) el.setAttribute('aria-label',el.title);
}
const [nameZh, nameEn] = document.title.split(' ');
$('#brand').append(node('b',nameZh),' ',nameEn);

const dialog = $('dialog');
const panel = $('#panel');
const paper = $('#paper');
const items = $('#items');
const view = mode => document.body.dataset.view = mode;
let feeds = [], articles = [], folder = '', feedId = null, unread = false;
let current, version = 0, more = false, noticeTimer;
const source = id => feeds.find(feed => feed.id === id);
const belongs = (feed,path) => !path || feed.folder === path || feed.folder.startsWith(path + '/');
const count = path => feeds.reduce((sum,f) => sum + (belongs(f,path) ? f.unread : 0),0);
function date(value, full = false) {
  if (!value || isNaN(Date.parse(value))) return '';
  const time = new Date(value);
  const sameYear = time.getFullYear() === new Date().getFullYear();
  return time.toLocaleString('zh-TW', {
    year:full || !sameYear ? 'numeric' : undefined, month:'numeric', day:'numeric',
    hour:'2-digit',minute:'2-digit',hour12:false
  });
}
function notify(text) {
  clearTimeout(noticeTimer);
  $('#notice').textContent = text;
  noticeTimer = setTimeout(() => $('#notice').textContent = '', 5500);
}
function error(e) {
  if (dialog.open) $('#problem').textContent = e.message;
  else notify(e.message);
}
async function api(path, method = 'GET', data) {
  const headers = {};
  let body;
  if (method !== 'GET') headers['X-Reader'] = '1';
  if (data instanceof FormData) body = data;
  else if (data) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(data);
  }
  let res;
  try {
    res = await fetch('/api/' + path, {method, headers, body});
  } catch {
    throw Error('連不上伺服器，請檢查網路後再試。');
  }
  if (res.ok && path === 'export') return res.blob();
  const result = await res.json().catch(() => null);
  if (!res.ok || !result) throw Error(result?.error || '伺服器回應異常，請稍後再試。');
  return result;
}

function navigate(id, path = '') {
  feedId = id;
  folder = path;
  view('list');
  $('h1').focus();
  load();
}
function drawNav() {
  const nav = $('nav');
  const fragment = document.createDocumentFragment();
  function row(feed, path, depth) {
    const label = feed?.title || path.split('/').pop() || '所有文章';
    const el = button('', () => navigate(feed?.id ?? null, path), path ? 'folder' : '');
    el.append(icon(feed?.kind || (path ? 'folder' : 'book')),node('span',label));
    el.title = feed?.error ? label + ' · ' + feed.error : label;
    if (feed?.error) el.append(node('b','!','warn'));
    const total = feed?.unread ?? count(path);
    if (total) el.append(node('small',total));
    el.style.setProperty('--indent', Math.min(depth,3)*14 + 'px');
    el.setAttribute('aria-current',feed ? feed.id === feedId : !feedId && folder === path);
    fragment.append(el);
  }
  row(null,'',0);
  fragment.append(node('h3','訂閱來源 · ' + feeds.length));
  const paths = new Set();
  for (const f of feeds) {
    let path = '';
    for (const part of f.folder.split('/').filter(Boolean)) {
      path = path ? path + '/' + part : part;
      paths.add(path);
    }
  }
  for (const path of ['', ...[...paths].sort()]) {
    const depth = path ? path.split('/').length : 0;
    if (path) row(null,path,depth-1);
    for (const feed of feeds) if (feed.folder === path) row(feed,'',depth);
  }
  nav.replaceChildren(fragment);
  $('#unread span').textContent = source(feedId)?.unread ?? count(folder);
}
function drawHeading() {
  const feed = source(feedId);
  $('h1').textContent = feed?.title || folder || '所有文章';
  $('h1').title = $('h1').textContent;
  $('#edit').hidden = !feed;
  $('#refresh').hidden = feed?.kind === 'newsletter';
  const label = feed ? '更新這個訂閱' : '更新所有訂閱';
  $('#refresh').title = label;
  $('#refresh').setAttribute('aria-label',label);
  const status = $('#status');
  status.replaceChildren();
  if (feed && feed.kind !== 'newsletter') {
    status.append(node('p','上次檢查　' + (date(feed.last_checked,true) || '尚未檢查')),
      node('p','上次成功　' + (date(feed.last_success,true) || '尚未成功')));
    if (feed.error) status.append(node('p',feed.error,'warn'));
  } else if (!feed) {
    const broken = feeds.filter(f => belongs(f,folder) && f.error);
    if (broken.length) status.append(button(broken.length + ' 個訂閱更新失敗，查看原因', () => {
      modal('更新失敗');
      for (const f of broken) panel.append(button(f.title, () => {
        dialog.close();
        navigate(f.id);
      }),node('p',f.error,'warn'));
    },'warn'));
  }
}
function entry(a) {
  const el = button('', () => select(a),'entry');
  el.id = 'a' + a.id;
  const meta = node('div','','meta');
  meta.append(node('span',source(a.feed_id)?.title),node('time',date(a.published)));
  el.append(meta,node('b',a.title || '無標題'),node('span',a.content.slice(0,180),'summary'));
  el.classList.toggle('unseen',!a.read);
  el.setAttribute('aria-current',a === current);
  return el;
}
function empty(title, text) {
  const el = node('div','','empty');
  const art = node('img','');
  art.src = '/static/hills.svg';
  art.alt = '';
  el.append(art,node('h3',title),node('p',text));
  return el;
}
function drawArticle() {
  const a = current;
  const index = articles.indexOf(a);
  $('#prev').disabled = index < 1;
  $('#next').disabled = !a || (!more && index === articles.length - 1);
  $('#remove').hidden = source(a?.feed_id)?.kind !== 'newsletter';
  $('#mark').hidden = !a;
  paper.scrollTop = 0;
  if (!a) {
    const start = !feeds.length;
    const el = start ? empty('加入第一個訂閱','貼上 RSS 或網頁網址，或從 OPML 檔案匯入訂閱清單。')
      : unread ? empty('都讀完了','切換到「全部」就能重讀之前的文章。')
      : empty('還沒有文章','更新訂閱後，新文章會出現在這裡。');
    if (start) el.append(button('新增訂閱',() => edit(),'primary'),button('匯入檔案',settings));
    else if (unread) el.append(button('顯示全部',() => filter(false)));
    else if (source(feedId)?.kind === 'newsletter') el.append(button('匯入電子報',settings,'primary'));
    else el.append(button('更新訂閱',refresh,'primary'));
    paper.replaceChildren(el);
    const summary = node('div','','empty');
    summary.append(node('p',start ? '尚未訂閱任何來源' : el.querySelector('h3').textContent));
    if (start) summary.append(button('匯入檔案',settings));
    items.replaceChildren(summary);
    return;
  }
  const article = node('article','');
  const meta = node('div','','meta');
  meta.append(node('span',source(a.feed_id)?.title),node('time',date(a.published,true)));
  article.append(meta,node('h2',a.title || '無標題'),node('div',a.content || '這篇文章沒有內文。','copy'));
  if (/^https?:\/\//i.test(a.url)) {
    const link = node('a','閱讀原文','link');
    link.href = a.url;
    link.target = '_blank';
    link.rel = 'noopener noreferrer';
    link.append(icon('open'));
    article.append(link);
  }
  paper.replaceChildren(article);
  drawMark();
}
function drawMark() {
  $('#mark').replaceChildren(icon(current.read ? 'unread' : 'read'),current.read ? '標為未讀' : '標為已讀');
  $('#mark').disabled = !!current.pending;
}
async function mark(a) {
  if (!a || a.pending) return;
  a.pending = true;
  drawMark();
  const read = !a.read;
  try {
    await api('articles/' + a.id,'PATCH',{read});
    if (!articles.includes(a)) return load();
    a.read = read;
    const f = source(a.feed_id);
    if (f) f.unread = Math.max(0,f.unread + (read ? -1 : 1));
    $('#a' + a.id)?.classList.toggle('unseen',!read);
    drawNav();
  } catch (e) { error(e); }
  finally {
    a.pending = false;
    if (a === current) drawMark();
  }
}
function select(a) {
  if (!a) return;
  $('.entry[aria-current=true]')?.setAttribute('aria-current',false);
  current = a;
  const el = $('#a' + a.id);
  el.setAttribute('aria-current',true);
  el.scrollIntoView({block:'nearest'});
  view('article');
  drawArticle();
  paper.focus({preventScroll:true});
  if (!a.read) mark(a);
}

async function load(append = false) {
  const token = ++version;
  if (append) $('#more').disabled = true;
  else {
    current = null;
    articles = [];
    items.replaceChildren(node('p','正在載入…','empty'));
    paper.replaceChildren();
    $('#mark').hidden = $('#remove').hidden = true;
    $('#status').replaceChildren();
    $('#prev').disabled = $('#next').disabled = true;
  }
  const params = new URLSearchParams({limit:50,offset:articles.filter(a => !unread || !a.read).length});
  if (feedId) params.set('feed',feedId);
  if (folder) params.set('folder',folder);
  if (unread) params.set('unread',1);
  try {
    const [sources, rows] = await Promise.all([append ? feeds : api('feeds'),api('articles?' + params)]);
    if (version !== token) return;
    feeds = sources;
    drawNav();
    drawHeading();
    if (!append) items.replaceChildren();
    $('#more')?.remove();
    for (const a of rows) {
      if (articles.some(old => old.id === a.id)) continue;
      articles.push(a);
      items.append(entry(a));
    }
    more = rows.length === 50;
    if (more) {
      const el = button('載入更多',() => load(true));
      el.id = 'more';
      items.append(el);
    }
    if (!append) {
      current = articles[0];
      $('.entry')?.setAttribute('aria-current',true);
      drawArticle();
    } else $('#next').disabled = !more && current === articles.at(-1);
  } catch (e) {
    if (version !== token) return;
    if (append) {
      $('#more').disabled = false;
      error(e);
    } else {
      view('list');
      const el = node('div','','empty');
      el.append(node('p',e.message,'warn'),button('重新載入',() => load(),'primary'));
      items.replaceChildren(el);
    }
  }
}
async function move(step) {
  const index = articles.indexOf(current) + step;
  if (more && index === articles.length && $('#more') && !$('#more').disabled) await load(true);
  select(articles[index]);
}
function filter(value) {
  unread = value;
  $('#all').setAttribute('aria-pressed',!value);
  $('#unread').setAttribute('aria-pressed',value);
  view('list');
  load();
}
async function refresh() {
  const control = $('#refresh');
  if (control.disabled || control.hidden) return;
  control.disabled = true;
  notify('正在更新訂閱…');
  try {
    const token = version;
    const {added, failed} = await api('refresh','POST',feedId ? {feed_id:feedId} : {});
    if (token === version && current && document.body.dataset.view === 'article') {
      const updated = await api('feeds');
      if (token === version) {
        feeds = updated;
        drawNav();
        drawHeading();
        if (added) $('#status').prepend(button('查看新文章',() => navigate(feedId,folder)));
      }
    } else if (token === version) await load();
    notify('新增 ' + added + ' 篇文章' + (failed ? '，' + failed + ' 個訂閱更新失敗' : '。'));
  } catch (e) { error(e); }
  finally { control.disabled = false; }
}

function modal(title, html = '') {
  $('#heading').textContent = title;
  $('#problem').textContent = '';
  panel.innerHTML = html;
  if (!dialog.open) dialog.showModal();
  dialog.scrollTop = 0;
}
function submit(form, action) {
  form.onsubmit = async event => {
    event.preventDefault();
    const save = form.querySelector('[type=submit]');
    if (save.disabled) return;
    save.disabled = true;
    $('#problem').textContent = '';
    try { await action(new FormData(form)); }
    catch (e) { error(e); }
    finally { save.disabled = false; }
  };
}
function confirmRemove(feed, article) {
  modal(article ? '刪除這封電子報？' : '刪除這個訂閱？',
    '<form><b></b><p></p><div class="actions"><button type="button">取消</button><button class="danger" type="submit">確定刪除</button></div></form>');
  $('#panel b').textContent = (article || feed).title;
  $('#panel p').textContent = article ? '刪除後就無法復原。' : '這個訂閱的文章也會一併刪除，刪除後就無法復原。';
  $('#panel button').onclick = () => dialog.close();
  submit($('#panel form'),async () => {
    await api(article ? 'articles/' + article.id : 'feeds/' + feed.id,'DELETE');
    dialog.close();
    navigate(article ? feedId : null,article ? folder : '');
  });
}
function edit(feed) {
  modal(feed ? '編輯訂閱' : '新增訂閱',`
    <form>
      <label>類型<select name="kind"><option value="rss">RSS 或 Atom</option><option value="web">追蹤網頁變動</option><option value="newsletter">電子報</option></select></label>
      <label>訂閱名稱<input name="title" required></label>
      <label>網址<input name="url" type="url" placeholder="https://" required></label>
      <label>CSS 選擇器<input name="selector" placeholder="例如 article"><small>指定要追蹤的區塊，留白則追蹤整頁。</small></label>
      <label>資料夾<input name="folder" list="folders" placeholder="例如 生活/旅行"><small>用半形斜線 / 分隔多層資料夾。</small></label>
      <datalist id="folders"></datalist>
      <label>每隔幾分鐘檢查一次？<input name="interval" type="number" min="5" value="60" required></label>
      <div class="actions"><button class="danger" type="button">刪除訂閱</button><button class="primary" type="submit"></button></div>
    </form>`);
  const form = $('#panel form');
  const fields = form.elements;
  for (const key of ['title','url','kind','selector','folder','interval']) {
    if (feed) fields[key].value = feed[key];
  }
  if (!feed) fields.folder.value = folder;
  for (const path of new Set(feeds.map(f => f.folder).filter(Boolean))) $('#folders').append(new Option(path,path));
  const mail = feed?.kind === 'newsletter';
  fields.kind.lastChild.hidden = !mail;
  fields.kind.disabled = mail;
  function toggle() {
    for (const key of ['url','selector','interval']) {
      const field = fields[key];
      field.disabled = field.parentElement.hidden = mail || (key === 'selector' && fields.kind.value !== 'web');
    }
  }
  fields.kind.onchange = toggle;
  toggle();
  $('#panel .danger').hidden = !feed;
  $('#panel .danger').onclick = () => confirmRemove(feed);
  $('#panel .primary').textContent = feed ? '儲存' : '加入訂閱';
  fields.title.focus();
  submit(form,async data => {
    const body = Object.fromEntries(data);
    if (!mail) {
      body.interval = Number(body.interval);
      body.selector ||= '';
    }
    const result = await api(feed ? 'feeds/' + feed.id : 'feeds',feed ? 'PATCH' : 'POST',body);
    dialog.close();
    navigate(feed?.id ?? result.id ?? null);
    notify(feed ? '已儲存訂閱設定' : '已加入訂閱');
  });
}

const systemDark = matchMedia('(prefers-color-scheme: dark)');
const prefs = {theme:'auto',size:'19',face:'serif'};
try {
  for (const key in prefs) prefs[key] = localStorage.getItem(key) || prefs[key];
} catch {}
function applyPrefs() {
  const root = document.documentElement;
  root.dataset.theme = prefs.theme === 'auto' ? (systemDark.matches ? 'dark' : 'light') : prefs.theme;
  root.style.setProperty('--size',prefs.size + 'px');
  root.style.setProperty('--face',prefs.face === 'sans' ? 'var(--sans)' : 'var(--serif)');
}
systemDark.onchange = applyPrefs;
applyPrefs();
function settings() {
  modal('設定與匯入',`
    <label>外觀<select name="theme"><option value="auto">跟隨系統</option><option value="light">淺色</option><option value="dark">深色</option></select></label>
    <label>內文字型<select name="face"><option value="serif">宋體</option><option value="sans">黑體</option></select></label>
    <label>內文字級<select name="size"><option>16</option><option>19</option><option>22</option><option>26</option></select></label>
    <small>閱讀設定會保存在這個瀏覽器。</small>
    <h3>匯入檔案</h3>
    <form><label>訂閱清單（.opml）或單封電子報（.eml）<input type="file" name="file" accept=".opml,.xml,.eml" required></label>
      <button type="submit" class="primary">匯入</button></form>
    <button id="export">匯出 OPML 訂閱清單</button>
    <small>OPML 不含文章和閱讀紀錄。訂閱網址可能含有私人存取碼，請妥善保管檔案。</small>`);
  for (const el of panel.querySelectorAll('select')) {
    el.value = prefs[el.name];
    el.onchange = () => {
      prefs[el.name] = el.value;
      applyPrefs();
      try { localStorage.setItem(el.name,el.value); }
      catch { $('#problem').textContent = '瀏覽器無法儲存設定，這次變更只在本頁生效。'; }
    };
  }
  submit($('#panel form'),async data => {
    const mail = /\.eml$/i.test(data.get('file').name);
    const res = await api(mail ? 'newsletter' : 'import','POST',data);
    modal('匯入結果');
    panel.append(node('p',mail ? '已匯入電子報。' : '新增 ' + res.added + ' 筆，重複 ' + res.duplicates + ' 筆，失敗 ' + res.failed + ' 筆。'),
      button('完成',() => dialog.close(),'primary'));
    navigate(null);
  });
  $('#export').onclick = async () => {
    try {
      const link = node('a','');
      link.href = URL.createObjectURL(await api('export'));
      link.download = 'subscriptions.opml';
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href),30000);
    } catch (e) { error(e); }
  };
}
function help() {
  modal('鍵盤快速鍵',`
    <p><kbd>J / K</kbd>下一篇／上一篇</p>
    <p><kbd>Enter</kbd>開啟目前文章</p>
    <p><kbd>M</kbd>切換已讀或未讀</p>
    <p><kbd>U</kbd>切換全部或未讀</p>
    <p><kbd>R</kbd>更新訂閱</p>
    <p><kbd>Esc</kbd>關閉視窗或回到清單</p>
    <p><kbd>?</kbd>顯示快速鍵</p>`);
}
function back() {
  view('list');
  if (current) $('#a' + current.id).focus();
  else $('h1').focus();
}
$('#back').onclick = $('#closeNav').onclick = back;
$('#menu').onclick = () => { view('nav'); $('#closeNav').focus(); };
$('#settings').onclick = $('#type').onclick = settings;
$('#close').onclick = () => dialog.close();
$('#help').onclick = help;
$('#edit').onclick = () => edit(source(feedId));
$('#add').onclick = $('#mobileAdd').onclick = () => edit();
$('#mark').onclick = () => mark(current);
$('#remove').onclick = () => confirmRemove(null,current);
$('#prev').onclick = () => move(-1);
$('#next').onclick = () => move(1);
$('#refresh').onclick = refresh;
$('#all').onclick = () => filter(false);
$('#unread').onclick = () => filter(true);
document.addEventListener('keydown', event => {
  if (dialog.open || event.ctrlKey || event.altKey || event.metaKey || event.isComposing) return;
  if (event.key === 'Enter' && event.target.closest('button,a')) return;
  const keys = new Map([
    ['j',() => move(1)],['k',() => move(-1)],['m',() => mark(current)],
    ['u',() => filter(!unread)],['r',refresh],['?',help],['escape',back],['enter',() => select(current)]
  ]);
  const action = keys.get(event.key.toLowerCase());
  if (action) {
    event.preventDefault();
    action();
  }
});
load();
